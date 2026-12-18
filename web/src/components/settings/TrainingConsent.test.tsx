import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { expect, it, vi } from 'vitest'
import { settingsApi, type TrainingChoice } from '../../api/settings'
import { TrainingConsent } from './TrainingConsent'

vi.mock('../../contexts/AuthContext', () => ({ useAuth: () => ({ user: { id: 'owner' } }) }))

it('requires a separate choice and supports withdrawal before review', async () => {
  const user = userEvent.setup()
  const row: TrainingChoice = { id: 'opaque', expires_at: '2030-01-01 00:00:00', state: 'available',
    event: { concept: 'notice', prediction: 'candidate', control: 'text', outcome: 'answered', policy_version: 1, correction: 'none' } }
  const list = vi.spyOn(settingsApi.training, 'list').mockResolvedValueOnce([row])
    .mockResolvedValueOnce([{ ...row, state: 'pending' }]).mockResolvedValue([{ ...row, state: 'withdrawn' }])
  const decide = vi.spyOn(settingsApi.training, 'decide').mockResolvedValue(undefined)
  render(<QueryClientProvider client={new QueryClient()}><TrainingConsent /></QueryClientProvider>)
  expect(list).not.toHaveBeenCalled()
  await user.click(screen.getByRole('button', { name: /Manage optional AI training/ }))
  const button = await screen.findByRole('button', { name: /Allow this record/ })
  expect(decide).not.toHaveBeenCalled()
  expect(screen.queryByText('Approve for training')).toBeNull()
  await user.click(button)
  expect(decide).toHaveBeenCalledWith(false, 'opaque', 'consent')
  await user.click(await screen.findByRole('button', { name: /Withdraw consent/ }))
  expect(decide).toHaveBeenCalledWith(false, 'opaque', 'withdraw')
  expect(await screen.findByText(/Withdrawn/)).toBeVisible()
  expect(screen.queryByRole('button', { name: /Allow this record/ })).toBeNull()
  vi.restoreAllMocks()
})
