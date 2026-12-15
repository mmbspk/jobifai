import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router-dom'
import { botApi } from '../api/bot'
import { LogPanel } from '../components/LogPanel'
import { PageHeader } from '../components/shell/PageHeader'
import { useAuth } from '../contexts/AuthContext'
import { useLogs, parseLogLine, type LogLine } from '../hooks/useLogs'

export function RunLogs() {
  const { user } = useAuth()
  const { connected } = useLogs(user?.id ?? '')
  const { data, isPending, isError } = useQuery({
    queryKey: ['bot-run-logs', 'all', user?.id],
    queryFn: botApi.allRunLogs,
    refetchInterval: 2000,
  })
  const [cleared, setCleared] = useState<{ runId: string; lineId: string } | null>(null)
  const allLines: LogLine[] = (data?.lines ?? []).flatMap(line => {
    const parsed = parseLogLine(line.raw_json)
    return parsed ? [{ ...parsed, historical: true }] : []
  })
  const clearedIndex = cleared && cleared.runId === data?.run_id
    ? allLines.findIndex(line => line.id === cleared.lineId)
    : -1
  const lines = clearedIndex >= 0 ? allLines.slice(clearedIndex + 1) : allLines

  return (
    <div className="run-logs-page" data-tone="sky">
      <PageHeader
        eyebrow="Your workspace"
        title="Run logs"
        description="All activity from your latest automation run."
        actions={<Link className="workspace-text-action" to="/">Back to dashboard</Link>}
      />
      {isError && <p role="alert">Could not load run logs. Retrying…</p>}
      <LogPanel
        lines={lines}
        connected={connected && !isError}
        onClear={() => setCleared({ runId: data?.run_id ?? '', lineId: allLines.at(-1)?.id ?? '' })}
        searchAlwaysVisible
        className="run-logs-panel"
      />
      {isPending && <span className="sr-only">Loading run logs</span>}
    </div>
  )
}
