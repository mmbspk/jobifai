import { useAuth } from '../../contexts/AuthContext'
import { useApplicationInputRequests } from '../../hooks/useApplicationInput'
import { mergeApplicationInput, useApplicationInputOutcomes } from '../../state/applicationInputStore'
import { Button } from '../Button'
import { ApplicationInputItem } from './ApplicationInputItem'

// The AI Apply result shows its own question with the same controls as the queue.
export function ApplicationInputInline({ requestId }: { requestId: string }) {
  const { user } = useAuth()
  const requests = useApplicationInputRequests(true)
  const outcomes = useApplicationInputOutcomes(user?.id ?? '')
  const entry = mergeApplicationInput(requests.data?.items ?? [], outcomes).find(e => e.item.id === requestId)
  return <section aria-label="Question for this application" className="space-y-3 rounded-xl border border-[var(--color-accent)]/30 bg-[var(--color-accent-soft)] p-4">
    <p className="text-sm font-medium text-[var(--color-text)]">This application needs your answer</p>
    {requests.isPending && <p role="status" className="text-sm text-[var(--color-text-muted)]">Loading the question…</p>}
    {requests.isError && <div role="alert" className="space-y-2 text-sm text-[var(--color-danger)]">
      <p>Could not load the question. Your draft is kept.</p>
      <Button variant="secondary" onClick={() => void requests.refetch()}>Try again</Button>
    </div>}
    {entry && <ApplicationInputItem item={entry.item} outcome={entry.outcome} receivedAt={requests.dataUpdatedAt} />}
    {!requests.isPending && !requests.isError && !entry && <p role="status" className="text-sm text-[var(--color-text-muted)]">This application no longer needs your answer. Check its result in Jobs.</p>}
  </section>
}
