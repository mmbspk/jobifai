import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { questionMeaningsApi } from '../../api/question-meanings'
import type { MeaningState, QuestionMeaning } from '../../api/question-meanings'
import { Button } from '../Button'
import { SettingsField, SettingsSection } from '../settings/settings-ui'
import { inputClassName } from '../ui/input'

const stateLabels: Record<MeaningState, string> = {
  candidate: 'Waiting for confirmation',
  verified: 'In use',
  disputed: 'Disputed, not in use',
  retired: 'Retired, not in use',
}

// SQLite CURRENT_TIMESTAMP is UTC 'YYYY-MM-DD HH:MM:SS'.
function sqliteTime(value: string) {
  const date = new Date(value.replace(' ', 'T') + 'Z')
  return Number.isNaN(date.getTime()) ? value : date.toLocaleString()
}

function describe(m: QuestionMeaning) {
  if (!m.requirement.concept) return 'Waiting for a new verified reading'
  const qualifiers = Object.entries(m.requirement.qualifiers ?? {}).map(([k, v]) => k + ': ' + v).join(', ')
  return m.requirement.concept + (qualifiers ? ' (' + qualifiers + ')' : '') + (m.requirement.threshold?.number !== undefined ? ', at least ' + m.requirement.threshold.number + ' ' + (m.requirement.threshold.unit ?? '') : '')
}

const maxSamplePercent = 50

function SampleRateSetting() {
  const qc = useQueryClient()
  const settings = useQuery({ queryKey: ['admin-question-meaning-settings'], queryFn: questionMeaningsApi.settings })
  const [draft, setDraft] = useState<string | null>(null)
  const save = useMutation({
    mutationFn: questionMeaningsApi.saveSettings,
    onSuccess: data => { qc.setQueryData(['admin-question-meaning-settings'], data); setDraft(null) },
  })
  if (settings.isError) return <p role="alert">Could not load the check setting.</p>
  if (!settings.data) return null
  const value = draft ?? String(Math.round(settings.data.sample_rate * 1000) / 10)
  const percent = Number(value)
  const valid = value.trim() !== '' && Number.isFinite(percent) && percent >= 0 && percent <= maxSamplePercent
  return <div className="space-y-2">
    <SettingsField label="Answers checked again (%)">
      <input aria-label="Answers checked again (%)" className={inputClassName} type="number" min={0} max={maxSamplePercent} step={0.5} value={value} onChange={e => setDraft(e.target.value)} />
    </SettingsField>
    <p className="text-sm text-muted-foreground">This share of answers from shared meanings is checked again by the AI model and its verifier, so a wrong meaning can still be found and disputed. Each check uses one model request. Use 0 to {maxSamplePercent}. 0 turns the checks off. Changes apply to the next application.</p>
    {!valid ? <p role="alert">Enter a number from 0 to {maxSamplePercent}.</p> : null}
    <Button variant="primary" disabled={!valid || draft === null} loading={save.isPending} onClick={() => save.mutate({ sample_rate: percent / 100 })}>Save check setting</Button>
    {save.isError ? <p role="alert">Could not save the check setting.</p> : null}
  </div>
}

export function QuestionMeaningSettings() {
  const qc = useQueryClient()
  const [filter, setFilter] = useState<MeaningState | ''>('')
  const [retiring, setRetiring] = useState<string | null>(null)
  const [reason, setReason] = useState('')
  const meanings = useQuery({ queryKey: ['admin-question-meanings', filter], queryFn: () => questionMeaningsApi.list(filter || undefined) })
  const events = useQuery({ queryKey: ['admin-question-meaning-events'], queryFn: questionMeaningsApi.events })
  const refresh = () => {
    void qc.invalidateQueries({ queryKey: ['admin-question-meanings'] })
    void qc.invalidateQueries({ queryKey: ['admin-question-meaning-events'] })
  }
  const retire = useMutation({ mutationFn: questionMeaningsApi.retire, onSuccess: () => { setRetiring(null); setReason(''); refresh() } })
  const reset = useMutation({ mutationFn: questionMeaningsApi.reset, onSuccess: refresh })
  const approve = useMutation({ mutationFn: questionMeaningsApi.approve, onSuccess: refresh })
  return <SettingsSection title="Shared question meanings">
    <p className="text-sm text-muted-foreground">Question meanings learned from independently verified answers and shared across accounts. They hold question wording and interpretation only, never anyone's answers. A meaning is used after two accounts confirm it, or once an admin confirms or approves it. Retire a wrong meaning to stop using it immediately. Clearing its reading lets the next verified reading replace it.</p>
    <SampleRateSetting />
    <SettingsField label="Show">
      <select aria-label="Meaning state filter" className={inputClassName} value={filter} onChange={e => setFilter(e.target.value as MeaningState | '')}>
        <option value="">All meanings</option>
        {(Object.keys(stateLabels) as MeaningState[]).map(s => <option key={s} value={s}>{stateLabels[s]}</option>)}
      </select>
    </SettingsField>
    {meanings.isError ? <p role="alert">Could not load question meanings.</p> : meanings.data?.meanings.length ? <ul className="space-y-3">
      {meanings.data.meanings.map(m => <li key={m.signature} className="space-y-2 border-b pb-3 text-sm">
        <p className="font-medium">{m.shape.text}</p>
        {m.shape.options?.length ? <p className="text-muted-foreground">Choices: {m.shape.options.join(', ')}</p> : null}
        <p>{describe(m)}</p>
        <p className="text-muted-foreground">{stateLabels[m.state]}{m.state_reason ? '. ' + m.state_reason : ''} · {m.confirmations} confirmations · seen by {m.users} accounts, {m.sightings} times · {m.rejections} form rejections · version {m.version}</p>
        {retiring === m.signature ? <div className="space-y-2">
          <SettingsField label="Reason for retiring"><input aria-label="Reason for retiring" className={inputClassName} value={reason} maxLength={500} onChange={e => setReason(e.target.value)} /></SettingsField>
          <div className="flex gap-2">
            <Button variant="primary" disabled={!reason.trim()} loading={retire.isPending} onClick={() => retire.mutate({ signature: m.signature, reason: reason.trim() })}>Retire meaning</Button>
            <Button variant="secondary" onClick={() => { setRetiring(null); setReason('') }}>Cancel</Button>
          </div>
        </div> : <div className="flex gap-2">
          {m.state === 'candidate' && m.requirement?.concept ? <Button variant="primary" disabled={approve.isPending} onClick={() => approve.mutate(m.signature)}>Approve</Button> : null}
          {m.state !== 'retired' ? <Button variant="secondary" onClick={() => { setRetiring(m.signature); setReason('') }}>Retire</Button> : null}
          {m.state === 'retired' || m.state === 'disputed' ? <Button variant="secondary" disabled={reset.isPending} onClick={() => reset.mutate(m.signature)}>Clear reading and re-learn</Button> : null}
        </div>}
      </li>)}
    </ul> : <p className="text-sm text-muted-foreground">No shared meanings yet. Verified answers add them here.</p>}
    {retire.isError ? <p role="alert">Could not retire this meaning.</p> : null}
    {reset.isError ? <p role="alert">Could not reset this meaning.</p> : null}
    {approve.isError ? <p role="alert">Could not approve this meaning.</p> : null}
    <details>
      <summary className="cursor-pointer text-sm font-medium">Recent changes</summary>
      <div className="mt-3 space-y-1 text-sm">
        {events.isError ? <p role="alert">Could not load recent changes.</p> : events.data?.events.length ? events.data.events.slice(0, 20).map(e => <p key={e.id}>{sqliteTime(e.created_at)} · {e.kind}{e.reason ? ': ' + e.reason : ''}{e.actor_email ? ' (by ' + e.actor_email + ')' : ''}</p>) : <p className="text-muted-foreground">No changes yet.</p>}
      </div>
    </details>
  </SettingsSection>
}
