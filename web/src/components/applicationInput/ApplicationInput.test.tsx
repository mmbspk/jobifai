import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router-dom'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { applicationInputApi } from '../../api/applicationInput'
import { ApiError } from '../../api/client'
import type { ApplicationInputRequest, ApplicationInputSummary } from '../../types'
import { applicationInputStore } from '../../state/applicationInputStore'
import { ApplicationInputBanner, ApplicationInputHeaderButton } from './ApplicationInputBanner'
import { ApplicationInputPanel } from './ApplicationInputPanel'
import { ApplicationInputInline } from './ApplicationInputInline'
import { ApplicationInputSettingsFields } from '../settings/ApplicationInputSettings'
import { boundedInputSettings } from '../../lib/applicationInput'

const auth = vi.hoisted(() => ({ id: 'candidate' }))
vi.mock('../../contexts/AuthContext', () => ({ useAuth: () => ({ user: { id: auth.id } }) }))
vi.mock('../../api/applicationInput', () => ({ applicationInputApi: {
  summary: vi.fn(), requests: vi.fn(), answer: vi.fn(), later: vi.fn(), skip: vi.fn(), retry: vi.fn(), settings: vi.fn(), saveSettings: vi.fn(),
} }))
const api = vi.mocked(applicationInputApi)

const job = (employer = 'Harbour Clinic', id = 'job-1') => ({ job_id: id, title: 'Practice Coordinator', employer, link: 'https://jobs.example.com/' + id, source: 'bot' as const })
const waiting: ApplicationInputRequest = {
  id: 'req-wait', review_id: 'rev-1', kind: 'missing_information', state: 'waiting', question: 'What is your notice period?', reason: 'Your profile does not say how soon you can start.',
  field: { version: 1, type: 'select', options: ['Two weeks', 'One month'] }, jobs: [job()], live: true, deadline: new Date(Date.now() + 150_000).toISOString(), seconds_left: 150, revision: 4, created_at: '', updated_at: '',
}
const deferred: ApplicationInputRequest = {
  id: 'req-later', review_id: 'rev-2', kind: 'conflict', state: 'deferred', question: 'Which city do you live in?', reason: 'Your profile and CV list different cities.',
  field: { version: 1, type: 'text' }, jobs: [job('Northside Library', 'job-2'), job('Northside Library', 'job-3')], live: false, revision: 7, created_at: '', updated_at: '',
}
const permission: ApplicationInputRequest = {
  id: 'req-perm', review_id: 'rev-3', kind: 'permission', verification_method: 'reference_check', state: 'waiting', question: 'Do you consent to a reference check?', reason: 'This employer asks for your permission.',
  field: { version: 1, type: 'radio', options: ['Yes', 'No'] }, jobs: [job('Acme Foods', 'job-4')], live: true, revision: 1, created_at: '', updated_at: '',
}

const answered: ApplicationInputRequest = {
  id: 'req-ready', review_id: 'rev-4', kind: 'missing_information', state: 'answered', question: 'Do you hold a driving licence?', reason: 'Saved from your profile.',
  jobs: [job('Coastal Transport', 'job-5')], live: false, revision: 11, created_at: '', updated_at: '', evidence: ['Profile: full driving licence since 2015'],
}

let summary: ApplicationInputSummary
let items: ApplicationInputRequest[]

function mount(ui: React.ReactNode) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const view = render(<QueryClientProvider client={qc}><MemoryRouter>{ui}</MemoryRouter></QueryClientProvider>)
  return { qc, ...view }
}

beforeEach(() => {
  vi.clearAllMocks()
  auth.id = 'candidate'
  sessionStorage.clear()
  applicationInputStore.reset()
  summary = { waiting: 1, deferred: 1, intake_paused: false }
  items = [waiting, deferred]
  api.summary.mockImplementation(async () => summary)
  api.requests.mockImplementation(async () => ({ items }))
})
afterEach(() => {
  Object.defineProperty(navigator, 'onLine', { value: true, configurable: true })
  act(() => { window.dispatchEvent(new Event('online')) })
})

describe('entry points', () => {
  it('hides the banner and header button when nothing needs an answer', async () => {
    summary = { waiting: 0, deferred: 0, intake_paused: false }
    mount(<><ApplicationInputBanner /><ApplicationInputHeaderButton /></>)
    await waitFor(() => expect(api.summary).toHaveBeenCalled())
    expect(screen.queryByText(/need your answer/)).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /Answers needed/ })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'View questions' })).not.toBeInTheDocument()
  })

  it('counts waiting and deferred questions and explains paused intake', async () => {
    summary = { waiting: 1, deferred: 1, intake_paused: true }
    mount(<><ApplicationInputBanner /><ApplicationInputHeaderButton /></>)
    expect(await screen.findByText('2 questions need your answer')).toBeInTheDocument()
    expect(screen.getByText(/New applications are paused/)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Answers needed · 2' })).toBeInTheDocument()
  })

  it('counts multiple deferred questions without assuming separate applications', async () => {
    summary = { waiting: 0, deferred: 3, intake_paused: false }
    mount(<ApplicationInputBanner />)
    expect(await screen.findByText('3 questions need your answer')).toBeInTheDocument()
    expect(screen.getByText('Answer the questions before retrying.')).toBeInTheDocument()
  })

  it('uses singular copy and says other work continues', async () => {
    summary = { waiting: 1, deferred: 0, intake_paused: false }
    mount(<ApplicationInputBanner />)
    expect(await screen.findByText('1 question needs your answer')).toBeInTheDocument()
    expect(screen.getByText('Other applications continue in the meantime.')).toBeInTheDocument()
  })
})

describe('queue panel', () => {
  it('orders waiting before answer later, labels kinds, and links every job', async () => {
    const user = userEvent.setup()
    mount(<><ApplicationInputBanner /><ApplicationInputPanel /></>)
    await user.click(await screen.findByRole('button', { name: 'View questions' }))
    const dialog = await screen.findByRole('dialog', { name: 'Questions for your applications' })
    const sections = within(dialog).getAllByRole('region')
    expect(sections.map(s => s.getAttribute('aria-label'))).toEqual(['Waiting now', 'Answer later'])
    expect(within(sections[0]).getByText('Missing information')).toBeInTheDocument()
    expect(within(sections[1]).getByText('Conflicting information')).toBeInTheDocument()
    expect(within(sections[1]).getAllByRole('link', { name: /View job description/ })).toHaveLength(2)
    expect(within(sections[0]).getByRole('button', { name: 'Answer and continue' })).toBeInTheDocument()
    expect(within(sections[0]).getByRole('button', { name: 'Answer later' })).toBeInTheDocument()
    expect(within(sections[1]).getByRole('button', { name: 'Save answer' })).toBeInTheDocument()
    expect(within(sections[1]).queryByRole('button', { name: 'Answer later' })).not.toBeInTheDocument()
    expect(within(sections[0]).getByText(/^2:[0-9]{2} left$/)).toBeInTheDocument()
    expect(within(sections[1]).queryByText(/left$/)).not.toBeInTheDocument()
  })

  it('keeps drafts after closing and returns focus to the opener', async () => {
    const user = userEvent.setup()
    mount(<><ApplicationInputHeaderButton /><ApplicationInputPanel /></>)
    const opener = await screen.findByRole('button', { name: 'Answers needed · 2' })
    await user.click(opener)
    const dialog = await screen.findByRole('dialog')
    await user.type(within(dialog).getByRole('textbox', { name: 'Your answer' }), 'Hobart')
    await user.click(within(dialog).getByRole('button', { name: 'Close questions' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(opener).toHaveFocus()
    await user.click(opener)
    expect(await screen.findByRole('textbox', { name: 'Your answer' })).toHaveValue('Hobart')
    expect(api.answer).not.toHaveBeenCalled()
  })

  it('shows an empty state without actions when the queue clears', async () => {
    items = []
    act(() => applicationInputStore.open())
    mount(<ApplicationInputPanel />)
    expect(await screen.findByText('No questions need your answer')).toBeInTheDocument()
  })

  it('shows a load error and keeps the panel usable', async () => {
    api.requests.mockRejectedValue(new Error('down'))
    act(() => applicationInputStore.open())
    mount(<ApplicationInputPanel />)
    expect(await screen.findByText(/Could not load your questions/)).toBeInTheDocument()
  })
})

describe('ready to retry', () => {
  it('groups answered requests last with Retry and Skip using their revision', async () => {
    const user = userEvent.setup()
    items = [waiting, deferred, answered]
    api.retry.mockResolvedValue({ message: 'queued' })
    act(() => applicationInputStore.open())
    mount(<ApplicationInputPanel />)
    const ready = await screen.findByRole('region', { name: 'Ready to retry' })
    const dialog = screen.getByRole('dialog')
    expect(within(dialog).getAllByRole('region').map(r => r.getAttribute('aria-label'))).toEqual(['Waiting now', 'Answer later', 'Ready to retry'])
    expect(within(ready).queryByRole('button', { name: 'Save answer' })).not.toBeInTheDocument()
    expect(within(ready).getByRole('button', { name: 'Skip this application' })).toBeInTheDocument()
    await user.click(within(ready).getByRole('button', { name: 'Retry application' }))
    await waitFor(() => expect(api.retry).toHaveBeenCalledWith('req-ready', 11))
    expect(await within(ready).findByText(/Application queued for the next bot run/)).toBeInTheDocument()
  })

  it('shows the retry conflict instead of claiming the question changed', async () => {
    const user = userEvent.setup()
    items = [answered]
    api.retry.mockRejectedValueOnce(new ApiError(409, 'Answer the other questions for this application before retrying it.'))
    act(() => applicationInputStore.open())
    mount(<ApplicationInputPanel />)
    await user.click(await screen.findByRole('button', { name: 'Retry application' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('Answer the other questions for this application before retrying it.')
    expect(screen.queryByText(/This question changed while you were answering/)).not.toBeInTheDocument()
  })

  it('skips a ready request after confirmation', async () => {
    const user = userEvent.setup()
    items = [answered]
    api.skip.mockResolvedValue({ ...answered, state: 'skipped', revision: 12 })
    act(() => applicationInputStore.open())
    mount(<ApplicationInputPanel />)
    await user.click(await screen.findByRole('button', { name: 'Skip this application' }))
    await user.click(screen.getByRole('button', { name: 'Confirm skip' }))
    await waitFor(() => expect(api.skip).toHaveBeenCalledWith('req-ready', 11))
  })

  it('shows a small link only where the banner would be when nothing else is open', async () => {
    const user = userEvent.setup()
    summary = { waiting: 0, deferred: 0, intake_paused: false }
    items = [answered]
    mount(<><ApplicationInputHeaderButton /><ApplicationInputBanner /><ApplicationInputPanel /></>)
    const link = await screen.findByRole('button', { name: '1 application ready to retry' })
    expect(screen.queryByText(/need your answer/)).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /Answers needed/ })).not.toBeInTheDocument()
    await user.click(link)
    expect(await screen.findByRole('region', { name: 'Ready to retry' })).toBeInTheDocument()
  })

  it('shows nothing when there is nothing to retry', async () => {
    summary = { waiting: 0, deferred: 0, intake_paused: false }
    items = []
    mount(<ApplicationInputBanner />)
    await waitFor(() => expect(api.requests).toHaveBeenCalledTimes(1))
    expect(screen.queryByRole('button', { name: /ready to retry/ })).not.toBeInTheDocument()
  })

  it('does not fetch the list for the link while the banner is showing', async () => {
    mount(<ApplicationInputBanner />)
    expect(await screen.findByText('2 questions need your answer')).toBeInTheDocument()
    expect(api.requests).not.toHaveBeenCalled()
  })
})

describe('evidence', () => {
  it('keeps saved information collapsed until opened', async () => {
    const user = userEvent.setup()
    items = [{ ...deferred, evidence: ['CV: lives in Hobart', 'Profile: lives in Launceston'] }]
    act(() => applicationInputStore.open())
    mount(<ApplicationInputPanel />)
    const summaryEl = await screen.findByText('Saved information we checked')
    const details = summaryEl.closest('details')!
    expect(details).not.toHaveAttribute('open')
    await user.click(summaryEl)
    expect(details).toHaveAttribute('open')
    expect(within(details).getByText('CV: lives in Hobart')).toBeVisible()
  })
})

describe('actions', () => {
  it('answers a waiting question with its revision and refreshes narrow caches', async () => {
    const user = userEvent.setup()
    api.answer.mockResolvedValue({ ...waiting, state: 'answered', revision: 5 })
    act(() => applicationInputStore.open())
    const { qc } = mount(<ApplicationInputPanel />)
    const spy = vi.spyOn(qc, 'invalidateQueries')
    await user.selectOptions(await screen.findByRole('combobox', { name: 'Your answer' }), 'One month')
    await user.click(screen.getByRole('button', { name: 'Answer and continue' }))
    await waitFor(() => expect(api.answer).toHaveBeenCalledWith('req-wait', { answer: 'One month', revision: 4 }))
    expect(await screen.findByText('Answer saved. The application is continuing.')).toBeInTheDocument()
    const keys = spy.mock.calls.map(c => JSON.stringify(c[0]?.queryKey))
    expect(keys).toEqual(expect.arrayContaining(['["application-input-summary"]', '["application-input-requests"]', '["application-answer-reviews"]']))
  })

  it('sets a waiting question aside and skips only after confirmation', async () => {
    const user = userEvent.setup()
    api.later.mockImplementation(async () => {
      const updated = { ...waiting, state: 'deferred' as const, live: false, deadline: undefined, revision: 5 }
      items = [updated, deferred]
      return updated
    })
    api.skip.mockResolvedValue({ ...deferred, state: 'skipped', revision: 8 })
    act(() => applicationInputStore.open())
    mount(<ApplicationInputPanel />)
    await user.click(await screen.findByRole('button', { name: 'Answer later' }))
    await waitFor(() => expect(api.later).toHaveBeenCalledWith('req-wait', 4))
    const later = await screen.findByRole('region', { name: 'Answer later' })
    await waitFor(() => expect(within(later).getAllByRole('article')).toHaveLength(2))
    const cityCard = within(later).getByRole('article', { name: 'Which city do you live in?' })
    expect(within(later).getByRole('article', { name: 'What is your notice period?' })).toBeInTheDocument()
    await user.click(within(cityCard).getByRole('button', { name: 'Skip this application' }))
    expect(api.skip).not.toHaveBeenCalled()
    await user.click(within(cityCard).getByRole('button', { name: 'Confirm skip' }))
    await waitFor(() => expect(api.skip).toHaveBeenCalledWith('req-later', 7))
    expect(await screen.findByText(/Application skipped/)).toBeInTheDocument()
  })

  it('saves a deferred answer and then retries with the new revision', async () => {
    const user = userEvent.setup()
    items = [deferred]
    api.answer.mockResolvedValue({ ...deferred, state: 'answered', revision: 8 })
    api.retry.mockResolvedValue({ message: 'queued' })
    act(() => applicationInputStore.open())
    mount(<ApplicationInputPanel />)
    await user.type(await screen.findByRole('textbox', { name: 'Your answer' }), 'Hobart')
    await user.click(screen.getByRole('button', { name: 'Save answer' }))
    await waitFor(() => expect(api.answer).toHaveBeenCalledWith('req-later', expect.objectContaining({ answer: 'Hobart', revision: 7 })))
    // The answered request leaves the open list; the retry stays reachable.
    items = []
    await user.click(await screen.findByRole('button', { name: 'Retry application' }))
    await waitFor(() => expect(api.retry).toHaveBeenCalledWith('req-later', 8))
    expect(await screen.findByText(/Application queued for the next bot run/)).toBeInTheDocument()
  })

  it('handles a stale revision by refreshing while keeping the draft', async () => {
    const user = userEvent.setup()
    items = [deferred]
    api.answer.mockRejectedValueOnce(new ApiError(409, 'stale revision'))
    act(() => applicationInputStore.open())
    mount(<ApplicationInputPanel />)
    await user.type(await screen.findByRole('textbox', { name: 'Your answer' }), 'Hobart')
    await user.click(screen.getByRole('button', { name: 'Save answer' }))
    expect(await screen.findByText(/This question changed while you were answering/)).toBeInTheDocument()
    items = [{ ...deferred, revision: 9 }]
    await user.click(screen.getByRole('button', { name: 'Refresh question' }))
    await waitFor(() => expect(screen.queryByText(/This question changed/)).not.toBeInTheDocument())
    expect(screen.getByRole('textbox', { name: 'Your answer' })).toHaveValue('Hobart')
    api.answer.mockResolvedValue({ ...deferred, state: 'answered', revision: 10 })
    await waitFor(() => expect(api.requests).toHaveBeenCalledTimes(2))
    await user.click(screen.getByRole('button', { name: 'Save answer' }))
    await waitFor(() => expect(api.answer).toHaveBeenLastCalledWith('req-later', expect.objectContaining({ revision: 9 })))
  })

  it('switches to deferred actions when the countdown expires', async () => {
    items = [{ ...waiting, seconds_left: 1 }]
    act(() => applicationInputStore.open())
    mount(<ApplicationInputPanel />)
    expect(await screen.findByRole('button', { name: 'Answer and continue' })).toBeInTheDocument()
    expect(await screen.findByText(/Time ran out, so this application was set aside/, undefined, { timeout: 4000 })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Save answer' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Answer later' })).not.toBeInTheDocument()
    expect(screen.getByText('Time ran out for this application.')).toHaveAttribute('aria-live', 'polite')
  })

  it('disables actions while offline and keeps the draft', async () => {
    items = [deferred]
    act(() => applicationInputStore.open())
    mount(<ApplicationInputPanel />)
    fireEvent.change(await screen.findByRole('textbox', { name: 'Your answer' }), { target: { value: 'Hobart' } })
    Object.defineProperty(navigator, 'onLine', { value: false, configurable: true })
    act(() => { window.dispatchEvent(new Event('offline')) })
    expect(await screen.findByText(/You are offline/)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Save answer' })).toBeDisabled()
    expect(screen.getByRole('textbox', { name: 'Your answer' })).toHaveValue('Hobart')
  })

  it('does not double-submit when the same question is open inline and in the panel', async () => {
    const user = userEvent.setup()
    items = [deferred]
    let resolve: (r: ApplicationInputRequest) => void = () => {}
    api.answer.mockImplementation(() => new Promise(r => { resolve = r }))
    act(() => applicationInputStore.open())
    mount(<><ApplicationInputInline requestId="req-later" /><ApplicationInputPanel /></>)
    const dialog = await screen.findByRole('dialog')
    await user.type(await within(dialog).findByRole('textbox', { name: 'Your answer' }), 'Hobart')
    await user.click(within(dialog).getByRole('button', { name: 'Save answer' }))
    // Inline shares the draft and is locked while the panel saves.
    act(() => applicationInputStore.close())
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(screen.getByRole('textbox', { name: 'Your answer' })).toHaveValue('Hobart')
    expect(screen.getByRole('button', { name: 'Save answer' })).toBeDisabled()
    expect(api.answer).toHaveBeenCalledTimes(1)
    await act(async () => resolve({ ...deferred, state: 'answered', revision: 8 }))
  })
})

describe('application-only decisions', () => {
  it.each([
    'Do you agree to our privacy policy?',
    'I certify that these answers are accurate.',
    'Do you agree to pre-employment verification?',
    'Do you decline a reference check?',
    'Can you work weekends?',
  ])('accepts %s without asking for verification details', async question => {
    const user = userEvent.setup()
    items = [{ ...permission, verification_method: undefined, question }]
    api.answer.mockResolvedValue({ ...items[0], state: 'answered', revision: 2 })
    act(() => applicationInputStore.open())
    mount(<ApplicationInputPanel />)
    await user.click(await screen.findByRole('radio', { name: 'Yes' }))
    expect(screen.queryByRole('checkbox')).not.toBeInTheDocument()
    expect(screen.queryByLabelText('Information type')).not.toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Answer and continue' }))
    await waitFor(() => expect(api.answer).toHaveBeenCalledWith('req-perm', { answer: 'Yes', revision: 1 }))
  })

  it('asks only about unresolved independent permissions', async () => {
    const user = userEvent.setup()
    const options = ['Reference check', 'Background check', 'Biometric verification', 'Government-issued ID check']
    const saved = ['allow', 'allow', 'decline', '']
    items = [{ ...permission, verification_method: undefined, question: 'Which verification methods do you authorize?', permission_decisions: saved, field: { version: 1, type: 'checkbox', options, required: true } }]
    api.answer.mockResolvedValue({ ...permission, state: 'answered', revision: 2 })
    act(() => applicationInputStore.open())
    mount(<ApplicationInputPanel />)
    expect(await screen.findByText(/Biometric verification — Declined/)).toBeVisible()
    expect(screen.getAllByRole('radio')).toHaveLength(2)
    const submit = screen.getByRole('button', { name: 'Answer and continue' })
    expect(submit).toBeDisabled()
    await user.click(screen.getByRole('radio', { name: 'Decline' }))
    await user.click(submit)
    await waitFor(() => expect(api.answer).toHaveBeenCalledWith('req-perm', { answer: 'Reference check,Background check', selections: options.slice(0, 2), permission_decisions: saved, revision: 1 }))
  })

  it.each(['Yes', 'No'])('keeps reference check %s application-only by default', async answer => {
    const user = userEvent.setup()
    items = [permission]
    api.answer.mockResolvedValue({ ...permission, state: 'answered', revision: 2 })
    act(() => applicationInputStore.open())
    mount(<ApplicationInputPanel />)
    await user.click(await screen.findByRole('radio', { name: answer }))
    expect(screen.getByRole('combobox', { name: /Where to use/ })).toHaveValue('question')
    await user.click(screen.getByRole('button', { name: 'Answer and continue' }))
    await waitFor(() => expect(api.answer).toHaveBeenCalledWith('req-perm', { answer, revision: 1 }))
  })

  it('requires explicit opt-in to reuse standard recruitment privacy terms', async () => {
    const user = userEvent.setup()
    const question = 'Do you agree to our privacy policy?'
    items = [{ ...permission, question, verification_method: 'recruitment_privacy' }]
    api.answer.mockResolvedValue({ ...permission, state: 'answered', revision: 2 })
    act(() => applicationInputStore.open())
    mount(<ApplicationInputPanel />)
    await user.click(await screen.findByRole('radio', { name: 'Yes' }))
    const scope = screen.getByRole('combobox', { name: /Where to use/ })
    expect(scope).toHaveValue('question')
    await user.selectOptions(scope, 'equivalent')
    expect(screen.getByText(/Changes, extra uses or missing text/)).toBeVisible()
    await user.click(screen.getByRole('button', { name: 'Answer and continue' }))
    await waitFor(() => expect(api.answer).toHaveBeenCalledWith('req-perm', { revision: 1, answer: 'Yes', reuse: {
      scope: 'equivalent', meaning: { policy_version: 1, kind: 'privacy_consent', decision: 'allow', methods: ['recruitment_privacy'], statement: 'Question: ' + question + '\nConfirmed answer: Yes' },
    } }))
  })

  it('keeps country scope by default and requires a fresh worldwide opt-in', async () => {
    const user = userEvent.setup()
    items = [{ ...permission, country: 'Germany' }]
    api.answer.mockResolvedValue({ ...permission, state: 'answered', revision: 2 })
    act(() => applicationInputStore.open())
    mount(<ApplicationInputPanel />)
    await user.click(await screen.findByRole('radio', { name: 'Yes' }))
    const scope = screen.getByRole('combobox', { name: /Where to use/ })
    expect(scope).toHaveValue('question')
    await user.selectOptions(scope, 'equivalent')
    expect(screen.getByText(/Applies only in Germany/)).toBeVisible()
    await user.selectOptions(scope, 'worldwide')
    await user.click(screen.getByRole('radio', { name: 'No' }))
    expect(scope).toHaveValue('question')
    await user.selectOptions(scope, 'worldwide')
    await user.click(screen.getByRole('button', { name: 'Answer and continue' }))
    await waitFor(() => expect(api.answer).toHaveBeenCalledWith('req-perm', {
      revision: 1, answer: 'No', reuse: { scope: 'equivalent', meaning: expect.objectContaining({ worldwide: true, decision: 'decline' }) },
    }))
  })

  it('requires fresh employer opt-in when the decision changes', async () => {
    const user = userEvent.setup()
    items = [permission]
    api.answer.mockResolvedValue({ ...permission, state: 'answered', revision: 2 })
    act(() => applicationInputStore.open())
    mount(<ApplicationInputPanel />)
    await user.click(await screen.findByRole('radio', { name: 'Yes' }))
    await user.selectOptions(screen.getByRole('combobox'), 'employer')
    await user.click(screen.getByRole('radio', { name: 'No' }))
    expect(screen.getByRole('combobox', { name: /Where to use/ })).toHaveValue('question')
    await user.selectOptions(screen.getByRole('combobox'), 'employer')
    await user.click(screen.getByRole('button', { name: 'Answer and continue' }))
    await waitFor(() => expect(api.answer).toHaveBeenCalledWith('req-perm', expect.objectContaining({ answer: 'No', reuse: expect.objectContaining({ scope: 'employer', meaning: expect.objectContaining({ kind: 'verification_consent', decision: 'decline', methods: ['reference_check'] }) }) })))
  })
})

describe('countdown source', () => {
  it('counts from seconds_left at fetch time, not the device clock against the deadline', async () => {
    items = [{ ...waiting, deadline: new Date(Date.now() - 3_600_000).toISOString(), seconds_left: 150 }]
    act(() => applicationInputStore.open())
    mount(<ApplicationInputPanel />)
    expect(await screen.findByText(/^2:(30|29) left$/)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Answer and continue' })).toBeInTheDocument()
    expect(screen.queryByText(/Time ran out/)).not.toBeInTheDocument()
    expect(screen.getByText(/^Open until/)).toBeInTheDocument()
  })

  it('shows no countdown without seconds_left', async () => {
    items = [{ ...waiting, seconds_left: undefined }]
    act(() => applicationInputStore.open())
    mount(<ApplicationInputPanel />)
    expect(await screen.findByRole('button', { name: 'Answer and continue' })).toBeInTheDocument()
    expect(screen.queryByText(/ left$/)).not.toBeInTheDocument()
  })
})

describe('account and availability changes', () => {
  it('closes the panel and drops drafts and list when the account changes', async () => {
    const user = userEvent.setup()
    items = [deferred]
    api.requests.mockImplementation(async () => ({ items: auth.id === 'candidate' ? items : [] }))
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    const tree = () => <QueryClientProvider client={qc}><MemoryRouter><ApplicationInputPanel /></MemoryRouter></QueryClientProvider>
    act(() => applicationInputStore.open())
    const view = render(tree())
    await user.type(await screen.findByRole('textbox', { name: 'Your answer' }), 'Hobart')
    expect(sessionStorage.getItem('jobifai:application-input-drafts:candidate')).toContain('Hobart')
    auth.id = 'other-account'
    view.rerender(tree())
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(sessionStorage.getItem('jobifai:application-input-drafts:candidate')).toBeNull()
    act(() => applicationInputStore.open())
    expect(await screen.findByText('No questions need your answer')).toBeInTheDocument()
    expect(screen.queryByText('Which city do you live in?')).not.toBeInTheDocument()
    expect(screen.queryByDisplayValue('Hobart')).not.toBeInTheDocument()
    expect(applicationInputStore.draft('candidate', 'req-later')).toBeUndefined()
  })

  it('explains when the queue becomes unavailable and stops polling', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    try {
      let calls = 0
      api.summary.mockImplementation(async () => {
        calls++
        if (calls > 1) throw new ApiError(404, 'not found')
        return { waiting: 1, deferred: 0, intake_paused: false }
      })
      act(() => applicationInputStore.open())
      mount(<ApplicationInputPanel />)
      expect(await screen.findByRole('button', { name: 'Answer and continue' })).toBeInTheDocument()
      await act(() => vi.advanceTimersByTimeAsync(3_500))
      expect(await screen.findByText('Questions are not available right now')).toBeInTheDocument()
      expect(screen.getByRole('dialog')).toBeInTheDocument()
      const seen = calls
      const listCalls = api.requests.mock.calls.length
      await act(() => vi.advanceTimersByTimeAsync(30_000))
      expect(calls).toBe(seen)
      expect(api.requests.mock.calls.length).toBe(listCalls)
    } finally {
      vi.useRealTimers()
    }
  })
})

describe('inline AI Apply question', () => {
  it('shows the linked request with the shared answer controls', async () => {
    mount(<ApplicationInputInline requestId="req-wait" />)
    expect(await screen.findByText('This application needs your answer')).toBeInTheDocument()
    expect(await screen.findByText('What is your notice period?')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Answer and continue' })).toBeInTheDocument()
  })

  it('explains when the request is no longer open', async () => {
    items = []
    mount(<ApplicationInputInline requestId="req-wait" />)
    expect(await screen.findByText(/no longer needs your answer/)).toBeInTheDocument()
  })
})

describe('settings', () => {
  it('offers only the supported bounds and clamps server values', async () => {
    const onChange = vi.fn()
    mount(<ApplicationInputSettingsFields value={{ response_minutes: 3, max_waiting: 3 }} onChange={onChange} />)
    const minutes = screen.getByRole('combobox', { name: 'Time to answer a question' })
    const waitingAtOnce = screen.getByRole('combobox', { name: 'Applications waiting at once' })
    expect(within(minutes).getAllByRole('option').map(o => (o as HTMLOptionElement).value)).toEqual(['2', '3', '4', '5'])
    expect(within(waitingAtOnce).getAllByRole('option').map(o => (o as HTMLOptionElement).value)).toEqual(['1', '2', '3', '4', '5'])
    await userEvent.setup().selectOptions(minutes, '5')
    expect(onChange).toHaveBeenCalledWith({ response_minutes: 5, max_waiting: 3 })
    expect(boundedInputSettings({ response_minutes: 9, max_waiting: 0 })).toEqual({ response_minutes: 5, max_waiting: 1 })
    expect(boundedInputSettings({})).toEqual({ response_minutes: 3, max_waiting: 3 })
  })
})

describe('equivalent questions', () => {
  const first = { ...waiting, id: 'first', group: { key: 'notice', options: ['two', 'one'], can_remember: true } }
  const second: ApplicationInputRequest = { ...first, id: 'second', revision: 7, question: 'Notice period', jobs: [job('Second employer', 'second-job')], seconds_left: 65,
    field: { version: 1, type: 'radio', options: ['1 month', '2 weeks'] }, group: { key: 'notice', options: ['one', 'two'], can_remember: true } }
  const third = { ...second, id: 'third', jobs: [job('Third employer', 'third-job')], revision: 3 }
  const answer = () => screen.getByRole('combobox', { name: 'Your answer' })
  const submit = () => screen.getByRole('button', { name: /Save for selected/ })
  function openGroup() {
    act(() => applicationInputStore.open())
    return mount(<ApplicationInputPanel />)
  }
  it('renders each local label, keeps the original recipients and lets the candidate exclude jobs', async () => {
    const user = userEvent.setup()
    items = [first, second]
    const { qc } = openGroup()
    await screen.findByText(/Earliest deadline in 1:05/)
    await user.selectOptions(answer(), 'One month')
    expect(screen.getByText('radio · 1 month')).toBeVisible()
    items = [third, second, first]
    await act(() => qc.invalidateQueries({ queryKey: ['application-input-requests'] }))
    await waitFor(() => expect(screen.getByRole('checkbox', { name: /Third employer/ })).not.toBeChecked())
    await user.click(screen.getByRole('checkbox', { name: /Harbour Clinic/ }))
    api.answer.mockResolvedValueOnce({ ...second, state: 'answered', revision: 8, live_at_answer: true })
    await user.click(submit())
    await screen.findByText(/Saved 1 of 1/)
    expect(api.answer).toHaveBeenCalledTimes(1)
    expect(api.answer).toHaveBeenCalledWith('second', { answer: '1 month', revision: 7, group: { key: 'notice', option: 'one', job_id: 'second-job', remember: false } })
  })
  it('retains a failed answer for individual correction and offers retry only for the released job', async () => {
    const user = userEvent.setup()
    items = [first, second, third]
    api.answer.mockImplementation(async id => {
      if (id === 'second') throw new ApiError(409, 'Changed')
      const item = id === 'first' ? first : third
      return { ...item, revision: item.revision + 1, state: 'answered', live_at_answer: id === 'third' }
    })
    openGroup()
    await screen.findByText(/Earliest deadline/)
    await user.selectOptions(answer(), 'One month')
    await user.click(submit())
    expect(await screen.findByText(/Saved 2 of 3.*Second employer/)).toBeVisible()
    expect(screen.getAllByRole('button', { name: 'Retry application' })).toHaveLength(1)
    expect(screen.getByRole('radio', { name: '1 month' })).toBeChecked()
    expect(api.retry).not.toHaveBeenCalled()
    api.answer.mockResolvedValueOnce({ ...second, state: 'answered', revision: 8 })
    await user.click(screen.getByRole('radio', { name: '2 weeks' }))
    await user.click(screen.getByRole('button', { name: 'Answer and continue' }))
    await waitFor(() => expect(api.answer).toHaveBeenLastCalledWith('second', { answer: '2 weeks', revision: 7 }))
  })
  it('keeps permission requests separate even with an unexpected group hint', async () => {
    items = [first, { ...permission, group: first.group }]
    openGroup()
    await screen.findByText(permission.question)
    expect(screen.queryByRole('button', { name: /Save for selected/ })).toBeNull()
  })
})
