import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router-dom'
import { beforeEach, expect, it, vi } from 'vitest'
import { jobsApi } from '../api/jobs'
import { JobsSkipped } from './JobsSkipped'

vi.mock('../api/jobs', () => ({ jobsApi: { skippedPage: vi.fn(), deleteSkipped: vi.fn() } }))
vi.mock('../hooks/useGeneralSettings', () => ({ useGeneralSettings: () => ({ data: {} }) }))

beforeEach(() => {
  vi.clearAllMocks()
  vi.mocked(jobsApi.skippedPage).mockImplementation(async query => query?.score === '6'
    ? { items: [{ id: 'score-six', platform: 'linkedin', company: 'Acme', role: 'Analyst', link: 'https://example.com', skip_reason: 'Below suitability threshold', suitability_score: 6, viewed_at: '2026-01-03T00:00:00Z' }], total: 1 }
    : { items: [
      { id: 'score-six', platform: 'linkedin', company: 'Acme', role: 'Analyst', link: 'https://example.com', skip_reason: 'Below suitability threshold', suitability_score: 6, viewed_at: '2026-01-03T00:00:00Z' },
      { id: 'score-eight', platform: 'seek', company: 'Other', role: 'Manager', link: 'https://example.com', skip_reason: 'Manual skip', suitability_score: 8, viewed_at: '2026-01-04T00:00:00Z' },
    ], total: 2 })
})

it('updates the total and requests the selected score in newest-first order', async () => {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(<QueryClientProvider client={client}><MemoryRouter><JobsSkipped /></MemoryRouter></QueryClientProvider>)
  expect(await screen.findByRole('status')).toHaveTextContent('Showing 2 of 2 jobs')

  await userEvent.setup().selectOptions(screen.getByRole('combobox', { name: 'Score filter' }), '6')
  await waitFor(() => expect(jobsApi.skippedPage).toHaveBeenLastCalledWith(expect.objectContaining({ score: '6', sort: 'latest', limit: 50, offset: 0 })))
  expect(await screen.findByRole('status')).toHaveTextContent('Showing 1 of 1 jobs')
  client.clear()
})
