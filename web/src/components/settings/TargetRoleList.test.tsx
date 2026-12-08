import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router-dom'
import { useState } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { TargetRoleList } from './TargetRoleList'
import type { TargetRole, WorkPreferences } from '../../types'

vi.mock('../../api/documents', () => ({ documentsApi: { list: vi.fn() }, fetchDocumentOriginal: vi.fn(), fetchDocumentPdf: vi.fn() }))
vi.mock('../../api/settings', () => ({ settingsApi: { preferences: { uploadRoleDocument: vi.fn(), attachRoleDocument: vi.fn() } } }))
import { documentsApi } from '../../api/documents'
import { settingsApi } from '../../api/settings'

const persist = vi.fn()
const refresh = vi.fn()
function fixture(roles: TargetRole[], limit = 2, unlimited = false) {
  function Harness() {
    const [preferences, setPreferences] = useState<WorkPreferences>({ target_roles: roles, target_role_limit: limit, target_role_unlimited: unlimited, target_role_plan: 'trial' })
    persist.mockImplementation(async () => preferences)
    return <TargetRoleList preferences={preferences} policies={{ resume_mode: 'default', cover_mode: 'general_default' }} onChange={target_roles => setPreferences(p => ({ ...p, target_roles }))} persist={persist} refresh={refresh} onBusyChange={() => {}} />
  }
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  return render(<MemoryRouter><QueryClientProvider client={client}><Harness /></QueryClientProvider></MemoryRouter>)
}

beforeEach(() => {
  vi.clearAllMocks()
  vi.mocked(documentsApi.list).mockResolvedValue({ documents: [], defaults: {} })
  vi.mocked(settingsApi.preferences.uploadRoleDocument).mockResolvedValue({ content_version_id: 'uploaded' })
  vi.mocked(settingsApi.preferences.attachRoleDocument).mockResolvedValue(undefined)
  refresh.mockResolvedValue(undefined)
})

describe('Target Role document controls', () => {
  it('allows unlimited accounts to add roles beyond the ordinary cap without an upgrade prompt', async () => {
    const user = userEvent.setup()
    fixture([{ id: 'pm', title: 'Product Manager' }, { id: 'ba', title: 'Business Analyst' }], 0, true)
    expect(screen.getByText('2 roles · Unlimited')).toBeInTheDocument()
    await user.type(screen.getByRole('textbox', { name: 'New Target Role' }), 'Operations Manager')
    await user.click(screen.getByRole('button', { name: 'Add role' }))
    expect(screen.getByText('3 roles · Unlimited')).toBeInTheDocument()
    expect(screen.queryByRole('link', { name: 'View plans' })).not.toBeInTheDocument()
    expect(screen.getByRole('textbox', { name: 'New Target Role' })).toBeEnabled()
  })
  it('adds a role, enforces the membership cap, and retains editable role controls', async () => {
    const user = userEvent.setup()
    fixture([{ id: 'pm', title: 'Product Manager' }])
    await user.type(screen.getByRole('textbox', { name: 'New Target Role' }), 'Business Analyst')
    await user.click(screen.getByRole('button', { name: 'Add role' }))
    expect(screen.getByText('2 of 2 roles')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Add role' })).toBeDisabled()
    expect(screen.getByRole('button', { name: 'Rename Product Manager' })).toBeEnabled()
    expect(screen.getByLabelText('Upload resume for Business Analyst')).toBeEnabled()
  })
  it('rejects duplicate roles after whitespace/case normalization', async () => {
    const user = userEvent.setup()
    fixture([{ id: 'pm', title: 'Product Manager' }])
    await user.type(screen.getByRole('textbox', { name: 'New Target Role' }), ' product   MANAGER ')
    await user.click(screen.getByRole('button', { name: 'Add role' }))
    expect(screen.getByRole('alert')).toHaveTextContent('already in your list')
  })
  it('uploads to the correct role and document kind after persisting roles', async () => {
    fixture([{ id: 'pm', title: 'Product Manager' }, { id: 'ba', title: 'Business Analyst' }])
    const file = new File(['Dear hiring team, I bring relevant experience.'], 'cover.txt', { type: 'text/plain' })
    fireEvent.change(screen.getByLabelText('Upload cover letter for Business Analyst'), { target: { files: [file] } })
    await waitFor(() => expect(settingsApi.preferences.uploadRoleDocument).toHaveBeenCalledWith('ba', 'cover_letter', file, ''))
    expect(persist).toHaveBeenCalled()
    await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent('Saved cover letter for Business Analyst'))
    expect(settingsApi.preferences.attachRoleDocument).not.toHaveBeenCalled()
  })
  it('selects an immutable saved version and preserves the other slot', async () => {
    const user = userEvent.setup()
    vi.mocked(documentsApi.list).mockResolvedValue({ documents: [{ id: 'd', kind: 'resume', title: 'Role resume', created_at: '', updated_at: '', versions: [{ id: 'v', version_number: 2, source: 'profile_render', content_kind: 'resume_json', reconstructible: true, has_pdf: true, created_at: '' }] }], defaults: {} })
    fixture([{ id: 'pm', title: 'Product Manager', cover_version_id: 'cover' }])
    await user.click(screen.getByRole('button', { name: 'Choose saved resume for Product Manager' }))
    await user.click(await screen.findByRole('button', { name: 'Role resume · Version 2' }))
    await waitFor(() => expect(settingsApi.preferences.attachRoleDocument).toHaveBeenCalledWith('pm', 'resume', 'v', ''))
  })
  it('keeps existing attachments and explains upload failures', async () => {
    vi.mocked(settingsApi.preferences.uploadRoleDocument).mockRejectedValue(new Error('Invalid PDF'))
    fixture([{ id: 'pm', title: 'Product Manager', resume_version_id: 'existing' }])
    fireEvent.change(screen.getByLabelText('Upload resume for Product Manager'), { target: { files: [new File(['bad'], 'bad.pdf')] } })
    await waitFor(() => expect(screen.getByRole('alert')).toHaveTextContent('Invalid PDF'))
    expect(screen.getByRole('button', { name: 'Preview resume for Product Manager' })).toBeInTheDocument()
  })
  it('preserves attachments when renaming and reordering roles', async () => {
    const user = userEvent.setup()
    fixture([{ id: 'pm', title: 'Product Manager', resume_version_id: 'existing' }, { id: 'ba', title: 'Business Analyst' }])
    await user.click(screen.getByRole('button', { name: 'Rename Product Manager' }))
    const input = screen.getByRole('textbox', { name: 'Rename Target Role' })
    await user.clear(input); await user.type(input, 'Senior Product Manager')
    await user.click(screen.getByRole('button', { name: 'Update role' }))
    expect(screen.getByRole('button', { name: 'Preview resume for Senior Product Manager' })).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Move Senior Product Manager down' }))
    expect(screen.getAllByRole('heading', { level: 3 }).map(h => h.textContent)).toEqual(['Business Analyst', 'Senior Product Manager'])
  })
})
