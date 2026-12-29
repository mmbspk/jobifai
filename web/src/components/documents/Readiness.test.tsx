import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { expect, it, vi } from 'vitest'
import { apiGet } from '../../api/client'
import { Readiness } from './Readiness'

vi.mock('../../api/client', () => ({ apiGet: vi.fn() }))
vi.mock('../../contexts/AuthContext', () => ({ useAuth: () => ({ user: { id: 'owner' } }) }))
function panel(client = new QueryClient()) {
  render(<QueryClientProvider client={client}><Readiness version="v1" /></QueryClientProvider>)
  return client
}
const report = {
  version_id: 'v1', version_number: 3, profile_state: 'different',
  present: 3, total: 4, bytes: 123, pages: 1, limit: 10485760, readable: false, blocked: true,
  findings: [
    { group: 'missing', source: 'Role 1', action: 'Add location', section: 'experience', record: 'r1' },
    { group: 'format', blocking: true, source: 'PDF', action: 'Replace the file' },
  ],
}
it('only checks on request, preserves blocking issues and refuses stale responses', async () => {
  const user = userEvent.setup()
  vi.mocked(apiGet).mockResolvedValueOnce(report).mockResolvedValueOnce({ ...report, version_id: 'other' })
  panel()
  expect(apiGet).not.toHaveBeenCalled()
  await user.tab()
  await user.keyboard('{Enter}')
  expect(await screen.findByText('Replace the file')).toBeInTheDocument()
  expect(screen.getByText(/differs from/)).toBeInTheDocument()
  expect(screen.getByRole('link')).toHaveAttribute('href', '/settings/resume?entry=experience-r1')
  await user.click(screen.getByRole('button', { name: 'Dismiss suggestion for Role 1: Add location' }))
  expect(screen.queryByText('Add location')).not.toBeInTheDocument()
  expect(screen.getByText('Replace the file')).toBeInTheDocument()
  await user.click(screen.getByText('Recheck'))
  expect(await screen.findByRole('alert')).toHaveTextContent(/could not check/i)
  expect(screen.queryByText('Replace the file')).not.toBeInTheDocument()
})
it('retries an unavailable check and never implies external verification', async () => {
  const user = userEvent.setup()
  vi.mocked(apiGet).mockRejectedValueOnce(new Error()).mockResolvedValueOnce(report)
  panel()
  await user.click(screen.getByRole('button'))
  expect(await screen.findByRole('alert')).toBeInTheDocument()
  await user.click(screen.getByText('Recheck'))
  expect(await screen.findByText(/Employer autofill is unverified/)).toBeInTheDocument()
})

it('does not hide replacement findings or claim success on unreadable files', async () => {
  const user = userEvent.setup()
  vi.mocked(apiGet).mockResolvedValueOnce(report)
  const client = panel()
  await user.tab()
  await user.keyboard('{Enter}')
  await user.click(await screen.findByRole('button', { name: 'Dismiss suggestion for Role 1: Add location' }))
  const key = ['document-readiness', 'owner', 'v1']
  client.setQueryData(key, { ...report, blocked: false, findings: [{ ...report.findings[0], action: 'Review school dates', record: 'r2' }] })
  expect(await screen.findByText('Review school dates')).toBeVisible()
  expect(screen.getByRole('link')).toHaveAttribute('href', '/settings/resume?entry=experience-r2')
  client.setQueryData(key, { ...report, blocked: false, findings: [] })
  await waitFor(() => expect(screen.queryByText('Review school dates')).toBeNull())
  expect(screen.getByRole('heading')).toHaveTextContent('Text unverified')
})

it('withdraws a passing verdict when profile changes invalidate the report', async () => {
  const user = userEvent.setup()
  const clean = { ...report, profile_state: 'same', findings: [], readable: true, blocked: false }
  vi.mocked(apiGet).mockResolvedValueOnce(clean).mockResolvedValueOnce(clean)
  const client = panel()
  await user.click(screen.getByRole('button'))
  expect(await screen.findByText(/Local checks passed/)).toBeVisible()
  await client.invalidateQueries({ queryKey: ['document-readiness', 'owner', 'v1'], refetchType: 'none' })
  expect(await screen.findByText(/Recheck needed/)).toBeVisible()
  expect(screen.queryByText(/Local checks passed/)).toBeNull()
  screen.getByRole('button', { name: 'Recheck' }).focus()
  await user.keyboard('{Enter}')
  expect(await screen.findByText(/Local checks passed/)).toBeVisible()
})

it('marks cached reports stale after profile updates and clears the notice after rechecking', async () => {
  const user = userEvent.setup()
  vi.mocked(apiGet).mockResolvedValueOnce(report).mockResolvedValueOnce(report)
  const client = panel()
  await user.click(screen.getByRole('button'))
  expect(await screen.findByText('Replace the file')).toBeInTheDocument()

  await client.invalidateQueries({ queryKey: ['document-readiness', 'owner', 'v1'], refetchType: 'none' })
  expect(await screen.findByText(/may be out of date/)).toBeInTheDocument()

  await user.click(screen.getByText('Recheck'))
  await waitFor(() => expect(screen.queryByText(/may be out of date/)).not.toBeInTheDocument())
})
