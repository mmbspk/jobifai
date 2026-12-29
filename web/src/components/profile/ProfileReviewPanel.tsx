import { ApiError } from '../../api/client'
import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { settingsApi, type ProfileReviewItem, type ProfileReviewResponse } from '../../api/settings'

import type { ResumeProfile } from '../../types'
import { reviewedDraft } from './reviewedDraft'

const ANSWER_LABELS: Record<string, string> = {
  qualitative: 'Describe the result',
  exact_number: 'Exact number',
  approximate_number: 'Approximate number',
  team_attribution: 'Team result',
  confidential: 'Confidential (describe what you can share)',
}
const KEY = ['settings-resume-review']

function draftAction(item: ProfileReviewItem): string {
  switch (item.kind) {
    case 'vague_responsibility': return 'Replace bullet'
    case 'partial_dates': return 'Update dates'
    case 'missing_institution': return 'Add institution'
    case 'missing_completion': return 'Add completion date'
    case 'missing_credential_date': return 'Add credential date'
    case 'missing_issuer': return 'Add credential issuer'
    default: return 'Add location'
  }
}

function PromptCard({ item, onSave, onWithdraw, busy, onDraft }: {
  onDraft?: () => void
  item: ProfileReviewItem
  onSave: (r: ProfileReviewResponse) => void
  onWithdraw: () => void
  busy: boolean
}) {
  const kinds = (item.answer_kinds ?? []).filter(k => k in ANSWER_LABELS)
  const [kind, setKind] = useState(item.response?.answer_kind ?? kinds[0] ?? '')
  const [text, setText] = useState(item.response?.text ?? '')
  const [editing, setEditing] = useState(!item.response)
  const inputId = `review-${item.id}`
  const resolved = item.response && !editing
  const privateNote = item.response?.answer_kind === 'confidential'

  return (
    <li className="rounded-[var(--radius-md)] border border-[var(--color-border)] p-3 text-sm">
      <p className="text-[var(--color-text)]">{item.question}</p>
      <p className="mt-1 text-xs text-[var(--color-text-dim)]">{item.source} · Used for: {item.intended_use}</p>
      {!resolved && (item.confirmed_statements?.length ?? 0) > 0 && (
        <div className="mt-2 text-xs text-[var(--color-text-dim)]">
          <p>You already confirmed this about the same employer. Reuse it only if it applies:</p>
          <ul className="mt-1 list-disc pl-4">
            {item.confirmed_statements!.map(s => (
              <li key={s}>
                <q>{s}</q>{' '}
                <button type="button" className="min-h-11 underline" onClick={() => setText(s)}>Use as my answer</button>
              </li>
            ))}
          </ul>
        </div>
      )}
      {resolved ? (
        <div className="mt-2 flex flex-wrap items-center gap-3 text-xs">
          <span>
            {privateNote ? 'Confidential note saved. Choose Edit to view it.' : item.response!.status === 'answered' ? <>Your answer: <q>{item.response!.text}</q></> : item.response!.status === 'skipped' ? 'Skipped' : "Marked as unknown"}
          </span>
          {item.kind === 'vague_responsibility' && !item.original_line && item.response?.status === 'answered' && <span>Check the current bullet and save your answer again before copying it into your CV.</span>}
          {item.kind === 'partial_dates' && !item.original_value && item.response?.status === 'answered' && <span>Profile dates changed; save a new answer before copying it into your CV.</span>}
          {onDraft && !privateNote && <button type="button" disabled={busy} className="min-h-11 underline" onClick={onDraft}>
            {draftAction(item)} in CV draft for documents and Q&A (review before saving)
          </button>}
          <button type="button" className="min-h-11 underline" onClick={() => setEditing(true)}>Edit</button>
          <button type="button" className="min-h-11 underline" disabled={busy} onClick={onWithdraw}>Withdraw</button>
        </div>
      ) : (
        <div className="mt-2 space-y-2">
          {kinds.length > 0 && (
            <div>
              <label htmlFor={`${inputId}-kind`} className="block text-xs text-[var(--color-text-dim)]">Type of answer</label>
              <select id={`${inputId}-kind`} value={kind} onChange={e => setKind(e.target.value)} className="mt-1 min-h-11 w-full rounded border border-[var(--color-border)] bg-transparent px-2">
                {kinds.map(k => <option key={k} value={k}>{ANSWER_LABELS[k]}</option>)}
              </select>
            </div>
          )}
          <div>
            <label htmlFor={inputId} className="block text-xs text-[var(--color-text-dim)]">Your answer</label>
            <textarea id={inputId} value={text} maxLength={1000} onChange={e => setText(e.target.value)} rows={2} className="mt-1 w-full rounded border border-[var(--color-border)] bg-transparent px-2 py-1" />
          </div>
          {kind === 'confidential' ? <p role="status" className="text-xs text-[var(--color-text-dim)]">This note stays in profile review. It cannot be copied into a CV draft. Omit names and sensitive details.</p> : text.trim() && <p className="text-xs text-[var(--color-text-dim)]">Will be saved with your profile notes as: <q>{text.trim()}</q>. Your profile and application settings are not changed.</p>}
          <div className="flex flex-wrap gap-2">
            <button type="button" className="min-h-11 rounded border border-[var(--color-border)] px-3" disabled={busy || !text.trim()} onClick={() => { onSave({ status: 'answered', answer_kind: kinds.length ? kind : undefined, text: text.trim() }); setEditing(false) }}>Save answer</button>
            <button type="button" className="min-h-11 rounded border border-[var(--color-border)] px-3" disabled={busy} onClick={() => onSave({ status: 'skipped' })}>Skip</button>
            <button type="button" className="min-h-11 rounded border border-[var(--color-border)] px-3" disabled={busy} onClick={() => onSave({ status: 'unknown' })}>I don't know</button>
            {item.response && <button type="button" className="min-h-11 px-3 underline" onClick={() => {
              setText(item.response?.text ?? '')
              setKind(item.response?.answer_kind ?? kinds[0] ?? '')
              setEditing(false)
            }}>Cancel</button>}
          </div>
        </div>
      )}
    </li>
  )
}

// Optional suggestions only: nothing here is required to apply, and answers
// never change the profile or application permissions.
export function ProfileReviewPanel({ profile, onDraft }: { profile?: ResumeProfile; onDraft?: (p: ResumeProfile) => void }) {
  const qc = useQueryClient()
  const { data } = useQuery({ queryKey: KEY, queryFn: settingsApi.resume.review })
  const save = useMutation({
    mutationFn: ({ id, r }: { id: string; r: ProfileReviewResponse }) => settingsApi.resume.respondToReview(id, r),
    onSuccess: () => qc.invalidateQueries({ queryKey: KEY }),
    onError: error => {
      if (error instanceof ApiError && error.status === 409) return qc.invalidateQueries({ queryKey: KEY })
    },
  })
  const withdraw = useMutation({
    mutationFn: (id: string) => settingsApi.resume.withdrawReview(id),
    onSuccess: () => qc.invalidateQueries({ queryKey: KEY }),
  })
  const open = data?.prompts ?? []
  const resolved = data?.resolved ?? []
  if (open.length + resolved.length === 0) return null
  const busy = save.isPending || withdraw.isPending
  return (
    <section aria-labelledby="profile-review-heading" className="rounded-[var(--radius-lg)] border border-[var(--color-border)] bg-[var(--color-surface)] p-4 shadow-[var(--shadow-sm)]">
      <h2 id="profile-review-heading" className="text-sm font-medium text-[var(--color-text)]">Strengthen your profile (optional)</h2>
      <p className="mt-1 text-xs text-[var(--color-text-dim)]">
        {open.length} {open.length === 1 ? 'suggestion' : 'suggestions'} open. You can apply without answering any of them.
      </p>
      {(save.isError || withdraw.isError) && <p role="alert" className="mt-2 text-xs text-red-400">{save.error instanceof ApiError && save.error.status === 409 ? 'Your profile changed. Review the updated question before saving again.' : 'Could not save. Try again.'}</p>}
      <ul className="mt-3 space-y-2">
        {[...open, ...resolved].map(item => {
          const next = profile && onDraft && reviewedDraft(profile, item)
          return <PromptCard key={`${item.id}:${item.source_revision}:${item.response?.status ?? 'open'}:${item.response?.updated_at ?? ''}`} item={item} busy={busy} onDraft={next && onDraft ? () => onDraft(next) : undefined}
            onSave={r => save.mutate({ id: item.id, r: { ...r, source_revision: item.source_revision } })} onWithdraw={() => withdraw.mutate(item.id)} />
        })}
      </ul>
    </section>
  )
}
