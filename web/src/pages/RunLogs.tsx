import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Link } from 'react-router-dom'
import { botApi } from '../api/bot'
import { LogPanel } from '../components/LogPanel'
import { PageHeader } from '../components/shell/PageHeader'
import { useAuth } from '../contexts/AuthContext'
import { useLogs, parseLogLine, type LogLine } from '../hooks/useLogs'

interface RunLogsSnapshot {
  runId: string
  lines: LogLine[]
}

export function RunLogs() {
  const { user } = useAuth()
  const { connected } = useLogs(user?.id ?? '')
  const queryClient = useQueryClient()
  const queryKey = ['bot-run-logs', 'all', user?.id] as const
  const { data, isPending, isError } = useQuery({
    queryKey,
    queryFn: async () => {
      const previous = queryClient.getQueryData<RunLogsSnapshot>(queryKey)
      const result = await botApi.allRunLogs(previous?.lines.at(-1)?.id)
      const incoming: LogLine[] = result.lines.flatMap(line => {
        const parsed = parseLogLine(line.raw_json)
        return parsed ? [{ ...parsed, historical: true }] : []
      })
      if (previous?.runId === result.run_id) {
        if (incoming.length === 0) return previous
        return { ...previous, lines: [...previous.lines, ...incoming] }
      }
      return { runId: result.run_id, lines: incoming }
    },
    refetchInterval: 2000,
  })
  const [cleared, setCleared] = useState<{ runId: string; lineId: string } | null>(null)
  const allLines = data?.lines ?? []
  const clearedIndex = cleared && cleared.runId === data?.runId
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
        onClear={() => setCleared({ runId: data?.runId ?? '', lineId: allLines.at(-1)?.id ?? '' })}
        searchAlwaysVisible
        className="run-logs-panel"
      />
      {isPending && <span className="sr-only">Loading run logs</span>}
    </div>
  )
}
