import { apiGet, apiPost, apiPut } from './client'
import type { QuestionMeaningSettings } from '../types'

export type MeaningState = 'candidate' | 'verified' | 'disputed' | 'retired'
export interface QuestionShape { text: string; help?: string; kind: string; options?: string[] }
export interface MeaningRequirement { concept: string; kind: string; qualifiers?: Record<string, string>; unit?: string; threshold?: { number?: number; unit?: string } }
export interface QuestionMeaning {
  signature: string
  shape: QuestionShape
  requirement: MeaningRequirement
  state: MeaningState
  state_reason?: string
  version: number
  confirmations: number
  users: number
  sightings: number
  rejections: number
  updated_at: string
}
export interface MeaningEvent { id: number; signature: string; actor_email?: string; kind: string; reason?: string; created_at: string }

const path = '/admin/question-meanings'
export const questionMeaningsApi = {
  list: (state?: MeaningState) => apiGet<{ meanings: QuestionMeaning[] }>(path + (state ? '?state=' + state : '')),
  events: () => apiGet<{ events: MeaningEvent[] }>(path + '/events'),
  retire: ({ signature, reason }: { signature: string; reason: string }) => apiPost<{ message: string }>(path + '/' + encodeURIComponent(signature) + '/retire', { reason }),
  approve: (signature: string) => apiPost<{ message: string }>(path + '/' + encodeURIComponent(signature) + '/approve', {}),
  reset: (signature: string) => apiPost<{ message: string }>(path + '/' + encodeURIComponent(signature) + '/reset', {}),
  settings: () => apiGet<QuestionMeaningSettings>(path + '/settings'),
  saveSettings: (settings: QuestionMeaningSettings) => apiPut<QuestionMeaningSettings>(path + '/settings', settings),
}
