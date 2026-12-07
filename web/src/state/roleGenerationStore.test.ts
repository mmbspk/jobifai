import { beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError } from '../api/client'
import { resumeApi } from '../api/resume'
import { settingsApi } from '../api/settings'
import { fetchDocumentPdf } from '../api/documents'
import { generationStore } from './generationStore'
import { roleGenerationStore as store } from './roleGenerationStore'

vi.mock('../api/resume', () => ({ resumeApi: { generateRole: vi.fn(), generate: vi.fn() } }))
vi.mock('../api/settings', () => ({ settingsApi: { preferences: { attachRoleDocument: vi.fn() } } }))
vi.mock('../api/documents', () => ({ fetchDocumentPdf: vi.fn() }))

const pdf = new Blob(['%PDF-role'], { type: 'application/pdf' })
const enter = (flow = 'flow', role = 'pm', kind: 'resume' | 'cover_letter' = 'resume') => store.enter('user', flow, { id: role, title: role === 'pm' ? 'Product Manager' : 'Business Analyst' }, kind)
function deferred<T>() { let resolve!: (v: T) => void; const promise = new Promise<T>(r => { resolve = r }); return { promise, resolve } }
beforeEach(() => {
  store.setUser(null); sessionStorage.clear(); localStorage.clear(); vi.clearAllMocks()
  URL.createObjectURL = vi.fn(() => 'blob:role-preview'); URL.revokeObjectURL = vi.fn()
  vi.mocked(resumeApi.generateRole).mockResolvedValue({ blob: pdf, versionId: 'exact-version' })
  vi.mocked(settingsApi.preferences.attachRoleDocument).mockResolvedValue(undefined)
  vi.mocked(fetchDocumentPdf).mockResolvedValue(pdf)
})

describe('role generation flow isolation and recovery', () => {
  it('seeds once, preserves edited/removed instructions and never starts AI on entry', () => {
    enter(); expect(store.getSnapshot().form.promptHint).toContain('Target Role: Product Manager')
    store.setForm({ promptHint: '' }); store.leave(); enter()
    expect(store.getSnapshot().form.promptHint).toBe('')
    store.setUser(null); enter()
    expect(store.getSnapshot().form.promptHint).toBe('')
    expect(resumeApi.generateRole).not.toHaveBeenCalled()
  })
  it('preserves an explicit Generic market choice across refresh', () => {
    enter(); store.setForm({ market: '' }); store.setUser(null); enter()
    expect(store.getSnapshot().form.market).toBe(''); expect(store.getSnapshot().marketChosen).toBe(true)
  })
  it('sends final instructions and attaches the exact version independently of ordinary drafts', async () => {
    generationStore.setForm({ jobUrl: 'https://example.test/old-job', jobDesc: 'An unrelated long job description', promptHint: 'ordinary draft', resumeFile: new File(['old'], 'old.pdf') })
    enter(); store.setForm({ promptHint: 'my final text', jobUrl: 'stale', resumeFile: new File(['old'], 'old.pdf') })
    await store.generate()
    expect(resumeApi.generateRole).toHaveBeenCalledWith('pm', 'resume', expect.objectContaining({ promptHint: 'my final text' }))
    expect(store.getSnapshot().form.jobUrl).toBe(''); expect(store.getSnapshot().form.resumeFile).toBeNull()
    expect(settingsApi.preferences.attachRoleDocument).toHaveBeenCalledWith('pm', 'resume', 'exact-version', '')
    expect(store.getSnapshot().attachment).toBe('attached')
    expect(generationStore.getSnapshot().form.promptHint).toBe('ordinary draft')
    expect(generationStore.getSnapshot().form.jobUrl).toBe('https://example.test/old-job')
  })
  it('pins overlapping role/kind requests and never replaces another flow’s preview', async () => {
    const first = deferred<{ blob: Blob; versionId: string }>(), second = deferred<{ blob: Blob; versionId: string }>()
    vi.mocked(resumeApi.generateRole).mockReturnValueOnce(first.promise).mockReturnValueOnce(second.promise)
    enter('one'); const one = store.generate()
    enter('two', 'ba', 'cover_letter'); const two = store.generate()
    second.resolve({ blob: pdf, versionId: 'cover-v' }); await two
    first.resolve({ blob: pdf, versionId: 'resume-v' }); await one
    expect(store.getSnapshot().context?.roleId).toBe('ba'); expect(store.getSnapshot().versionId).toBe('cover-v')
    expect(settingsApi.preferences.attachRoleDocument).toHaveBeenCalledWith('pm', 'resume', 'resume-v', '')
    expect(settingsApi.preferences.attachRoleDocument).toHaveBeenCalledWith('ba', 'cover_letter', 'cover-v', '')
  })
  it('completes attachment after leaving Generate while preserving the pinned destination', async () => {
    const result = deferred<{ blob: Blob; versionId: string }>()
    vi.mocked(resumeApi.generateRole).mockReturnValueOnce(result.promise)
    enter(); const run = store.generate(); store.leave()
    result.resolve({ blob: pdf, versionId: 'v' }); await run
    expect(settingsApi.preferences.attachRoleDocument).toHaveBeenCalledWith('pm', 'resume', 'v', '')
    expect(store.getSnapshot().context).toBeNull()
    enter(); expect(store.getSnapshot().attachment).toBe('attached')
  })
  it('retains the billing key through uncertain failure, refresh and retry', async () => {
    vi.mocked(resumeApi.generateRole).mockRejectedValueOnce(new ApiError(504, 'timeout'))
    enter(); await store.generate()
    const key = store.getSnapshot().pendingKey?.key
    store.setUser(null); enter(); await store.generate()
    expect(vi.mocked(resumeApi.generateRole).mock.calls[1][2].idempotencyKey).toBe(key)
  })
  it('creates a new request identity when the user changes instructions', async () => {
    vi.mocked(resumeApi.generateRole).mockRejectedValue(new ApiError(504, 'timeout'))
    enter(); await store.generate(); const key = store.getSnapshot().pendingKey?.key
    store.setForm({ promptHint: 'new wording' }); await store.generate()
    expect(store.getSnapshot().pendingKey?.key).not.toBe(key)
  })
  it('retries only attachment after generation succeeds without calling AI again', async () => {
    vi.mocked(settingsApi.preferences.attachRoleDocument).mockRejectedValueOnce(new ApiError(500, 'storage unavailable'))
    enter(); await store.generate(); expect(store.getSnapshot().attachment).toBe('failed')
    await store.retryAttachment()
    expect(resumeApi.generateRole).toHaveBeenCalledTimes(1); expect(store.getSnapshot().attachment).toBe('attached')
  })
  it('recovers a failed first PDF render with the same saved version and original request', async () => {
    const error = new ApiError(500, 'PDF failed'); error.contentVersionId = 'exact-version'
    vi.mocked(resumeApi.generateRole).mockRejectedValueOnce(error)
    enter(); store.setForm({ promptHint: 'original instructions' }); await store.generate()
    const key = store.getSnapshot().pendingKey?.key
    store.setForm({ promptHint: 'later draft' }); await store.restorePreview()
    expect(vi.mocked(resumeApi.generateRole).mock.calls[1][2]).toMatchObject({ promptHint: 'original instructions', idempotencyKey: key })
    expect(vi.mocked(resumeApi.generateRole).mock.calls[1][3]).toBe('exact-version')
    expect(store.getSnapshot().versionId).toBe('exact-version'); expect(store.getSnapshot().attachment).toBe('attached')
  })
  it.each([404, 409])('preserves generated content and never overwrites a changed/deleted slot (%s)', async status => {
    vi.mocked(settingsApi.preferences.attachRoleDocument).mockRejectedValue(new ApiError(status, 'conflict'))
    enter(); await store.generate(); await store.retryAttachment()
    expect(store.getSnapshot().attachment).toBe('conflict'); expect(store.getSnapshot().versionId).toBe('exact-version')
    expect(store.getSnapshot().pdfUrl).toBe('blob:role-preview'); expect(settingsApi.preferences.attachRoleDocument).toHaveBeenCalledTimes(1)
  })
  it('keeps PDF output but never guesses a missing document version', async () => {
    vi.mocked(resumeApi.generateRole).mockResolvedValue({ blob: pdf, versionId: '' })
    enter(); await store.generate()
    expect(store.getSnapshot().pdfUrl).toBeDefined(); expect(settingsApi.preferences.attachRoleDocument).not.toHaveBeenCalled()
  })
  it('cancel/account changes prevent late results from attaching or leaking into another user', async () => {
    const result = deferred<{ blob: Blob; versionId: string }>()
    vi.mocked(resumeApi.generateRole).mockReturnValueOnce(result.promise)
    enter(); const run = store.generate(); store.cancelGenerate(); store.setUser('other-user')
    result.resolve({ blob: pdf, versionId: 'v' }); await run
    expect(store.getSnapshot().context).toBeNull(); expect(settingsApi.preferences.attachRoleDocument).not.toHaveBeenCalled()
  })
  it('restores the exact saved version’s preview after refresh without generating again', async () => {
    enter(); await store.generate(); store.setUser(null); enter()
    await vi.waitFor(() => expect(fetchDocumentPdf).toHaveBeenCalledWith('exact-version'))
    expect(resumeApi.generateRole).toHaveBeenCalledTimes(1)
  })
  it('uses its own newly attached version as the expected slot for an explicit regeneration', async () => {
    enter(); await store.generate()
    vi.mocked(resumeApi.generateRole).mockResolvedValue({ blob: pdf, versionId: 'next-version' })
    await store.generate()
    expect(settingsApi.preferences.attachRoleDocument).toHaveBeenLastCalledWith('pm', 'resume', 'next-version', 'exact-version')
  })
})
