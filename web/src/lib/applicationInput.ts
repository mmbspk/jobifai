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

// Decision implied by the chosen original option, when it says so plainly.
export function permissionDecision(answer: string): 'allow' | 'decline' | undefined {
  if (/\b(no|not|decline|refuse|don'?t|cannot|withhold)\b/i.test(answer)) return 'decline'
  if (/\b(yes|consent|agree|allow|authori[sz]e|accept)\b/i.test(answer)) return 'allow'
  return undefined
}

const METHOD_PATTERNS: [string, RegExp][] = [
  ['identity_document', /\bidentity\b|\bID\b|passport|government[- ]issued|identification/],
  ['facial_biometrics', /facial|\bface\b|biometric/i],
  ['background_check', /background (check|screening)|criminal|police (check|clearance)|record check/i],
  ['reference_check', /\breferences?\b/i],
]

// Verification methods named in the question or chosen option. Unnamed methods are never assumed.
export function permissionMethods(question: string, answer: string): string[] {
  const text = question + '\n' + answer
  return METHOD_PATTERNS.filter(([, re]) => re.test(text)).map(([key]) => key)
}

export function defaultReuse(item: ApplicationInputRequest, answer: string): AnswerMeaningConfirmation {
  const draft = answerMeaningDraft(item.question, answer)
  if (item.kind !== 'permission') return draft
  // Permissions stay with the employer that asked. Broader reuse is always the user's choice.
  const methods = permissionMethods(item.question, answer)
  return {
    scope: sharedEmployer(item) ? 'employer' : 'question',
    meaning: { ...draft.meaning, kind: 'verification_consent', decision: answer ? permissionDecision(answer) : undefined, ...(methods.length && { methods }) },
  }
}

const METHOD_LABELS: Record<string, string> = { identity_document: 'government-issued ID checks', facial_biometrics: 'facial or biometric verification', background_check: 'background checks', reference_check: 'reference checks' }

// The permission being saved, in plain words, so a prefilled decision is always visible.
export function permissionSummary(reuse: AnswerMeaningConfirmation): string | undefined {
  const { kind, decision, methods } = reuse.meaning
  if (kind !== 'verification_consent' || !decision || !methods?.length) return undefined
  const list = methods.map(m => METHOD_LABELS[m] ?? m.replaceAll('_', ' '))
  const joined = list.length > 1 ? list.slice(0, -1).join(', ') + ' and ' + list[list.length - 1] : list[0]
  return decision === 'allow' ? `You allow ${joined}.` : `You decline ${list.length > 1 ? 'this combination: ' : ''}${joined}.`
}

// What is still missing before a reusable meaning can be saved.
export function meaningProblem(item: ApplicationInputRequest, reuse: AnswerMeaningConfirmation): string | undefined {
  if (!reuse.meaning.statement.trim()) return 'Describe what this answer means.'
  if (item.kind === 'permission' && reuse.meaning.kind !== 'verification_consent') return 'Save this as a permission, not as a fact or preference.'
  if (reuse.meaning.kind === 'verification_consent' && !reuse.meaning.decision) return 'Choose whether you allow or decline.'
  if (reuse.meaning.kind === 'verification_consent' && !reuse.meaning.methods?.length) return 'Choose which methods this permission covers.'
  return undefined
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
