import { MessageCircleQuestion } from 'lucide-react'
import { useApplicationInputRequests, useApplicationInputSummary } from '../../hooks/useApplicationInput'
import { applicationInputStore } from '../../state/applicationInputStore'
import { Button } from '../Button'
import { applicationsNeedAnswer } from '../../lib/applicationInput'

function ReadyToRetryLink() {
  const requests = useApplicationInputRequests(true, false)
  const ready = requests.data?.items.filter(i => i.state === 'answered').length ?? 0
  if (!ready) return null
  return <div className="mb-5 text-sm">
    <button type="button" onClick={e => applicationInputStore.open(e.currentTarget)} className="inline-flex min-h-11 items-center text-[var(--color-accent)] hover:underline focus-visible:outline-2 focus-visible:outline-[var(--color-accent)]">
      {ready} {ready === 1 ? 'application' : 'applications'} ready to retry
    </button>
  </div>
}

export function ApplicationInputBanner({ hidden = false }: { hidden?: boolean }) {
  const { total, waiting, intakePaused, isSuccess } = useApplicationInputSummary()
  if (hidden) return null
  if (total === 0) return isSuccess ? <ReadyToRetryLink /> : null
  const detail = intakePaused
    ? 'New applications are paused until you answer or time runs out. They start again automatically.'
    : waiting > 0 ? 'Other applications continue in the meantime.' : 'These applications were set aside until you answer.'
  return <div className="mb-5 flex flex-col gap-3 rounded-lg border border-[var(--color-accent)]/30 bg-[var(--color-accent-soft)] px-4 py-3 text-sm sm:flex-row sm:items-center sm:justify-between">
    <div className="flex min-w-0 items-start gap-2">
      <MessageCircleQuestion size={16} aria-hidden className="mt-0.5 shrink-0 text-[var(--color-accent)]" />
      <div className="min-w-0">
        <p className="font-medium text-[var(--color-text)]">{applicationsNeedAnswer(total)}</p>
        <p className="text-xs text-[var(--color-text-muted)]">{detail}</p>
      </div>
    </div>
    <Button variant="secondary" className="shrink-0" onClick={e => applicationInputStore.open(e.currentTarget)}>View questions</Button>
  </div>
}

export function ApplicationInputHeaderButton() {
  const { total } = useApplicationInputSummary()
  if (total === 0) return null
  return <button type="button" onClick={e => applicationInputStore.open(e.currentTarget)}
    className="hidden h-9 items-center gap-1 rounded-full border border-[var(--color-accent)]/30 bg-[var(--color-accent-soft)] px-3 text-xs font-semibold text-[var(--color-accent)] hover:border-[var(--color-accent)] focus-visible:outline-2 focus-visible:outline-[var(--color-accent)] md:inline-flex">
    Answers needed · {total}
  </button>
}
