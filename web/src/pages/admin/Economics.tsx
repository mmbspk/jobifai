import type { ReactNode } from 'react'
import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { apiGet } from '../../api/client'
import { PageHeader } from '../../components/shell/PageHeader'
import { StatCard } from '../../components/StatCard'
import { AnswerQuality } from '../../components/admin/AnswerQuality'
import { ADMIN_PERIODS, type AdminPeriod, pct, usdFromMicro } from '../../lib/adminFormat'
import type { EconomicsOverview } from '../../types'

type TaskRow = {
  task: string
  calls: number
  raw_cost_usd_micro: number
  loaded_cost_usd_micro: number
  credits_burned: number
  avg_latency_ms: number
  error_rate?: number
  error_rate_available: boolean
}

export function AdminEconomicsPage() {
  const [period, setPeriod] = useState<AdminPeriod>('30d')
  const [scenario, setScenario] = useState<ScenarioInputs>(emptyScenario)

  const overviewQ = useQuery({
    queryKey: ['admin-economics-overview', period],
    queryFn: () => apiGet<EconomicsOverview>(`/admin/economics/overview?period=${period}`),
  })
  const tasksQ = useQuery({
    queryKey: ['admin-economics-tasks', period],
    queryFn: () => apiGet<{ tasks: TaskRow[]; failure_tracking_enabled: boolean }>(`/admin/economics/tasks?period=${period}`),
  })
  const modelsQ = useQuery({
    queryKey: ['admin-economics-models', period],
    queryFn: () => apiGet<{ models: Record<string, unknown>[] }>(`/admin/economics/models?period=${period}`),
  })
  const usersQ = useQuery({
    queryKey: ['admin-economics-users', period],
    queryFn: () => apiGet<{ users: Record<string, unknown>[] }>(`/admin/economics/users?period=${period}`),
  })

  const o = overviewQ.data
  const errRate = o && o.calls > 0 ? 1 - o.success_calls / o.calls : null
  const res = o?.resource
  const ai = o?.ai

  return (
    <div className="space-y-6">
      <PageHeader
        title="Economics"
        description="AI catalog rates and fallback estimates plus configured resource rates from the event ledger. These are not provider invoices or measured local-compute costs; no prompt or resume content is shown."
      />

      <div className="flex flex-wrap gap-2">
        {ADMIN_PERIODS.map(p => (
          <button
            key={p.value}
            type="button"
            onClick={() => setPeriod(p.value)}
            className={
              period === p.value
                ? 'rounded-[var(--radius-md)] border border-[var(--color-admin)]/40 bg-[var(--color-admin-soft)] px-3 py-1.5 text-sm'
                : 'rounded-[var(--radius-md)] border border-[var(--color-border)] px-3 py-1.5 text-sm text-[var(--color-text-muted)]'
            }
          >
            {p.label}
          </button>
        ))}
      </div>

      {overviewQ.isError && (
        <p className="text-sm text-[var(--color-danger)]">Could not load economics overview.</p>
      )}

      <section className="space-y-2">
        <h2 className="text-sm font-semibold text-[var(--color-text-muted)]">Totals (AI + resource)</h2>
        <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
          <StatCard label="Total credits burned" value={o ? (o.total_credits_burned ?? 0).toLocaleString() : '…'} accent />
          <StatCard label="Total loaded cost (USD)" value={o ? usdFromMicro(o.total_loaded_cost_usd_micro ?? 0) : '…'} />
          <StatCard label="Total raw (priced + estimates, USD)" value={o ? usdFromMicro(o.total_raw_cost_usd_micro ?? 0) : '…'} />
        </div>
      </section>

      <section className="space-y-2">
        <h2 className="text-sm font-semibold text-[var(--color-text-muted)]">AI</h2>
        <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
          <StatCard label="Calls" value={o ? String(o.calls) : '…'} />
          <StatCard label="Credits" value={ai ? ai.credits_burned.toLocaleString() : (o ? String(o.credits_burned) : '…')} />
          <StatCard label="Raw cost (priced + estimate, USD)" value={ai ? usdFromMicro(ai.raw_cost_usd_micro) : (o ? usdFromMicro(o.raw_cost_usd_micro) : '…')} />
          <StatCard label="Loaded cost (USD)" value={ai ? usdFromMicro(ai.loaded_cost_usd_micro) : (o ? usdFromMicro(o.loaded_cost_usd_micro) : '…')} />
          <StatCard label="Avg recorded raw $/call" value={o ? o.avg_raw_cost_per_call_usd.toFixed(6) : '…'} />
          <StatCard label="Error rate" value={errRate != null ? pct(errRate) : o ? 'No calls' : '…'} />
        </div>
        {ai?.pricing_coverage && (
          <p className="text-xs text-[var(--color-text-muted)]">
            Pricing coverage: {ai.pricing_coverage.priced_calls} catalog-priced, {ai.pricing_coverage.estimated_calls} fallback-estimated ({usdFromMicro(ai.pricing_coverage.estimated_raw_cost_usd_micro)}), {ai.pricing_coverage.unpriced_calls} unpriced. Fallback values are estimates, not provider invoices; unpriced local compute is excluded.
          </p>
        )}
      </section>

      <AnswerQuality period={period} />

      {res && (
        <section className="space-y-2">
          <h2 className="text-sm font-semibold text-[var(--color-text-muted)]">Resource usage</h2>
          <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
            <StatCard label="Credits" value={res.credits_burned.toLocaleString()} />
            <StatCard label="Raw cost (USD)" value={usdFromMicro(res.raw_cost_usd_micro)} />
            <StatCard label="Loaded cost (USD)" value={usdFromMicro(res.loaded_cost_usd_micro)} />
            <StatCard label="Browser events" value={String(res.browser_events)} />
            <StatCard label="Browser active time" value={res.browser_duration_ms > 0 ? `${(res.browser_duration_ms / 60_000).toFixed(1)} min` : '0'} />
            <StatCard label="Render events" value={String(res.render_events)} />
          </div>
          {(res.server_work_events == null || res.server_work_duration_ms == null || res.server_work_unpriced_events == null) ? null : (
            <div className="rounded-[var(--radius-md)] border border-[var(--color-border)] p-3 text-sm text-[var(--color-text-muted)]">
              <p>
                Server work: {res.server_work_events} events, {(res.server_work_duration_ms / 1000).toFixed(2)} wall seconds;
                {` ${res.server_work_unpriced_events} unpriced. `}
                Processing duration is not CPU time and is not converted into dollars or credits.
              </p>
            {(res.server_work_categories ?? []).length > 0 && (
              <ul className="mt-2 space-y-1">
                {(res.server_work_categories ?? []).map(item => (
                  <li key={item.category}>
                    {item.category}: {item.events} events, {(item.duration_ms / 1000).toFixed(2)} wall seconds, {item.unpriced_events} unpriced
                  </li>
                ))}
              </ul>
            )}
            </div>
          )}
        </section>
      )}

      <ScenarioCalculator overview={o} inputs={scenario} setInputs={setScenario} />

      <EconomicsTable title="By task" loading={tasksQ.isLoading}>
        <thead className="bg-[var(--color-surface-2)] text-left text-[var(--color-text-muted)]">
          <tr>
            <th className="px-4 py-2 font-medium">Task</th>
            <th className="px-4 py-2 font-medium">Calls</th>
            <th className="px-4 py-2 font-medium">Raw USD</th>
            <th className="px-4 py-2 font-medium">Loaded USD</th>
            <th className="px-4 py-2 font-medium">Credits</th>
            <th className="px-4 py-2 font-medium">Avg latency</th>
            <th className="px-4 py-2 font-medium">Error rate</th>
          </tr>
        </thead>
        <tbody>
          {(tasksQ.data?.tasks ?? []).map(row => (
            <tr key={row.task} className="border-t border-[var(--color-border-subtle)]">
              <td className="px-4 py-2 font-mono text-xs">{row.task}</td>
              <td className="px-4 py-2 tabular-nums">{row.calls}</td>
              <td className="px-4 py-2 tabular-nums">{usdFromMicro(row.raw_cost_usd_micro)}</td>
              <td className="px-4 py-2 tabular-nums">{usdFromMicro(row.loaded_cost_usd_micro)}</td>
              <td className="px-4 py-2 tabular-nums">{row.credits_burned}</td>
              <td className="px-4 py-2 tabular-nums">{Math.round(row.avg_latency_ms)} ms</td>
              <td className="px-4 py-2 tabular-nums">
                {row.error_rate_available && row.error_rate != null ? pct(row.error_rate) : 'Not available'}
              </td>
            </tr>
          ))}
        </tbody>
      </EconomicsTable>

      <EconomicsTable title="By model (requested × actual)" loading={modelsQ.isLoading}>
        <thead className="bg-[var(--color-surface-2)] text-left text-[var(--color-text-muted)]">
          <tr>
            <th className="px-4 py-2 font-medium">Requested</th>
            <th className="px-4 py-2 font-medium">Actual</th>
            <th className="px-4 py-2 font-medium">Calls</th>
            <th className="px-4 py-2 font-medium">Tokens in/out</th>
            <th className="px-4 py-2 font-medium">Raw USD</th>
            <th className="px-4 py-2 font-medium">Loaded USD</th>
            <th className="px-4 py-2 font-medium">Avg $/call</th>
            <th className="px-4 py-2 font-medium">Failures</th>
          </tr>
        </thead>
        <tbody>
          {(modelsQ.data?.models ?? []).map((row, i) => (
            <tr key={i} className="border-t border-[var(--color-border-subtle)]">
              <td className="px-4 py-2 text-xs">{String(row.requested_model)}</td>
              <td className="px-4 py-2 text-xs">{String(row.actual_model)}</td>
              <td className="px-4 py-2 tabular-nums">{String(row.calls)}</td>
              <td className="px-4 py-2 tabular-nums text-xs">
                {Number(row.input_tokens).toLocaleString()} / {Number(row.output_tokens).toLocaleString()}
              </td>
              <td className="px-4 py-2 tabular-nums">{usdFromMicro(Number(row.raw_cost_usd_micro))}</td>
              <td className="px-4 py-2 tabular-nums">{usdFromMicro(Number(row.loaded_cost_usd_micro))}</td>
              <td className="px-4 py-2 tabular-nums">{Number(row.avg_cost_per_call_usd).toFixed(6)}</td>
              <td className="px-4 py-2 tabular-nums">{String(row.failures)}</td>
            </tr>
          ))}
        </tbody>
      </EconomicsTable>

      <EconomicsTable title="By user (top 100)" loading={usersQ.isLoading}>
        <thead className="bg-[var(--color-surface-2)] text-left text-[var(--color-text-muted)]">
          <tr>
            <th className="px-4 py-2 font-medium">User ID</th>
            <th className="px-4 py-2 font-medium">Calls</th>
            <th className="px-4 py-2 font-medium">Raw USD</th>
            <th className="px-4 py-2 font-medium">Loaded USD</th>
            <th className="px-4 py-2 font-medium">Credits</th>
          </tr>
        </thead>
        <tbody>
          {(usersQ.data?.users ?? []).map((row, i) => (
            <tr key={i} className="border-t border-[var(--color-border-subtle)]">
              <td className="px-4 py-2 font-mono text-xs">{String(row.user_id)}</td>
              <td className="px-4 py-2 tabular-nums">{String(row.calls)}</td>
              <td className="px-4 py-2 tabular-nums">{usdFromMicro(Number(row.raw_cost_usd_micro))}</td>
              <td className="px-4 py-2 tabular-nums">{usdFromMicro(Number(row.loaded_cost_usd_micro))}</td>
              <td className="px-4 py-2 tabular-nums">{String(row.credits_burned)}</td>
            </tr>
          ))}
        </tbody>
      </EconomicsTable>
    </div>
  )
}

type ScenarioInputs = {
  applications: string
  logicalAIOperationsPerApplication: string
  cacheHitPercent: string
  retriesPerMiss: string
  rawAIUSDPerAttempt: string
  browserMinutesPerApplication: string
  rawBrowserUSDPerHour: string
  documentsPerApplication: string
  rawRenderUSDPerDocument: string
  serverWallSecondsPerApplication: string
  rawServerUSDPerSecond: string
}

const emptyScenario: ScenarioInputs = {
  applications: '',
  logicalAIOperationsPerApplication: '',
  cacheHitPercent: '',
  retriesPerMiss: '',
  rawAIUSDPerAttempt: '',
  browserMinutesPerApplication: '',
  rawBrowserUSDPerHour: '',
  documentsPerApplication: '',
  rawRenderUSDPerDocument: '',
  serverWallSecondsPerApplication: '',
  rawServerUSDPerSecond: '',
}

function scenarioNumber(value: string): number | null {
  if (!value.trim()) return null
  const parsed = Number(value)
  return Number.isFinite(parsed) && parsed >= 0 ? parsed : null
}

function ScenarioCalculator({
  overview,
  inputs,
  setInputs,
}: {
  overview: EconomicsOverview | undefined
  inputs: ScenarioInputs
  setInputs: (next: ScenarioInputs) => void
}) {
  const applicationCount = scenarioNumber(inputs.applications)
  const aiOpsPerApplication = scenarioNumber(inputs.logicalAIOperationsPerApplication)
  const cacheHitPercent = scenarioNumber(inputs.cacheHitPercent)
  const retriesPerMiss = scenarioNumber(inputs.retriesPerMiss)
  const rawAIUSDPerAttempt = scenarioNumber(inputs.rawAIUSDPerAttempt)
  const browserMinutesPerApplication = scenarioNumber(inputs.browserMinutesPerApplication)
  const rawBrowserUSDPerHour = scenarioNumber(inputs.rawBrowserUSDPerHour)
  const documentsPerApplication = scenarioNumber(inputs.documentsPerApplication)
  const rawRenderUSDPerDocument = scenarioNumber(inputs.rawRenderUSDPerDocument)
  const serverWallSecondsPerApplication = scenarioNumber(inputs.serverWallSecondsPerApplication)
  const rawServerUSDPerSecond = scenarioNumber(inputs.rawServerUSDPerSecond)

  const ready =
    applicationCount !== null &&
    aiOpsPerApplication !== null &&
    cacheHitPercent !== null &&
    cacheHitPercent <= 100 &&
    retriesPerMiss !== null &&
    rawAIUSDPerAttempt !== null &&
    browserMinutesPerApplication !== null &&
    rawBrowserUSDPerHour !== null &&
    documentsPerApplication !== null &&
    rawRenderUSDPerDocument !== null &&
    serverWallSecondsPerApplication !== null

  const forecast = ready
    ? (() => {
        const aiAttempts = applicationCount * aiOpsPerApplication * (1 - cacheHitPercent / 100) * (1 + retriesPerMiss)
        const documents = applicationCount * documentsPerApplication
        const aiRawUSD = aiAttempts * rawAIUSDPerAttempt
        const browserRawUSD = applicationCount * browserMinutesPerApplication / 60 * rawBrowserUSDPerHour
        const renderRawUSD = documents * rawRenderUSDPerDocument
        const serverSeconds = applicationCount * serverWallSecondsPerApplication
        const serverRawUSD = rawServerUSDPerSecond === null ? null : serverSeconds * rawServerUSDPerSecond
        const knownRawUSD = aiRawUSD + browserRawUSD + renderRawUSD + (serverRawUSD ?? 0)
        return {
          aiAttempts,
          documents,
          aiRawUSD,
          browserRawUSD,
          renderRawUSD,
          serverSeconds,
          serverRawUSD,
          knownRawUSD,
          rawUSDPerApplication: applicationCount > 0 ? knownRawUSD / applicationCount : null,
          rawUSDPerDocument: documents > 0 ? knownRawUSD / documents : null,
        }
      })()
    : null

  const update = (key: keyof ScenarioInputs, value: string) => setInputs({ ...inputs, [key]: value })
  const fields: Array<{ key: keyof ScenarioInputs; label: string; step?: string; max?: number }> = [
    { key: 'applications', label: 'Application volume', step: '1' },
    { key: 'logicalAIOperationsPerApplication', label: 'Logical AI operations / application', step: 'any' },
    { key: 'cacheHitPercent', label: 'Cache hit rate (%)', step: 'any', max: 100 },
    { key: 'retriesPerMiss', label: 'Retry attempts / cache miss', step: 'any' },
    { key: 'rawAIUSDPerAttempt', label: 'Raw AI USD / provider attempt', step: 'any' },
    { key: 'browserMinutesPerApplication', label: 'Browser minutes / application', step: 'any' },
    { key: 'rawBrowserUSDPerHour', label: 'Raw browser USD / hour', step: 'any' },
    { key: 'documentsPerApplication', label: 'Documents / application', step: 'any' },
    { key: 'rawRenderUSDPerDocument', label: 'Raw render USD / document', step: 'any' },
    { key: 'serverWallSecondsPerApplication', label: 'Server wall seconds / application', step: 'any' },
    { key: 'rawServerUSDPerSecond', label: 'Calibrated raw server USD / wall second (optional)', step: 'any' },
  ]

  const actual = overview
  const res = actual?.resource
  const measuredEstimate = res?.server_unpriced_ms == null || rawServerUSDPerSecond == null
    ? null : Math.round(res.server_unpriced_ms * rawServerUSDPerSecond * 1000)
  const ai = actual?.ai
  const fmt = (value: number | null | undefined) => value == null ? '—' : usdFromMicro(Math.round(value * 1_000_000))

  return (
    <section className="space-y-3 rounded-[var(--radius-lg)] border border-[var(--color-border)] p-4">
      <div>
        <h2 className="text-sm font-semibold">Cost mix scenario</h2>
        <p className="mt-1 text-xs text-[var(--color-text-muted)]">
          Enter every assumption explicitly. Forecasts are raw-cost estimates only, do not change billing, and use no default rates.
          Cache hits reduce provider attempts; retries are added per cache miss. Server wall time remains unpriced unless you enter a calibrated rate.
        </p>
      </div>
      <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
        {fields.map(field => (
          <label key={field.key} className="space-y-1 text-xs text-[var(--color-text-muted)]">
            <span>{field.label}</span>
            <input
              aria-label={field.label}
              type="number"
              min="0"
              max={field.max}
              step={field.step}
              value={inputs[field.key]}
              onChange={event => update(field.key, event.target.value)}
              className="w-full rounded-[var(--radius-md)] border border-[var(--color-border)] bg-[var(--color-surface)] px-3 py-2 text-sm text-[var(--color-text)]"
            />
          </label>
        ))}
      </div>
      {forecast ? (
        <div className="space-y-2">
          <div className="overflow-x-auto rounded-[var(--radius-md)] border border-[var(--color-border)]">
            <table className="w-full text-sm">
              <thead className="bg-[var(--color-surface-2)] text-left text-[var(--color-text-muted)]">
                <tr>
                  <th className="px-3 py-2 font-medium">Cost share</th>
                  <th className="px-3 py-2 font-medium">Scenario forecast, raw USD</th>
                  <th className="px-3 py-2 font-medium">Selected-period actual, raw USD</th>
                </tr>
              </thead>
              <tbody>
                <tr className="border-t border-[var(--color-border-subtle)]"><td className="px-3 py-2">AI ({forecast.aiAttempts.toFixed(1)} provider attempts)</td><td className="px-3 py-2">{forecast.aiRawUSD.toFixed(6)}</td><td className="px-3 py-2">{ai ? usdFromMicro(ai.raw_cost_usd_micro) : '—'}</td></tr>
                <tr className="border-t border-[var(--color-border-subtle)]"><td className="px-3 py-2">Browser</td><td className="px-3 py-2">{forecast.browserRawUSD.toFixed(6)}</td><td className="px-3 py-2">{res?.browser_raw_cost_usd_micro == null ? '—' : usdFromMicro(res.browser_raw_cost_usd_micro)}</td></tr>
                <tr className="border-t border-[var(--color-border-subtle)]"><td className="px-3 py-2">Document render ({forecast.documents.toFixed(1)} documents)</td><td className="px-3 py-2">{forecast.renderRawUSD.toFixed(6)}</td><td className="px-3 py-2">{res?.render_raw_cost_usd_micro == null ? '—' : usdFromMicro(res.render_raw_cost_usd_micro)}</td></tr>
                <tr className="border-t border-[var(--color-border-subtle)]"><td className="px-3 py-2">Server compute ({forecast.serverSeconds.toFixed(2)} wall seconds)</td><td className="px-3 py-2">{forecast.serverRawUSD == null ? 'Unpriced' : forecast.serverRawUSD.toFixed(6)}</td><td className="px-3 py-2">{res?.server_work_duration_ms == null ? '—' : `${(res.server_work_duration_ms / 1000).toFixed(2)} sec, ${res.server_work_unpriced_events ?? 0} unpriced`}</td></tr>
                <tr className="border-t border-[var(--color-border-subtle)] font-semibold"><td className="px-3 py-2">Known raw total</td><td className="px-3 py-2">{forecast.knownRawUSD.toFixed(6)}</td><td className="px-3 py-2">{actual ? usdFromMicro(actual.total_raw_cost_usd_micro) : '—'}</td></tr>
              </tbody>
            </table>
          </div>
          {actual && measuredEstimate != null && Number.isSafeInteger(measuredEstimate) && (
            <p>Measured unpriced server work at this rate: {(measuredEstimate / 1e6).toFixed(6)} USD.
              {' '}Known costs plus server estimate: {((actual.total_raw_cost_usd_micro + measuredEstimate) / 1e6).toFixed(6)} USD.</p>
          )}
          <p className="text-xs text-[var(--color-text-muted)]">
            Forecast average: {forecast.rawUSDPerApplication == null ? '—' : `${forecast.rawUSDPerApplication.toFixed(6)} USD/application`};
            {' '}{forecast.rawUSDPerDocument == null ? '—' : `${forecast.rawUSDPerDocument.toFixed(6)} USD/document`}.
            {' '}Observed priced/estimated actual: {actual?.unit_economics ? `${fmt(actual.unit_economics.raw_cost_per_application_usd)} USD/application across ${actual.unit_economics.attributed_applications} attributed applications (${actual.unit_economics.unpriced_attributed_events} associated events unpriced); ${fmt(actual.unit_economics.raw_cost_per_document_usd)} USD/render across ${actual.unit_economics.priced_documents} priced renders (${actual.unit_economics.unpriced_documents} successful renders unpriced).` : 'unit rates unavailable'} Document cost is the render event only; it does not allocate AI or browser cost.
          </p>
        </div>
      ) : (
        <p className="text-xs text-[var(--color-text-muted)]">Enter valid scenario inputs to calculate a forecast. Blank assumptions are not treated as zero.</p>
      )}
    </section>
  )
}

function EconomicsTable({
  title,
  loading,
  children,
}: {
  title: string
  loading: boolean
  children: ReactNode
}) {
  return (
    <section className="space-y-2">
      <h2 className="text-sm font-semibold text-[var(--color-text-muted)]">{title}</h2>
      <div className="overflow-x-auto rounded-[var(--radius-lg)] border border-[var(--color-border)]">
        <table className="w-full text-sm min-w-[640px]">{children}</table>
        {loading && <p className="p-3 text-sm text-[var(--color-text-dim)]">Loading…</p>}
      </div>
    </section>
  )
}
