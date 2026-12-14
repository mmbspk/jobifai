import type { ApplicationAnswerField } from '../../api/settings'
import { useId } from 'react'

const controlClass = 'w-full min-h-11 rounded-lg border border-[var(--color-border)] bg-[var(--color-surface-2)] px-3 py-2 text-base sm:text-sm text-[var(--color-text)] outline-none focus:border-[var(--color-accent)]'

// Matches the existing runtime's CSV checkbox contract, including quoted commas.
function checkboxAnswers(value: string, options: string[]): string[] {
  if (options.includes(value)) return [value]
  const selected: string[] = []
  let item = '', quoted = false
  for (let i = 0; i < value.length; i++) {
    const ch = value[i]
    if (ch === '"') {
      if (quoted && value[i + 1] === '"') { item += '"'; i++ }
      else quoted = !quoted
    } else if (ch === ',' && !quoted) { selected.push(item.trim()); item = '' }
    else item += ch
  }
  if (item.trim()) selected.push(item.trim())
  return selected
}

function checkboxValue(labels: string[]): string {
  if (labels.length === 1) return labels[0]
  return labels.map(label => /[",\n]/.test(label) ? '"' + label.replaceAll('"', '""') + '"' : label).join(',')
}

export function OriginalAnswerControl({ field, value, onChange, label = 'Answer for future use' }: { field?: ApplicationAnswerField; value: string; onChange: (value: string) => void; label?: string }) {
  const groupId = useId()
  const choices = field?.options ?? []
  const complete = field?.version === 1 && !field.truncated
  const choiceControl = field?.type === 'select' || field?.type === 'radio' || field?.type === 'checkbox'
  const staleDraft = choiceControl && value && (field?.type === 'checkbox'
    ? checkboxAnswers(value, choices).some(label => !choices.includes(label)) : !choices.includes(value))
  const limits = { maxLength: field?.max_chars || 2000, min: field?.min_value || undefined, max: field?.max_value || undefined, step: field?.step_value || undefined, pattern: field?.pattern || undefined }
  const supported = ['text', 'textarea', 'date', 'number', 'select', 'radio', 'checkbox'].includes(field?.type ?? '')
  if (field && (!complete || !supported || choiceControl && choices.length === 0)) return <div role="alert" className="text-sm text-[var(--color-text-dim)]">The original control is incomplete or unsupported. Refresh the application form before confirming. Your draft is preserved: {value || 'No answer entered'}.</div>
  return <div className="space-y-2">
    {field?.group && <p className="text-xs text-[var(--color-text-dim)]">{field.group}</p>}
    {field?.help_text && <p className="text-sm text-[var(--color-text-dim)]">{field.help_text}</p>}
    {staleDraft && <p role="status" className="text-sm text-[var(--color-warn)]">Draft answer: {value}. Choose an original option to confirm.</p>}
    {field?.type === 'select' ? <label className="block text-xs text-[var(--color-text-dim)]">{label}<select className={controlClass} value={choices.includes(value) ? value : ''} onChange={e => onChange(e.target.value)}><option value="">Choose an answer</option>{choices.map((label, i) => <option key={i} value={label}>{label}</option>)}</select></label>
      : field?.type === 'radio' || field?.type === 'checkbox' ? <fieldset className="space-y-2"><legend className="text-xs text-[var(--color-text-dim)]">{label}</legend>{choices.map((label, i) => <label key={i} className="flex min-h-11 items-center gap-2 text-sm"><input type={field.type} name={groupId} checked={field.type === 'radio' ? value === label : checkboxAnswers(value, choices).includes(label)} onChange={e => { if (field.type === 'radio') onChange(label); else { const selected = new Set(checkboxAnswers(value, choices)); if (e.target.checked) selected.add(label); else selected.delete(label); onChange(checkboxValue(choices.filter(option => selected.has(option)))) } }} />{label}</label>)}</fieldset>
      : <label className="block text-xs text-[var(--color-text-dim)]">{label}{field?.type === 'textarea' || !field ? <textarea className={controlClass} rows={3} value={value} onChange={e => onChange(e.target.value)} maxLength={limits.maxLength} /> : <input className={controlClass} type={field.type === 'number' ? 'number' : ['date', 'email', 'tel', 'url', 'search'].includes(field.input_type ?? field.type) ? field.input_type ?? field.type : 'text'} value={value} onChange={e => onChange(e.target.value)} {...limits} />}</label>}
    {!field && <p className="text-xs text-[var(--color-text-dim)]">The original control is unavailable for this older review. Its saved answer will still be checked before confirmation.</p>}
  </div>
}
