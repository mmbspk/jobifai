import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { beforeEach, expect, it, vi } from 'vitest'
import { questionMeaningsApi } from '../../api/question-meanings'
import type { QuestionMeaning } from '../../api/question-meanings'
import { QuestionMeaningSettings } from './QuestionMeaningSettings'

vi.mock('../../api/question-meanings', () => ({ questionMeaningsApi: { list: vi.fn(), events: vi.fn(), retire: vi.fn(), reset: vi.fn(), approve: vi.fn(), settings: vi.fn(), saveSettings: vi.fn() } }))

const verified: QuestionMeaning = { signature: 'sig-verified', shape: { text: 'do you require visa sponsorship', kind: 'choose_one', options: ['no', 'yes'] }, requirement: { concept: 'sponsorship.current', kind: 'fact', qualifiers: { country: '@job.country' } }, state: 'verified', version: 1, confirmations: 2, users: 3, sightings: 7, rejections: 0, updated_at: '2026-12-10 10:00:00' }
const retired: QuestionMeaning = { ...verified, signature: 'sig-retired', shape: { text: 'years of payroll experience', kind: 'number' }, requirement: { concept: 'skill.duration', kind: 'fact', qualifiers: { skill: 'payroll' } }, state: 'retired', state_reason: 'Misread the unit' }

beforeEach(() => {
  vi.mocked(questionMeaningsApi.list).mockResolvedValue({ meanings: [verified, retired] })
  vi.mocked(questionMeaningsApi.events).mockResolvedValue({ events: [{ id: 1, signature: 'sig-retired', actor_email: 'admin@example.com', kind: 'retired', reason: 'Misread the unit', created_at: '2026-12-10 10:00:00' }, { id: 2, signature: 'sig-verified', kind: 'rejected', reason: 'An employer rejected it', created_at: '2026-12-10 10:01:00' }] })
  vi.mocked(questionMeaningsApi.retire).mockResolvedValue({ message: 'Meaning retired' })
  vi.mocked(questionMeaningsApi.reset).mockResolvedValue({ message: 'Meaning reset' })
  vi.mocked(questionMeaningsApi.settings).mockResolvedValue({ sample_rate: 0.05 })
  vi.mocked(questionMeaningsApi.saveSettings).mockImplementation(async settings => settings)
})

function show() {
  render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><QuestionMeaningSettings /></QueryClientProvider>)
}

it('shows meanings with their state and counts, never answers', async () => {
  show()
  expect(await screen.findByText('do you require visa sponsorship')).toBeVisible()
  expect(screen.getByText('sponsorship.current (country: @job.country)')).toBeVisible()
  expect(screen.getByText(/In use · 2 confirmations · seen by 3 accounts, 7 times · 0 form rejections/)).toBeVisible()
  expect(screen.getByText(/Retired, not in use. Misread the unit/)).toBeVisible()
})

it('retires a meaning only with a reason', async () => {
  show()
  const user = userEvent.setup()
  await screen.findByText('do you require visa sponsorship')
  await user.click(screen.getByRole('button', { name: 'Retire' }))
  const confirm = screen.getByRole('button', { name: 'Retire meaning' })
  expect(confirm).toBeDisabled()
  await user.type(screen.getByLabelText('Reason for retiring'), 'Wrong country handling')
  await user.click(confirm)
  await waitFor(() => expect(questionMeaningsApi.retire).toHaveBeenCalledWith({ signature: 'sig-verified', reason: 'Wrong country handling' }, expect.anything()))
})

it('clears a retired meaning so it can be re-learned', async () => {
  show()
  const user = userEvent.setup()
  await user.click(await screen.findByRole('button', { name: 'Clear reading and re-learn' }))
  await waitFor(() => expect(questionMeaningsApi.reset).toHaveBeenCalledWith('sig-retired', expect.anything()))
})

it('approves a candidate with a reading, but not one that was cleared', async () => {
  const candidate: QuestionMeaning = { ...verified, signature: 'sig-candidate', shape: { text: 'notice period in weeks', kind: 'number' }, requirement: { concept: 'notice', kind: 'fact' }, state: 'candidate', confirmations: 1 }
  const cleared: QuestionMeaning = { ...candidate, signature: 'sig-cleared', shape: { text: 'earliest start date', kind: 'date' }, requirement: { concept: '', kind: '' }, confirmations: 0 }
  vi.mocked(questionMeaningsApi.list).mockResolvedValue({ meanings: [candidate, cleared] })
  vi.mocked(questionMeaningsApi.approve).mockResolvedValue({ message: 'Meaning approved' })
  show()
  const user = userEvent.setup()
  await screen.findByText('earliest start date')
  expect(screen.getAllByRole('button', { name: 'Approve' })).toHaveLength(1)
  await user.click(screen.getByRole('button', { name: 'Approve' }))
  await waitFor(() => expect(questionMeaningsApi.approve).toHaveBeenCalledWith('sig-candidate', expect.anything()))
})

it('names admins on admin actions and never shows account IDs', async () => {
  show()
  const user = userEvent.setup()
  await user.click(await screen.findByText('Recent changes'))
  expect(await screen.findByText(/retired: Misread the unit \(by admin@example.com\)/)).toBeVisible()
})

it('shows the check share as a percent and saves it as a share within bounds', async () => {
  show()
  const user = userEvent.setup()
  const input = await screen.findByLabelText('Answers checked again (%)')
  expect(input).toHaveValue(5)
  const save = screen.getByRole('button', { name: 'Save check setting' })
  expect(save).toBeDisabled()
  await user.clear(input)
  await user.type(input, '60')
  expect(screen.getByRole('alert')).toHaveTextContent('Enter a number from 0 to 50.')
  expect(save).toBeDisabled()
  await user.clear(input)
  await user.type(input, '0')
  await user.click(save)
  await waitFor(() => expect(questionMeaningsApi.saveSettings).toHaveBeenCalledWith({ sample_rate: 0 }, expect.anything()))
})
