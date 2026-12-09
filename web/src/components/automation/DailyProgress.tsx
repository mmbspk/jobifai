import { cn } from '../../lib'

interface DailyProgressProps {
  readonly count: number
  readonly limit: number
  readonly className?: string
}

export function DailyProgress({ count, limit, className }: DailyProgressProps) {
  const pct = limit > 0 ? Math.min((count / limit) * 100, 100) : 0
  return <div className={cn('daily-progress', className)}>
    <span>Daily applications <strong>{count} / {limit > 0 ? limit : 'Not available'}</strong></span>
    {limit > 0 && <div className="daily-progress-track" role="progressbar" aria-label="Daily applications" aria-valuenow={count} aria-valuemin={0} aria-valuemax={Math.max(limit, count)}>
      <div style={{ width: pct + '%' }} />
    </div>}
  </div>
}
