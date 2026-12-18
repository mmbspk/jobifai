import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router-dom'
import { describe, expect, it, vi, beforeEach } from 'vitest'
import { settingsApi, type ApplicationAnswerReview } from '../../api/settings'
import { ApplicationAnswerReviewRow } from './ApplicationAnswerReviews'

vi.mock('../../api/settings', () => ({ settingsApi: { applicationAnswers: { confirm: vi.fn(), updateMeaning: vi.fn(), adoptMeaning: vi.fn(), dismiss: vi.fn(), review: vi.fn() } } }))
const item: ApplicationAnswerReview = { id: 'original', question: 'Do you consent to government-issued ID and facial verification?', status: 'required', lifecycle: 'active', revision: 4, profile_revision: 'profile', employer: 'Commerce', country: 'Australia', field: { version: 1, type: 'select', options: ['Yes, I consent', 'No, I do not consent'], required: true } }
function wrap(row: ApplicationAnswerReview) { return <MemoryRouter><QueryClientProvider client={new QueryClient({ defaultOptions: { mutations: { retry: false } } })}><ApplicationAnswerReviewRow item={row} /></QueryClientProvider></MemoryRouter> }
beforeEach(() => vi.clearAllMocks())

describe('Review labels', () => {
  it('shows the literal answer and allows revocation without widening its scope', () => {
    render(wrap({ ...item, lifecycle: 'resolved', confirmation: {
      id: 'literal', revision: 1, status: 'active', original: { question: item.question, answer: 'No, I do not consent' },
      meaning: { kind: 'answer_only', statement: '' }, scope: { level: 'question', exact_jobs: ['job'] },
    } }))
    expect(screen.getByText('No, I do not consent')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Revoke decision' })).toBeEnabled()
    expect(screen.queryByRole('button', { name: 'Edit confirmed information' })).not.toBeInTheDocument()
  })

  it('offers explicit future reuse in Settings for a supported permission', async () => {
    const user = userEvent.setup()
    const question = 'Do you consent to a background check?'
    render(wrap({ ...item, question, category: 'permission', verification_method: 'background_check', field: { version: 1, type: 'radio', options: ['Yes', 'No'] } }))
    await user.click(screen.getByRole('button', { name: 'Answer question' }))
    await user.click(screen.getByRole('radio', { name: 'Yes' }))
    const scope = screen.getByRole('combobox', { name: /Where to use/ })
    expect(scope).toHaveValue('question')
    await user.selectOptions(scope, 'equivalent')
    expect(screen.getByText(/Applies only in Australia/)).toBeVisible()
    await user.click(screen.getByRole('button', { name: 'Save decision' }))
    await waitFor(() => expect(settingsApi.applicationAnswers.confirm).toHaveBeenCalledWith(item.id, expect.objectContaining({
      answer: 'Yes', reuse: { scope: 'equivalent', meaning: { policy_version: 1, kind: 'verification_consent', decision: 'allow', methods: ['background_check'], statement: 'Question: ' + question + '\nConfirmed answer: Yes' } },
    })))
  })

  it('can narrow worldwide reuse to the original country', async () => {
    const user = userEvent.setup()
    const question = 'Do you consent to a background check?'
    const meaning = { worldwide: true, policy_version: 1, kind: 'verification_consent' as const, decision: 'allow' as const, methods: ['background_check'], statement: 'Question: ' + question + '\nConfirmed answer: Yes' }
    render(wrap({ ...item, question, lifecycle: 'resolved', confirmation: {
      id: 'world', revision: 2, status: 'active', original: { question, answer: 'Yes', country: 'Germany' },
      meaning, scope: { level: 'equivalent' },
    } }))
    await user.click(screen.getByRole('button', { name: 'Edit confirmed information' }))
    const scope = screen.getByRole('combobox', { name: /Where to reuse it/ })
    expect(scope).toHaveValue('worldwide')
    await user.selectOptions(scope, 'All future applications in Germany')
    await user.click(screen.getByRole('button', { name: 'Save confirmed information' }))
    await waitFor(() => expect(settingsApi.applicationAnswers.updateMeaning).toHaveBeenCalledWith('world', {
      revision: 2, scope: 'equivalent', meaning: { ...meaning, worldwide: undefined },
    }))
  })

  it('answers a permission without promoting it to a reusable fact', async () => {
    const user = userEvent.setup()
    render(wrap({ ...item, category: 'permission' }))
    await user.click(screen.getByRole('button', { name: 'Answer question' }))
    expect(screen.queryByLabelText('Information type')).not.toBeInTheDocument()
    await user.selectOptions(screen.getByRole('combobox'), 'No, I do not consent')
    await user.click(screen.getByRole('button', { name: 'Save decision' }))
    await waitFor(() => expect(settingsApi.applicationAnswers.confirm).toHaveBeenCalledWith(item.id, { answer: 'No, I do not consent', revision: 4, profile_revision: 'profile' }))
  })

  it('names a permission, a conflict and missing information differently', () => {
    const { unmount } = render(wrap({ ...item, category: 'permission' }))
    expect(screen.getByText('Permission needed')).toBeInTheDocument()
    expect(screen.queryByText('One application needs this fact')).not.toBeInTheDocument()
    unmount()
    const second = render(wrap({ ...item, category: 'conflict' }))
    expect(screen.getByText('Your saved information conflicts')).toBeInTheDocument()
    second.unmount()
    render(wrap({ ...item, category: 'missing_information' }))
    expect(screen.getByText('One application needs this fact')).toBeInTheDocument()
  })
})

describe('Confirmed answer meaning', () => {
  it('adds explicit meaning to an older saved answer using its review revision', async () => {
    const user = userEvent.setup()
    render(wrap({ ...item, lifecycle: 'resolved', confirmed_answer: 'Yes, I consent' }))
    expect(settingsApi.applicationAnswers.adoptMeaning).not.toHaveBeenCalled()
    await user.click(screen.getByRole('button', { name: 'Set meaning for this saved answer' }))
    await user.selectOptions(screen.getByLabelText('Where to reuse it'), 'equivalent')
    await user.click(screen.getByRole('button', { name: 'Confirm meaning and scope' }))
    await waitFor(() => expect(settingsApi.applicationAnswers.adoptMeaning).toHaveBeenCalledWith('original', { revision: 4, reuse: expect.objectContaining({ scope: 'equivalent' }) }))
  })
  it('confirms the original choice alongside explicit meaning, methods and equivalent scope', async () => {
    const user = userEvent.setup()
    vi.mocked(settingsApi.applicationAnswers.confirm).mockResolvedValue({ value: {}, revision: 'saved' })
    render(wrap(item))
    await user.click(screen.getByRole('button', { name: 'Add answer' }))
    await user.selectOptions(screen.getByLabelText('Answer for future use'), 'Yes, I consent')
    await user.clear(screen.getByLabelText('What this answer means'))
    await user.type(screen.getByLabelText('What this answer means'), 'I allow ID and facial verification for hiring.')
    await user.selectOptions(screen.getByLabelText('Where to reuse it'), 'equivalent')
    await user.selectOptions(screen.getByLabelText('Information type'), 'verification_consent')
    expect(screen.getByRole('button', { name: 'Save and confirm for future use' })).toBeDisabled()
    await user.selectOptions(screen.getByLabelText('Your verification decision'), 'allow')
    await user.click(screen.getByLabelText('Government-issued ID'))
    await user.click(screen.getByLabelText('Facial or biometric verification'))
    expect(screen.getByLabelText('Background checks')).not.toBeChecked()
    await user.type(screen.getByLabelText('Conditions, purpose or recipient'), 'Hiring only')
    await user.click(screen.getByRole('button', { name: 'Save and confirm for future use' }))
    await waitFor(() => expect(settingsApi.applicationAnswers.confirm).toHaveBeenCalledWith('original', { answer: 'Yes, I consent', revision: 4, profile_revision: 'profile', reuse: { scope: 'equivalent', meaning: { statement: 'I allow ID and facial verification for hiring.', kind: 'verification_consent', decision: 'allow', methods: ['identity_document', 'facial_biometrics'], conditions: 'Hiring only' } } }))
  })
  it('keeps a failed correction and its revision until the user explicitly reloads', async () => {
    const user = userEvent.setup()
    const confirmed: ApplicationAnswerReview = { ...item, lifecycle: 'resolved', confirmation: { id: 'fact', revision: 1, status: 'active', original: { question: item.question, answer: 'Yes, I consent' }, scope: { level: 'equivalent' }, meaning: { kind: 'verification_consent', statement: 'I allow ID checks.', decision: 'allow', methods: ['identity_document'] } } }
    vi.mocked(settingsApi.applicationAnswers.updateMeaning).mockRejectedValue(new Error('Changed; reload'))
    const view = render(wrap(confirmed))
    await user.click(screen.getByRole('button', { name: 'Edit confirmed information' }))
    await user.clear(screen.getByLabelText('What this answer means'))
    await user.type(screen.getByLabelText('What this answer means'), 'I decline ID checks.')
    view.rerender(wrap({ ...confirmed, confirmation: { ...confirmed.confirmation!, revision: 2 } }))
    await user.click(screen.getByRole('button', { name: 'Save confirmed information' }))
    await screen.findByRole('alert')
    expect(screen.getByLabelText('What this answer means')).toHaveValue('I decline ID checks.')
    expect(settingsApi.applicationAnswers.updateMeaning).toHaveBeenLastCalledWith('fact', expect.objectContaining({ revision: 1 }))
    await user.click(screen.getByRole('button', { name: 'Cancel' }))
    await user.click(screen.getByRole('button', { name: 'Revoke future reuse' }))
    await waitFor(() => expect(settingsApi.applicationAnswers.updateMeaning).toHaveBeenLastCalledWith('fact', { revision: 2, revoke: true }))
  })
})
