import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { Link, MemoryRouter, Route, Routes } from 'react-router-dom'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { Generate } from './Generate'
import { Preferences } from './settings/Preferences'
import { settingsApi } from '../api/settings'
import { documentsApi } from '../api/documents'
import { resumeApi } from '../api/resume'
import { ApiError } from '../api/client'
import { roleGenerationStore } from '../state/roleGenerationStore'
import type { WorkPreferences } from '../types'

vi.mock('../contexts/AuthContext', () => { const user = { id: 'role-user' }; return { useAuth: () => ({ user }) } })
vi.mock('../hooks/useQuota', () => ({ useQuota: () => ({ aiDisabled: false, data: { remaining_credits: 100 } }) }))
vi.mock('../api/settings', () => ({ settingsApi: {
  preferences: { get: vi.fn(), set: vi.fn(), attachRoleDocument: vi.fn(), uploadRoleDocument: vi.fn() },
  resume: { get: vi.fn() }, general: { get: vi.fn(async () => ({})) }, markets: { list: vi.fn(async () => []) },
} }))
vi.mock('../api/documents', () => ({ documentsApi: { list: vi.fn() }, fetchDocumentPdf: vi.fn(), fetchDocumentOriginal: vi.fn() }))
vi.mock('../api/resume', () => ({ resumeApi: { generateRole: vi.fn(), estimateRole: vi.fn(async () => ({ ai_credits: 10, render_credits: 2, credits_estimate: 12 })) } }))
vi.mock('../api/bot', () => ({ botApi: { currentApplyTask: vi.fn(async () => ({ task: null })), startApplyTask: vi.fn() } }))

let saved: WorkPreferences
beforeEach(() => {
  roleGenerationStore.setUser(null); localStorage.clear(); sessionStorage.clear(); vi.clearAllMocks()
  URL.createObjectURL = vi.fn(() => 'blob:generated-role'); URL.revokeObjectURL = vi.fn()
  window.scrollTo = vi.fn()
  saved = { target_roles: [{ id: 'pm', title: 'Product Manager' }, { id: 'ba', title: 'Business Analyst' }], target_roles_revision: 'revision', target_role_limit: 2, target_role_plan: 'trial', company_blacklist: [] }
  vi.mocked(settingsApi.preferences.get).mockImplementation(async () => structuredClone(saved))
  vi.mocked(settingsApi.preferences.set).mockImplementation(async body => { saved = structuredClone(body) })
  vi.mocked(settingsApi.preferences.attachRoleDocument).mockImplementation(async (roleId, kind, id) => { saved = { ...saved, target_roles: saved.target_roles?.map(r => r.id === roleId ? { ...r, [kind === 'resume' ? 'resume_version_id' : 'cover_version_id']: id } : r), target_roles_revision: 'attached-revision' } })
  vi.mocked(settingsApi.resume.get).mockResolvedValue({ summary: 'Confirmed professional facts' })
  vi.mocked(resumeApi.generateRole).mockResolvedValue({ blob: new Blob(['%PDF'], { type: 'application/pdf' }), versionId: 'exact-version' })
  vi.mocked(documentsApi.list).mockResolvedValue({ documents: [{ id: 'doc', title: 'Product Manager resume', kind: 'resume', created_at: '', updated_at: '', versions: [{ id: 'exact-version', version_number: 1, source: 'ai_improve', content_kind: 'resume_json', reconstructible: true, has_pdf: true, created_at: '' }] }], defaults: {} })
})

function fixture(entry: string) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  const view = render(<QueryClientProvider client={qc}><MemoryRouter initialEntries={[entry]}>
    <Link to="/generate?tab=resume&role=pm&flow=mounted">Open role resume</Link>
    <Link to="/generate?tab=cover&role=ba&flow=cover-mounted">Open role cover</Link>
    <Routes><Route path="/generate" element={<Generate />} /><Route path="/settings/preferences" element={<Preferences />} /></Routes>
  </MemoryRouter></QueryClientProvider>)
  return { qc, ...view }
}

describe('role generation entry, editing and exact attachment', () => {
  it.each([['resume', 'Generate resume', 'resume'], ['cover', 'Generate cover letter', 'cover_letter']])('opens %s with expanded visible instructions and attaches the final edited request', async (tab, button, kind) => {
    const user = userEvent.setup()
    fixture('/generate?tab=' + tab + '&role=pm&flow=test')
    const instructions = await screen.findByRole('textbox', { name: 'Additional Instructions (optional)' })
    await waitFor(() => expect((instructions as HTMLTextAreaElement).value).toContain('Target Role: Product Manager'))
    expect(instructions).toHaveAttribute('rows', '5'); expect(screen.getByRole('button', { name: /More Options/ })).toHaveAttribute('aria-expanded', 'true')
    expect(screen.queryByPlaceholderText('https://linkedin.com/jobs/view/…')).not.toBeInTheDocument()
    expect(screen.queryByText('Choose file')).not.toBeInTheDocument(); expect(resumeApi.generateRole).not.toHaveBeenCalled()
    await user.clear(instructions); await user.type(instructions, 'My final wording')
    await user.click(screen.getByRole('button', { name: button }))
    await waitFor(() => expect(settingsApi.preferences.attachRoleDocument).toHaveBeenCalledWith('pm', kind, 'exact-version', ''))
    expect(resumeApi.generateRole).toHaveBeenCalledWith('pm', kind, expect.objectContaining({ promptHint: 'My final wording' }))
    expect(await screen.findByRole('link', { name: 'View in Preferences' })).toHaveAttribute('href', '/settings/preferences#target-role-pm')
    expect(screen.getByTitle('PDF Preview')).toHaveAttribute('src', 'blob:generated-role')
    expect(screen.getByText(/Estimated 12 credits/)).toHaveTextContent('100 credits available')
  })
  it('expands instructions on already-mounted navigation to either role tab', async () => {
    const user = userEvent.setup(); fixture('/generate?tab=resume')
    expect(screen.getByRole('button', { name: /More Options/ })).toHaveAttribute('aria-expanded', 'false')
    await user.click(screen.getByText('Open role resume'))
    await screen.findByRole('heading', { name: 'Resume for Product Manager' })
    expect(screen.getByRole('button', { name: /More Options/ })).toHaveAttribute('aria-expanded', 'true')
    await user.click(screen.getByRole('button', { name: /More Options/ }))
    await user.click(screen.getByText('Open role cover'))
    await screen.findByRole('heading', { name: 'Cover letter for Business Analyst' })
    expect(screen.getByRole('button', { name: /More Options/ })).toHaveAttribute('aria-expanded', 'true')
  })
  it('saves a new role before navigation and preserves unrelated unsaved preferences through generation and return', async () => {
    const user = userEvent.setup(); fixture('/settings/preferences')
    await screen.findByText('Product Manager')
    await user.type(screen.getByPlaceholderText('Add company…'), 'Unsaved Company{Enter}')
    await user.click(screen.getByRole('button', { name: 'Generate resume for Product Manager' }))
    await screen.findByRole('heading', { name: 'Resume for Product Manager' })
    expect(saved.company_blacklist).toEqual([])
    await user.click(screen.getByRole('button', { name: 'Generate resume' }))
    const returnLink = await screen.findByRole('link', { name: 'View in Preferences' })
    saved = { ...saved, title_blacklist: ['Changed elsewhere'] }
    await user.click(returnLink)
    await screen.findByText('Product Manager resume')
    expect(screen.getByText('Unsaved Company')).toBeInTheDocument()
    expect(screen.getByText('Changed elsewhere')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Preview resume for Product Manager' })).toBeInTheDocument()
  })
  it('shows the saved-profile setup action instead of starting an empty-profile generation', async () => {
    vi.mocked(settingsApi.resume.get).mockResolvedValue({})
    fixture('/generate?tab=resume&role=pm&flow=profile')
    await screen.findByRole('link', { name: 'Set up profile' })
    expect(screen.getByRole('button', { name: 'Generate resume' })).toBeDisabled()
    expect(resumeApi.generateRole).not.toHaveBeenCalled()
  })
  it('shows conflict recovery and preserves the preview when attachment cannot replace a newer choice', async () => {
    const user = userEvent.setup()
    vi.mocked(settingsApi.preferences.attachRoleDocument).mockRejectedValue(new ApiError(409, 'changed slot'))
    fixture('/generate?tab=resume&role=pm&flow=conflict')
    await screen.findByRole('heading', { name: 'Resume for Product Manager' })
    await user.click(screen.getByRole('button', { name: 'Generate resume' }))
    await screen.findByText('Generated, but not attached')
    expect(screen.getByRole('alert')).toHaveTextContent('choose it explicitly in Preferences')
    expect(screen.getByTitle('PDF Preview')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Retry attachment' })).not.toBeInTheDocument()
  })
})
