import { beforeEach, expect, it, vi } from 'vitest'
import { resumeApi } from './resume'
import { ApiError } from './client'

beforeEach(() => { localStorage.clear(); vi.stubGlobal('fetch', vi.fn()) })
it('keeps the exact response version and excludes unrelated job/upload inputs', async () => {
  vi.mocked(fetch).mockResolvedValue(new Response(new Blob(['%PDF']), { headers: { 'Content-Type': 'application/pdf', 'X-Jobifai-Document-Version': 'v-exact' } }))
  const result = await resumeApi.generateRole('pm', 'resume', { promptHint: '', jobUrl: 'https://stale.test', resumeFile: new File(['stale'], 'old.pdf'), idempotencyKey: 'same-action' })
  expect(result.versionId).toBe('v-exact')
  const init = vi.mocked(fetch).mock.calls[0][1]!
  expect(init.headers).toMatchObject({ 'Idempotency-Key': 'same-action' })
  const form = init.body as FormData
  expect(form.get('target_role_id')).toBe('pm'); expect(form.get('job_url')).toBeNull(); expect(form.get('resume_file')).toBeNull(); expect(form.get('prompt_hint')).toBeNull()
})
it('preserves a saved content ID on PDF-generation failure for recovery without another AI call', async () => {
  vi.mocked(fetch).mockResolvedValue(new Response(JSON.stringify({ message: 'PDF failed', content_version_id: 'v-saved' }), { status: 500 }))
  try { await resumeApi.generateRole('pm', 'resume', { idempotencyKey: 'retry' }); throw new Error('expected failure') }
  catch (e) { expect(e).toBeInstanceOf(ApiError); expect((e as ApiError).contentVersionId).toBe('v-saved') }
})

it('marks preview recovery with its exact saved version so the server cannot restart AI', async () => {
  vi.mocked(fetch).mockResolvedValue(new Response(new Blob(['%PDF']), { headers: { 'Content-Type': 'application/pdf', 'X-Jobifai-Document-Version': 'saved-v' } }))
  await resumeApi.generateRole('pm', 'resume', { idempotencyKey: 'original-action' }, 'saved-v')
  const form = vi.mocked(fetch).mock.calls[0][1]!.body as FormData
  expect(form.get('recover_version_id')).toBe('saved-v')
})
