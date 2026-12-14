import { useQuery } from '@tanstack/react-query'
import { answerMetricsApi } from '../../api/answer-metrics'
import type { AdminPeriod } from '../../lib/adminFormat'
import { pct } from '../../lib/adminFormat'
import { StatCard } from '../StatCard'

const outcomeLabels: Record<string, string> = {
  profile: 'From profile',
  fact: 'From facts and shared meanings',
  mapping: 'From saved mappings',
  document: 'From documents',
  model: 'Model answered',
  blank: 'Left blank',
  asked: 'Asked the candidate',
  held: 'Technical hold',
  failed: 'Failed',
}

const reasonLabels: Record<string, string> = {
  missing_profile: 'Missing information',
  needs_permission: 'Needs permission',
  unverified: 'Could not be verified',
  composition: 'Written answer not composed',
  ambiguous: 'More than one possible answer',
  incomplete_date: 'Date only partly answerable',
  invalid_option: 'Did not fit the form',
  duplicate_control: 'Duplicate controls',
  optional: 'Optional, no request made',
}

function decimal(value?: number) {
  return value == null ? 'Not available' : value.toFixed(1)
}

// Answer quality shows how application questions were answered, so coverage
// work can target what still needs a model call or a candidate request.
export function AnswerQuality({ period }: { period: AdminPeriod }) {
  const q = useQuery({ queryKey: ['admin-answer-metrics', period], queryFn: () => answerMetricsApi.get(period) })
  // Treat an incomplete response as not loaded rather than failing the page.
  const m = q.data?.fields && q.data.applications && q.data.catalog ? q.data : undefined
  if (q.isError) return <p role="alert">Could not load answer metrics.</p>
  const order = ['profile', 'fact', 'mapping', 'document', 'model', 'blank', 'asked', 'held', 'failed']
  return <section className="space-y-3" aria-label="Answer quality">
    <h2 className="text-sm font-semibold text-[var(--color-text-muted)]">Answer quality</h2>
    <p className="text-sm text-[var(--color-text-dim)]">Each application question counts once, with its final outcome. No question text or answers are stored.</p>
    <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
      <StatCard label="Answered without a model call" value={m ? pct(m.fields.free_share) : '…'} accent />
      <StatCard label="From facts and shared meanings" value={m ? pct(m.fields.fact_share) : '…'} />
      <StatCard label="Model calls per application" value={m ? decimal(m.applications.calls_per_attempt) : '…'} />
      <StatCard label="Credits per submitted application" value={m ? decimal(m.applications.credits_per_submitted) : '…'} />
    </div>
    {m ? <div className="grid gap-4 md:grid-cols-2">
      <div className="space-y-1 text-sm">
        <p className="font-medium">Questions by outcome ({m.fields.total})</p>
        {order.filter(k => m.fields.by_outcome[k]).map(k => <p key={k} className="flex justify-between gap-4"><span>{outcomeLabels[k] ?? k}</span><span className="tabular-nums">{m.fields.by_outcome[k]}</span></p>)}
        {m.fields.total === 0 ? <p className="text-[var(--color-text-dim)]">No application questions in this period.</p> : null}
      </div>
      <div className="space-y-1 text-sm">
        <p className="font-medium">Why questions were not answered</p>
        {m.reasons.filter(r => r.outcome !== 'blank').slice(0, 8).map(r => <p key={r.outcome + r.reason} className="flex justify-between gap-4"><span>{outcomeLabels[r.outcome] ?? r.outcome}: {reasonLabels[r.reason] ?? r.reason}</span><span className="tabular-nums">{r.count}</span></p>)}
        <p className="pt-2 font-medium">Applications ({m.applications.attempts}, {m.applications.submitted} submitted)</p>
        {Object.entries(m.applications.by_reason).sort((a, b) => b[1] - a[1]).slice(0, 6).map(([k, n]) => <p key={k} className="flex justify-between gap-4"><span>{k.replace(':', ': ').replace(/_/g, ' ')}</span><span className="tabular-nums">{n}</span></p>)}
        <p className="pt-2 font-medium">Shared meanings</p>
        <p>{Object.entries(m.catalog.by_state).map(([s, n]) => n + ' ' + s).join(', ') || 'None yet'} · {m.catalog.sightings} sightings · {m.catalog.sampled} sampled · {m.catalog.rejected} form rejections</p>
      </div>
    </div> : null}
  </section>
}
