import { useSyncExternalStore } from 'react'
import { documentsApi, fetchDocumentPdf } from '../api/documents'
import { ApiError, isAbortError } from '../api/client'
import { resumeApi } from '../api/resume'

export type DocumentKind = 'resume' | 'cover_letter'
export type CreationForm = { mode: 'profile' | 'improve' | 'manual' | 'ai'; title: string; market: string; style: string; instructions: string; jobTitle: string; company: string; jobUrl: string; jobDescription: string; body: string }
export type CreationState = { form: CreationForm; loading: boolean; versionId?: string; pdfUrl?: string; error?: string; needsPdfRetry?: boolean; renderFailed?: boolean; defaultsChosen?: boolean }
type Session = { state: CreationState; controller?: AbortController; restoring?: boolean; pendingKey?: { key: string; fingerprint: string } }
const sessions = new Map<string, Session>()
const listeners = new Set<() => void>()
let owner: string | null = null
const savedListeners = new Set<(userId: string) => void>()
const initial = (kind: DocumentKind): CreationState => ({ loading: false, form: { mode: kind === 'resume' ? 'profile' : 'manual', title: '', market: '', style: '', instructions: '', jobTitle: '', company: '', jobUrl: '', jobDescription: '', body: '' } })
const keyFor = (userId: string, flowId: string, kind: DocumentKind) => 'jobifai:document-creation:' + userId + ':' + flowId + ':' + kind

function sessionFor(userId: string, flowId: string, kind: DocumentKind): Session {
  const key = keyFor(userId, flowId, kind)
  const existing = sessions.get(key)
  if (existing) return existing
  const session: Session = { state: initial(kind) }
  try {
    const saved = JSON.parse(sessionStorage.getItem(key) || 'null')
    const modes = kind === 'resume' ? ['profile', 'improve'] : ['manual', 'ai']
    if (saved?.userId === userId && saved.flowId === flowId && saved.kind === kind && modes.includes(saved.form?.mode) && Object.values(saved.form).every(value => typeof value === 'string')) {
      session.state = { ...session.state, form: { ...session.state.form, ...saved.form }, versionId: typeof saved.versionId === 'string' ? saved.versionId : undefined, needsPdfRetry: saved.renderFailed === true, renderFailed: saved.renderFailed === true, defaultsChosen: saved.defaultsChosen === true,
        error: saved.loading ? 'Generation was interrupted. Your draft is preserved; check Documents before generating again.' : typeof saved.error === 'string' ? saved.error : undefined }
      if (typeof saved.pendingKey?.key === 'string' && typeof saved.pendingKey.fingerprint === 'string') session.pendingKey = saved.pendingKey
    }
  } catch { /* An unavailable or invalid storage record cannot start generation. */ }
  sessions.set(key, session)
  return session
}

function publish(userId: string, flowId: string, kind: DocumentKind, session: Session, patch: Partial<CreationState>) {
  session.state = { ...session.state, ...patch }
  const saved = { ...session.state, pdfUrl: undefined }
  if (owner === userId) {
    try { sessionStorage.setItem(keyFor(userId, flowId, kind), JSON.stringify({ ...saved, userId, flowId, kind, pendingKey: session.pendingKey })) } catch { /* Keep the live draft when storage is unavailable. */ }
  }
  listeners.forEach(listener => listener())
}

export function useDocumentCreation(userId: string, flowId: string, kind: DocumentKind) {
  return useSyncExternalStore(listener => { listeners.add(listener); return () => listeners.delete(listener) }, () => sessionFor(userId, flowId, kind).state)
}

export const documentCreationStore = {
  getSnapshot(userId: string, flowId: string, kind: DocumentKind) { return sessionFor(userId, flowId, kind).state },
  onSaved(listener: (userId: string) => void) { savedListeners.add(listener); return () => { savedListeners.delete(listener) } },
  setUser(userId: string | null) {
    if (owner === userId) return
    owner = userId
    for (const session of sessions.values()) {
      session.controller?.abort()
      if (session.state.pdfUrl) URL.revokeObjectURL(session.state.pdfUrl)
    }
    sessions.clear()
    listeners.forEach(listener => listener())
  },
  setForm(userId: string, flowId: string, kind: DocumentKind, patch: Partial<CreationForm>) {
    const session = sessionFor(userId, flowId, kind)
    publish(userId, flowId, kind, session, { form: { ...session.state.form, ...patch }, defaultsChosen: session.state.defaultsChosen || patch.market !== undefined })
  },
  setDefaults(userId: string, flowId: string, kind: DocumentKind, market: string) {
    const session = sessionFor(userId, flowId, kind)
    if (session.state.defaultsChosen) return
    publish(userId, flowId, kind, session, { form: { ...session.state.form, market }, defaultsChosen: true })
  },
  cancel(userId: string, flowId: string, kind: DocumentKind) { sessionFor(userId, flowId, kind).controller?.abort() },
  async start(userId: string, flowId: string, kind: DocumentKind) {
    if (!userId || owner !== userId || !/^[a-zA-Z0-9_-]{1,80}$/.test(flowId)) return
    const session = sessionFor(userId, flowId, kind)
    if (session.state.loading) return
    const form = { ...session.state.form }
    const fingerprint = JSON.stringify(form)
    if (session.pendingKey?.fingerprint !== fingerprint) session.pendingKey = { key: crypto.randomUUID(), fingerprint }
    session.controller = new AbortController()
    const opts = { signal: session.controller.signal, idempotencyKey: session.pendingKey!.key }
    if (session.state.pdfUrl) URL.revokeObjectURL(session.state.pdfUrl)
    publish(userId, flowId, kind, session, { loading: true, error: undefined, pdfUrl: undefined, versionId: undefined, needsPdfRetry: false, renderFailed: false })
    const label = [form.company.trim(), form.jobTitle.trim()].filter(Boolean).join(' — ')
    const body = { title: form.title.trim() || (label ? label + (kind === 'resume' ? ' resume' : ' cover letter') : kind === 'resume' ? 'Resume from profile' : 'Cover letter'), market: form.market, style: form.style, job_title: form.jobTitle.trim(), company: form.company.trim(), job_url: (form.mode === 'improve' || form.mode === 'ai') ? form.jobUrl.trim() : undefined }
    try {
      let versionId: string
      let blob: Blob | undefined
      const hasJob = !!(form.jobUrl.trim() || form.jobDescription.trim())
      if ((form.mode === 'improve' || form.mode === 'ai') && hasJob) {
        const result = await resumeApi.generateDocument(kind, { ...opts, documentTitle: body.title, jobUrl: form.jobUrl.trim(), jobDescription: form.jobDescription, jobTitle: form.jobTitle, company: form.company, promptHint: form.instructions, market: form.market, style: form.style })
        if (owner !== userId || sessions.get(keyFor(userId, flowId, kind)) !== session) return
        versionId = result.versionId
        blob = result.blob
      } else {
        const result = kind === 'resume'
          ? form.mode === 'profile' ? await documentsApi.createResumeFromProfile(body, opts) : await documentsApi.aiImproveResume({ ...body, prompt_hint: form.instructions }, opts)
          : form.mode === 'manual' ? await documentsApi.saveCoverLetter({ ...body, body: form.body }, opts) : await documentsApi.aiGenerateCover({ ...body, prompt_hint: form.instructions }, opts)
        if (owner !== userId || sessions.get(keyFor(userId, flowId, kind)) !== session) return
        versionId = result.content_version_id
        if (result.render_status === 'failed') {
          publish(userId, flowId, kind, session, { versionId, needsPdfRetry: true, renderFailed: true, error: result.message || 'Content was saved, but PDF rendering failed. Create the PDF from the saved content.' })
          savedListeners.forEach(listener => listener(userId))
          return
        }
      }
      if (!versionId) throw new Error('The server did not return a saved document version. Check Documents before generating again.')
      publish(userId, flowId, kind, session, { versionId })
      savedListeners.forEach(listener => listener(userId))
      blob ??= await fetchDocumentPdf(versionId)
      if (owner !== userId || sessions.get(keyFor(userId, flowId, kind)) !== session) return
      publish(userId, flowId, kind, session, { pdfUrl: URL.createObjectURL(blob) })
      session.pendingKey = undefined
    } catch (error) {
      if (owner !== userId || sessions.get(keyFor(userId, flowId, kind)) !== session) return
      const versionId = (error instanceof ApiError ? error.contentVersionId : undefined) || session.state.versionId
      publish(userId, flowId, kind, session, { error: isAbortError(error) ? 'Creation cancelled. Your draft is preserved; check Documents before generating again.' : error instanceof Error ? error.message : 'Could not create this document.', versionId, needsPdfRetry: !!versionId, renderFailed: !!(error instanceof ApiError && error.contentVersionId) })
      if (versionId) savedListeners.forEach(listener => listener(userId))
    } finally { if (owner === userId && sessions.get(keyFor(userId, flowId, kind)) === session) publish(userId, flowId, kind, session, { loading: false }) }
  },
  async restorePreview(userId: string, flowId: string, kind: DocumentKind, retry = false) {
    if (owner !== userId) return
    const session = sessionFor(userId, flowId, kind)
    if (session.restoring || session.state.loading || !session.state.versionId || session.state.pdfUrl || session.state.needsPdfRetry && !retry) return
    session.restoring = true
    publish(userId, flowId, kind, session, { loading: true })
    try {
      const blob = await fetchDocumentPdf(session.state.versionId)
      if (owner !== userId || sessions.get(keyFor(userId, flowId, kind)) !== session) return
      publish(userId, flowId, kind, session, { pdfUrl: URL.createObjectURL(blob), error: undefined, needsPdfRetry: false, renderFailed: false })
    } catch (error) { if (owner === userId && sessions.get(keyFor(userId, flowId, kind)) === session) publish(userId, flowId, kind, session, { error: error instanceof Error ? error.message : 'Could not restore the saved PDF.', needsPdfRetry: true }) }
    finally { session.restoring = false; if (owner === userId && sessions.get(keyFor(userId, flowId, kind)) === session) publish(userId, flowId, kind, session, { loading: false }) }
  },
}
