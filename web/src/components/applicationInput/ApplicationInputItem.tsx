import { useEffect, useId, useRef, useState } from 'react'
import { useIsMutating, useMutation, useQueryClient } from '@tanstack/react-query'
import { ExternalLink } from 'lucide-react'
import { applicationInputApi } from '../../api/applicationInput'
import { ApiError } from '../../api/client'
import type { ApplicationInputRequest } from '../../types'
import { useAuth } from '../../contexts/AuthContext'
import { APPLICATION_INPUT_REQUESTS_KEY, APPLICATION_INPUT_SUMMARY_KEY, applicationInputRequestsKey, useCountdown, useOnline } from '../../hooks/useApplicationInput'
import { applicationInputStore, useApplicationInputDraft, type ApplicationInputOutcome } from '../../state/applicationInputStore'
import { answerMeaningDraft } from '../../lib/applicationAnswerContext'
import { KIND_BADGE, KIND_LABEL, verificationReuse, meaningProblem, reuseSummary, safeLink, sharedEmployer } from '../../lib/applicationInput'
import { Button } from '../Button'
import { Badge } from '../ui/badge'
import { checkboxAnswers, checkboxValue } from '../../lib/checkboxSelections'
import { OriginalAnswerControl } from '../settings/OriginalAnswerControl'
import { PermissionScope } from '../settings/PermissionScope'
import { AnswerMeaningControl } from '../settings/AnswerMeaningControl'

function deadlineText(deadline: string) {
  const d = new Date(deadline)
  return Number.isNaN(d.getTime()) ? '' : d.toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' })
}

function countdownText(seconds: number) {
  return `${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, '0')}`
}

// Announced only when the bucket changes, never every second.
function countdownAnnouncement(seconds: number) {
  if (seconds <= 0) return 'Time ran out for this application.'
  if (seconds > 60) return `About ${Math.ceil(seconds / 60)} minutes left to answer.`
  if (seconds > 30) return 'About 1 minute left to answer.'
  return 'Less than 30 seconds left to answer.'
}

function errorMessage(error: unknown, action: string) {
  if (error instanceof ApiError) {
    if (error.status === 409) return action === 'retry this application'
      ? (error.message || 'This application cannot be queued yet. Refresh its status in Jobs.')
      : 'This question changed while you were answering. Refresh it to see the latest version. Your draft is kept.'
    if (error.status === 404) return 'This question is no longer open. It may have been answered somewhere else.'
    if (error.status === 400) return (error.message ? error.message + '. ' : '') + 'Check your answer and try again. Your draft is kept.'
  }
  return `Could not ${action}. Try again. Your draft is kept.`
}

function JobLinks({ item }: { item: ApplicationInputRequest }) {
  return <ul className="space-y-1">
    {item.jobs.map(job => {
      const href = safeLink(job.link)
      const name = [job.title, job.employer].filter(Boolean).join(' at ')
      return <li key={job.job_id} className="flex flex-wrap items-center gap-x-2 text-sm">
        <span className="font-medium text-[var(--color-text)] break-words">{name || 'Application'}</span>
        {href && <a href={href} target="_blank" rel="noopener noreferrer" aria-label={`View job description for ${name || 'this application'}`} className="inline-flex min-h-11 items-center gap-1 text-xs text-[var(--color-accent)] hover:underline focus-visible:outline-2 focus-visible:outline-[var(--color-accent)]">View job<ExternalLink size={12} aria-hidden /></a>}
      </li>
    })}
  </ul>
}

const OUTCOME_TEXT: Record<Exclude<ApplicationInputOutcome['kind'], 'saved'>, string> = {
  continuing: 'Answer saved. The application is continuing.',
  skipped: 'Application skipped. It is recorded as skipped by you.',
  retried: 'Application queued for the next bot run. You can follow it in Jobs.',
}

export function ApplicationInputItem({ item, outcome, receivedAt = 0, headingLevel = 3 }: { item: ApplicationInputRequest; outcome?: ApplicationInputOutcome; receivedAt?: number; headingLevel?: 3 | 4 }) {
  const { user } = useAuth()
  const userId = user?.id ?? ''
  const qc = useQueryClient()
  const online = useOnline()
  const id = useId()
  const Heading = headingLevel === 3 ? 'h3' : 'h4'
  const [draft, setDraft] = useApplicationInputDraft(userId, item.id)
  const [showReuse, setShowReuse] = useState(false)
  const [confirmSkip, setConfirmSkip] = useState(false)
  const busy = useIsMutating({ mutationKey: ['application-input', item.id] }) > 0

  const seconds = useCountdown(item.state === 'waiting' && item.live ? item.seconds_left : undefined, receivedAt)
  const expired = seconds !== null && seconds <= 0
  const waiting = item.state === 'waiting' && item.live && !expired

  useEffect(() => {
    if (!expired) return
    void qc.invalidateQueries({ queryKey: APPLICATION_INPUT_SUMMARY_KEY })
    void qc.invalidateQueries({ queryKey: APPLICATION_INPUT_REQUESTS_KEY })
  }, [expired, qc])

  const saved = item.permission_decisions
  const options = item.field?.options ?? []
  const decisionKey = JSON.stringify([item.id, item.revision, saved, options])
  const [choices, setChoices] = useState<{ key: string; values: string[] }>()
  const decisions = saved?.map((value, i) => value || (choices?.key === decisionKey && choices.values[i]) || '')
  const answer = decisions ? checkboxValue(options.filter((_, i) => decisions[i] === 'allow')) : draft?.answer ?? ''
  const complete = !decisions || (decisions.length === options.length && decisions.every(Boolean))
  const isPermission = item.kind === 'permission'
  const verification = verificationReuse(item, answer)
  const [optIn, setOptIn] = useState<{ key: string; worldwide?: boolean; scope: 'question' | 'employer' | 'equivalent' }>()
  const permissionKey = JSON.stringify([decisionKey, verification, item.country, item.jobs])
  const scope = optIn?.key === permissionKey ? optIn.scope : 'question'
  const reuse = draft?.reuse ?? answerMeaningDraft(item.question, answer)
  const worldwide = scope === 'equivalent' && optIn?.worldwide
  const requestedReuse = isPermission ? (verification && scope !== 'question' ? { ...verification, scope, meaning: { ...verification.meaning, worldwide: worldwide || undefined } } : undefined) : reuse.scope === 'question' ? undefined : reuse
  const employer = sharedEmployer(item)

  const refreshAll = () => {
    void qc.invalidateQueries({ queryKey: APPLICATION_INPUT_SUMMARY_KEY })
    void qc.invalidateQueries({ queryKey: APPLICATION_INPUT_REQUESTS_KEY })
  }
  const replaceCached = (updated: ApplicationInputRequest) => {
    qc.setQueryData<{ items: ApplicationInputRequest[] }>(applicationInputRequestsKey(user?.id), old => old && { items: old.items.map(i => i.id === updated.id ? updated : i) })
  }

  const wasWaiting = useRef(waiting)
  const save = useMutation({
    mutationKey: ['application-input', item.id, 'answer'],
    mutationFn: () => {
      wasWaiting.current = waiting
      return applicationInputApi.answer(item.id, { answer, revision: item.revision,
        ...(item.field?.type === 'checkbox' && { selections: checkboxAnswers(answer, options) }),
        ...(saved && { permission_decisions: saved }),
        ...(requestedReuse && { reuse: requestedReuse }) })
    },
    onSuccess: updated => {
      applicationInputStore.clearDraft(userId, item.id)
      applicationInputStore.setOutcome(userId, { request: updated, kind: wasWaiting.current ? 'continuing' : 'saved' })
      replaceCached(updated)
      refreshAll()
      void qc.invalidateQueries({ queryKey: ['application-answer-reviews'] })
    },
  })
  const later = useMutation({
    mutationKey: ['application-input', item.id, 'later'],
    mutationFn: () => applicationInputApi.later(item.id, item.revision),
    onSuccess: updated => { replaceCached(updated); refreshAll() },
  })
  const skip = useMutation({
    mutationKey: ['application-input', item.id, 'skip'],
    mutationFn: () => applicationInputApi.skip(item.id, item.revision),
    onSuccess: updated => {
      setConfirmSkip(false)
      applicationInputStore.clearDraft(userId, item.id)
      applicationInputStore.setOutcome(userId, { request: updated, kind: 'skipped' })
      replaceCached(updated)
      refreshAll()
    },
  })
  const retry = useMutation({
    mutationKey: ['application-input', item.id, 'retry'],
    mutationFn: () => applicationInputApi.retry(item.id, item.revision),
    onSuccess: res => {
      applicationInputStore.setOutcome(userId, { request: item, kind: 'retried', message: res?.message })
      refreshAll()
      void qc.invalidateQueries({ queryKey: ['jobs-applied'] })
      void qc.invalidateQueries({ queryKey: ['jobs-cannot-apply'] })
    },
  })
  const failed = [save, later, skip, retry].find(m => m.isError)
  const stale = failed?.error instanceof ApiError && (failed.error.status === 409 || failed.error.status === 404)
  const refreshStale = () => {
    for (const m of [save, later, skip, retry]) m.reset()
    refreshAll()
  }

  const title = item.jobs.map(j => [j.title, j.employer].filter(Boolean).join(' at ')).join(', ') || 'Application'
  const card = 'space-y-3 rounded-xl border border-[var(--color-border)] bg-[var(--color-surface)] p-4'

  if (outcome && outcome.kind !== 'saved') {
    return <article className={card} aria-labelledby={id + '-title'}>
      <Heading id={id + '-title'} className="text-sm font-semibold break-words">{title}</Heading>
      <p role="status" className="text-sm text-[var(--color-text-muted)]">{outcome.kind === 'continuing' && outcome.message || OUTCOME_TEXT[outcome.kind]}</p>
    </article>
  }

  const evidence = item.evidence?.length ? <details className="text-xs text-[var(--color-text-dim)]">
    <summary className="inline-flex min-h-11 cursor-pointer items-center text-[var(--color-accent)] focus-visible:outline-2 focus-visible:outline-[var(--color-accent)]">Saved information we checked</summary>
    <ul className="list-disc space-y-1 pl-4">{item.evidence.map((e, i) => <li key={i} className="break-words">{e}</li>)}</ul>
  </details> : null
  const skipControls = confirmSkip
    ? <div className="space-y-2 rounded-lg border border-[var(--color-border)] p-3">
      <p className="text-sm">Skip {item.jobs.length > 1 ? 'these applications' : 'this application'}? {item.jobs.length > 1 ? 'They are' : 'It is'} recorded as skipped by you and not submitted.</p>
      <div className="flex flex-col gap-2 sm:flex-row">
        <Button type="button" size="lg" variant="danger" disabled={busy || !online} loading={skip.isPending} onClick={() => skip.mutate()}>Confirm skip</Button>
        <Button type="button" size="lg" variant="secondary" disabled={skip.isPending} onClick={() => setConfirmSkip(false)}>Keep it</Button>
      </div>
    </div>
    : null
  const skipButton = !confirmSkip && <Button type="button" size="lg" variant="ghost" disabled={busy || !online} onClick={() => setConfirmSkip(true)}>Skip this application</Button>

  if (outcome?.kind === 'saved' || item.state === 'answered') {
    return <article className={card} aria-labelledby={id + '-title'}>
      <JobLinks item={item} />
      <Heading id={id + '-title'} className="text-base font-semibold break-words text-[var(--color-text)]">{item.question}</Heading>
      <p role="status" className="text-sm text-[var(--color-text-muted)]">Your answer is saved. Retry queues the application with all its saved answers for the next bot run. Answer any other questions for this application first.</p>
      {evidence}
      {!online && <p role="status" className="text-sm text-[var(--color-warn)]">You are offline. Actions are available again when you reconnect.</p>}
      <div className="flex flex-col gap-2 sm:flex-row sm:flex-wrap">
        <Button size="lg" loading={retry.isPending} disabled={busy || !online} onClick={() => retry.mutate()}>Retry application</Button>
        {skipButton}
      </div>
      {skipControls}
      {failed && <p role="alert" className="text-sm text-[var(--color-danger)]">{errorMessage(failed.error, failed === skip ? 'skip this application' : 'retry this application')}</p>}
      {stale && <Button variant="secondary" onClick={refreshStale}>Refresh question</Button>}
    </article>
  }

  const field = item.field
  const fieldUnavailable = field && (field.version !== 1 || field.truncated || !['select', 'radio', 'checkbox', 'number', 'text', 'textarea', 'date'].includes(field.type) || ['select', 'radio', 'checkbox'].includes(field.type) && !field.options?.length)
  const invalidChoice = field && ['select', 'radio'].includes(field.type) && !field.options?.includes(answer)
  const problem = requestedReuse && meaningProblem(item, requestedReuse)
  const invalidMeaning = !!problem
  const reuseOpen = showReuse || (!!answer.trim() && invalidMeaning)
  const canSubmit = complete && !!answer.trim() && !fieldUnavailable && !invalidChoice && !invalidMeaning && online && !busy

  const changeAnswer = (value: string) => {
    let nextReuse = draft?.reuse
    if (nextReuse && nextReuse.meaning.statement === answerMeaningDraft(item.question, answer).meaning.statement) {
      nextReuse = { ...nextReuse, meaning: { ...nextReuse.meaning, statement: answerMeaningDraft(item.question, value).meaning.statement } }
    }
    if (isPermission) {
      setOptIn(undefined)
      setDraft({ answer: value })
      return
    }
    setDraft({ answer: value, reuse: nextReuse })
  }

  return <article className={card} aria-labelledby={id + '-title'}>
    <div className="flex flex-wrap items-center gap-2">
      <Badge variant={KIND_BADGE[item.kind] ?? 'default'}>{KIND_LABEL[item.kind] ?? 'Question'}</Badge>
      {waiting && seconds !== null && <span className="text-xs tabular-nums text-[var(--color-text-muted)]" aria-hidden>{countdownText(seconds)} left</span>}
      {waiting && item.deadline && <span className="text-xs text-[var(--color-text-dim)]">Open until <time dateTime={item.deadline}>{deadlineText(item.deadline)}</time></span>}
      {seconds !== null && <span role="status" aria-live="polite" className="sr-only">{countdownAnnouncement(seconds)}</span>}
    </div>
    <JobLinks item={item} />
    <Heading id={id + '-title'} className="text-base font-semibold break-words text-[var(--color-text)]">{item.question}</Heading>
    {item.reason && <p className="text-sm text-[var(--color-text-dim)]">{item.reason}</p>}
    {evidence}
    {waiting
      ? <p className="text-xs text-[var(--color-text-dim)]">The application is open and waiting for you. If time runs out, it is set aside and you can answer later.</p>
      : expired
        ? <p role="alert" className="text-sm text-[var(--color-warn)]">Time ran out, so this application was set aside. Save your answer, then retry the application.</p>
        : <p className="text-xs text-[var(--color-text-dim)]">This application was set aside. Save your answer, then retry the application.</p>}

    <form className="space-y-3" onSubmit={e => { e.preventDefault(); if (canSubmit) save.mutate() }}>
      {saved && decisions ? <div className="space-y-3 text-sm">
        {options.map((option, i) => saved[i]
          ? <p key={option}>{option} — {saved[i] === 'allow' ? 'Allowed' : 'Declined'} (saved)</p>
          : <fieldset key={option}><legend>{option}</legend>
            {['allow', 'decline'].map(value => <label key={value} className="mr-5 inline-flex min-h-11 items-center gap-2">
              <input type="radio" name={id + '-' + i} checked={decisions[i] === value} onChange={() => {
                const values = [...decisions]
                values[i] = value
                setChoices({ key: decisionKey, values })
              }} />{value === 'allow' ? 'Allow' : 'Decline'}
            </label>)}
          </fieldset>)}
        {complete && !answer && <p role="status">No methods authorized. You can skip this application.</p>}
      </div> : <OriginalAnswerControl field={field} value={answer} onChange={changeAnswer} label="Your answer" />}
      <div className="space-y-2 rounded-lg bg-[var(--color-surface-2)] p-3">
        {isPermission ? <>
          {verification ? <PermissionScope instruction={verification} scope={scope} worldwide={worldwide} onChange={(scope, worldwide) => setOptIn({ key: permissionKey, scope, worldwide })} employer={employer} country={item.country} linked={item.jobs.length > 1} />
            : <p className="text-xs text-[var(--color-text-muted)]">{item.jobs.length > 1 ? 'Only for this question in the listed applications.' : reuseSummary(item, 'question')}</p>}
        </> : <>
          <p className="text-xs text-[var(--color-text-muted)]">{reuseSummary(item, reuse.scope)}</p>
          {answer.trim() && problem && <p role="status" className="text-xs text-[var(--color-warn)]">{problem}</p>}
          {!(answer.trim() && invalidMeaning) && <button type="button" aria-expanded={reuseOpen} aria-controls={id + '-reuse'} onClick={() => setShowReuse(!reuseOpen)} className="inline-flex min-h-11 items-center text-xs font-medium text-[var(--color-accent)] hover:underline focus-visible:outline-2 focus-visible:outline-[var(--color-accent)]">
            {reuseOpen ? 'Hide reuse details' : 'Change where to reuse it'}
          </button>}
          {reuseOpen && <div id={id + '-reuse'}>
            <AnswerMeaningControl value={reuse} onChange={next => setDraft({ answer, reuse: next })} employer={employer} country={item.country} applicationInput />
          </div>}
        </>}
      </div>
      {!online && <p role="status" className="text-sm text-[var(--color-warn)]">You are offline. Your draft is kept on this device. Actions are available again when you reconnect.</p>}
      <div className="flex flex-col gap-2 sm:flex-row sm:flex-wrap">
        <Button type="submit" size="lg" disabled={!canSubmit} loading={save.isPending}>{waiting ? 'Answer and continue' : 'Save answer'}</Button>
        {waiting && <Button type="button" size="lg" variant="secondary" disabled={busy || !online} loading={later.isPending} onClick={() => later.mutate()}>Answer later</Button>}
        {skipButton}
      </div>
      {skipControls}
    </form>
    {failed && <p role="alert" className="text-sm text-[var(--color-danger)]">{errorMessage(failed.error, failed === save ? 'save your answer' : failed === later ? 'set this aside' : failed === skip ? 'skip this application' : 'retry this application')}</p>}
    {stale && <Button variant="secondary" onClick={refreshStale}>Refresh question</Button>}
  </article>
}
