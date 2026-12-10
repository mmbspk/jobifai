import { apiGet } from './client'
import type { AdminPeriod } from '../lib/adminFormat'

export interface AnswerReasonCount { outcome: string; reason: string; count: number }
export interface AnswerMetrics {
  period: string
  fields: { total: number; by_outcome: Record<string, number>; free_share?: number; fact_share?: number }
  reasons: AnswerReasonCount[]
  applications: { attempts: number; submitted: number; by_reason: Record<string, number>; model_calls: number; credits: number; calls_per_attempt?: number; credits_per_attempt?: number; credits_per_submitted?: number }
  catalog: { by_state: Record<string, number>; sightings: number; sampled: number; rejected: number }
}

export const answerMetricsApi = {
  get: (period: AdminPeriod) => apiGet<AnswerMetrics>(`/admin/answer-metrics?period=${period}`),
}
