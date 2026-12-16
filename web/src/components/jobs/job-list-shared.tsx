import { ChevronDown, X } from 'lucide-react'
import { Link } from 'react-router-dom'
import { cn } from '../../lib'
import { inputClassName } from '../ui/input'
import { Button } from '../ui/button'
import { PageHeader } from '../shell/PageHeader'

export function JobListPage({
  title,
  description,
  children,
}: {
  title: string
  description: string
  children: React.ReactNode
}) {
  return (
    <div className="workspace-page jobs-page">
      <PageHeader title={title} description={description} />
      {children}
    </div>
  )
}

export function JobSearchBar({
  value,
  onChange,
  placeholder = 'Search company or role…',
  children,
}: {
  value: string
  onChange: (v: string) => void
  placeholder?: string
  children?: React.ReactNode
}) {
  return (
    <div className="feature-panel job-search-bar flex flex-wrap gap-2 p-3">
      <input
        value={value}
        onChange={e => onChange(e.target.value)}
        placeholder={placeholder}
        aria-label={placeholder}
        className={cn(inputClassName, 'min-w-[180px] flex-[1_1_220px]')}
      />
      {children}
    </div>
  )
}

export function FilterSelect({
  value,
  onChange,
  children,
  'aria-label': ariaLabel,
}: {
  value: string
  onChange: (v: string) => void
  children: React.ReactNode
  'aria-label'?: string
}) {
  return (
    <select
      value={value}
      onChange={e => onChange(e.target.value)}
      aria-label={ariaLabel}
      className={cn(inputClassName, 'sm:w-auto sm:min-w-[140px]')}
    >
      {children}
    </select>
  )
}

export function ScoreFilter({ value, onChange, includeUnknown = false }: { value: string; onChange: (v: string) => void; includeUnknown?: boolean }) {
  return (
    <FilterSelect value={value} onChange={onChange} aria-label="Score filter">
      <option value="">Any score</option>
      {Array.from({ length: 11 }, (_, score) => <option key={score} value={score}>Score {score}</option>)}
      {includeUnknown && <option value="unknown">Not scored</option>}
    </FilterSelect>
  )
}

export function SortFilter({ value, onChange }: { value: string; onChange: (v: string) => void }) {
  return (
    <FilterSelect value={value} onChange={onChange} aria-label="Sort jobs">
      <option value="latest">Newest first</option>
      <option value="oldest">Oldest first</option>
      <option value="score_desc">Highest score</option>
      <option value="score_asc">Lowest score</option>
    </FilterSelect>
  )
}

export function ActiveFilterChip({ label, onClear }: { label: string; onClear: () => void }) {
  return (
    <div className="flex items-center gap-2 px-3 py-1.5 rounded-full bg-[var(--color-accent-soft)] border border-[var(--color-accent)]/25 text-xs text-[var(--color-accent)] w-fit">
      <span>{label}</span>
      <button type="button" onClick={onClear} className="hover:opacity-80" aria-label={`Clear ${label} filter`}>
        <X size={12} />
      </button>
    </div>
  )
}

export function JobListPanel({ children }: { children: React.ReactNode }) {
  return (
    <div className="feature-panel job-list-panel divide-y divide-[var(--color-border-subtle)] overflow-hidden" data-surface="plain">
      {children}
    </div>
  )
}

export function JobListEmpty({ message, action }: { message: string; action?: { label: string; to: string } }) {
  return (
    <div className="px-4 py-14 text-center space-y-3">
      <p className="text-sm text-[var(--color-text-muted)]">{message}</p>
      {action && (
        <Link to={action.to} className="text-sm font-medium text-[var(--color-accent)] hover:underline">
          {action.label}
        </Link>
      )}
    </div>
  )
}

export function JobListSkeleton() {
  return <div className="px-4 py-10 text-center text-sm text-[var(--color-text-dim)]">Loading…</div>
}

export function LoadMoreButton({ onClick, loading }: { onClick: () => void; loading: boolean }) {
  return (
    <div className="flex justify-center pt-2">
      <Button variant="secondary" leftIcon={<ChevronDown size={14} />} loading={loading} onClick={onClick}>
        {loading ? 'Loading…' : 'Load more'}
      </Button>
    </div>
  )
}

export function ListFooter({ shown, total }: { shown: number; total?: number }) {
  return (
    <p className="text-xs text-[var(--color-text-dim)] text-right tabular-nums" role="status">
      {total != null ? `Showing ${shown} of ${total} jobs` : `Showing ${shown} jobs`}
    </p>
  )
}

export function InfoBanner({ children, variant = 'info' }: { children: React.ReactNode; variant?: 'info' | 'warn' | 'accent' }) {
  const styles = {
    info: 'bg-[var(--color-info-soft)] border-[var(--color-info)]/25 text-[var(--color-text-muted)]',
    warn: 'bg-[var(--color-warn-soft)] border-[var(--color-warn)]/25 text-[var(--color-text-muted)]',
    accent: 'bg-[var(--color-accent-soft)] border-[var(--color-accent)]/25 text-[var(--color-text-muted)]',
  }[variant]
  return (
    <div className={cn('flex items-start gap-3 p-4 rounded-[var(--radius-lg)] border text-sm', styles)}>
      {children}
    </div>
  )
}
