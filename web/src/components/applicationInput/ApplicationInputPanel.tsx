import { useEffect, useLayoutEffect, useRef } from 'react'
import * as Dialog from '@radix-ui/react-dialog'
import { useQueryClient } from '@tanstack/react-query'
import { Check, X } from 'lucide-react'
import { useAuth } from '../../contexts/AuthContext'
import { APPLICATION_INPUT_REQUESTS_KEY, useApplicationInputRequests, useApplicationInputSummary } from '../../hooks/useApplicationInput'
import { applicationInputStore, mergeApplicationInput, useApplicationInputOutcomes, useApplicationInputPanelOpen, type ApplicationInputEntry } from '../../state/applicationInputStore'
import { Button } from '../Button'
import { ApplicationInputItem } from './ApplicationInputItem'
import { inputGroup } from '../../lib/applicationInput'

function QueueSection({ title, entries, receivedAt }: { title: string; entries: ApplicationInputEntry[]; receivedAt: number }) {
  if (!entries.length) return null
  return <section aria-label={title} className="space-y-3">
    <h3 className="text-xs font-semibold uppercase tracking-wide text-[var(--color-text-dim)]">{title} · {entries.length}</h3>
    {entries.map(e => <ApplicationInputItem key={e.item.id} item={e.item} outcome={e.outcome} receivedAt={receivedAt} headingLevel={4} />)}
  </section>
}

export function ApplicationInputQueue() {
  const { user } = useAuth()
  const summary = useApplicationInputSummary()
  // Once the feature reports itself unavailable, the list stops polling too.
  const requests = useApplicationInputRequests(!summary.unavailable)
  const qc = useQueryClient()
  const outcomes = useApplicationInputOutcomes(user?.id ?? '')

  // Counts changing means the list is out of date; refetch it once instead of polling faster.
  const counts = summary.data ? `${summary.waiting}:${summary.deferred}` : ''
  const lastCounts = useRef(counts)
  useEffect(() => {
    if (counts && lastCounts.current && counts !== lastCounts.current) void qc.invalidateQueries({ queryKey: APPLICATION_INPUT_REQUESTS_KEY })
    lastCounts.current = counts
  }, [counts, qc])

  if (summary.unavailable) return <div role="alert" className="space-y-2 py-10 text-center">
    <p className="font-semibold">Questions are not available right now</p>
    <p className="text-sm text-[var(--color-text-dim)]">Jobifai cannot load application questions at the moment. Your drafts are kept on this device. Try again later.</p>
  </div>
  if (requests.isPending) return <p role="status" className="text-sm text-[var(--color-text-muted)]">Loading questions…</p>
  const entries = mergeApplicationInput(requests.data?.items ?? [], outcomes)
  const waiting = entries.filter(e => inputGroup(e) === 'waiting')
  const later = entries.filter(e => inputGroup(e) === 'later')
  const ready = entries.filter(e => inputGroup(e) === 'ready')
  return <div className="space-y-6">
    {requests.isError && <div role="alert" className="space-y-2 rounded-lg border border-[var(--color-danger)]/30 p-3 text-sm text-[var(--color-danger)]">
      <p>Could not load your questions. Your drafts are kept.</p>
      <Button variant="secondary" onClick={() => void requests.refetch()}>Try again</Button>
    </div>}
    {summary.intakePaused && <p className="rounded-lg bg-[var(--color-warn-soft)] p-3 text-sm text-[var(--color-warn)]">New applications are paused until you answer or time runs out. They start again automatically.</p>}
    {!requests.isError && entries.length === 0 && <div className="space-y-2 py-10 text-center">
      <Check size={24} aria-hidden className="mx-auto text-[var(--color-accent)]" />
      <p className="font-semibold">No questions need your answer</p>
      <p className="text-sm text-[var(--color-text-dim)]">New questions appear here when an application needs you.</p>
    </div>}
    <QueueSection title="Waiting now" entries={waiting} receivedAt={requests.dataUpdatedAt} />
    <QueueSection title="Answer later" entries={later} receivedAt={requests.dataUpdatedAt} />
    <QueueSection title="Ready to retry" entries={ready} receivedAt={requests.dataUpdatedAt} />
  </div>
}

export function ApplicationInputPanel() {
  const { user } = useAuth()
  const open = useApplicationInputPanelOpen()
  useLayoutEffect(() => { applicationInputStore.setUser(user?.id ?? null) }, [user?.id])
  const close = () => {
    applicationInputStore.close()
    if (user) applicationInputStore.clearFinishedOutcomes(user.id)
  }
  return <Dialog.Root open={open} onOpenChange={next => { if (!next) close() }}>
    <Dialog.Portal>
      <Dialog.Overlay className="fixed inset-0 z-50 bg-black/40" />
      <Dialog.Content
        onCloseAutoFocus={e => {
          const opener = applicationInputStore.takeOpener()
          if (opener) { e.preventDefault(); opener.focus() }
        }}
        className="fixed inset-0 z-50 flex flex-col bg-[var(--color-surface)] text-[var(--color-text)] shadow-[var(--shadow-popover)] focus:outline-none md:left-auto md:w-[min(480px,100vw)] md:border-l md:border-[var(--color-border)]"
        style={{ paddingTop: 'env(safe-area-inset-top)' }}
      >
        <div className="flex items-start justify-between gap-3 border-b border-[var(--color-border-subtle)] px-4 py-3 sm:px-5">
          <div className="min-w-0">
            <Dialog.Title className="text-base font-semibold">Questions for your applications</Dialog.Title>
            <Dialog.Description className="mt-1 text-sm text-[var(--color-text-dim)]">Answer what is needed to continue. Closing keeps your drafts.</Dialog.Description>
          </div>
          <Dialog.Close aria-label="Close questions" className="flex h-11 w-11 shrink-0 items-center justify-center rounded-md text-[var(--color-text-dim)] hover:bg-[var(--color-surface-2)] hover:text-[var(--color-text)] focus-visible:outline-2 focus-visible:outline-[var(--color-accent)]">
            <X size={18} />
          </Dialog.Close>
        </div>
        <div className="flex-1 overflow-y-auto overscroll-contain px-4 py-4 sm:px-5" style={{ paddingBottom: 'max(1rem, env(safe-area-inset-bottom))' }}>
          {open && <ApplicationInputQueue />}
        </div>
      </Dialog.Content>
    </Dialog.Portal>
  </Dialog.Root>
}
