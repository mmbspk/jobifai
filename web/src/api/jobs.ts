import { apiGet, apiGetWithTotal, apiPost, apiDelete } from './client'
import type { AppliedJob, SkippedJob, JobStats, PendingReview } from '../types'

export interface JobsQuery {
  platform?: string
  skip_reason?: string
  limit?: number
  offset?: number
  today?: boolean
  needs_verification?: boolean
  search?: string
  score?: string
  sort?: string
  with_total?: boolean
}

function qs(q: JobsQuery): string {
  const p = new URLSearchParams()
  if (q.platform) p.set('platform', q.platform)
  if (q.skip_reason) p.set('skip_reason', q.skip_reason)
  if (q.limit != null) p.set('limit', String(q.limit))
  if (q.offset != null) p.set('offset', String(q.offset))
  if (q.today) p.set('today', 'true')
  if (q.needs_verification) p.set('needs_verification', 'true')
  if (q.search) p.set('search', q.search)
  if (q.score) p.set('score', q.score)
  if (q.sort) p.set('sort', q.sort)
  if (q.with_total) p.set('with_total', 'true')
  const s = p.toString()
  return s ? `?${s}` : ''
}

export const jobsApi = {
  applied: (q: JobsQuery = {}) => apiGet<AppliedJob[]>(`/jobs/applied${qs(q)}`),
  appliedPage: (q: JobsQuery = {}) => apiGetWithTotal<AppliedJob>(`/jobs/applied${qs({ ...q, with_total: true })}`),
  deleteApplied: (id: string) => apiDelete<{ status: string }>(`/jobs/applied/${id}`),
  skipped: (q: JobsQuery = {}) => apiGet<SkippedJob[]>(`/jobs/skipped${qs(q)}`),
  skippedPage: (q: JobsQuery = {}) => apiGetWithTotal<SkippedJob>(`/jobs/skipped${qs({ ...q, with_total: true })}`),
  deleteSkipped: (id: string) => apiDelete<{ status: string }>(`/jobs/skipped/${id}`),
  cannotApply: (q: JobsQuery = {}) => apiGet<SkippedJob[]>(`/jobs/cannot-apply${qs(q)}`),
  cannotApplyPage: (q: JobsQuery = {}) => apiGetWithTotal<SkippedJob>(`/jobs/cannot-apply${qs({ ...q, with_total: true })}`),
  requeueCannotApply: (id: string) => apiPost<{ status: string }>(`/jobs/cannot-apply/${id}/requeue`),
  retryCannotApply: (id: string) => apiPost<{ status: string }>(`/jobs/cannot-apply/${id}/retry`),
  retryAllCannotApply: (platform?: string) =>
    apiPost<{ queued: number }>(`/jobs/cannot-apply/retry-all${platform ? `?platform=${platform}` : ''}`),
  markAppliedFromCannotApply: (id: string) => apiPost<{ status: string }>(`/jobs/cannot-apply/${id}/mark-applied`),
  topMatches: (q: JobsQuery = {}) => apiGet<PendingReview[]>(`/jobs/top-matches${qs(q)}`),
  topMatchesPage: (q: JobsQuery = {}) => apiGetWithTotal<PendingReview>(`/jobs/top-matches${qs({ ...q, with_total: true })}`),
  deletePendingReview: (id: string) => apiDelete<{ status: string }>(`/jobs/pending-review/${id}`),
  markApplied: (id: string) => apiPost<{ status: string }>(`/jobs/pending-review/${id}/mark-applied`),
  blacklistCompany: (id: string) => apiPost<{ status: string }>(`/jobs/pending-review/${id}/blacklist`),
  stats: () => apiGet<JobStats>(`/jobs/stats`),
  get: (id: string) => apiGet<{ id: string; status: string; applied_job?: AppliedJob; skipped_job?: SkippedJob }>(`/jobs/${id}`),
}
