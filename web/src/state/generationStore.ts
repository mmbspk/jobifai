import { useSyncExternalStore } from 'react'
import { resumeApi, type SalarySuggestion, type TailoredOptions } from '../api/resume'
import { ApiError, isAbortError } from '../api/client'
import type { HalalVerdict, QuestionAnswer } from '../types'

export type GenTab = 'resume' | 'cover' | 'evaluate' | 'questions' | 'salary'

/** Held per-tab between network attempts so retries reuse the same billing key. */
type PendingKey = { key: string; fingerprint: string }

export const STEPS: Record<string, string[]> = {
  resume_tailored: ['Fetching job description…', 'Analysing requirements…', 'Tailoring your profile…', 'Rendering PDF…'],
  resume_base:     ['Loading profile…', 'Rendering PDF…'],
  cover_tailored:  ['Fetching job description…', 'Analysing requirements…', 'Writing cover letter…', 'Rendering PDF…'],
  cover_base:      ['Loading profile…', 'Writing cover letter…', 'Rendering PDF…'],
  evaluate:        ['Fetching job description…', 'Evaluating fit…'],
  questions:       ['Fetching job description…', 'Answering questions…'],
  salary:          ['Fetching job description…', 'Researching salary ranges…'],
}

export type FormState = {
  jobUrl: string
  jobDesc: string
  market: string
  promptHint: string
  linkedinUrl: string
  githubUrl: string
  resumeFile: File | null
  questions: Array<{ id: number; value: string }>
}

export type InFlight = { step: number; activeStepKey: string }

export type GenerationState = {
  form: FormState
  inFlight: Partial<Record<GenTab, InFlight>>
  outputs: {
    resume?: { pdfUrl: string; versionId?: string }
    cover?: { pdfUrl: string; versionId?: string }
    evaluate?: { scoreResult: { score: number; reasoning: string }; halalResult: HalalVerdict | null }
    questions?: { answers: QuestionAnswer[] }
    salary?: SalarySuggestion
  }
  errors: Partial<Record<GenTab, string>>
  urlAlerts: Partial<Record<GenTab, boolean>>
}

const initialForm = (): FormState => ({
  jobUrl: '', jobDesc: '', market: '',
  promptHint: '', linkedinUrl: '', githubUrl: '',
  resumeFile: null,
  questions: [{ id: 0, value: '' }],
})

let state: GenerationState = {
  form: initialForm(),
  inFlight: {},
  outputs: {},
  errors: {},
  urlAlerts: {},
}

const abortControllers: Partial<Record<GenTab, AbortController>> = {}
/** Survives across startGenerate calls so retries reuse the same billing key. */
const pendingKeys: Partial<Record<GenTab, PendingKey>> = {}

/**
 * Stable fingerprint of all inputs that materially determine the rendered output.
 * A change to any of these → different render → new idempotency key.
 *
 * Only applied for resume/cover tabs (the tabs that use the pending-key mechanism).
 * Evaluate and questions tabs never touch pendingKeys.
 */
function computeFingerprint(tab: GenTab, f: FormState, skipUrlFetch: boolean): string {
  const mode = tab === 'resume' || tab === 'cover'
    ? (() => {
        const hasDesc = f.jobDesc.trim().length > 20
        const hasUrl = f.jobUrl.trim().startsWith('http')
        const useTailored = skipUrlFetch ? hasDesc : (hasUrl || hasDesc)
        return `${tab}_${useTailored ? 'tailored' : 'base'}`
      })()
    : tab
  const fileId = f.resumeFile
    ? { name: f.resumeFile.name, size: f.resumeFile.size, type: f.resumeFile.type, lastModified: f.resumeFile.lastModified }
    : null
  return JSON.stringify({
    mode,
    jobUrl: f.jobUrl.trim(),
    jobDesc: f.jobDesc.trim(),
    skipUrlFetch,
    market: f.market.trim(),
    promptHint: f.promptHint.trim(),
    linkedinUrl: f.linkedinUrl.trim(),
    githubUrl: f.githubUrl.trim(),
    resumeFile: fileId,
  })
}

const listeners = new Set<() => void>()
function emit() {
  state = { ...state }
  listeners.forEach(l => l())
}

function revokePdf(tab: GenTab) {
  const out = state.outputs[tab]
  if (out && 'pdfUrl' in out && out.pdfUrl) {
    try { URL.revokeObjectURL(out.pdfUrl) } catch { /* ignore */ }
  }
}

export const generationStore = {
  getSnapshot(): GenerationState { return state },
  subscribe(listener: () => void): () => void {
    listeners.add(listener)
    return () => listeners.delete(listener)
  },

  setForm(patch: Partial<FormState>) {
    state.form = { ...state.form, ...patch }
    emit()
  },

  clearOutput(tab: GenTab) {
    revokePdf(tab)
    const next = { ...state.outputs }
    delete next[tab]
    state.outputs = next
    emit()
  },

  setUrlAlert(tab: GenTab, v: boolean) {
    if (!!state.urlAlerts[tab] === v) return
    state.urlAlerts = { ...state.urlAlerts, [tab]: v || undefined }
    emit()
  },

  setError(tab: GenTab, v: string | null) {
    state.errors = { ...state.errors, [tab]: v ?? undefined }
    emit()
  },

  cancelGenerate(tab: GenTab) {
    abortControllers[tab]?.abort()
  },

  async startGenerate(tab: GenTab, skipUrlFetch: boolean, halalFilter: boolean): Promise<void> {
    if (state.inFlight[tab]) return

    const controller = new AbortController()
    abortControllers[tab] = controller
    const signal = controller.signal

    const f = state.form

    // Stable idempotency key for billing deduplication.
    // Only resume and cover tabs use the pending-key mechanism — evaluate and questions
    // do not have PDF billing and do not need retry-safe idempotency keys.
    // Reuse the key stored from a prior uncertain failure (timeout/abort) when the
    // inputs haven't changed, so a retry doesn't double-bill.
    // Generate a fresh key when the inputs have changed or no prior key exists.
    let idempotencyKey: string = crypto.randomUUID()
    if (tab === 'resume' || tab === 'cover') {
      const fingerprint = computeFingerprint(tab, f, skipUrlFetch)
      const prior = pendingKeys[tab]
      idempotencyKey = (prior && prior.fingerprint === fingerprint)
        ? prior.key
        : crypto.randomUUID()
      pendingKeys[tab] = { key: idempotencyKey, fingerprint }
    }

    const hasJobInput = f.jobUrl.trim().startsWith('http') || f.jobDesc.trim().length > 20
    const hasDescAsContext = f.jobDesc.trim().length > 20

    let activeStepKey: string = tab
    if (tab === 'resume' || tab === 'cover') {
      const useTailored = skipUrlFetch ? hasDescAsContext : hasJobInput
      activeStepKey = useTailored ? `${tab}_tailored` : `${tab}_base`
    }

    revokePdf(tab)
    const nextOutputs = { ...state.outputs }
    delete nextOutputs[tab]
    state.outputs = nextOutputs
    state.errors = { ...state.errors, [tab]: undefined }
    state.urlAlerts = { ...state.urlAlerts, [tab]: undefined }
    state.inFlight = { ...state.inFlight, [tab]: { step: 0, activeStepKey } }
    emit()

    const steps = STEPS[activeStepKey]
    const timers: ReturnType<typeof setTimeout>[] = []
    steps.forEach((_, i) => {
      if (i > 0) {
        timers.push(setTimeout(() => {
          const cur = state.inFlight[tab]
          if (cur) {
            state.inFlight = { ...state.inFlight, [tab]: { ...cur, step: i } }
            emit()
          }
        }, i * 1400))
      }
    })

    let versionId: string | undefined
    const opts: TailoredOptions = {
      onVersion: id => { versionId = id },
      jobUrl: f.jobUrl || undefined,
      jobDescription: f.jobDesc || undefined,
      skipUrlFetch,
      promptHint: f.promptHint || undefined,
      linkedinUrl: f.linkedinUrl || undefined,
      githubUrl: f.githubUrl || undefined,
      resumeFile: f.resumeFile || undefined,
      market: f.market || undefined,
      signal,
      idempotencyKey,
    }

    try {
      let succeeded = false
      if (tab === 'resume') {
        const useTailored = skipUrlFetch ? hasDescAsContext : hasJobInput
        const blob = useTailored
          ? await resumeApi.generateTailored(opts)
          : await resumeApi.generate(
            f.resumeFile || undefined,
            f.promptHint || undefined,
            f.linkedinUrl || undefined,
            f.githubUrl || undefined,
            f.market || undefined,
            signal,
            idempotencyKey,
            opts.onVersion,
          )
        state.outputs = { ...state.outputs, resume: { pdfUrl: URL.createObjectURL(blob), versionId } }
        succeeded = true
      } else if (tab === 'cover') {
        const blob = await resumeApi.generateCoverLetter(opts)
        state.outputs = { ...state.outputs, cover: { pdfUrl: URL.createObjectURL(blob), versionId } }
        succeeded = true
      } else if (tab === 'questions') {
        const nonEmpty = f.questions.filter(q => q.value.trim()).map(q => q.value.trim())
        const answers = await resumeApi.answerQuestions({
          jobUrl: f.jobUrl || undefined,
          jobDescription: f.jobDesc || undefined,
          questions: nonEmpty,
          signal,
        })
        state.outputs = { ...state.outputs, questions: { answers } }
        succeeded = true
      } else if (tab === 'salary') {
        const salary = await resumeApi.suggestSalary({
          jobUrl: f.jobUrl || undefined,
          jobDescription: f.jobDesc || undefined,
          market: f.market || undefined,
          promptHint: f.promptHint || undefined,
          signal,
        })
        state.outputs = { ...state.outputs, salary }
        succeeded = true
      } else {
        const halalOpts = {
          jobUrl: f.jobUrl || undefined,
          jobDescription: f.jobDesc || undefined,
          skipUrlFetch,
          signal,
        }
        const [scoreResult, halalResult] = await Promise.all([
          resumeApi.evaluate(opts),
          halalFilter ? resumeApi.checkHalal(halalOpts).catch(e => (isAbortError(e) ? Promise.reject(e) : null)) : Promise.resolve(null),
        ])
        state.outputs = { ...state.outputs, evaluate: { scoreResult, halalResult } }
        succeeded = true
      }
      if (succeeded) {
        if (tab === 'resume' || tab === 'cover') delete pendingKeys[tab]
      }
    } catch (e: unknown) {
      if (isAbortError(e) || signal.aborted) return
      if (e instanceof ApiError && e.code === 'url_unreachable') {
        state.urlAlerts = { ...state.urlAlerts, [tab]: true }
      } else {
        state.errors = { ...state.errors, [tab]: e instanceof Error ? e.message : 'Generation failed' }
      }
    } finally {
      timers.forEach(clearTimeout)
      delete abortControllers[tab]
      const next = { ...state.inFlight }
      delete next[tab]
      state.inFlight = next
      emit()
    }
  },
}

export function useGenerationState(): GenerationState {
  return useSyncExternalStore(generationStore.subscribe, generationStore.getSnapshot, generationStore.getSnapshot)
}

/** Returns the pending idempotency key for a tab, or undefined if none is stored. For testing only. */
export function getPendingKey(tab: GenTab): string | undefined {
  return pendingKeys[tab]?.key
}

/** Clears all pending keys. For testing only. */
export function clearPendingKeys(): void {
  for (const tab of Object.keys(pendingKeys) as GenTab[]) {
    delete pendingKeys[tab]
  }
}
