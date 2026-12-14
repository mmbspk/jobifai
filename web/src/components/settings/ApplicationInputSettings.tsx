import { SettingsField, SettingsSelect } from './settings-ui'
import type { ApplicationInputSettings } from '../../types'
import { MAX_WAITING, RESPONSE_MINUTES } from '../../lib/applicationInput'


export function ApplicationInputSettingsFields({ value, onChange, disabled }: { value: ApplicationInputSettings; onChange: (v: ApplicationInputSettings) => void; disabled?: boolean }) {
  return <div id="application-questions" className="space-y-4">
    <SettingsField label="Time to answer a question" sub="How long an open application waits for your answer before it is set aside for later">
      <SettingsSelect aria-label="Time to answer a question" value={value.response_minutes} disabled={disabled} onChange={e => onChange({ ...value, response_minutes: Number(e.target.value) })}>
        {RESPONSE_MINUTES.map(m => <option key={m} value={m}>{m} minutes</option>)}
      </SettingsSelect>
    </SettingsField>
    <SettingsField label="Applications waiting at once" sub="When this many are waiting for you, new applications pause and start again after you answer">
      <SettingsSelect aria-label="Applications waiting at once" value={value.max_waiting} disabled={disabled} onChange={e => onChange({ ...value, max_waiting: Number(e.target.value) })}>
        {MAX_WAITING.map(n => <option key={n} value={n}>{n} {n === 1 ? 'application' : 'applications'}</option>)}
      </SettingsSelect>
    </SettingsField>
  </div>
}
