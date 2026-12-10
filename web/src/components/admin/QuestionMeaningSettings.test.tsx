import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { beforeEach, expect, it, vi } from 'vitest'
import { questionMeaningsApi } from '../../api/question-meanings'
import type { QuestionMeaning } from '../../api/question-meanings'
import { QuestionMeaningSettings } from './QuestionMeaningSettings'

vi.mock('../../api/question-meanings', () => ({ questionMeaningsApi: { list: vi.fn(), events: vi.fn(), retire: vi.fn(), reset: vi.fn() } }))

const verified: QuestionMeaning = { signature: 'sig-verified', shape: { text: 'do you require visa sponsorship', kind: 'choose_one', options: ['no', 'yes'] }, requirement: { concept: 'sponsorship.current', kind: 'fact', qualifiers: { country: '@job.country' } }, state: 'verified', version: 1, confirmations: 2, users: 3, sightings: 7, rejections: 0, updated_at: '2026-12-10 10:00:00' }
const retired: QuestionMeaning = { ...verified, signature: 'sig-retired', shape: { text: 'years of payroll experience', kind: 'number' }, requirement: { concept: 'skill.duration', kind: 'fact', qualifiers: { skill: 'payroll' } }, state: 'retired', state_reason: 'Misread the unit' }

beforeEach(() => {
  vi.mocked(questionMeaningsApi.list).mockResolvedValue({ meanings: [verified, retired] })
  vi.mocked(questionMeaningsApi.events).mockResolvedValue({ events: [{ id: 1, signature: 'sig-retired', actor: 'admin-1', actor_email: 'admin@example.com', kind: 'retired', reason: 'Misread the unit', created_at: '2026-12-10 10:00:00' }, { id: 2, signature: 'sig-verified', actor: 'candidate-7', kind: 'rejected', reason: 'An employer rejected it', created_at: '2026-12-10 10:01:00' }] })
  vi.mocked(questionMeaningsApi.retire).mockResolvedValue({ message: 'Meaning retired' })
  vi.mocked(questionMeaningsApi.reset).mockResolvedValue({ message: 'Meaning reset' })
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

it('names admins on admin actions and never shows account IDs', async () => {
  show()
  const user = userEvent.setup()
  await user.click(await screen.findByText('Recent changes'))
  expect(await screen.findByText(/retired: Misread the unit \(by admin@example.com\)/)).toBeVisible()
  expect(screen.queryByText(/candidate-7/)).toBeNull()
  expect(screen.queryByText(/admin-1/)).toBeNull()
})
