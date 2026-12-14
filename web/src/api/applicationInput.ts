import { apiGet, apiPost, apiPut } from './client'
import type { AnswerMeaningConfirmation } from './settings'
import type { ApplicationInputRequest, ApplicationInputSettings, ApplicationInputSummary } from '../types'

const base = '/application-input/requests/'
const path = (id: string, action: string) => base + encodeURIComponent(id) + '/' + action

export const applicationInputApi = {
  summary: () => apiGet<ApplicationInputSummary>('/application-input/summary'),
  list: () => apiGet<{ items: ApplicationInputRequest[] }>('/application-input/requests'),
  answer: (id: string, body: { answer: string; revision: number; reuse?: AnswerMeaningConfirmation }) =>
    apiPost<ApplicationInputRequest>(path(id, 'answer'), body),
  later: (id: string, revision: number) => apiPost<ApplicationInputRequest>(path(id, 'later'), { revision }),
  skip: (id: string, revision: number) => apiPost<ApplicationInputRequest>(path(id, 'skip'), { revision }),
  retry: (id: string, revision: number) => apiPost<{ message: string }>(path(id, 'retry'), { revision }),
  getSettings: () => apiGet<ApplicationInputSettings>('/settings/application-input'),
  saveSettings: (settings: ApplicationInputSettings) => apiPut<ApplicationInputSettings>('/settings/application-input', settings),
}
