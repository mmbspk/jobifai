import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router-dom'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { beforeEach, expect, test, vi } from 'vitest'
import { BottomNav } from './BottomNav'
import { ApplicationInputPanel } from './applicationInput/ApplicationInputPanel'
import { applicationInputApi } from '../api/applicationInput'
import { applicationInputStore } from '../state/applicationInputStore'

vi.mock('../contexts/AuthContext', () => ({ useAuth: () => ({ user: { id: 'test-user', is_admin: false }, loading: false }) }))
vi.mock('../api/bot', () => ({ botApi: { reviewPending: vi.fn().mockResolvedValue([]) } }))
vi.mock('../api/applicationInput', () => ({ applicationInputApi: { summary: vi.fn(), requests: vi.fn() } }))

function mount() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  qc.setQueryData(['settings-general', 'test-user'], { require_review_before_submit: true })
  render(<QueryClientProvider client={qc}><MemoryRouter><BottomNav /><ApplicationInputPanel /></MemoryRouter></QueryClientProvider>)
}

beforeEach(() => {
  vi.clearAllMocks()
  applicationInputStore.reset()
  vi.mocked(applicationInputApi.requests).mockResolvedValue({ items: [] })
})

test('shows no Jobs badge or input entry while nothing needs an answer', async () => {
  vi.mocked(applicationInputApi.summary).mockResolvedValue({ waiting: 0, deferred: 0, intake_paused: false })
  mount()
  await waitFor(() => expect(applicationInputApi.summary).toHaveBeenCalled())
  await userEvent.setup().click(screen.getByRole('button', { name: 'Jobs' }))
  expect(screen.queryByRole('button', { name: /Needs your input/ })).not.toBeInTheDocument()
  expect(screen.getAllByRole('listitem')[0]).toHaveTextContent('Applied')
})

test('badges Jobs and lists Needs your input first, opening the full-screen queue', async () => {
  vi.mocked(applicationInputApi.summary).mockResolvedValue({ waiting: 1, deferred: 2, intake_paused: false })
  const user = userEvent.setup()
  mount()
  const jobs = await screen.findByRole('button', { name: 'Jobs, 3 applications need your input' })
  await user.click(jobs)
  const entry = screen.getByRole('button', { name: 'Needs your input · 3' })
  expect(screen.getAllByRole('listitem')[0]).toContainElement(entry)
  await user.click(entry)
  expect(await screen.findByRole('dialog', { name: 'Questions for your applications' })).toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Close questions' }))
  await waitFor(() => expect(jobs).toHaveFocus())
})
