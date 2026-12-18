import { useId } from 'react'
import type { AnswerMeaningConfirmation } from '../../api/settings'

const methods = [['identity_document', 'Government-issued ID'], ['facial_biometrics', 'Facial or biometric verification'], ['background_check', 'Background checks'], ['reference_check', 'Reference checks']]
const inputClass = 'w-full rounded-lg border border-[var(--color-border)] bg-[var(--color-bg)] p-2 text-sm'

export function AnswerMeaningControl({ value, onChange, employer, country, applicationInput = false, original }: { original?: AnswerMeaningConfirmation; value: AnswerMeaningConfirmation; onChange: (v: AnswerMeaningConfirmation) => void; employer?: string; country?: string; applicationInput?: boolean }) {
  const id = useId()
  const change = (patch: Partial<typeof value.meaning>) => onChange({ ...value, meaning: { ...value.meaning, ...patch } })
  if (value.meaning.policy_version) return <fieldset className="space-y-3 text-sm">
    <legend>Saved permission</legend>
    <label className="block">Where to reuse it<select className={inputClass} value={value.meaning.worldwide ? 'worldwide' : value.scope} onChange={e => {
      const worldwide = e.target.value === 'worldwide'
      onChange({ ...value, scope: worldwide ? 'equivalent' : e.target.value as typeof value.scope, meaning: { ...value.meaning, worldwide: worldwide || undefined } })
    }}>
      <option value="question">Only this application</option>
      {original?.scope !== 'question' && <option value="employer" disabled={!employer}>Only {employer || 'this employer'}</option>}
      {original?.scope === 'equivalent' && <option value="equivalent">All future applications{country ? ' in ' + country : ''}</option>}
      {original?.meaning.worldwide && <option value="worldwide">All future applications worldwide</option>}
    </select></label>
    <label className="block">Valid until<input type="date" className={inputClass} required={!!original?.meaning.valid_until} max={original?.meaning.valid_until} value={value.meaning.valid_until || ''} onChange={e => change({ valid_until: e.target.value })} /></label>
  </fieldset>
  return <fieldset className="space-y-3 rounded-lg border border-[var(--color-border)] p-3">
    <legend className="px-1 text-sm font-medium">Information to remember</legend>
    <label className="block space-y-1 text-sm" htmlFor={id + '-scope'}><span>Where to reuse it</span><select id={id + '-scope'} className={inputClass} value={value.scope} onChange={e => onChange({ ...value, scope: e.target.value as typeof value.scope })}><option value="question">This question in this application</option><option value="employer" disabled={!employer}>Equivalent questions from {employer || 'this employer'}</option><option value="equivalent">Equivalent questions across applications</option></select></label>
    {country && <p className="text-xs text-[var(--color-text-dim)]">Country: {country}</p>}
    {(!applicationInput || value.scope !== 'question') && <>
      <label className="block space-y-1 text-sm" htmlFor={id + '-statement'}><span>What this answer means</span><textarea id={id + '-statement'} className={inputClass} required maxLength={2000} value={value.meaning.statement} onChange={e => change({ statement: e.target.value })} /></label>
      <label className="block space-y-1 text-sm" htmlFor={id + '-kind'}><span>Information type</span><select id={id + '-kind'} className={inputClass} value={value.meaning.kind} onChange={e => change({ kind: e.target.value as typeof value.meaning.kind, decision: undefined, methods: undefined })}><option value="fact">Fact or preference</option><option value="verification_consent">Permission for hiring verification</option></select></label>
      {value.meaning.kind === 'verification_consent' && <>
        <label className="block space-y-1 text-sm" htmlFor={id + '-decision'}><span>Your verification decision</span><select id={id + '-decision'} className={inputClass} required value={value.meaning.decision || ''} onChange={e => change({ decision: e.target.value as 'allow' | 'decline' })}><option value="">Choose your decision</option><option value="allow">I allow these verification methods</option><option value="decline">I decline this combination of methods</option></select></label>
        <fieldset className="space-y-1"><legend className="mb-1 text-sm">Methods you explicitly mean</legend>{methods.map(([key, label]) => <label key={key} className="flex min-h-11 items-center gap-2 text-sm"><input type="checkbox" checked={value.meaning.methods?.includes(key) || false} onChange={e => change({ methods: e.target.checked ? [...(value.meaning.methods || []), key] : value.meaning.methods?.filter(m => m !== key) })} />{label}</label>)}</fieldset>
        <p className="text-xs text-[var(--color-text-dim)]">Select only methods you approve or decline. Declining a combination does not decline each method separately. Permission for a check does not answer questions about your history or eligibility.</p>
      </>}
      <label className="block space-y-1 text-sm" htmlFor={id + '-conditions'}><span>Conditions, purpose or recipient</span><textarea id={id + '-conditions'} className={inputClass} maxLength={2000} value={value.meaning.conditions || ''} onChange={e => change({ conditions: e.target.value })} /></label>
      <label className="block space-y-1 text-sm" htmlFor={id + '-until'}><span>Valid until (optional)</span><input id={id + '-until'} type="date" className={inputClass} value={value.meaning.valid_until || ''} onChange={e => change({ valid_until: e.target.value })} /></label>
      <p className="text-xs text-[var(--color-text-dim)]">Reuse requires the same meaning and conditions. A different method, purpose or set of terms may need your answer again.</p>
    </>}
  </fieldset>
}
