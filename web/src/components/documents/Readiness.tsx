import { useId, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { apiGet } from '../../api/client'
import { useAuth } from '../../contexts/AuthContext'

const groups = { format: 'File format', readability: 'Reading order and text', missing: 'Missing details', duplicate: 'Repeated content' }
type Finding = { group: keyof typeof groups; source: string; action: string; section?: string; record?: string; blocking?: boolean }
interface Report {
  version_id: string; version_number: number; profile_state: 'same' | 'different' | 'unknown'
  total: number; present: number; bytes: number; limit: number; pages: number
  readable: boolean; blocked: boolean; findings: Finding[]
}

export function Readiness({ version, label = 'Check readiness' }: { version?: string; label?: string }) {
  const [open, setOpen] = useState(false)
  const id = useId()
  if (!version) return null
  return <div className={open ? 'min-w-0 basis-full' : 'min-w-0'}>
    <button type="button" aria-expanded={open} aria-controls={id} onClick={() => setOpen(!open)}
      className="min-h-11 text-xs font-medium text-[var(--color-accent)] underline underline-offset-4 focus-visible:outline-2">
      {open ? 'Hide checks' : label} · 0 credits
    </button>
    <div id={id}>{open && <Checks key={version} version={version} />}</div>
  </div>
}

function Checks({ version }: { version: string }) {
  const { user } = useAuth()
  const [hidden, setHidden] = useState<string[]>([])
  const result = useQuery({
    queryKey: ['document-readiness', user?.id, version],
    enabled: !!user, retry: false, staleTime: 60_000, refetchOnWindowFocus: false,
    queryFn: async () => {
      const report = await apiGet<Report>('/documents/versions/' + encodeURIComponent(version) + '/readiness')
      if (report.version_id !== version) throw new Error('Version changed')
      return report
    },
  })
  const r = result.data
  // A cache refresh can replace or reorder findings without remounting this panel.
  const keyFor = (f: Finding) => JSON.stringify([user?.id, version, f.group, f.record, f.section, f.source, f.action])
  return <section aria-label="Saved document checks" className="max-w-3xl space-y-3 border-l-2 border-[var(--color-border)] pl-3 text-left text-sm text-[var(--color-text)] [overflow-wrap:anywhere]">
    {result.isFetching ? <p role="status">Checking saved file…</p> : result.isError || !r ?
      <p role="alert">Could not check this version. Refresh Documents or choose another saved PDF.</p> :
      <>
        {result.isStale && <p role="status">This readiness report may be out of date. Recheck before using this version.</p>}
        <h3 className="font-semibold">Version {r.version_number} · {r.blocked ? 'Upload blocked' : result.isStale ? 'Recheck needed' : !r.readable ? 'Text unverified' : r.findings.length ? 'Review suggested' : 'Local checks passed'}</h3>
        <p className="text-xs text-[var(--color-text-muted)]">PDF · {r.pages} pages · {Math.ceil(r.bytes / 1024)} KB of {r.limit / 1048576} MB local limit · {r.readable ? 'Text extracted' : 'Text unverified'}. Employer autofill is unverified.</p>
        {r.total > 0 && <p>{r.present} of {r.total} role and education fields present</p>}
        {r.profile_state === 'different' && <p>This version differs from your current profile. Check the changes before using it.</p>}
        {r.profile_state === 'unknown' && <p>Current profile comparison unavailable.</p>}
        {Object.entries(groups).map(([group, title]) => {
          const rows = r.findings.map((f, index) => ({ f, index })).filter(({ f }) => f.group === group && (f.blocking || !hidden.includes(keyFor(f))))
          return rows.length > 0 && <div key={group} className="border-t border-[var(--color-border)] pt-2">
            <h4 className="font-medium">{title}</h4>
            {rows.map(({ f, index }) => <div key={index} className="mt-2 text-xs">
              <p className="text-[var(--color-text-muted)]">{f.source}</p>
              <p>{f.action}</p>
              {f.section && <a className="mr-4 inline-flex min-h-11 items-center underline" href={'/settings/resume' + (f.record ? '?entry=' + encodeURIComponent(f.section + '-' + f.record) : '')}>{f.record ? 'Review entry' : 'Review profile'}</a>}
              {!f.blocking && <button type="button" aria-label={`Dismiss suggestion for ${f.source}: ${f.action}`} className="min-h-11 underline" onClick={() => setHidden(prev => [...prev, keyFor(f)])}>Dismiss suggestion</button>}
            </div>)}
          </div>
        })}
      </>}
    <button type="button" disabled={result.isFetching} className="min-h-11 font-medium underline" onClick={() => { setHidden([]); void result.refetch() }}>Recheck</button>
    <p className="text-xs text-[var(--color-text-muted)]">No AI calls or credits. Changes to your profile leave this saved version intact.</p>
  </section>
}
