import { useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { settingsApi, type ApplicationAnswerReview, type AnswerMeaningConfirmation } from '../../api/settings'
import { Button } from '../Button'
import { AnswerMeaningControl } from './AnswerMeaningControl'
import { answerJobContext } from '../../lib/applicationAnswerContext'

export function ConfirmedAnswerMeaning({ item }: { item: ApplicationAnswerReview }) {
  const a = item.confirmation!
  const context = answerJobContext(item)
  const literal = a.meaning.kind === 'answer_only'
  const editable = a.meaning.kind === 'answer_only' ? undefined : a.meaning
  const qc = useQueryClient()
  const [editing, setEditing] = useState(false)
  const [draft, setDraft] = useState<AnswerMeaningConfirmation>({ meaning: editable ?? { kind: 'fact', statement: '' }, scope: a.scope.level })
  const [revision, setRevision] = useState(a.revision)
  const save = useMutation({
    mutationFn: (body: { revision: number; revoke?: boolean; meaning?: typeof draft.meaning; scope?: typeof draft.scope }) => settingsApi.applicationAnswers.updateMeaning(a.id, body),
    onSuccess: () => { setEditing(false); void qc.invalidateQueries({ queryKey: ['application-answer-reviews'] }); void qc.invalidateQueries({ queryKey: ['application-answer-review', item.id] }); void qc.invalidateQueries({ queryKey: ['application-answers'] }) },
  })
  return <section className="space-y-2 rounded-lg bg-[var(--color-bg)] p-3">
    <p className="text-xs font-medium">{a.status === 'active' ? 'Confirmed information' : 'Revoked information'}</p>
    <p className="whitespace-pre-wrap break-words text-sm">{literal ? a.original.answer : a.meaning.statement}</p>
    <p className="text-xs text-[var(--color-text-dim)]">{literal ? 'Only for this question in the linked applications' : a.scope.level === 'equivalent' ? editable?.worldwide ? 'Equivalent questions worldwide' : 'Equivalent questions across applications' : a.scope.level === 'employer' ? 'Equivalent questions from ' + (context.employer || 'this employer') : 'This question in this application'}{a.scope.country ? ' · ' + a.scope.country : ''}</p>
    {editable?.conditions && <p className="whitespace-pre-wrap text-xs">Conditions: {editable?.conditions}</p>}
    {editable?.methods?.length ? <p className="text-xs">{editable?.decision === 'allow' ? 'Allowed methods' : 'Declined combination'}: {editable?.methods.map(m => m.replaceAll('_', ' ')).join(', ')}</p> : null}
    {editable?.valid_until && <p className="text-xs">Valid until: {editable?.valid_until}</p>}
    {a.status === 'active' && (editing ? <form className="space-y-3" onSubmit={e => { e.preventDefault(); save.mutate({ revision, ...draft }) }}><AnswerMeaningControl original={editable && { meaning: editable, scope: a.scope.level }} value={draft} onChange={setDraft} employer={context.employer} country={a.scope.country || a.original.country} /><div className="flex flex-wrap gap-2"><Button type="submit" loading={save.isPending} disabled={!draft.meaning.statement.trim() || draft.meaning.kind === 'verification_consent' && (!draft.meaning.decision || !draft.meaning.methods?.length)}>Save confirmed information</Button><Button variant="secondary" disabled={save.isPending} onClick={() => setEditing(false)}>Cancel</Button></div></form> : <div className="flex flex-wrap gap-2">{editable && <Button variant="secondary" onClick={() => { setRevision(a.revision); setDraft({ meaning: editable, scope: a.scope.level }); save.reset(); setEditing(true) }}>Edit confirmed information</Button>}<Button variant="secondary" loading={save.isPending} onClick={() => save.mutate({ revision: a.revision, revoke: true })}>{literal ? 'Revoke decision' : 'Revoke future reuse'}</Button></div>)}
    {save.isError && <p role="alert" className="text-sm text-red-400">{save.error instanceof Error ? save.error.message : 'Could not update confirmed information.'} Reload this question before retrying. Your draft is still here.</p>}
  </section>
}

export function LegacyAnswerMeaning({ item }: { item: ApplicationAnswerReview }) {
  const qc = useQueryClient()
  const [editing, setEditing] = useState(false)
  const [revision, setRevision] = useState(item.revision)
  const [draft, setDraft] = useState<AnswerMeaningConfirmation>({ scope: 'question', meaning: { kind: 'fact', statement: 'Question: ' + item.question + '\nConfirmed answer: ' + item.confirmed_answer } })
  const save = useMutation({ mutationFn: () => settingsApi.applicationAnswers.adoptMeaning(item.id, { revision, reuse: draft }), onSuccess: () => { setEditing(false); void qc.invalidateQueries({ queryKey: ['application-answer-reviews'] }); void qc.invalidateQueries({ queryKey: ['application-answer-review', item.id] }) } })
  return <section className="space-y-3">
    <p className="text-xs text-[var(--color-text-dim)]">This answer has no separately confirmed meaning or reuse scope yet.</p>
    {editing ? <form className="space-y-3" onSubmit={e => { e.preventDefault(); save.mutate() }}><p className="whitespace-pre-wrap text-sm">Original confirmed answer: {item.confirmed_answer}</p><AnswerMeaningControl value={draft} onChange={setDraft} employer={answerJobContext(item).employer} country={item.country} /><div className="flex flex-wrap gap-2"><Button type="submit" loading={save.isPending} disabled={!draft.meaning.statement.trim() || draft.meaning.kind === 'verification_consent' && (!draft.meaning.decision || !draft.meaning.methods?.length)}>Confirm meaning and scope</Button><Button variant="secondary" disabled={save.isPending} onClick={() => setEditing(false)}>Cancel</Button></div></form> : <Button variant="secondary" onClick={() => { setRevision(item.revision); save.reset(); setEditing(true) }}>Set meaning for this saved answer</Button>}
    {save.isError && <p role="alert" className="text-sm text-red-400">{save.error instanceof Error ? save.error.message : 'Could not confirm meaning.'} Reload this question before retrying. Your draft is still here.</p>}
  </section>
}
