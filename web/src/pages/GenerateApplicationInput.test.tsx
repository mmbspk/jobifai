import { render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router-dom'
import { beforeEach, expect, it, vi } from 'vitest'
import { AIApplyPanel } from '../components/automation/AIApplyPanel'
import { botApi } from '../api/bot'
import { applicationInputApi } from '../api/applicationInput'
import type { ApplicationInputRequest } from '../types'

vi.mock('../components/documents/DocumentCreation', () => ({ DocumentCreation: () => null }))
vi.mock('../contexts/AuthContext', () => ({ useAuth: () => ({ user: { id: 'test-user' } }) }))
vi.mock('../api/bot', () => ({ botApi: { currentApplyTask: vi.fn(), startApplyTask: vi.fn(), cancelApplyTask: vi.fn() } }))
vi.mock('../hooks/useQuota', () => ({ useQuota: () => ({ aiDisabled: false, data: null }) }))
vi.mock('../api/settings', () => ({ settingsApi: {
  markets: { list: vi.fn(async () => []) }, general: { get: vi.fn(async () => ({})) },
  resume: { get: vi.fn(async () => ({})) }, preferences: { get: vi.fn(async () => ({ target_roles: [] })) },
} }))
vi.mock('../api/applicationInput', () => ({ applicationInputApi: { summary: vi.fn(), requests: vi.fn(), answer: vi.fn() } }))

const url = 'https://www.seek.com.au/job/12345678'
const request: ApplicationInputRequest = {
  id: 'req-1', review_id: 'rev-1', kind: 'permission', state: 'waiting', question: 'Do you consent to a background check?', reason: 'This employer asks for your permission.',
  field: { version: 1, type: 'radio', options: ['Yes', 'No'] }, jobs: [{ job_id: 'j1', title: 'Store Manager', employer: 'Acme Foods', source: 'ai_apply' }],
  live: true, deadline: new Date(Date.now() + 120_000).toISOString(), revision: 2, created_at: '', updated_at: '',
}

beforeEach(() => {
  vi.clearAllMocks()
  localStorage.clear()
  sessionStorage.clear()
  vi.mocked(applicationInputApi.summary).mockResolvedValue({ waiting: 1, deferred: 0, intake_paused: false })
  vi.mocked(applicationInputApi.requests).mockResolvedValue({ items: [request] })
})

function renderApply() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(<QueryClientProvider client={qc}><MemoryRouter initialEntries={['/generate?tab=apply&url=' + encodeURIComponent(url)]}><AIApplyPanel /></MemoryRouter></QueryClientProvider>)
}

it('shows the waiting question inline instead of Application failed', async () => {
  vi.mocked(botApi.currentApplyTask).mockResolvedValue({ task: { id: 't1', url, market: '', force: false, state: 'failed', error: 'needs input', input_request_id: 'req-1', started_at: '' } })
  renderApply()
  expect(await screen.findByText('Do you consent to a background check?')).toBeInTheDocument()
  expect(screen.getByText('Permission needed')).toBeInTheDocument()
  expect(screen.queryByText('Application failed')).not.toBeInTheDocument()
  // The only open question is already inline, so the banner does not repeat it.
  expect(screen.queryByRole('button', { name: 'View questions' })).not.toBeInTheDocument()
})

it('replaces the running spinner with the question while the application waits', async () => {
  vi.mocked(botApi.currentApplyTask).mockResolvedValue({ task: { id: 't1', url, market: '', force: false, state: 'running', input_request_id: 'req-1', started_at: '' } })
  renderApply()
  expect(await screen.findByRole('button', { name: 'Answer and continue' })).toBeInTheDocument()
  expect(screen.queryByText('AI Apply is running')).not.toBeInTheDocument()
})

it('shows the banner on AI Apply when other applications need answers', async () => {
  vi.mocked(botApi.currentApplyTask).mockResolvedValue({ task: null })
  vi.mocked(applicationInputApi.summary).mockResolvedValue({ waiting: 0, deferred: 2, intake_paused: false })
  renderApply()
  expect(await screen.findByText('2 applications need your answer')).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'View questions' })).toBeInTheDocument()
  await waitFor(() => expect(applicationInputApi.requests).not.toHaveBeenCalled())
})
