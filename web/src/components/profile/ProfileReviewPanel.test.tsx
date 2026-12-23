import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { ProfileReviewPanel } from './ProfileReviewPanel'
import { reviewedDraft } from './reviewedDraft'
import { settingsApi, type ProfileReviewItem } from '../../api/settings'

const item: ProfileReviewItem = {
  id: 'pr_1', kind: 'vague_responsibility', section: 'experience', record_id: 'r1', field: 'key_responsibilities/0',
  label: 'Nurse at Clinic', requirement: 'optional', question: 'What was the result?', source: 'Your profile: Nurse at Clinic',
  intended_use: 'stronger statements', answer_kinds: ['qualitative', 'skip', 'unknown'],
}

function renderPanel() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(<QueryClientProvider client={qc}><ProfileReviewPanel /></QueryClientProvider>)
}

afterEach(() => vi.restoreAllMocks())

describe('ProfileReviewPanel', () => {
  it('promotes only explicit non-confidential answers on the original role and line', () => {
    const role = { id: 'r1', position: 'Nurse', company: 'Clinic', key_responsibilities: ['Helped with care'] }
    const profile = { experience_details: [{ ...role, id: 'r2' }, role] }
    const answer: ProfileReviewItem = { ...item, original_line: 'Helped with care', response: { status: 'answered', text: 'Our team improved handovers', answer_kind: 'team_attribution' }, answer_kinds: ['team_attribution'] }
    const draft = reviewedDraft(profile, answer)
    expect(draft?.experience_details?.[1].key_responsibilities).toEqual(['Our team improved handovers'])
    expect(draft?.experience_details?.[0]).toEqual(profile.experience_details[0])
    expect(role.key_responsibilities).toEqual(['Helped with care'])
    expect(reviewedDraft(profile, { ...answer, original_line: 'Changed' })).toBeNull()
    expect(reviewedDraft({ experience_details: [role, role] }, answer)).toBeNull()
    expect(reviewedDraft(profile, { ...answer, response: { ...answer.response!, answer_kind: 'confidential' } })).toBeNull()
    expect(reviewedDraft(profile, { ...answer, response: undefined })).toBeNull()
  })
  it('previews and saves an answer, and states it is optional', async () => {
    vi.spyOn(settingsApi.resume, 'review').mockResolvedValue({ prompts: [item], resolved: [] })
    const respond = vi.spyOn(settingsApi.resume, 'respondToReview').mockResolvedValue({ status: 'answered' })
    renderPanel()
    expect(await screen.findByRole('heading', { name: /strengthen your profile/i })).toBeInTheDocument()
    expect(screen.getByText(/apply without answering/i)).toBeInTheDocument()
    expect(screen.getByText(/Used for: stronger statements/)).toBeInTheDocument()
    await userEvent.type(screen.getByLabelText('Your answer'), 'Cut errors by a third')
    expect(screen.getByText(/Your profile and application settings are not changed/)).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: 'Save answer' }))
    expect(respond).toHaveBeenCalledWith('pr_1', { status: 'answered', answer_kind: 'qualitative', text: 'Cut errors by a third' })
  })

  it('offers a previously confirmed statement as an optional starting point', async () => {
    vi.spyOn(settingsApi.resume, 'review').mockResolvedValue({
      prompts: [{ ...item, confirmed_statements: ['I led the ward audits'] }], resolved: [],
    })
    const respond = vi.spyOn(settingsApi.resume, 'respondToReview').mockResolvedValue({ status: 'answered' })
    renderPanel()
    expect(await screen.findByText(/already confirmed this about the same employer/i)).toBeInTheDocument()
    expect(respond).not.toHaveBeenCalled()
    await userEvent.click(screen.getByRole('button', { name: 'Use as my answer' }))
    expect(screen.getByLabelText('Your answer')).toHaveValue('I led the ward audits')
    expect(respond).not.toHaveBeenCalled()
  })

  it('supports skip, and withdrawing a resolved answer', async () => {
    vi.spyOn(settingsApi.resume, 'review').mockResolvedValue({
      prompts: [{ ...item, id: 'pr_2' }],
      resolved: [{ ...item, response: { status: 'answered', answer_kind: 'qualitative', text: 'Done' } }],
    })
    const respond = vi.spyOn(settingsApi.resume, 'respondToReview').mockResolvedValue({ status: 'skipped' })
    const withdraw = vi.spyOn(settingsApi.resume, 'withdrawReview').mockResolvedValue(undefined)
    renderPanel()
    await userEvent.click(await screen.findByRole('button', { name: 'Skip' }))
    expect(respond).toHaveBeenCalledWith('pr_2', { status: 'skipped' })
    await userEvent.click(screen.getByRole('button', { name: 'Withdraw' }))
    expect(withdraw).toHaveBeenCalledWith('pr_1')
  })

  it('renders nothing when there are no gaps', async () => {
    vi.spyOn(settingsApi.resume, 'review').mockResolvedValue({ prompts: [], resolved: [] })
    const { container } = renderPanel()
    await vi.waitFor(() => expect(settingsApi.resume.review).toHaveBeenCalled())
    expect(container).toBeEmptyDOMElement()
  })
})
