import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { ProfileReviewPanel } from './ProfileReviewPanel'
import { reviewedDraft } from './reviewedDraft'
import { ApiError } from '../../api/client'
import { settingsApi, type ProfileReviewItem } from '../../api/settings'

const item: ProfileReviewItem = {
  id: 'pr_1', source_revision: 'rev1', kind: 'vague_responsibility', section: 'experience', record_id: 'r1', field: 'key_responsibilities/0',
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
  it('treats whitespace-only source fields and padded credential names as empty', () => {
    const profile = {
      experience_details: [{ id: 'r1', position: 'Teacher', company: 'School', location: '  ' }],
      education_details: [{ id: 'e1', education_level: 'Bachelor', institution: '  ', year_of_completion: ' ' }],
      certifications: [{ id: 'c1', name: ' First Aid ', date: ' ', issuer: '\t' }],
    }
    const answered = (text: string, changes: Partial<ProfileReviewItem>) => ({
      ...item,
      response: { status: 'answered' as const, text },
      ...changes,
    })
    expect(reviewedDraft(profile, answered('North', {
      kind: 'missing_location', record_id: 'r1', label: 'Teacher at School',
    }))?.experience_details?.[0].location).toBe('North')
    expect(reviewedDraft(profile, answered('North College', {
      section: 'education', kind: 'missing_institution', record_id: 'e1', label: 'Bachelor',
    }))?.education_details?.[0].institution).toBe('North College')
    expect(reviewedDraft(profile, answered('2024', {
      section: 'education', kind: 'missing_completion', record_id: 'e1', label: 'Bachelor',
    }))?.education_details?.[0].year_of_completion).toBe('2024')
    expect(reviewedDraft(profile, answered('2027', {
      section: 'certifications', kind: 'missing_credential_date', record_id: 'c1', label: 'First Aid',
    }))?.certifications?.[0].date).toBe('2027')
    expect(reviewedDraft(profile, answered('College', {
      section: 'certifications', kind: 'missing_issuer', record_id: 'c1', label: 'First Aid',
    }))?.certifications?.[0].issuer).toBe('College')
  })
  it('promotes field-level answers only to the matching empty profile fields', () => {
    const profile = {
      experience_details: [{ id: 'r1', position: 'Teacher', company: 'School', employment_period: '2019 - 2021' }],
      education_details: [{ id: 'e1', education_level: 'Bachelor' }],
      certifications: [{ id: 'c1', name: 'First Aid' }],
    }
    const answered = (text: string, changes: Partial<ProfileReviewItem>) => ({
      ...item,
      response: { status: 'answered' as const, text },
      ...changes,
    })
    expect(reviewedDraft(profile, answered('Jan 2019 - Dec 2021', {
      kind: 'partial_dates', field: 'employment_period', label: 'Teacher at School', original_value: '2019 - 2021',
    }))?.experience_details?.[0].employment_period).toBe('Jan 2019 - Dec 2021')
    expect(reviewedDraft(profile, answered('North College', {
      section: 'education', kind: 'missing_institution', field: 'institution', record_id: 'e1', label: 'Bachelor',
    }))?.education_details?.[0].institution).toBe('North College')
    expect(reviewedDraft(profile, answered('2024', {
      section: 'education', kind: 'missing_completion', field: 'year_of_completion', record_id: 'e1', label: 'Bachelor',
    }))?.education_details?.[0].year_of_completion).toBe('2024')
    expect(reviewedDraft(profile, answered('College of First Aid', {
      section: 'certifications', kind: 'missing_issuer', field: 'issuer', record_id: 'c1', label: 'First Aid',
    }))?.certifications?.[0].issuer).toBe('College of First Aid')
    expect(reviewedDraft(profile, answered('expires 2027', {
      section: 'certifications', kind: 'missing_credential_date', field: 'date', record_id: 'c1', label: 'First Aid',
    }))?.certifications?.[0].date).toBe('expires 2027')
    expect(reviewedDraft(profile, answered('Feb 2019 - Dec 2021', {
      kind: 'partial_dates', field: 'employment_period', label: 'Teacher at School', original_value: 'Jan 2020 - Dec 2022',
    }))).toBeNull()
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
    expect(respond).toHaveBeenCalledWith('pr_1', { source_revision: 'rev1', status: 'answered', answer_kind: 'qualitative', text: 'Cut errors by a third' })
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

  it('drops stale input when the same prompt is refreshed after a conflict', async () => {
    vi.spyOn(settingsApi.resume, 'review')
      .mockResolvedValueOnce({ prompts: [item], resolved: [] })
      .mockResolvedValue({ prompts: [{ ...item, source_revision: 'rev2', question: 'Updated question' }], resolved: [] })
    const respond = vi.spyOn(settingsApi.resume, 'respondToReview').mockRejectedValue(new ApiError(409, 'Changed'))
    renderPanel()
    await userEvent.type(await screen.findByLabelText('Your answer'), 'Old answer')
    await userEvent.click(screen.getByRole('button', { name: 'Save answer' }))
    expect(await screen.findByText('Updated question')).toBeInTheDocument()
    expect(screen.getByLabelText('Your answer')).toHaveValue('')
    expect(screen.getByRole('alert')).toHaveTextContent('Your profile changed')
    expect(respond).toHaveBeenCalledTimes(1)
  })

  it('keeps confidential responses collapsed until explicit keyboard editing', async () => {
    const user = userEvent.setup()
    vi.spyOn(settingsApi.resume, 'review').mockResolvedValue({ prompts: [], resolved: [{
      ...item, answer_kinds: ['qualitative', 'confidential'],
      response: { status: 'answered', answer_kind: 'confidential', text: 'Private note' },
    }] })
    renderPanel()
    expect(await screen.findByText(/Confidential note saved/)).toBeInTheDocument()
    expect(screen.queryByText(/Private note/)).toBeNull()
    expect(screen.queryByRole('button', { name: /CV draft/ })).toBeNull()
    screen.getByRole('button', { name: 'Edit' }).focus()
    await user.keyboard('{Enter}')
    expect(screen.getByLabelText('Your answer')).toHaveValue('Private note')
    expect(screen.getByRole('status')).toHaveTextContent('cannot be copied')
    expect(screen.queryByText(/Will be saved/)).toBeNull()
    await user.selectOptions(screen.getByLabelText('Type of answer'), 'qualitative')
    await user.type(screen.getByLabelText('Your answer'), ' discarded change')
    await user.click(screen.getByRole('button', { name: 'Cancel' }))
    await user.click(screen.getByRole('button', { name: 'Edit' }))
    expect(screen.getByLabelText('Type of answer')).toHaveValue('confidential')
    expect(screen.getByLabelText('Your answer')).toHaveValue('Private note')
    expect(screen.queryByText(/Will be saved/)).toBeNull()
  })

  it('clears withdrawn confidential text when the same prompt reopens', async () => {
    const prompt = { ...item, answer_kinds: ['qualitative', 'confidential'] }
    vi.spyOn(settingsApi.resume, 'review')
      .mockResolvedValueOnce({ prompts: [], resolved: [{
        ...prompt, response: { status: 'answered', answer_kind: 'confidential', text: 'Private details' },
      }] })
      .mockResolvedValue({ prompts: [prompt], resolved: [] })
    vi.spyOn(settingsApi.resume, 'withdrawReview').mockResolvedValue(undefined)
    renderPanel()
    await userEvent.click(await screen.findByRole('button', { name: 'Withdraw' }))
    expect(await screen.findByLabelText('Your answer')).toHaveValue('')
    expect(screen.getByLabelText('Type of answer')).toHaveValue('qualitative')
    expect(screen.getByRole('button', { name: 'Save answer' })).toBeDisabled()
    expect(screen.queryByDisplayValue('Private details')).toBeNull()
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
    expect(respond).toHaveBeenCalledWith('pr_2', { source_revision: 'rev1', status: 'skipped' })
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
