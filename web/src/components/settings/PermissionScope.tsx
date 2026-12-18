import type { AnswerMeaningConfirmation } from '../../api/settings'
import { permissionSummary } from '../../lib/applicationInput'

type Scope = AnswerMeaningConfirmation['scope']

export function PermissionScope({ instruction, scope, worldwide, onChange, employer, country, linked }: {
  instruction: AnswerMeaningConfirmation
  scope: Scope
  worldwide?: boolean
  onChange: (scope: Scope, worldwide?: boolean) => void
  employer?: string
  country?: string
  linked?: boolean
}) {
  const privacy = instruction.meaning.kind === 'privacy_consent'
  return <div className="space-y-2 text-sm">
    <p>{permissionSummary(instruction)}</p>
    <label className="block">Where to use this decision
      <select className="mt-1 block min-h-11 w-full rounded-lg border border-[var(--color-border)] bg-[var(--color-bg)] px-2" value={worldwide ? 'worldwide' : scope} onChange={e => e.target.value === 'worldwide' ? onChange('equivalent', true) : onChange(e.target.value as Scope)}>
        <option value="question">{linked ? 'Only the listed applications' : 'Only this application'}</option>
        <option value="employer" disabled={!employer}>Only {employer || 'this employer'}</option>
        <option value="equivalent">All future applications{country ? ' in ' + country : ''}</option>
        {country && (privacy || ['reference_check', 'background_check'].includes(instruction.meaning.methods?.[0] ?? '')) && <option value="worldwide">All future applications worldwide</option>}
      </select>
    </label>
    {scope !== 'question' && <p className="text-xs text-[var(--color-text-muted)]">
      {privacy ? 'Only the recruitment terms shown above qualify. Changes, extra uses or missing text will require your decision.' : 'Only the same hiring check qualifies. Other methods and additional conditions require your decision.'}
      {worldwide ? ' Applies to all employers in every country.' : country && ' Applies only in ' + country + '.'} Change or revoke this decision in Settings.
    </p>}
  </div>
}
