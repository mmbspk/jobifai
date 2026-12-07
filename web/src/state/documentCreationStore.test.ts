import { beforeEach, describe, expect, it, vi } from 'vitest'
import { documentCreationStore as store } from './documentCreationStore'
import { documentsApi, fetchDocumentPdf } from '../api/documents'
import { resumeApi } from '../api/resume'
import { ApiError } from '../api/client'
import { generationStore } from './generationStore'

vi.mock('../api/documents', () => ({ documentsApi: { createResumeFromProfile: vi.fn(), aiImproveResume: vi.fn(), saveCoverLetter: vi.fn(), aiGenerateCover: vi.fn() }, fetchDocumentPdf: vi.fn() }))
vi.mock('../api/resume', () => ({ resumeApi: { generateDocument: vi.fn() } }))
const pdf = new Blob(['%PDF-test'], { type: 'application/pdf' })
const snapshot = (kind: 'resume' | 'cover_letter' = 'resume', flow = 'draft') => store.getSnapshot('user', flow, kind)
beforeEach(() => {
 store.setUser(null); sessionStorage.clear(); vi.clearAllMocks(); store.setUser('user')
 URL.createObjectURL = vi.fn(() => 'blob:creation'); URL.revokeObjectURL = vi.fn()
 vi.mocked(documentsApi.createResumeFromProfile).mockResolvedValue({ content_version_id: 'profile-v' })
 vi.mocked(documentsApi.saveCoverLetter).mockResolvedValue({ content_version_id: 'cover-v' })
 vi.mocked(documentsApi.aiImproveResume).mockResolvedValue({ content_version_id: 'ai-v' })
 vi.mocked(documentsApi.aiGenerateCover).mockResolvedValue({ content_version_id: 'ai-cover-v' })
 vi.mocked(resumeApi.generateDocument).mockResolvedValue({ blob: pdf, versionId: 'tailored-v' })
 vi.mocked(fetchDocumentPdf).mockResolvedValue(pdf)
})

describe('document creation choices and recovery', () => {
 it('renders the profile and saves manual text without AI requests', async () => {
  await store.start('user', 'draft', 'resume')
  store.setForm('user', 'draft', 'cover_letter', { body: 'My full cover letter', company: 'Acme' })
  await store.start('user', 'draft', 'cover_letter')
  expect(documentsApi.createResumeFromProfile).toHaveBeenCalledOnce()
  expect(documentsApi.saveCoverLetter).toHaveBeenCalledWith(expect.objectContaining({ body: 'My full cover letter', company: 'Acme' }), expect.anything())
  expect(documentsApi.aiImproveResume).not.toHaveBeenCalled(); expect(documentsApi.aiGenerateCover).not.toHaveBeenCalled(); expect(resumeApi.generateDocument).not.toHaveBeenCalled()
  expect(snapshot().versionId).toBe('profile-v'); expect(snapshot('cover_letter').versionId).toBe('cover-v')
 })
 it('sends the final instructions to either general AI or the tailored Generate endpoint', async () => {
  store.setForm('user', 'draft', 'resume', { mode: 'improve', instructions: 'My edited instructions' })
  await store.start('user', 'draft', 'resume')
  expect(documentsApi.aiImproveResume).toHaveBeenCalledWith(expect.objectContaining({ prompt_hint: 'My edited instructions' }), expect.anything())
  store.setForm('user', 'cover', 'cover_letter', { mode: 'ai', jobDescription: 'A short JD', instructions: 'Use a concise tone', title: 'Custom name', jobTitle: 'Engineer', company: 'Acme' })
  await store.start('user', 'cover', 'cover_letter')
  expect(resumeApi.generateDocument).toHaveBeenCalledWith('cover_letter', expect.objectContaining({ jobDescription: 'A short JD', promptHint: 'Use a concise tone', documentTitle: 'Custom name', jobTitle: 'Engineer', company: 'Acme' }))
 })
 it('keeps independent drafts and leaves ordinary Generate state intact', () => {
  generationStore.setForm({ promptHint: 'ordinary draft' })
  store.setForm('user', 'draft', 'resume', { instructions: 'resume draft' })
  store.setForm('user', 'other', 'resume', { instructions: 'another draft' })
  expect(snapshot().form.instructions).toBe('resume draft')
  expect(snapshot('resume', 'other').form.instructions).toBe('another draft')
  expect(generationStore.getSnapshot().form.promptHint).toBe('ordinary draft')
  expect(documentsApi.aiImproveResume).not.toHaveBeenCalled()
 })
 it('does not overwrite an explicit market when defaults arrive later', () => {
  store.setForm('user', 'draft', 'resume', { market: '' })
  store.setDefaults('user', 'draft', 'resume', 'Australia')
  expect(snapshot().form.market).toBe('')
 })
 it('finishes a pending operation after navigation and restores its exact saved result after refresh', async () => {
  let resolve!: (result: { content_version_id: string }) => void
  vi.mocked(documentsApi.createResumeFromProfile).mockReturnValueOnce(new Promise(r => { resolve = r }))
  const saved = vi.fn(); const unsubscribe = store.onSaved(saved)
  const pending = store.start('user', 'draft', 'resume')
  expect(snapshot().loading).toBe(true)
  // No component owns the request; a fresh flow cannot replace its destination.
  store.setForm('user', 'other', 'resume', { title: 'Another draft' })
  resolve({ content_version_id: 'exact-v' }); await pending
  expect(saved).toHaveBeenCalledWith('user'); unsubscribe()
  store.setUser(null); store.setUser('user')
  expect(snapshot().versionId).toBe('exact-v'); expect(snapshot().loading).toBe(false)
  await store.restorePreview('user', 'draft', 'resume')
  expect(fetchDocumentPdf).toHaveBeenLastCalledWith('exact-v')
  expect(documentsApi.createResumeFromProfile).toHaveBeenCalledOnce()
 })
 it('restores an interrupted draft without starting AI automatically', () => {
  sessionStorage.setItem('jobifai:document-creation:user:draft:resume', JSON.stringify({ userId: 'user', flowId: 'draft', kind: 'resume', loading: true, form: { ...snapshot('resume', 'seed').form, mode: 'improve', instructions: 'Preserved' } }))
  expect(snapshot().error).toContain('interrupted')
  expect(snapshot().form.instructions).toBe('Preserved')
  expect(snapshot().loading).toBe(false)
  expect(documentsApi.aiImproveResume).not.toHaveBeenCalled()
 })
 it('retries PDF creation from saved content without a second AI call', async () => {
  const error = new ApiError(500, 'PDF failed'); error.contentVersionId = 'saved-v'
  vi.mocked(resumeApi.generateDocument).mockRejectedValueOnce(error)
  store.setForm('user', 'draft', 'resume', { mode: 'improve', jobDescription: 'Job description' })
  await store.start('user', 'draft', 'resume')
  expect(snapshot().needsPdfRetry).toBe(true)
  await store.restorePreview('user', 'draft', 'resume', true)
  expect(fetchDocumentPdf).toHaveBeenCalledWith('saved-v'); expect(resumeApi.generateDocument).toHaveBeenCalledOnce()
 })
 it('discards late results on an account change and keeps another account’s draft empty', async () => {
  let resolve!: (result: { content_version_id: string }) => void
  vi.mocked(documentsApi.createResumeFromProfile).mockReturnValueOnce(new Promise(r => { resolve = r }))
  const pending = store.start('user', 'draft', 'resume')
  store.setUser('other'); resolve({ content_version_id: 'private-v' }); await pending
  expect(store.getSnapshot('other', 'draft', 'resume').versionId).toBeUndefined()
  expect(fetchDocumentPdf).not.toHaveBeenCalled()
 })
 it('preserves the saved version on PDF download failure and retries a transient failure after refresh', async () => {
  vi.mocked(fetchDocumentPdf).mockRejectedValueOnce(new ApiError(503, 'Download temporarily unavailable'))
  await store.start('user', 'draft', 'resume')
  expect(snapshot().versionId).toBe('profile-v'); expect(snapshot().needsPdfRetry).toBe(true)
  store.setUser(null); store.setUser('user')
  expect(snapshot().needsPdfRetry).toBe(false)
  await store.restorePreview('user', 'draft', 'resume')
  expect(snapshot().pdfUrl).toBe('blob:creation')
  expect(documentsApi.createResumeFromProfile).toHaveBeenCalledOnce()
 })
 it('keeps an explicit failed render pending approval after refresh', async () => {
  vi.mocked(documentsApi.createResumeFromProfile).mockResolvedValueOnce({ content_version_id: 'saved-v', render_status: 'failed' })
  await store.start('user', 'draft', 'resume')
  store.setUser(null); store.setUser('user')
  await store.restorePreview('user', 'draft', 'resume')
  expect(snapshot().needsPdfRetry).toBe(true)
  expect(fetchDocumentPdf).not.toHaveBeenCalled()
 })
})
