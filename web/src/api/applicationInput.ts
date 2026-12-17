import { apiGet, apiPost, apiPut } from './client'
import type { AnswerMeaningConfirmation } from './settings'
import type { ApplicationInputRequest, ApplicationInputSettings, ApplicationInputSummary } from '../types'

export type { ApplicationInputJob, ApplicationInputRequest, ApplicationInputSettings, ApplicationInputSummary } from '../types'

export interface ApplicationInputAnswerBody {
  group?: { key: string; job_id: string; option?: string; remember?: boolean }
  selections?: string[]
  permission_decisions?: string[]
  answer: string
  revision: number
  reuse?: AnswerMeaningConfirmation
}

const request = (id: string, action: string) => '/application-input/requests/' + encodeURIComponent(id) + '/' + action

export const applicationInputApi = {
  summary: () => apiGet<ApplicationInputSummary>('/application-input/summary'),
  requests: () => apiGet<{ items: ApplicationInputRequest[] }>('/application-input/requests'),
  answer: (id: string, body: ApplicationInputAnswerBody) => apiPost<ApplicationInputRequest>(request(id, 'answer'), body),
  later: (id: string, revision: number) => apiPost<ApplicationInputRequest>(request(id, 'later'), { revision }),
  skip: (id: string, revision: number) => apiPost<ApplicationInputRequest>(request(id, 'skip'), { revision }),
  retry: (id: string, revision: number) => apiPost<{ message: string }>(request(id, 'retry'), { revision }),
  settings: () => apiGet<ApplicationInputSettings>('/settings/application-input'),
  saveSettings: (s: ApplicationInputSettings) => apiPut<ApplicationInputSettings>('/settings/application-input', s),
}
