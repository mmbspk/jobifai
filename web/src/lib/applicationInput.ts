import type { AnswerMeaningConfirmation } from '../api/settings'
import type { ApplicationInputKind, ApplicationInputRequest, ApplicationInputSettings } from '../types'
import type { ApplicationInputEntry } from '../state/applicationInputStore'
import { answerMeaningDraft } from './applicationAnswerContext'

export const KIND_LABEL: Record<ApplicationInputKind, string> = {
  missing_information: 'Missing information',
  permission: 'Permission needed',
  conflict: 'Conflicting information',
}
export const KIND_BADGE = { missing_information: 'default', permission: 'accent', conflict: 'warn' } as const

export function safeLink(link?: string) {
  if (!link) return undefined
  try {
    const url = new URL(link)
    return ['http:', 'https:'].includes(url.protocol) && !url.username && !url.password ? url.href : undefined
  } catch { return undefined }
}

// One employer name when every linked job shares it; employer reuse needs it.
export function sharedEmployer(item: ApplicationInputRequest) {
  const names = new Set(item.jobs.map(j => j.employer.trim()).filter(Boolean))
  return names.size === 1 ? [...names][0] : undefined
}

export function defaultReuse(item: ApplicationInputRequest, answer: string): AnswerMeaningConfirmation {
  const draft = answerMeaningDraft(item.question, answer)
  // Permissions stay with the employer that asked. Broader reuse is always the user's choice.
  if (item.kind === 'permission' && sharedEmployer(item)) return { ...draft, scope: 'employer' }
  return draft
}

export function reuseSummary(item: ApplicationInputRequest, scope: AnswerMeaningConfirmation['scope']) {
  const employer = sharedEmployer(item)
  if (scope === 'employer') return `Jobifai will reuse this answer only for the same kind of question from ${employer || 'this employer'}.` + (item.kind === 'permission' ? ' Other employers will still ask you.' : '')
  if (scope === 'equivalent') return 'Jobifai will reuse this answer for the same kind of question in other applications.'
  return 'Jobifai will use this answer only for this question in this application.' + (item.kind === 'permission' ? ' Other employers will still ask you.' : '')
}

export function applicationsNeedAnswer(n: number) {
  return `${n} ${n === 1 ? 'application needs' : 'applications need'} your answer`
}

export function isWaitingNow(entry: ApplicationInputEntry) {
  return !entry.outcome && entry.item.state === 'waiting' && entry.item.live
}

// Answered requests whose applications have not been retried yet.
export function isReadyToRetry(entry: ApplicationInputEntry) {
  return entry.item.state === 'answered' && (!entry.outcome || entry.outcome.kind === 'saved')
}

export type ApplicationInputGroup = 'waiting' | 'later' | 'ready'

// Finished notices stay where the user acted on them.
export function inputGroup(entry: ApplicationInputEntry): ApplicationInputGroup {
  if (entry.outcome?.kind === 'continuing') return 'waiting'
  if (entry.outcome?.kind === 'retried') return 'ready'
  if (entry.outcome?.kind === 'skipped') return 'later'
  if (isWaitingNow(entry)) return 'waiting'
  return isReadyToRetry(entry) ? 'ready' : 'later'
}

export const RESPONSE_MINUTES = [2, 3, 4, 5]
export const MAX_WAITING = [1, 2, 3, 4, 5]

const clamp = (v: number, allowed: number[], fallback: number) => allowed.includes(v) ? v : Number.isFinite(v) ? Math.min(allowed[allowed.length - 1], Math.max(allowed[0], Math.round(v))) : fallback

export function boundedInputSettings(s?: Partial<ApplicationInputSettings>): ApplicationInputSettings {
  return { response_minutes: clamp(Number(s?.response_minutes), RESPONSE_MINUTES, 3), max_waiting: clamp(Number(s?.max_waiting), MAX_WAITING, 3) }
}
