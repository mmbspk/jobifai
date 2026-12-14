import { MessageCircleQuestion } from 'lucide-react'
import { useApplicationInputSummary } from '../../hooks/useApplicationInput'
import { applicationInputStore } from '../../state/applicationInputStore'
import { Button } from '../Button'
import { applicationsNeedAnswer } from '../../lib/applicationInput'

export function ApplicationInputBanner({ hidden = false }: { hidden?: boolean }) {
  const { total, waiting, intakePaused } = useApplicationInputSummary()
  if (hidden || total === 0) return null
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
