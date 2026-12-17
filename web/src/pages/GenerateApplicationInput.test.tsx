import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router-dom'
import { beforeEach, expect, it, vi } from 'vitest'
import { AIApplyPanel } from '../components/automation/AIApplyPanel'
import { ApplicationInputPanel } from '../components/applicationInput/ApplicationInputPanel'
import { applicationInputStore } from '../state/applicationInputStore'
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
  applicationInputStore.reset()
  vi.mocked(applicationInputApi.summary).mockResolvedValue({ waiting: 1, deferred: 0, intake_paused: false })
  vi.mocked(applicationInputApi.requests).mockResolvedValue({ items: [request] })
})

function renderApply() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  localStorage.setItem('jobifai:ai-apply:test-user', JSON.stringify({ url }))
  render(<QueryClientProvider client={qc}><MemoryRouter initialEntries={['/?tab=apply']}>
    <AIApplyPanel /><ApplicationInputPanel />
  </MemoryRouter></QueryClientProvider>)
}

it('opens deferred permission questions in the shared side panel instead of Application failed', async () => {
  const user = userEvent.setup()
  vi.mocked(applicationInputApi.summary).mockResolvedValue({ waiting: 0, deferred: 1, intake_paused: false })
  vi.mocked(applicationInputApi.requests).mockResolvedValue({ items: [{ ...request, state: 'deferred', live: false }] })
  vi.mocked(botApi.currentApplyTask).mockResolvedValue({ task: {
    id: 't1', url, market: '', force: false, state: 'succeeded', input_request_id: 'req-1', started_at: '',
    response: { status: 'input_deferred', input_request_id: 'req-1' },
  } })
  renderApply()
  expect(await screen.findByRole('button', { name: 'AI Apply Action needed' })).toBeVisible()
  expect(screen.queryByText(request.question)).not.toBeInTheDocument()
  expect(screen.queryByText('Application failed')).not.toBeInTheDocument()
  await user.click(await screen.findByRole('button', { name: 'View questions' }))
  const dialog = await screen.findByRole('dialog', { name: 'Questions for your applications' })
  expect(await within(dialog).findByText(request.question)).toBeVisible()
  expect(within(dialog).getByText('Permission needed')).toBeVisible()
})

it('replaces the running spinner with an answer-needed message and opens the shared side panel', async () => {
  const user = userEvent.setup()
  vi.mocked(botApi.currentApplyTask).mockResolvedValue({ task: { id: 't1', url, market: '', force: false, state: 'running', input_request_id: 'req-1', started_at: '' } })
  renderApply()
  expect(await screen.findByText('AI Apply needs your answer')).toBeVisible()
  expect(screen.queryByText('AI Apply is running')).not.toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Answer and continue' })).not.toBeInTheDocument()
  await user.click(await screen.findByRole('button', { name: 'View questions' }))
  const dialog = await screen.findByRole('dialog', { name: 'Questions for your applications' })
  expect(await within(dialog).findByText(request.question)).toBeVisible()
  expect(within(dialog).getByRole('button', { name: 'Answer and continue' })).toBeVisible()
})

it('shows the banner on AI Apply when other applications need answers', async () => {
  vi.mocked(botApi.currentApplyTask).mockResolvedValue({ task: null })
  vi.mocked(applicationInputApi.summary).mockResolvedValue({ waiting: 0, deferred: 2, intake_paused: false })
  renderApply()
  expect(await screen.findByText('2 applications need your answer')).toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'View questions' })).toBeInTheDocument()
  await waitFor(() => expect(applicationInputApi.requests).not.toHaveBeenCalled())
})
