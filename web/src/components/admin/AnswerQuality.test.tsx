import { render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { beforeEach, expect, it, vi } from 'vitest'
import { answerMetricsApi } from '../../api/answer-metrics'
import { AnswerQuality } from './AnswerQuality'

vi.mock('../../api/answer-metrics', () => ({ answerMetricsApi: { get: vi.fn() } }))

beforeEach(() => {
  vi.mocked(answerMetricsApi.get).mockResolvedValue({
    period: '30d',
    fields: { total: 7, by_outcome: { profile: 2, fact: 1, model: 1, asked: 1, held: 1, blank: 1 }, free_share: 0.75, fact_share: 0.25 },
    reasons: [{ outcome: 'asked', reason: 'missing_profile', count: 1 }, { outcome: 'asked', reason: 'incomplete_date', count: 1 }, { outcome: 'held', reason: 'invalid_option', count: 1 }, { outcome: 'blank', reason: 'optional', count: 1 }],
    applications: { attempts: 3, submitted: 1, by_reason: { submitted_confirmed: 1, 'blocked:answer_format': 1 }, model_calls: 2, credits: 10, calls_per_attempt: 0.667, credits_per_submitted: 10 },
    catalog: { by_state: { verified: 1, candidate: 1 }, sightings: 5, sampled: 1, rejected: 0 },
  })
})

it('shows free-answer share, costs and reasons', async () => {
  render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><AnswerQuality period="30d" /></QueryClientProvider>)
  expect(await screen.findByText('75.0%')).toBeVisible()
  expect(screen.getByText('25.0%')).toBeVisible()
  expect(screen.getByText('0.7')).toBeVisible()
  expect(screen.getByText('10.0')).toBeVisible()
  expect(screen.getByText('Asked the candidate: Missing information')).toBeVisible()
  expect(screen.getByText('Asked the candidate: Date only partly answerable')).toBeVisible()
  expect(screen.getByText('Technical hold: Did not fit the form')).toBeVisible()
  expect(screen.queryByText(/Optional, no request made/)).toBeNull()
  expect(screen.getByText(/1 verified, 1 candidate · 5 sightings · 1 sampled · 0 form rejections/)).toBeVisible()
  expect(answerMetricsApi.get).toHaveBeenCalledWith('30d')
})
