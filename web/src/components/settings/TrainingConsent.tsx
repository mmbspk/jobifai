import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { settingsApi, type TrainingAction } from '../../api/settings'
import { useAuth } from '../../contexts/AuthContext'
import { Button } from '../Button'

const concepts: Record<string, string> = {
  notice: 'Notice period', working_hours: 'Working hours', 'relocation.willing': 'Relocation',
  travel: 'Travel', work_arrangement: 'Work arrangement', start_date: 'Start date',
}
const states = { available: 'Private', pending: 'Awaiting review', approved: 'Approved for training', withdrawn: 'Withdrawn', rejected: 'Excluded by reviewer' }

export function TrainingConsent() {
  const [open, setOpen] = useState(false)
  return <section className="border-t border-[var(--color-border)] pt-3">
    <button type="button" aria-expanded={open} className="min-h-11 text-sm font-medium text-[var(--color-accent)] focus-visible:outline-2" onClick={() => setOpen(!open)}>
      {open ? 'Hide training choices' : 'Manage optional AI training'}
    </button>
    {open && <TrainingChoices />}
  </section>
}

function TrainingChoices() {
  const { user } = useAuth()
  if (!user) return null
  return <div className="space-y-4 text-sm" key={user.id}>
    <p>Help improve how Jobifai handles application questions. Choose each record separately. Your choices have no effect on applications or saved answers.</p>
    <p>Only the question category, control type, prediction source, correction status, outcome and software versions are shared for review and training. Your answer, employer and question wording stay private.</p>
    <p>Approval requires a separate reviewer. Records expire 30 days after collection. Withdrawing stops future exports. It cannot undo completed training.</p>
    <Records userId={user.id} review={false} />
    {user.is_admin && <details><summary className="cursor-pointer py-3 font-medium">Review training requests</summary>
      <p>Approve only if the category, control, prediction and correction are consistent. Reject uncertain records.</p>
      <Records userId={user.id} review />
    </details>}
  </div>
}

function Records({ userId, review }: { userId: string; review: boolean }) {
  const qc = useQueryClient()
  const key = ['answer-training', userId, review]
  const query = useQuery({ queryKey: key, queryFn: () => settingsApi.training.list(review), retry: false })
  const save = useMutation({
    mutationFn: ({ id, action }: { id: string; action: TrainingAction }) => settingsApi.training.decide(review, id, action),
    retry: false,
    onSettled: () => qc.invalidateQueries({ queryKey: key }),
  })
  if (query.isLoading) return <p role="status">Loading training records…</p>
  if (query.isError) return <p role="alert">Could not load training choices. <button type="button" className="underline" onClick={() => void query.refetch()}>Try again</button></p>
  return <div aria-busy={save.isPending}>
    {save.isError && <p role="alert">Could not save this choice. Check the latest status and try again.</p>}
    {save.isSuccess && <p role="status">Training choice saved.</p>}
    {!query.data?.length && <p>{review ? 'No requests awaiting review.' : 'No eligible records in the last 30 days.'}</p>}
    {query.data?.map(({ id, event, state, expires_at }) => {
      const act = (action: TrainingAction) => save.mutate({ id, action })
      const title = concepts[event.concept] ?? event.concept
      return <fieldset key={id} disabled={save.isPending} className="mt-3 min-w-0 space-y-2 rounded-lg border border-[var(--color-border)] p-3">
        <legend className="px-1 font-medium">{title} · {event.control.replaceAll('_', ' ')}</legend>
        <p>{states[state]} · Expires {expires_at} UTC</p>
        <p>Source {event.prediction} · Correction {event.correction} · Outcome {event.outcome}</p>
        <p className="text-xs text-[var(--color-text-dim)]">Policy v{event.policy_version}{event.model_version && <> · Model {event.model_version === 1 ? 'unknown' : event.model_version} · Prompt v{event.prompt_version}</>}</p>
        <div className="flex flex-wrap gap-2">
          {review ? <>
            <Button type="button" onClick={() => act('approve')}>Approve for training</Button>
            <Button type="button" variant="secondary" onClick={() => act('reject')}>Reject</Button>
          </> : state === 'available' ? <Button type="button" variant="secondary" onClick={() => act('consent')}>Allow this record for AI training</Button>
            : (state === 'pending' || state === 'approved') && <Button type="button" variant="secondary" onClick={() => act('withdraw')}>Withdraw consent</Button>}
        </div>
      </fieldset>
    })}
  </div>
}
