import { useSyncExternalStore } from 'react'
import { ApiError, getToken, isAbortError } from '../api/client'
import { fetchDocumentPdf } from '../api/documents'
import { resumeApi } from '../api/resume'
import { settingsApi } from '../api/settings'
import type { TargetRole } from '../types'
import type { FormState } from './generationStore'

export type RoleDocumentKind = 'resume' | 'cover_letter'
export type RoleFlow = { userId: string; flowId: string; roleId: string; title: string; kind: RoleDocumentKind; expectedVersionId: string }
type Attachment = 'none' | 'attaching' | 'attached' | 'failed' | 'conflict'
export type RoleGenerationState = {
  context: RoleFlow | null
  form: FormState
  loading: boolean
  marketChosen?: boolean
  pdfUrl?: string
  versionId?: string
  attachment: Attachment
  error?: string
  pendingKey?: { key: string; fingerprint: string; form?: Pick<FormState, 'promptHint' | 'market' | 'linkedinUrl' | 'githubUrl'> }
}
type Session = { state: RoleGenerationState; controller?: AbortController; recovering?: boolean }
const emptyForm = (): FormState => ({ jobUrl: '', jobDesc: '', market: '', promptHint: '', linkedinUrl: '', githubUrl: '', resumeFile: null, questions: [], salaryLocation: '' })
const blank: RoleGenerationState = { context: null, form: emptyForm(), loading: false, attachment: 'none' }
const sessions = new Map<string, Session>()
const listeners = new Set<() => void>()
const attachedListeners = new Set<(userId: string) => void>()
let active: Session | undefined
let owner: string | null = null
const storageKey = (userId: string, flowId: string) => 'jobifai:role-generation:' + userId + ':' + flowId

export function roleInstructions(title: string, kind: RoleDocumentKind): string {
  return kind === 'resume'
    ? 'Create a reusable resume for the Target Role: ' + title + '. Emphasize relevant experience, skills, and achievements from my confirmed profile for this role. Preserve factual accuracy; do not invent qualifications, employers, dates, or accomplishments. Keep it suitable for applications to multiple employers rather than one company or job posting.'
    : 'Create a reusable cover letter for the Target Role: ' + title + ' using my confirmed profile. Emphasize relevant experience, skills, and motivation for this role without inventing facts. Keep it suitable for multiple employers; do not include company-specific claims, a specific employer name, or unresolved placeholders.'
}

function publish(session: Session, patch: Partial<RoleGenerationState>) {
  session.state = { ...session.state, ...patch }
  const c = session.state.context
  if (c && owner === c.userId) {
    const { form, versionId, attachment, pendingKey, marketChosen } = session.state
    try { sessionStorage.setItem(storageKey(c.userId, c.flowId), JSON.stringify({ context: c, form: { market: form.market, promptHint: form.promptHint, linkedinUrl: form.linkedinUrl, githubUrl: form.githubUrl }, versionId, attachment, pendingKey, marketChosen })) } catch { /* session storage may be unavailable */ }
  }
  if (session === active) listeners.forEach(listener => listener())
}

async function attach(session: Session) {
  const c = session.state.context
  const versionId = session.state.versionId
  if (!c || !versionId || owner !== c.userId || session.controller?.signal.aborted) return
  publish(session, { attachment: 'attaching', error: undefined })
  try {
    await settingsApi.preferences.attachRoleDocument(c.roleId, c.kind, versionId, c.expectedVersionId)
    if (owner !== c.userId || session.state.versionId !== versionId) return
    publish(session, { attachment: 'attached', context: { ...c, expectedVersionId: versionId } })
    attachedListeners.forEach(listener => listener(c.userId))
  } catch (e) {
    if (owner !== c.userId) return
    const conflict = e instanceof ApiError && (e.status === 404 || e.status === 409)
    publish(session, { attachment: conflict ? 'conflict' : 'failed', error: conflict
      ? 'The role was removed or its document changed during generation. Your generated document is saved in Documents; choose it explicitly in Preferences.'
      : 'Generated, but not attached. ' + (e instanceof Error ? e.message : 'Please retry attachment.') })
  }
}

export const roleGenerationStore = {
  getSnapshot: (): RoleGenerationState => active?.state ?? blank,
  subscribe(listener: () => void) { listeners.add(listener); return () => { listeners.delete(listener) } },
  onAttached(listener: (userId: string) => void) { attachedListeners.add(listener); return () => { attachedListeners.delete(listener) } },
  setUser(userId: string | null) {
    if (owner === userId) return
    for (const session of sessions.values()) { session.controller?.abort(); if (session.state.pdfUrl) URL.revokeObjectURL(session.state.pdfUrl) }
    sessions.clear(); active = undefined; owner = userId; listeners.forEach(listener => listener())
  },
  enter(userId: string, flowId: string, role: TargetRole, kind: RoleDocumentKind) {
    this.setUser(userId)
    const key = storageKey(userId, flowId)
    let session = sessions.get(key)
    if (session && (session.state.context?.roleId !== role.id || session.state.context?.kind !== kind)) return false
    if (!session) {
      const context: RoleFlow = { userId, flowId, roleId: role.id, title: role.title, kind, expectedVersionId: (kind === 'resume' ? role.resume_version_id : role.cover_version_id) ?? '' }
      session = { state: { ...blank, context, form: { ...emptyForm(), promptHint: roleInstructions(role.title, kind) } } }
      try {
        const saved = JSON.parse(sessionStorage.getItem(key) ?? 'null') as Partial<RoleGenerationState> | null
        if (saved?.context?.userId === userId && saved.context.roleId === role.id && saved.context.kind === kind && saved.context.flowId === flowId) {
          session.state = { ...session.state, context: saved.context, form: { ...session.state.form, market: saved.form?.market ?? '', promptHint: saved.form?.promptHint ?? session.state.form.promptHint, linkedinUrl: saved.form?.linkedinUrl ?? '', githubUrl: saved.form?.githubUrl ?? '' }, versionId: saved.versionId, pendingKey: saved.pendingKey, marketChosen: saved.marketChosen, attachment: saved.attachment === 'attached' ? 'attached' : saved.versionId ? 'failed' : 'none' }
        }
      } catch { /* restore only this user's valid flow */ }
      sessions.set(key, session)
    }
    if (active !== session) { active = session; listeners.forEach(listener => listener()) }
    if (session.state.versionId && !session.state.pdfUrl && !session.recovering) void this.restorePreview()
    return true
  },
  leave() { if (!active) return; active = undefined; listeners.forEach(listener => listener()) },
  setForm(patch: Partial<FormState>) {
    if (!active) return
    publish(active, { form: { ...active.state.form, ...patch, jobUrl: '', jobDesc: '', resumeFile: null }, marketChosen: 'market' in patch ? true : active.state.marketChosen })
  },
  cancelGenerate() { active?.controller?.abort() },
  async restorePreview() {
    const session = active
    if (!session?.state.versionId || session.recovering) return
    session.recovering = true
    const userId = session.state.context!.userId
    const versionId = session.state.versionId
    try {
      const pending = session.state.pendingKey
      const c = session.state.context!
      const result = pending ? await resumeApi.generateRole(c.roleId, c.kind, { ...pending.form, idempotencyKey: pending.key }, versionId) : null
      if (result && result.versionId !== versionId) throw new Error('The server returned a different saved version')
      const blob = result?.blob ?? await fetchDocumentPdf(versionId)
      if (owner !== userId || session.state.versionId !== versionId) return
      publish(session, { pdfUrl: URL.createObjectURL(blob), pendingKey: undefined, error: undefined })
      if (pending) await attach(session)
    } catch (e) { if (owner === userId) publish(session, { error: 'Saved to Documents, but preview could not be restored. ' + (e instanceof Error ? e.message : '') }) }
    finally { session.recovering = false }
  },
  async retryAttachment() {
    const session = active
    if (!session || session.state.attachment === 'attaching' || session.state.attachment === 'conflict') return
    await attach(session)
  },
  async generate() {
    const session = active
    const c = session?.state.context
    if (!session || !c || session.state.loading || session.state.attachment === 'attaching' || owner !== c.userId) return
    const f = { ...session.state.form }
    const fingerprint = JSON.stringify([c.roleId, c.kind, f.promptHint, f.market, f.linkedinUrl, f.githubUrl])
    const pendingKey = session.state.pendingKey?.fingerprint === fingerprint ? session.state.pendingKey : { fingerprint, key: crypto.randomUUID(), form: { promptHint: f.promptHint, market: f.market, linkedinUrl: f.linkedinUrl, githubUrl: f.githubUrl } }
    const controller = new AbortController()
    session.controller = controller
    const token = getToken()
    publish(session, { loading: true, error: undefined, pendingKey })
    try {
      const result = await resumeApi.generateRole(c.roleId, c.kind, { promptHint: f.promptHint, market: f.market, linkedinUrl: f.linkedinUrl, githubUrl: f.githubUrl, idempotencyKey: pendingKey.key, signal: controller.signal })
      if (owner !== c.userId || controller.signal.aborted || getToken() !== token) return
      if (session.state.pdfUrl) URL.revokeObjectURL(session.state.pdfUrl)
      publish(session, { pdfUrl: URL.createObjectURL(result.blob), versionId: result.versionId, attachment: 'none', pendingKey: undefined })
      if (result.versionId) await attach(session)
      else publish(session, { attachment: 'failed', error: 'Generated, but not attached: the server did not return a saved document version. Find the document in Documents.' })
    } catch (e) {
      if (owner !== c.userId || controller.signal.aborted || isAbortError(e)) return
      if (e instanceof ApiError && e.contentVersionId) publish(session, { versionId: e.contentVersionId, attachment: 'failed' })
      publish(session, { error: e instanceof Error ? e.message : 'Generation failed' })
    } finally {
      if (owner === c.userId) publish(session, { loading: false })
      if (session.controller === controller) session.controller = undefined
    }
  },
}

export function useRoleGenerationState(): RoleGenerationState {
  return useSyncExternalStore(roleGenerationStore.subscribe, roleGenerationStore.getSnapshot, roleGenerationStore.getSnapshot)
}
