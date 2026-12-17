import { AIApplyPanel } from '../components/automation/AIApplyPanel'
import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { Link, MemoryRouter, Route, Routes } from 'react-router-dom'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { Generate } from './Generate'
import { settingsApi } from '../api/settings'
import { botApi, type ApplyTask } from '../api/bot'
import { lastGenerateTab, rememberGenerateTab } from '../state/generateNavigation'
import { applicationInputApi } from '../api/applicationInput'
import { ApplicationInputPanel } from '../components/applicationInput/ApplicationInputPanel'
import { applicationInputStore } from '../state/applicationInputStore'
import type { ApplicationInputRequest } from '../types'

vi.mock('../components/documents/DocumentCreation', () => ({ DocumentCreation: ({ kind }: { kind: string }) => <p>Document creation: {kind}</p> }))

vi.mock('../contexts/AuthContext', () => ({ useAuth: () => ({ user: { id: 'test-user' } }) }))
vi.mock('../api/bot', () => ({ botApi: {
  currentApplyTask: vi.fn(async () => ({ task: null })),
  startApplyTask: vi.fn(), cancelApplyTask: vi.fn(async () => undefined),
} }))

vi.mock('../hooks/useQuota', () => ({ useQuota: () => ({ aiDisabled: false, data: null }) }))
vi.mock('../api/applicationInput', () => ({ applicationInputApi: {
  summary: vi.fn(), requests: vi.fn(),
} }))
vi.mock('../api/settings', () => ({ settingsApi: {
  markets: { list: vi.fn(async () => []) }, general: { get: vi.fn(async () => ({})) },
  resume: { get: vi.fn(async () => ({})) },
  preferences: { get: vi.fn(async () => ({ target_roles: [] as import('../types').TargetRole[] })) },
} }))
vi.mock('../state/generationStore', () => ({
  generationStore: { setForm: vi.fn() }, STEPS: {},
  useGenerationState: () => ({
    form: { jobUrl: '', jobDesc: '', market: '', promptHint: '', linkedinUrl: '', githubUrl: '', resumeFile: null, questions: [] },
    inFlight: {}, errors: {}, urlAlerts: {},
    outputs: {
      resume: { pdfUrl: 'blob:saved-resume' }, cover: { pdfUrl: 'blob:saved-cover' },
      salary: { range: '95,000 - 110,000', currency: 'AUD', pay_period: 'year', reasoning: 'Typical pay for this role in the region.', confidence: 'medium' },
    },
  }),
}))

const aiQuestion: ApplicationInputRequest = {
  id: 'ai-question', review_id: 'review-1', kind: 'missing_information',
  state: 'waiting', live: true, question: 'When can you start?', reason: 'Your availability is missing.',
  field: { version: 1, type: 'text' }, revision: 1, created_at: '', updated_at: '',
  jobs: [{ job_id: 'job-1', title: 'Coordinator', employer: 'Company', link: 'https://au.seek.com/job/123', source: 'ai_apply' }],
}

beforeEach(() => {
  vi.clearAllMocks()
  localStorage.clear()
  sessionStorage.clear()
  applicationInputStore.reset()
  vi.mocked(applicationInputApi.summary).mockResolvedValue({ waiting: 0, deferred: 0, intake_paused: false })
  vi.mocked(applicationInputApi.requests).mockResolvedValue({ items: [] })
  vi.mocked(botApi.currentApplyTask).mockResolvedValue({ task: null })
  vi.mocked(settingsApi.resume.get).mockResolvedValue({})
})

describe('AI Apply retries and background work', () => {
  it.each(['running', 'succeeded'] as const)('opens %s AI Apply questions in the shared side panel instead of inline', async state => {
    const user = userEvent.setup()
    const url = 'https://au.seek.com/job/123'
    localStorage.setItem('jobifai:ai-apply:test-user', JSON.stringify({ url }))
    vi.mocked(applicationInputApi.summary).mockResolvedValue({ waiting: state === 'running' ? 1 : 0, deferred: state === 'succeeded' ? 1 : 0, intake_paused: false })
    vi.mocked(applicationInputApi.requests).mockResolvedValue({ items: [{ ...aiQuestion,
      state: state === 'running' ? 'waiting' : 'deferred', live: state === 'running',
    }] })
    vi.mocked(botApi.currentApplyTask).mockResolvedValue({ task: {
      id: 'needs-answer', url, market: '', force: false, state, started_at: '',
      input_request_id: 'ai-question',
      response: state === 'succeeded' ? { status: 'input_deferred', input_request_id: 'ai-question' } : undefined,
    } })
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(<QueryClientProvider client={qc}><MemoryRouter initialEntries={['/?tab=apply']}>
      <AIApplyPanel /><ApplicationInputPanel />
    </MemoryRouter></QueryClientProvider>)
    await screen.findByRole('button', { name: 'AI Apply Action needed' })
    expect(screen.queryByRole('region', { name: 'Question for this application' })).not.toBeInTheDocument()
    expect(screen.queryByText('When can you start?')).not.toBeInTheDocument()
    const opener = await screen.findByRole('button', { name: 'View questions' })
    await user.click(opener)
    const dialog = await screen.findByRole('dialog', { name: 'Questions for your applications' })
    expect(await within(dialog).findByText('When can you start?')).toBeVisible()
    await user.type(within(dialog).getByRole('textbox', { name: 'Your answer' }), 'Next month')
    await user.click(within(dialog).getByRole('button', { name: 'Close questions' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(opener).toHaveFocus()
    await user.click(opener)
    expect(await screen.findByRole('textbox', { name: 'Your answer' })).toHaveValue('Next month')
    expect(botApi.startApplyTask).not.toHaveBeenCalled()
  })
  it.each([
    ['skipped', 'skipped', 'Skipped'],
    ['input_deferred', 'skipped', 'Skipped'],
    ['input_deferred', 'answered', 'Ready to retry'],
    ['input_deferred', null, 'Deferred'],
    ['awaiting_input', 'answered', 'Running'],
  ] as const)('clears Action needed for %s with question state %s', async (result, questionState, label) => {
    const url = 'https://au.seek.com/job/123'
    localStorage.setItem('jobifai:ai-apply:test-user', JSON.stringify({ url }))
    vi.mocked(applicationInputApi.requests).mockResolvedValue({ items: questionState ? [{ ...aiQuestion, state: questionState, live: false }] : [] })
    vi.mocked(botApi.currentApplyTask).mockResolvedValue({ task: {
      id: 'finished-input', url, market: '', force: false, state: result === 'awaiting_input' ? 'running' : 'succeeded',
      started_at: '', input_request_id: aiQuestion.id, response: { status: result, input_request_id: aiQuestion.id },
    } })
    renderGenerate('apply')
    expect(await screen.findByRole('button', { name: 'AI Apply ' + label })).toBeVisible()
    expect(screen.queryByRole('button', { name: 'AI Apply Action needed' })).not.toBeInTheDocument()
    expect(screen.queryByText('AI Apply needs your answer')).not.toBeInTheDocument()
    if (label === 'Skipped') expect(screen.getByText('Application skipped')).toBeVisible()
  })
  it('updates a deferred result from live answer outcomes without waiting for the task to change', async () => {
    const url = 'https://au.seek.com/job/123'
    localStorage.setItem('jobifai:ai-apply:test-user', JSON.stringify({ url }))
    vi.mocked(applicationInputApi.requests).mockResolvedValue({ items: [{ ...aiQuestion, state: 'deferred', live: false }] })
    vi.mocked(botApi.currentApplyTask).mockResolvedValue({ task: {
      id: 'deferred-input', url, market: '', force: false, state: 'succeeded', started_at: '',
      input_request_id: aiQuestion.id, response: { status: 'input_deferred', input_request_id: aiQuestion.id },
    } })
    renderGenerate('apply')
    await screen.findByRole('button', { name: 'AI Apply Action needed' })
    act(() => applicationInputStore.setOutcome('test-user', {
      request: { ...aiQuestion, state: 'skipped', live: false, revision: 2 }, kind: 'skipped',
    }))
    expect(await screen.findByRole('button', { name: 'AI Apply Skipped' })).toBeVisible()
    expect(screen.queryByRole('button', { name: 'AI Apply Action needed' })).not.toBeInTheDocument()
  })
  it('reports unavailable question state instead of a stale Action needed indicator', async () => {
    const url = 'https://au.seek.com/job/123'
    localStorage.setItem('jobifai:ai-apply:test-user', JSON.stringify({ url }))
    vi.mocked(applicationInputApi.requests).mockRejectedValue(new Error('Questions unavailable'))
    vi.mocked(botApi.currentApplyTask).mockResolvedValue({ task: {
      id: 'deferred-input', url, market: '', force: false, state: 'succeeded', started_at: '',
      input_request_id: aiQuestion.id, response: { status: 'input_deferred', input_request_id: aiQuestion.id },
    } })
    renderGenerate('apply')
    expect(await screen.findByText("Could not check this application's question status.")).toBeVisible()
    expect(screen.getByRole('button', { name: 'Refresh questions' })).toBeVisible()
    expect(screen.queryByRole('button', { name: 'AI Apply Action needed' })).not.toBeInTheDocument()
  })
  it('disables Apply now for unsupported sites and non-listing URLs', async () => {
    const user = userEvent.setup()
    renderGenerate('apply')
    const input = screen.getByRole('textbox', { name: 'Job posting URL' })
    const apply = screen.getByRole('button', { name: 'Apply now' })
    for (const url of ['https://example.com/job/123', 'https://seek.com.evil.example/job/123', 'http://au.seek.com/job/123', 'https://www.linkedin.com/jobs/search/', 'https://au.seek.com/job/no-id']) {
      await user.clear(input)
      await user.type(input, url)
      expect(apply).toBeDisabled()
      expect(input).toHaveAttribute('aria-invalid', 'true')
    }
    await user.clear(input)
    await user.type(input, 'https://au.seek.com/job/96450973')
    await waitFor(() => expect(apply).toBeEnabled())
    expect(input).toHaveAttribute('aria-invalid', 'false')
    expect(screen.getByText(/AI Apply supports only Seek Quick Apply and LinkedIn Easy Apply jobs/)).toBeVisible()
    expect(botApi.startApplyTask).not.toHaveBeenCalled()
  })
  it.each([
    ['https://au.seek.com/job/123', 'Seek Quick Apply required'],
    ['https://www.linkedin.com/jobs/view/123', 'LinkedIn Easy Apply required'],
  ])('names the native application requirement for %s', async (url, message) => {
    localStorage.setItem('jobifai:ai-apply:test-user', JSON.stringify({ url }))
    vi.mocked(botApi.currentApplyTask).mockResolvedValue({ task: { id: 'non-native', url, market: '', force: false, state: 'succeeded', started_at: '', response: { status: 'not_easy_apply' } } })
    renderGenerate('apply')
    expect(await screen.findByText(message)).toBeVisible()
    expect(screen.queryByText(/added to your Top Matches/)).not.toBeInTheDocument()
    expect(botApi.startApplyTask).not.toHaveBeenCalled()
  })
  it.each([['resume', 'resume'], ['cover', 'cover_letter']])('keeps ordinary tab memory while visiting %s document creation', async (tab, kind) => {
    const user = userEvent.setup()
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(<QueryClientProvider client={qc}><MemoryRouter initialEntries={['/generate?tab=questions']}>
      <Link to={'/generate?source=documents&tab=' + tab + '&flow=creation'}>Create document</Link>
      <Link to="/generate">Return to Generate</Link>
      <Generate />
    </MemoryRouter></QueryClientProvider>)
    expect(screen.getByRole('button', { name: 'Questions' })).toHaveAttribute('aria-pressed', 'true')
    await user.click(screen.getByText('Create document'))
    expect(screen.getByText('Document creation: ' + kind)).toBeInTheDocument()
    expect(lastGenerateTab('test-user')).toBe('questions')
    await user.click(screen.getByText('Return to Generate'))
    expect(screen.getByRole('button', { name: 'Questions' })).toHaveAttribute('aria-pressed', 'true')
  })

  it('remembers an ordinary tab when only the document source parameter changes', async () => {
    rememberGenerateTab('test-user', 'questions')
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(<QueryClientProvider client={qc}><MemoryRouter initialEntries={['/generate?source=documents&tab=resume&flow=creation']}>
      <Link to="/generate?tab=resume">Other Generate tools</Link><Generate />
    </MemoryRouter></QueryClientProvider>)
    expect(lastGenerateTab('test-user')).toBe('questions')
    await userEvent.setup().click(screen.getByText('Other Generate tools'))
    expect(screen.getByRole('button', { name: 'Resume' })).toHaveAttribute('aria-pressed', 'true')
    expect(lastGenerateTab('test-user')).toBe('resume')
  })

  it('keeps background application status visible when the panel is collapsed', async () => {
    vi.mocked(botApi.currentApplyTask).mockResolvedValue({ task: { id: 'background-task', url: 'https://www.seek.com.au/job/12345678', market: '', force: false, state: 'running', started_at: '' } })
    renderGenerate('apply')
    await userEvent.click(await screen.findByRole('button', { name: /AI Apply Running/ }))
    expect(screen.getByRole('button', { name: /AI Apply Running/ })).toHaveAttribute('aria-expanded', 'false')
    expect(botApi.startApplyTask).not.toHaveBeenCalled()
  })
  it('restores a running server flow when no local draft exists without starting it again', async () => {
    const url = 'https://www.seek.com.au/job/12345678'
    vi.mocked(botApi.currentApplyTask).mockResolvedValue({ task: { id: 'running-task', url, market: '', force: false, state: 'running', started_at: '' } })
    renderGenerate('apply')
    expect(await screen.findByText(url)).toBeVisible()
    expect(screen.getByRole('button', { name: 'Cancel' })).toBeEnabled()
    expect(screen.getByText('AI Apply is running')).toBeInTheDocument()
    expect(botApi.startApplyTask).not.toHaveBeenCalled()
  })
  it('keeps a cleared URL and dismissed historical result cleared across navigation', async () => {
    const user = userEvent.setup()
    const url = 'https://au.seek.com/job/95969588'
    localStorage.setItem('jobifai:ai-apply:test-user', JSON.stringify({ url }))
    vi.mocked(botApi.currentApplyTask).mockResolvedValue({ task: { id: 'old-task', url, market: '', force: false, state: 'succeeded', started_at: '', response: { status: 'score_warning', reasoning: 'Historical result', score: 5 } } })
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(<QueryClientProvider client={qc}><MemoryRouter initialEntries={['/generate?tab=apply']}>
      <Link to="/elsewhere">Leave Generate</Link>
      <Routes><Route path="/generate" element={<AIApplyPanel />} /><Route path="/elsewhere" element={<Link to="/generate?tab=apply">Return to Generate</Link>} /></Routes>
    </MemoryRouter></QueryClientProvider>)
    await screen.findByText('Historical result')
    const input = screen.getByPlaceholderText('https://linkedin.com/jobs/view/… or https://seek.com.au/job/…')
    await user.clear(input)
    await qc.invalidateQueries({ queryKey: ['ai-apply-task', 'test-user'] })
    expect(input).toHaveValue('')
    expect(screen.queryByText('Historical result')).not.toBeInTheDocument()
    await user.click(screen.getByText('Leave Generate'))
    await user.click(screen.getByText('Return to Generate'))
    expect(screen.getByPlaceholderText('https://linkedin.com/jobs/view/… or https://seek.com.au/job/…')).toHaveValue('')
    expect(screen.queryByText('Historical result')).not.toBeInTheDocument()
    expect(botApi.startApplyTask).not.toHaveBeenCalled()
  })

  it('remembers the selected tab independently of an old AI Apply draft', async () => {
    const user = userEvent.setup()
    localStorage.setItem('jobifai:ai-apply:test-user', JSON.stringify({ url: 'https://www.seek.com.au/job/12345678' }))
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(<QueryClientProvider client={qc}><MemoryRouter initialEntries={['/generate?tab=resume']}>
      <Link to="/elsewhere">Leave Generate</Link>
      <Routes><Route path="/generate" element={<Generate />} /><Route path="/elsewhere" element={<Link to="/generate">Return to Generate</Link>} /></Routes>
    </MemoryRouter></QueryClientProvider>)
    for (const tab of ['Resume', 'Cover Letter', 'Questions', 'Job Fit', 'Suggested Salary']) {
      await user.click(screen.getByRole('button', { name: tab }))
      await user.click(screen.getByText('Leave Generate'))
      await user.click(screen.getByText('Return to Generate'))
      expect(screen.getByRole('button', { name: tab })).toHaveAttribute('aria-pressed', 'true')
    }
    expect(botApi.startApplyTask).not.toHaveBeenCalled()
  })

  it.each(['https://au.seek.com/job/95969588', 'https://www.linkedin.com/jobs/view/4494759546/'])('opens the correct AI Apply URL for %s', async url => {
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(<QueryClientProvider client={qc}><MemoryRouter initialEntries={['/generate?' + new URLSearchParams({ tab: 'apply', url })]}>
      <Routes><Route path="/generate" element={<Generate />} /><Route path="/" element={<AIApplyPanel />} /></Routes>
    </MemoryRouter></QueryClientProvider>)
    expect(screen.getByPlaceholderText('https://linkedin.com/jobs/view/… or https://seek.com.au/job/…')).toHaveValue(url)
    expect(screen.getByRole('button', { name: 'Apply now' })).toBeVisible()
    expect(botApi.startApplyTask).not.toHaveBeenCalled()
  })

  it('restores running work and its completed result after leaving the page', async () => {
    const user = userEvent.setup()
    const url = 'https://au.seek.com/job/95969588'
    let serverTask: ApplyTask | null = null
    vi.mocked(botApi.currentApplyTask).mockImplementation(async () => ({ task: serverTask }))
    vi.mocked(botApi.startApplyTask).mockImplementation(async (id, jobUrl, market, force) => {
      serverTask = { id, url: jobUrl, market, force: force ?? false, state: 'running', started_at: new Date().toISOString() }
      return serverTask
    })
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(<QueryClientProvider client={qc}><MemoryRouter initialEntries={['/generate?tab=apply&url=' + encodeURIComponent(url)]}>
      <Link to="/elsewhere">Leave Generate</Link>
      <Routes>
        <Route path="/generate" element={<AIApplyPanel />} />
        <Route path="/elsewhere" element={<Link to="/generate?tab=apply">Return to Generate</Link>} />
      </Routes>
    </MemoryRouter></QueryClientProvider>)
    const apply = screen.getByRole('button', { name: 'Apply now' })
    await waitFor(() => expect(apply).toBeEnabled())
    await user.click(apply)
    await screen.findByText('AI Apply is running')
    await user.click(screen.getByText('Leave Generate'))
    expect(screen.queryByText('AI Apply is running')).not.toBeInTheDocument()
    await user.click(screen.getByText('Return to Generate'))
    await screen.findByText('AI Apply is running')
    expect(botApi.startApplyTask).toHaveBeenCalledTimes(1)
    await user.click(screen.getByText('Leave Generate'))
    serverTask = { ...serverTask!, state: 'succeeded', response: { status: 'score_warning', score: 5, company: 'Company', role: 'Engineer', reasoning: 'Role requires more relevant experience.' } }
    // A full refresh discards client query state; the server still holds the result.
    qc.clear()
    await user.click(screen.getByText('Return to Generate'))
    await screen.findByText('Role requires more relevant experience.')
    expect(screen.queryByText('AI Apply is running')).not.toBeInTheDocument()
    expect(botApi.startApplyTask).toHaveBeenCalledTimes(1)
  })
})

function renderGenerate(tab = 'evaluate') {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(<QueryClientProvider client={qc}><MemoryRouter initialEntries={[`/generate?tab=${tab}`]}>
    {tab === 'apply' ? <AIApplyPanel /> : <Generate />}
  </MemoryRouter></QueryClientProvider>)
  return qc
}

describe('Generate saved document result', () => {
  it.each(['resume', 'cover'])('links the %s result to Documents and refreshes cached documents', async tab => {
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    qc.setQueryData(['documents'], { documents: [] })
    render(<QueryClientProvider client={qc}><MemoryRouter initialEntries={[`/generate?tab=${tab}`]}>
      <Generate />
    </MemoryRouter></QueryClientProvider>)
    expect(screen.getByRole('link', { name: 'Saved to Documents' })).toHaveAttribute('href', '/documents')
    await waitFor(() => expect(qc.getQueryState(['documents'])?.isInvalidated).toBe(true))
  })
})

describe('Generate profile link shortcuts', () => {
  it('copies each saved profile URL and shows the copy hint on hover', async () => {
    const user = userEvent.setup()
    const writeText = vi.spyOn(navigator.clipboard, 'writeText')
    vi.mocked(settingsApi.resume.get).mockResolvedValue({ personal_information: {
      linkedin: ' https://linkedin.com/in/candidate ', github: 'https://github.com/candidate',
    } })
    renderGenerate()
    const linkedin = await screen.findByRole('button', { name: 'Copy LinkedIn profile link' })
    await user.hover(linkedin)
    expect(await screen.findByRole('tooltip')).toHaveTextContent('Click to copy the link')
    await user.click(linkedin)
    expect(writeText).toHaveBeenLastCalledWith('https://linkedin.com/in/candidate')
    expect(screen.getByRole('status')).toHaveTextContent('LinkedIn link copied')
    await user.click(screen.getByRole('button', { name: 'Copy GitHub profile link' }))
    expect(writeText).toHaveBeenLastCalledWith('https://github.com/candidate')
    expect(screen.getByRole('status')).toHaveTextContent('GitHub link copied')
  })

  it('greys out missing links and keeps their setup hints available to hover and keyboard focus', async () => {
    const user = userEvent.setup()
    const writeText = vi.spyOn(navigator.clipboard, 'writeText')
    vi.mocked(settingsApi.resume.get).mockResolvedValue({ personal_information: { linkedin: '   ' } })
    renderGenerate()
    await waitFor(() => expect(settingsApi.resume.get).toHaveBeenCalled())
    const linkedin = screen.getByRole('button', { name: 'LinkedIn profile link unavailable' })
    const github = screen.getByRole('button', { name: 'GitHub profile link unavailable' })
    expect(linkedin).toHaveAttribute('aria-disabled', 'true')
    expect(github).toHaveAttribute('aria-disabled', 'true')
    expect(linkedin).toHaveClass('opacity-40')
    await user.hover(linkedin)
    expect(await screen.findByRole('tooltip')).toHaveTextContent('Set up your LinkedIn link in Profile to make it available here')
    await user.click(linkedin)
    await user.unhover(linkedin)
    await user.tab()
    expect(github).toHaveFocus()
    expect(await screen.findByRole('tooltip')).toHaveTextContent('Set up your GitHub link in Profile to make it available here')
    await user.keyboard('{Enter}')
    expect(writeText).not.toHaveBeenCalled()
  })

  it('reports clipboard failure without claiming that the link was copied', async () => {
    const user = userEvent.setup()
    vi.spyOn(navigator.clipboard, 'writeText').mockRejectedValue(new Error('Clipboard denied'))
    vi.mocked(settingsApi.resume.get).mockResolvedValue({ personal_information: { github: 'https://github.com/candidate' } })
    renderGenerate('resume')
    await user.click(await screen.findByRole('button', { name: 'Copy GitHub profile link' }))
    expect(screen.getByRole('status')).toHaveTextContent('Could not copy your GitHub link. Please try again.')
  })

  it('keeps both shortcuts available when switching Generate tabs', async () => {
    const user = userEvent.setup()
    vi.mocked(settingsApi.resume.get).mockResolvedValue({ personal_information: {
      linkedin: 'https://linkedin.com/in/candidate', github: 'https://github.com/candidate',
    } })
    renderGenerate()
    await screen.findByRole('button', { name: 'Copy LinkedIn profile link' })
    for (const tab of ['Resume', 'Cover Letter', 'Questions', 'Job Fit', 'Suggested Salary']) {
      await user.click(screen.getByRole('button', { name: tab }))
      expect(screen.getByRole('button', { name: 'Copy LinkedIn profile link' })).toHaveAttribute('aria-disabled', 'false')
      expect(screen.getByRole('button', { name: 'Copy GitHub profile link' })).toHaveAttribute('aria-disabled', 'false')
    }
  })

  it('shows only the shared job inputs and extra context on the Suggested Salary tab', async () => {
    const user = userEvent.setup()
    renderGenerate()
    await user.click(screen.getByRole('button', { name: 'Suggested Salary' }))
    expect(screen.getByPlaceholderText('https://linkedin.com/jobs/view/…')).toBeVisible()
    expect(screen.getByPlaceholderText('Paste the full job description here…')).toBeVisible()
    expect(screen.queryByRole('textbox', { name: /Location/ })).not.toBeInTheDocument()
    expect(screen.getByRole('textbox', { name: /Additional context/ })).toBeVisible()
    expect(screen.getByRole('button', { name: 'Suggest Salary' })).toBeDisabled()
  })

  it('displays one suggested salary range with its reasoning', () => {
    renderGenerate('salary')
    expect(screen.getByRole('heading', { name: 'Suggested salary range' })).toBeInTheDocument()
    expect(screen.getByText(/95,000 - 110,000/)).toBeInTheDocument()
    expect(screen.getByText('Typical pay for this role in the region.')).toBeInTheDocument()
    expect(screen.getByText(/live-verified listing/)).toBeInTheDocument()
  })
})


describe('AI Apply Target Role', () => {
  it('pins the selected role in the background application request', async () => {
    const user = userEvent.setup()
    vi.mocked(settingsApi.preferences.get).mockResolvedValue({ target_roles: [{ id: 'pm', title: 'Product Manager' }] })
    vi.mocked(botApi.startApplyTask).mockImplementation(async (id, url, market, force, target_role_id) => ({ id, url, market, force: force ?? false, target_role_id, state: 'running', started_at: '' }))
    renderGenerate('apply')
    await screen.findByRole('option', { name: 'Product Manager' })
    await user.selectOptions(screen.getByRole('combobox', { name: 'Target Role' }), 'pm')
    await user.type(screen.getByPlaceholderText('https://linkedin.com/jobs/view/… or https://seek.com.au/job/…'), 'https://www.seek.com.au/job/12345678')
    const apply = screen.getByRole('button', { name: 'Apply now' })
    await waitFor(() => expect(apply).toBeEnabled())
    await user.click(apply)
    await waitFor(() => expect(botApi.startApplyTask).toHaveBeenCalledWith(expect.any(String), 'https://www.seek.com.au/job/12345678', '', false, 'pm'))
  })
})
