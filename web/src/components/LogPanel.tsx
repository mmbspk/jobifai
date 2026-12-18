import { useEffect, useRef, useState } from 'react'
import { cn } from '../lib'
import type { LogLine, LogLevel } from '../hooks/useLogs'

const LEVEL_STYLE: Record<LogLevel, string> = {
  debug:    'text-[var(--color-text-dim)]',
  info:     'text-[var(--color-info)]',
  success:  'text-[var(--color-success)]',
  warning:  'text-[var(--color-warn)]',
  error:    'text-[var(--color-danger)]',
  critical: 'text-[var(--color-danger)] font-bold',
}

const LEVEL_PREFIX: Record<LogLevel, string> = {
  debug:    'DBG',
  info:     'INF',
  success:  'OK ',
  warning:  'WRN',
  error:    'ERR',
  critical: 'CRT',
}

function isSuccessMessage(msg: string): boolean {
  return msg.includes('submitted successfully') ||
         msg.includes('submitted ✓') ||
         msg.includes('applied ✓')
}

function getBadgeClass(line: LogLine): string {
  if (line.llmCall) return line.message.includes('call failed') ? 'text-[var(--color-danger)]' : 'text-[var(--color-accent)]'
  if (isSuccessMessage(line.message)) return 'text-[var(--color-success)]'
  return LEVEL_STYLE[line.level]
}

function getMessageClass(line: LogLine): string {
  if (line.llmCall) return line.message.includes('call failed') ? 'text-[var(--color-danger)]' : 'text-[var(--color-accent)]'
  if (isSuccessMessage(line.message)) return 'text-[var(--color-success)]'
  if (line.level === 'error' || line.level === 'critical' || line.level === 'warning') return LEVEL_STYLE[line.level]
  return 'text-[var(--color-text-muted)]'
}

function getBadgeLabel(line: LogLine): string {
  if (line.llmCall) return 'LLM'
  if (isSuccessMessage(line.message)) return 'OK '
  return LEVEL_PREFIX[line.level]
}

function escapeHtml(s: string): string {
  return s.replaceAll('&', '&amp;').replaceAll('<', '&lt;').replaceAll('>', '&gt;')
}

function buildHighlightedHtml(text: string, query: string): string {
  if (!query) return escapeHtml(text)
  const lower = text.toLowerCase()
  const lowerQ = query.toLowerCase()
  let result = ''
  let i = 0
  while (i < text.length) {
    const idx = lower.indexOf(lowerQ, i)
    if (idx === -1) { result += escapeHtml(text.slice(i)); break }
    result += escapeHtml(text.slice(i, idx))
    result += `<mark class="log-highlight">${escapeHtml(text.slice(idx, idx + query.length))}</mark>`
    i = idx + query.length
  }
  return result
}

interface Props {
  readonly lines: LogLine[]
  readonly connected: boolean
  readonly onClear: () => void
  readonly className?: string
  readonly hasHistory?: boolean
  readonly searchAlwaysVisible?: boolean
  readonly currentJob?: { company: string; role: string } | null
}

export function LogPanel({ lines, connected, onClear, className, currentJob, hasHistory = false, searchAlwaysVisible = false }: Props) {
  const [autoScroll, setAutoScroll] = useState(true)
  const [showSearch, setShowSearch] = useState(false)
  const [searchQuery, setSearchQuery] = useState('')
  const containerRef = useRef<HTMLDivElement>(null)
  const searchRef = useRef<HTMLInputElement>(null)

  const [source, setSource] = useState<'All' | 'Bot' | 'AI Apply'>('All')
  const visible = source === 'All' ? lines : lines.filter(line => !!line.aiApply === (source === 'AI Apply'))
  const filteredLines = searchQuery
    ? visible.filter(l => l.message.toLowerCase().includes(searchQuery.toLowerCase()))
    : visible

  useEffect(() => {
    const area = containerRef.current
    if (autoScroll && !searchQuery && area) area.scrollTop = area.scrollHeight
  }, [lines, autoScroll, searchQuery, source])

  useEffect(() => {
    if (showSearch) searchRef.current?.focus()
  }, [showSearch])

  function handlePanelKeyDown(e: React.KeyboardEvent) {
    if ((e.ctrlKey || e.metaKey) && e.key === 'f') {
      e.preventDefault()
      setShowSearch(true)
      searchRef.current?.focus()
    }
  }

  function handleSearchKeyDown(e: React.KeyboardEvent) {
    if (e.key === 'Escape') { setShowSearch(false); setSearchQuery('') }
  }

  function closeSearch() { setShowSearch(false); setSearchQuery('') }

  function handleScroll() {
    const el = containerRef.current
    if (!el) return
    const atBottom = el.scrollHeight - el.scrollTop - el.clientHeight < 40
    setAutoScroll(atBottom)
  }

  return (
    <div role="region" aria-label="Automation logs" tabIndex={0} onKeyDown={handlePanelKeyDown} className={cn(
      'feature-panel log-panel flex min-h-0 flex-col overflow-hidden',
      className,
    )}>
      <div className="workspace-panel-head log-heading">
        <div><h2>Logs</h2><p>Automation and AI Apply</p></div>
        <span className="log-connection" data-connected={connected}>{connected ? 'live' : 'disconnected'}</span>
      </div>
      {currentJob && source !== 'AI Apply' && <div className="log-current-role"><span>Current role</span><strong>{currentJob.company}, {currentJob.role}</strong></div>}
      <div className="log-toolbar">
        <div className="log-toolbar-summary">
          {searchQuery || source !== 'All' ? (
            <span className="text-[var(--color-warn)] tabular-nums">{filteredLines.length} of {lines.length} lines</span>
          ) : (
            <span className="text-[var(--color-text-dim)]">{lines.length} lines</span>
          )}

        </div>
        <div className="flex items-center gap-2">
          {!searchAlwaysVisible && <button
            onClick={() => { setShowSearch(v => !v); if (showSearch) setSearchQuery('') }}
            className={cn(
              'text-xs px-2 py-0.5 rounded',
              showSearch
                ? 'bg-amber-500/15 text-[var(--color-warn)]'
                : 'text-[var(--color-text-dim)] hover:text-[var(--color-text-muted)]',
            )}
            aria-expanded={showSearch}
            title="Search logs (Ctrl+F)"
          >
            search
          </button>}
          <button
            aria-pressed={autoScroll}
            onClick={() => setAutoScroll(v => !v)}
            className={cn(
              'text-xs px-2 py-0.5 rounded',
              autoScroll
                ? 'bg-[var(--color-accent-soft)] text-[var(--color-accent)]'
                : 'text-[var(--color-text-dim)] hover:text-[var(--color-text-muted)]',
            )}
          >
            auto-scroll
          </button>
          <button
            onClick={onClear}
            className="text-xs text-[var(--color-text-dim)] hover:text-[var(--color-text-muted)] px-2 py-0.5 rounded hover:bg-[var(--color-surface-2)]"
          >
            clear
          </button>
        </div>
      </div>

      <div className="log-sources" role="group" aria-label="Log source">
        {(['All', 'Bot', 'AI Apply'] as const).map(item => (
          <button key={item} type="button" aria-pressed={source === item} onClick={() => setSource(item)}>
            {item === 'AI Apply' && <span aria-hidden="true">✦ </span>}{item}
          </button>
        ))}
      </div>
      {/* Search bar */}
      {(showSearch || searchAlwaysVisible) && (
        <div className="log-search flex shrink-0 items-center gap-2">
          <svg className="shrink-0 w-3 h-3 text-[var(--color-text-dim)]" viewBox="0 0 16 16" fill="currentColor">
            <path d="M6.5 0a6.5 6.5 0 1 1 0 13 6.5 6.5 0 0 1 0-13zm0 1a5.5 5.5 0 1 0 0 11 5.5 5.5 0 0 0 0-11zm4.78 9.72 3.5 3.5-.72.72-3.5-3.5.72-.72z"/>
          </svg>
          <input
            ref={searchRef}
            type="text"
            value={searchQuery}
            onChange={e => setSearchQuery(e.target.value)}
            onKeyDown={handleSearchKeyDown}
            aria-label="Filter logs"
            placeholder="filter logs…"
            className="min-w-0 flex-1 bg-transparent text-xs font-terminal text-[var(--color-text-muted)] placeholder:text-[var(--color-text-dim)] outline-none"
          />
          {searchQuery && (
            <span className="text-xs text-[var(--color-warn)] tabular-nums shrink-0">
              {filteredLines.length} {filteredLines.length === 1 ? 'match' : 'matches'}
            </span>
          )}
          {(!searchAlwaysVisible || searchQuery) && <button
            onClick={closeSearch}
            className="shrink-0 text-xs text-[var(--color-text-dim)] hover:text-[var(--color-text-muted)] leading-none"
            title="Close (Esc)"
          >
            ✕
          </button>}
        </div>
      )}

      {/* Log area */}
      <div
        ref={containerRef}
        onScroll={handleScroll}
        className="log-entries min-h-0 flex-1 overflow-y-auto p-3 space-y-0.5 font-terminal"
        role="log" aria-label="Application logs" aria-live="off" tabIndex={0}
      >
        {filteredLines.length === 0 && (
          <div className="text-[var(--color-text-dim)] text-xs">
            {searchQuery || source !== 'All' ? 'No matching lines.' : 'Waiting for logs…'}
          </div>
        )}
        {filteredLines.map((line, idx) => (
          <div key={line.id || `${line.time}-${idx}`}>
          {idx > 0 && line.message.includes(': processing,') && (
            <div className="my-1.5 border-t border-[var(--color-border)] opacity-40" />
          )}
          <div className="log-line flex gap-2 leading-relaxed">
            <span className="shrink-0 text-[var(--color-text-dim)] tabular-nums text-[0.7rem]">
              {new Date(line.time).toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit', second: '2-digit' })}
            </span>
            <span className={cn('log-level shrink-0 uppercase text-[0.7rem] font-semibold', getBadgeClass(line))}>
              {line.aiApply && <span className="ai-marker" aria-label="AI Apply" title="AI Apply">✦ </span>}{getBadgeLabel(line)}
            </span>
            <span
              className={cn('log-message break-all', getMessageClass(line))}
              dangerouslySetInnerHTML={{ __html: buildHighlightedHtml(line.message, searchQuery) }}
            />
          </div>
          </div>
        ))}
      </div>
      <div className="log-footer">{hasHistory ? 'Showing last run' : 'Search, AI work and application events'}</div>
    </div>
  )
}
