import { useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Check } from 'lucide-react'
import { settingsApi, type ApplicationAnswerReview, type AnswerMeaningConfirmation } from '../../api/settings'
import { ApiError } from '../../api/client'
import { Button } from '../Button'
import { PermissionScope } from './PermissionScope'
import { permissionInstruction } from '../../lib/applicationInput'
import { OriginalAnswerControl } from './OriginalAnswerControl'
import { AnswerMeaningControl } from './AnswerMeaningControl'
import { answerJobContext, answerMeaningDraft } from '../../lib/applicationAnswerContext'
import { ConfirmedAnswerMeaning, LegacyAnswerMeaning } from './ConfirmedAnswerMeaning'

// Missing information, permissions, conflicts, written answers and unchecked
// answers ask different things of the candidate, so each is named plainly.
function requiredState(item: ApplicationAnswerReview) {
  switch (item.category) {
    case 'permission': return 'Permission needed'
    case 'conflict': return 'Your saved information conflicts'
    case 'composition': return 'Written answer needed'
    case 'verification': return 'Answer could not be checked'
    default: return 'One application needs this fact'
  }
}

function requiredHint(item: ApplicationAnswerReview) {
  switch (item.category) {
    case 'permission': return item.verification_method ? 'Only this application by default.' : 'Your decision applies only to this question in the linked applications.'
    case 'conflict': return 'Your saved information allows more than one answer. Choose the answer to use.'
    case 'composition': return 'Write the answer you want to give.'
    case 'verification': return 'Check the answer for future use.'
    default: return 'Supply your answer for future use.'
  }
}

export function ApplicationAnswerReviewRow({ item }: { item: ApplicationAnswerReview }) {
  const qc = useQueryClient()
  const permission = item.category === 'permission'
  const original = item.suggested_answer ?? item.answer_used ?? ''
  const [editing, setEditing] = useState(false)
  const [answer, setAnswer] = useState(original)
  const [editVersion, setEditVersion] = useState({ revision: item.revision, profile_revision: item.profile_revision })
  const [editField, setEditField] = useState(item.field)
  const [editQuestion, setEditQuestion] = useState(item.question)
  const [reuse, setReuse] = useState<AnswerMeaningConfirmation>()
  const context = answerJobContext(item)
  const beginEditing = () => {
    setEditVersion({ revision: item.revision, profile_revision: item.profile_revision })
    setEditField(item.field)
    setEditQuestion(item.question)
    setAnswer(original)
    setReuse(permission ? undefined : answerMeaningDraft(item.question, original))
    setEditing(true)
  }
  const instruction = permission && editVersion.revision === item.revision ? permissionInstruction(editQuestion, item.verification_method, answer) : undefined
  const changeAnswer = (value: string) => {
    if (permission) { setReuse(undefined); setAnswer(value); return }
    if (reuse?.meaning.statement === answerMeaningDraft(editQuestion, answer).meaning.statement) {
      setReuse({ ...reuse, meaning: { ...reuse.meaning, statement: answerMeaningDraft(editQuestion, value).meaning.statement } })
    }
    setAnswer(value)
  }
  const save = useMutation({
    mutationFn: ({ value, version }: { value: string; version: typeof editVersion }) => settingsApi.applicationAnswers.confirm(item.id, { answer: value, revision: version.revision, ...(version.profile_revision && { profile_revision: version.profile_revision }), ...(reuse && { reuse }) }),
    onSuccess: () => {
      setEditing(false)
      setReuse(undefined)
      void qc.invalidateQueries({ queryKey: ['application-answer-reviews'] })
      void qc.invalidateQueries({ queryKey: ['application-answers'] })
      void qc.invalidateQueries({ queryKey: ['application-answer-review', item.id] })
    },
  })
  const dismiss = useMutation({ mutationFn: () => settingsApi.applicationAnswers.dismiss(item.id, item.revision), onSuccess: () => { void qc.invalidateQueries({ queryKey: ['application-answer-reviews'] }); void qc.invalidateQueries({ queryKey: ['application-answer-review', item.id] }) } })
  const refresh = useMutation({
    mutationFn: () => settingsApi.applicationAnswers.review(item.id),
    onSuccess: async fresh => {
      setEditVersion({ revision: fresh.revision, profile_revision: fresh.profile_revision })
      setEditField(fresh.field)
      if (permission) setReuse(undefined)
      else if (reuse?.meaning.statement === answerMeaningDraft(editQuestion, answer).meaning.statement) {
        setReuse({ ...reuse, meaning: { ...reuse.meaning, statement: answerMeaningDraft(fresh.question, answer).meaning.statement } })
      }
      setEditQuestion(fresh.question)
      qc.setQueryData(['application-answer-review', item.id], fresh)
      await qc.invalidateQueries({ queryKey: ['application-answer-reviews'] })
      save.reset()
    },
  })
  const conflict = save.isError && save.error instanceof ApiError && save.error.status === 409
  const actionable = !item.lifecycle || item.lifecycle === 'active' || item.lifecycle === 'optional'
  const fieldUnavailable = editField && (editField.version !== 1 || editField.truncated || !['select', 'radio', 'checkbox', 'number', 'text', 'textarea', 'date'].includes(editField.type) || ['select', 'radio', 'checkbox'].includes(editField.type) && !editField.options?.length)
  const invalidChoice = editField && ['select', 'radio'].includes(editField.type) && !editField.options?.includes(answer)
  const invalidMeaning = reuse && (!reuse.meaning.statement.trim() || reuse.meaning.kind === 'verification_consent' && (!reuse.meaning.decision || !reuse.meaning.methods?.length))
  const state = item.confirmation?.scope.exact_jobs?.length ? 'Application-only decision' : item.source === 'profile_information' && !actionable ? 'Answered from your profile' : item.lifecycle === 'optional' ? 'Optional question. Answer it if you want it filled next time' : !actionable ? { resolved: 'Confirmed for future use', dismissed: 'Review dismissed', outdated: 'Saved facts changed since this review', superseded: 'A newer decision replaced this review' }[item.lifecycle as 'resolved'] || 'Previous review' : item.status === 'required' ? requiredState(item) : item.status === 'used' ? item.use_status === 'submitted' ? 'Answer submitted. Confirm for future use' : item.use_status === 'submission_unknown' ? 'Answer filled. Submission outcome unknown' : item.use_status === 'filled' ? 'Answer filled. Submission not confirmed' : 'Answer used. Confirm for future use' : 'Suggestion. Not used in an application'
  return <article className="space-y-3 rounded-xl border border-[var(--color-border)] bg-[var(--color-surface)] p-4 sm:p-5">
    <p className="text-xs font-medium text-[var(--color-text-dim)]">{state}</p>
    {item.source === 'profile_information' && <p className="text-xs text-[var(--color-text-dim)]">Supported by current profile facts and independently verified. No further confirmation is needed.</p>}
    {item.source === 'confirmed_information' && <p className="text-xs text-[var(--color-text-dim)]">Answered from your confirmed information within its reuse scope.</p>}
    <h3 className="text-sm font-semibold">{editing ? editQuestion : item.question}</h3>
    {item.confirmation && <ConfirmedAnswerMeaning item={item} />}
    {!item.confirmation && item.lifecycle === 'resolved' && item.confirmed_answer && <LegacyAnswerMeaning item={item} />}
    {item.use_status === 'replaced' && <p className="text-xs text-[var(--color-text-dim)]">This answer was filled, then replaced before submission.</p>}
    {item.answer_used && <div><p className="text-xs text-[var(--color-text-dim)]">Answer actually used</p><p className="mt-1 whitespace-pre-wrap break-words text-sm">{item.answer_used}</p></div>}
    {item.suggested_answer && item.suggested_answer !== item.answer_used && <div><p className="text-xs text-[var(--color-text-dim)]">Suggested answer for future use</p><p className="mt-1 whitespace-pre-wrap break-words text-sm">{item.suggested_answer}</p></div>}
    {actionable && item.status === 'required' && <p className="text-sm text-[var(--color-text-dim)]">{requiredHint(item)} Other eligible applications can continue.</p>}
    <p className="break-words text-xs text-[var(--color-text-dim)]">{context.label || 'Application context unavailable'}{(item.occurrence_count ?? 0) > 1 ? ` · ${item.occurrence_count} recorded encounters` : ''}</p>
    {item.evidence?.length ? <details className="text-xs text-[var(--color-text-dim)]"><summary className="min-h-8 cursor-pointer text-[var(--color-accent)] focus-visible:outline-2 focus-visible:outline-[var(--color-accent)]">View context and evidence</summary><ul className="list-disc space-y-1 pl-4">{item.evidence.map((e, i) => <li key={i}>{e}</li>)}</ul></details> : null}
    {actionable && (editing ? <form className="space-y-3" onSubmit={e => { e.preventDefault(); if (!conflict && !fieldUnavailable && !invalidChoice && !invalidMeaning) save.mutate({ value: answer, version: editVersion }) }}>
      <OriginalAnswerControl field={editField} value={answer} onChange={changeAnswer} />
      {instruction && <PermissionScope instruction={instruction} scope={reuse?.scope ?? 'question'} employer={context.employer} country={item.country} worldwide={reuse?.meaning.worldwide} onChange={(scope, worldwide) => setReuse(scope === 'question' ? undefined : { ...instruction, scope, meaning: { ...instruction.meaning, worldwide } })} />}
      {!permission && reuse && <AnswerMeaningControl value={reuse} onChange={setReuse} employer={context.employer} country={item.country} />}
      {!permission && <p className="text-xs text-[var(--color-text-dim)]">Confirm the information once. Jobifai can form answers to equivalent questions using different wording or input choices within your selected scope.</p>}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" disabled={!answer.trim() || conflict || !!fieldUnavailable || !!invalidChoice || !!invalidMeaning} loading={save.isPending}>{permission ? 'Save decision' : 'Save and confirm for future use'}</Button>
        <Button variant="secondary" disabled={save.isPending} onClick={() => { setEditing(false); setReuse(undefined) }}>Cancel</Button>
      </div>
    </form> : <div className="flex flex-wrap gap-2">
      {!permission && <Button disabled={!original.trim()} onClick={beginEditing}>Confirm for future use</Button>}
      <Button variant="secondary" onClick={beginEditing}>{permission ? 'Answer question' : original ? 'Edit for future use' : 'Add answer'}</Button>
      <Button variant="secondary" loading={dismiss.isPending} disabled={save.isPending} onClick={() => dismiss.mutate()}>Dismiss review</Button>
    </div>)}
    {actionable && !permission && !editing && <p className="text-xs text-[var(--color-text-dim)]">Review the information to remember and where Jobifai can reuse it before confirming.</p>}
    {context.url && <a className="inline-flex min-h-11 items-center text-xs text-[var(--color-accent)] hover:underline focus-visible:outline-2 focus-visible:outline-[var(--color-accent)]" href={context.url} target="_blank" rel="noopener noreferrer">View job description</a>}
    {save.isError && <p role="alert" className="text-sm text-red-400">{save.error instanceof Error ? save.error.message : 'Could not confirm this answer.'} Your draft is still here.</p>}
    {conflict && <Button variant="secondary" loading={refresh.isPending} onClick={() => refresh.mutate()}>Refresh review before retrying</Button>}
    {refresh.isError && <p role="alert" className="text-sm text-red-400">Could not refresh this review. Your draft is still here.</p>}
    {dismiss.isError && <p role="alert" className="text-sm text-red-400">Could not dismiss this review. Your answer is unchanged.</p>}
  </article>
}

export function ApplicationAnswerReviews({ items, unresolvedCount, loading, error, hasMore, loadingMore, onLoadMore, onBack }: { items: ApplicationAnswerReview[]; unresolvedCount: number; loading: boolean; error: boolean; hasMore: boolean; loadingMore: boolean; onLoadMore: () => void; onBack: () => void }) {
  return <div className="space-y-4">
    <p className="max-w-prose text-sm text-[var(--color-text-dim)]">Confirm an answer to update what the bot uses in future applications. Previous application answers stay unchanged. Reading this view does not confirm anything.</p>
    {loading && <p role="status" className="text-sm">Loading answers to confirm…</p>}
    {error && <p role="alert" className="text-sm text-red-400">Could not load answers to confirm. Try again.</p>}
    {!loading && !error && unresolvedCount === 0 && <div className="space-y-3 rounded-xl border border-[var(--color-border)] bg-[var(--color-surface)] px-5 py-8 text-center"><Check size={24} aria-hidden className="mx-auto text-[var(--color-accent)]" /><h3 className="font-semibold">You’re all caught up</h3><p className="text-sm text-[var(--color-text-dim)]">New answers needing your attention will appear here.</p><Button variant="secondary" onClick={onBack}>Return to common answers</Button></div>}
    {items.map(item => <ApplicationAnswerReviewRow key={item.id} item={item} />)}
    {hasMore && <Button variant="secondary" loading={loadingMore} onClick={onLoadMore}>Load more answers</Button>}
  </div>
}
