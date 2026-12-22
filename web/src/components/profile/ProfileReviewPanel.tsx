import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { settingsApi, type ProfileReviewItem, type ProfileReviewResponse } from '../../api/settings'

import type { ResumeProfile } from '../../types'

const ANSWER_LABELS: Record<string, string> = {
  qualitative: 'Describe the result',
  exact_number: 'Exact number',
  approximate_number: 'Approximate number',
  team_attribution: 'Team result',
  confidential: 'Confidential (describe what you can share)',
}
const KEY = ['settings-resume-review']

// Only the user can promote a reviewed answer into the existing profile editor.
// Its normal revision check and fact projection run when the profile is saved.
export function reviewedDraft(profile: ResumeProfile, item: ProfileReviewItem): ResumeProfile | null {
  const answer = item.response
  if (answer?.status !== 'answered' || !answer.text?.trim() || answer.answer_kind === 'confidential') return null
  const text = answer.text.trim()
  const roles = profile.experience_details ?? []
  const schools = profile.education_details ?? []
  if (!item.record_id) return null
  if (item.section === 'education' && item.kind === 'missing_location') {
    const matches = schools.filter(s => s.id === item.record_id)
    if (matches.length !== 1 || matches[0].location || matches[0].institution !== item.label) return null
    return { ...profile, education_details: schools.map(s => s === matches[0] ? { ...s, location: text } : s) }
  }
  const matches = roles.filter(r => r.id === item.record_id)
  if (item.section !== 'experience' || matches.length !== 1) return null
  const role = matches[0]
  if ([role.position, role.company].filter(Boolean).join(' at ') !== item.label) return null
  let updated = { ...role }
  if (item.kind === 'missing_location' && !role.location) updated.location = text
  else {
    const match = /^key_responsibilities\/(\d+)$/.exec(item.field)
    if (item.kind !== 'vague_responsibility' || !match || !item.original_line || !answer.answer_kind || !item.answer_kinds?.includes(answer.answer_kind)) return null
    const index = Number(match[1])
    const lines = role.key_responsibilities ?? []
    if (lines[index] !== item.original_line || lines.includes(text)) return null
    updated = { ...role, key_responsibilities: lines.map((line, i) => i === index ? text : line) }
  }
  return { ...profile, experience_details: roles.map(r => r === role ? updated : r) }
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
            {item.response!.status === 'answered' ? <>Your answer: <q>{item.response!.text}</q></> : item.response!.status === 'skipped' ? 'Skipped' : "Marked as unknown"}
          </span>
          {onDraft && <button type="button" disabled={busy} className="min-h-11 underline" onClick={onDraft}>
            {item.original_line ? 'Replace bullet' : 'Add location'} in CV draft for documents and Q&A (review before saving)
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
          {text.trim() && <p className="text-xs text-[var(--color-text-dim)]">Will be saved with your profile notes as: <q>{text.trim()}</q>. Your profile and application settings are not changed.</p>}
          <div className="flex flex-wrap gap-2">
            <button type="button" className="min-h-11 rounded border border-[var(--color-border)] px-3" disabled={busy || !text.trim()} onClick={() => { onSave({ status: 'answered', answer_kind: kinds.length ? kind : undefined, text: text.trim() }); setEditing(false) }}>Save answer</button>
            <button type="button" className="min-h-11 rounded border border-[var(--color-border)] px-3" disabled={busy} onClick={() => onSave({ status: 'skipped' })}>Skip</button>
            <button type="button" className="min-h-11 rounded border border-[var(--color-border)] px-3" disabled={busy} onClick={() => onSave({ status: 'unknown' })}>I don't know</button>
            {item.response && <button type="button" className="min-h-11 px-3 underline" onClick={() => setEditing(false)}>Cancel</button>}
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
      {(save.isError || withdraw.isError) && <p role="alert" className="mt-2 text-xs text-red-400">Could not save. Try again.</p>}
      <ul className="mt-3 space-y-2">
        {[...open, ...resolved].map(item => {
          const next = profile && onDraft && reviewedDraft(profile, item)
          return <PromptCard key={item.id} item={item} busy={busy} onDraft={next && onDraft ? () => onDraft(next) : undefined}
            onSave={r => save.mutate({ id: item.id, r })} onWithdraw={() => withdraw.mutate(item.id)} />
        })}
      </ul>
    </section>
  )
}
