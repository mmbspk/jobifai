import { useEffect, useRef, useState } from 'react'
import { useIsMutating, useMutation, useQueryClient } from '@tanstack/react-query'
import { applicationInputApi } from '../../api/applicationInput'
import type { ApplicationInputRequest } from '../../types'
import { APPLICATION_INPUT_REQUESTS_KEY, APPLICATION_INPUT_SUMMARY_KEY, useCountdown, useOnline } from '../../hooks/useApplicationInput'
import { applicationInputStore, useApplicationInputDraft } from '../../state/applicationInputStore'
import { safeLink } from '../../lib/applicationInput'
import { OriginalAnswerControl } from '../settings/OriginalAnswerControl'
import { Button } from '../Button'

const targetId = (r: ApplicationInputRequest) => JSON.stringify([r.id, r.revision, r.jobs[0].job_id])
const jobName = (r: ApplicationInputRequest) => [r.jobs[0].title, r.jobs[0].employer].filter(Boolean).join(' at ') || 'Application'

export function GroupedQuestions({ items, userId, receivedAt, separate, report }: {
  items: ApplicationInputRequest[]
  userId: string
  receivedAt: number
  separate: () => void
  report: (result: string) => void
}) {
  const qc = useQueryClient()
  const online = useOnline()
  const first = items[0]
  const key = first.group!.key
  const draftKey = 'group:' + key
  const [draft, setDraft] = useApplicationInputDraft(userId, draftKey)
  const [remember, setRemember] = useState(false)
  const lock = useRef(false)
  const mutationKey = ['application-input-group', userId, key]
  const busy = useIsMutating({ mutationKey }) > 0
  const live = items.flatMap(r => r.live && r.seconds_left !== undefined ? [r.seconds_left] : [])
  const left = useCountdown(live.length ? Math.min(...live) : undefined, receivedAt)
  const expired = left === 0
  useEffect(() => {
    if (expired) void qc.invalidateQueries({ queryKey: APPLICATION_INPUT_REQUESTS_KEY })
  }, [expired, qc])

  // Freeze recipients when editing begins. Polling may add a job or replace
  // a revision, but cannot opt that new target into an answer in progress.
  const targets = draft?.targets ?? items.map(targetId)
  const render = (item: ApplicationInputRequest) => {
    const options = item.group?.options
    if (!options) return draft?.answer.trim() ?? ''
    return item.field?.options?.[options.indexOf(draft?.option ?? '')] ?? ''
  }
  const selected = items.filter(r => targets.includes(targetId(r)))
  const canRemember = selected.length === items.length && selected.every(r => r.group?.can_remember)
  const canSubmit = online && !busy && selected.length > 0 && selected.every(r => render(r))
  const save = useMutation({
    mutationKey,
    retry: false,
    networkMode: 'always',
    mutationFn: async () => {
      // Snapshot the preview, including its version and exact local label.
      const requests = selected.map(item => ({
        item, answer: render(item), group: { key, job_id: item.jobs[0].job_id, option: draft?.option, remember: canRemember && remember },
      }))
      const results = await Promise.allSettled(requests.map(({ item, answer, group }) =>
        applicationInputApi.answer(item.id, { answer, revision: item.revision, group })))
      return { requests, results }
    },
    onSuccess: ({ requests, results }) => {
      if (!applicationInputStore.isCurrentUser(userId)) return
      const failed: string[] = []
      results.forEach((result, i) => {
        const { item, answer } = requests[i]
        if (result.status === 'rejected') {
          failed.push(jobName(item))
          if (!applicationInputStore.draft(userId, item.id)) applicationInputStore.setDraft(userId, item.id, { answer })
          return
        }
        const updated = result.value
        applicationInputStore.setOutcome(userId, updated.live_at_answer
          ? { request: updated, kind: 'continuing', message: 'Answer saved. The application will continue once all its questions are answered.' }
          : { request: updated, kind: 'saved' })
      })
      applicationInputStore.clearDraft(userId, draftKey)
      const count = results.length - failed.length
      report('Saved ' + count + ' of ' + results.length + ' selected answers.' + (failed.length ? ' Check these applications before trying again. ' + failed.join(', ') : ''))
      for (const queryKey of [APPLICATION_INPUT_REQUESTS_KEY, APPLICATION_INPUT_SUMMARY_KEY, ['application-answer-reviews']]) void qc.invalidateQueries({ queryKey })
    },
    onSettled: () => { lock.current = false },
  })

  return <article className="space-y-3 rounded-xl border border-[var(--color-border)] bg-[var(--color-surface)] p-4">
    <h4 className="break-words font-semibold">{first.question}</h4>
    <p className="text-sm">{items.length} applications{first.country && ' · ' + first.country}
      {left !== null && <span className="font-medium text-[var(--color-warn)]"> · {expired ? 'Updating deadlines…' : 'Earliest deadline in ' + Math.floor(left / 60) + ':' + String(left % 60).padStart(2, '0')}</span>}
    </p>
    <form onSubmit={e => {
      e.preventDefault()
      if (!canSubmit || lock.current) return
      lock.current = true
      save.mutate()
    }}>
      <fieldset className="min-w-0 space-y-3" disabled={busy}>
        <OriginalAnswerControl field={first.field} label="Your answer" value={first.group?.options ? render(first) : draft?.answer ?? ''} onChange={answer => {
          setRemember(false)
          setDraft({ answer, targets, option: first.group?.options?.[first.field?.options?.indexOf(answer) ?? -1] })
        }} />
        <fieldset className="min-w-0 divide-y divide-[var(--color-border)] text-sm">
          <legend className="font-medium">Choose applications and review each answer</legend>
          {items.map(item => {
            const id = targetId(item)
            const checked = targets.includes(id)
            const href = safeLink(item.jobs[0].link)
            return <div key={id} className="break-words py-2">
              <label className="flex min-h-11 items-center gap-2 font-medium">
                <input type="checkbox" checked={checked} onChange={() => {
                  setRemember(false)
                  setDraft({ answer: draft?.answer ?? '', option: draft?.option, targets: checked ? targets.filter(t => t !== id) : [...targets, id] })
                }} />{jobName(item)}
              </label>
              <p>{item.question}</p>
              <p className="text-[var(--color-text-muted)]">{item.field?.type} · {checked ? render(item) || 'Awaiting your answer' : 'Excluded'}</p>
              <p className="text-xs">{item.live ? 'Waiting now' : 'Saved answers require a separate retry'}{href && <a href={href} target="_blank" rel="noopener noreferrer" className="ml-2 underline">View job</a>}</p>
            </div>
          })}
        </fieldset>
        {canRemember ? <label className="flex min-h-11 items-center gap-2 text-sm"><input type="checkbox" checked={remember} onChange={e => setRemember(e.target.checked)} />Remember this answer for equivalent questions from these employers</label>
          : <p className="text-xs">Only the selected applications will receive this answer.</p>}
        {!online && <p role="status">You are offline. Your draft is kept.</p>}
        <Button type="submit" size="lg" disabled={!canSubmit} loading={busy}>Save for selected applications ({selected.length})</Button>
        <Button type="button" size="lg" variant="ghost" onClick={separate}>Answer, defer or skip individually</Button>
      </fieldset>
    </form>
  </article>
}
