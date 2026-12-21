import { apiGet, apiPost, apiPut, type ApiRequestOpts } from './client'
import type { BotStatus, BotRunLogs, PendingReview, TargetRole } from '../types'

export interface ApplyURLResponse {
  status: 'dry_run' | 'pending_review' | 'applied' | 'score_warning' | 'already_applied' | 'not_easy_apply' | 'awaiting_input' | 'input_deferred' | 'skipped'
  message?: string
  /** Set while the application waits for an answer, or after it was deferred or skipped on one. */
  input_request_id?: string
  score?: number
  reasoning?: string
  job_id?: string
  company?: string
  role?: string
}

export interface ApplyTask {
  target_role_id?: string
  id: string
  url: string
  market: string
  force: boolean
  state: 'running' | 'succeeded' | 'failed' | 'cancelled' | 'interrupted'
  response?: ApplyURLResponse
  /** Same as response.input_request_id; present while waiting and after a deferral. */
  input_request_id?: string
  error?: string
  started_at: string
  finished_at?: string
}

export interface ReviewDocumentChoice {
  version_id: string
  document_id: string
  kind: string
  title: string
  source?: string
  is_original?: boolean
  has_pdf: boolean
  reconstructible?: boolean
}

export interface ReviewDocumentAction {
  kind: string
  mode?: string
  action: string
  uses_ai: boolean
  credits_estimate?: number | null
  credit_breakdown?: { ai: number; compute: number } | null
  hold_reason?: string
  version_id?: string
}

export interface ReviewDocumentsResponse {
  options: { resume: ReviewDocumentChoice[]; cover: ReviewDocumentChoice[] }
  preflight: {
    target_role?: TargetRole
    policies: { resume_mode?: string; cover_mode?: string; fallback?: Record<string, boolean> }
    fallbacks: Record<string, boolean>
    selection: {
      resume_version_id?: string
      cover_version_id?: string
      resume_use_site?: boolean
      cover_skip?: boolean
    }
    capabilities: Record<string, unknown>
    capabilities_known: boolean
    prepared: boolean
    resume: ReviewDocumentAction
    cover: ReviewDocumentAction
    blocking_reasons?: string[]
    pack_hold_reason?: string
  }
}

export const botApi = {
  status: () => apiGet<BotStatus>('/bot/status'),
  runLogs: () => apiGet<BotRunLogs>('/bot/run-logs'),
  allRunLogs: (afterId?: string) =>
    apiGet<BotRunLogs>(`/bot/run-logs?all=true${afterId ? `&after_id=${encodeURIComponent(afterId)}` : ''}`),
  start: (platform: string, dryRun = false) => apiPost<void>(dryRun ? '/bot/dry-run/start' : '/bot/start', { platform }),
  stop: () => apiPost<void>('/bot/stop'),
  pause: () => apiPost<void>('/bot/pause'),
  resume: () => apiPost<void>('/bot/resume'),
  reviewPending: () => apiGet<PendingReview[]>('/bot/review/pending'),
  reviewDocuments: (jobId: string) => apiGet<ReviewDocumentsResponse>(`/bot/review/${jobId}/documents`),
  reviewDocumentsPut: (
    jobId: string,
    body: {
      resume_version_id?: string
      cover_version_id?: string
      resume_use_site?: boolean
      cover_skip?: boolean
    },
  ) => apiPut<ReviewDocumentsResponse>(`/bot/review/${jobId}/documents`, body),
  reviewTargetRole: (jobId: string, targetRoleId: string) => apiPut<void>(`/bot/review/${encodeURIComponent(jobId)}/target-role`, { target_role_id: targetRoleId }),
  reviewPrepare: (jobId: string) => apiPost<void>(`/bot/review/${jobId}/prepare`, undefined, { timeoutMs: 4.5 * 60 * 1000 }),
  reviewApprove: (jobId: string) => apiPost<void>(`/bot/review/${jobId}/approve`, undefined, { timeoutMs: 4.5 * 60 * 1000 }),
  reviewReject: (jobId: string) => apiPost<void>(`/bot/review/${jobId}/reject`),
  startApplyTask: (id: string, url: string, market: string, force = false, targetRoleId = '', dryRun = false) =>
    apiPost<ApplyTask>(dryRun ? '/bot/dry-run/apply-tasks' : '/bot/apply-tasks', { id, url, market, force, target_role_id: targetRoleId }),
  currentApplyTask: () => apiGet<{ task: ApplyTask | null }>('/bot/apply-tasks/current'),
  cancelApplyTask: (id: string) => apiPost<void>('/bot/apply-tasks/' + encodeURIComponent(id) + '/cancel'),
  applyFromURL: (url: string, market: string, force = false, opts?: Pick<ApiRequestOpts, 'signal'>) =>
    apiPost<ApplyURLResponse>('/bot/apply-url', { url, market, force }, {
      timeoutMs: 4.5 * 60 * 1000,
      signal: opts?.signal,
    }),
}
