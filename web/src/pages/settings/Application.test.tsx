import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router-dom'
import { beforeEach, expect, it, vi } from 'vitest'
import { ApplicationSettingsPage } from './Application'
import { settingsApi } from '../../api/settings'
import { applicationInputApi } from '../../api/applicationInput'
import { ApiError } from '../../api/client'

vi.mock('../../contexts/AuthContext', () => ({ useAuth: () => ({ user: { id: 'u1' }, loading: false }) }))
vi.mock('../../api/settings', () => ({ settingsApi: { general: { get: vi.fn(), set: vi.fn() }, markets: { list: vi.fn(async () => []) } } }))
vi.mock('../../api/applicationInput', () => ({ applicationInputApi: { settings: vi.fn(), saveSettings: vi.fn() } }))

function mount() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(<QueryClientProvider client={qc}><MemoryRouter><ApplicationSettingsPage /></MemoryRouter></QueryClientProvider>)
}

beforeEach(() => {
  vi.clearAllMocks()
  vi.mocked(settingsApi.general.get).mockResolvedValue({ human_behavior: { daily_application_limit: 5 } })
  vi.mocked(settingsApi.general.set).mockResolvedValue()
})

it('saves the response window and waiting limit with the application settings', async () => {
  vi.mocked(applicationInputApi.settings).mockResolvedValue({ response_minutes: 3, max_waiting: 3 })
  vi.mocked(applicationInputApi.saveSettings).mockImplementation(async s => s)
  const user = userEvent.setup()
  mount()
  await user.selectOptions(await screen.findByRole('combobox', { name: 'Time to answer a question' }), '2')
  await user.selectOptions(screen.getByRole('combobox', { name: 'Applications waiting at once' }), '5')
  await user.click(screen.getByRole('button', { name: 'Save changes' }))
  await waitFor(() => expect(applicationInputApi.saveSettings).toHaveBeenCalledWith({ response_minutes: 2, max_waiting: 5 }))
  expect(settingsApi.general.set).toHaveBeenCalled()
})

it('does not resend unchanged values and hides the control when unavailable', async () => {
  vi.mocked(applicationInputApi.settings).mockRejectedValue(new ApiError(404, 'not found'))
  const user = userEvent.setup()
  mount()
  await waitFor(() => expect(applicationInputApi.settings).toHaveBeenCalled())
  await user.click(await screen.findByRole('button', { name: 'Save changes' }))
  await waitFor(() => expect(settingsApi.general.set).toHaveBeenCalled())
  expect(screen.queryByRole('combobox', { name: 'Time to answer a question' })).not.toBeInTheDocument()
  expect(applicationInputApi.saveSettings).not.toHaveBeenCalled()
})
