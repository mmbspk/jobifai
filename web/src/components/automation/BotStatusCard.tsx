import { Link } from 'react-router-dom'
import { Pause, Play, RotateCcw, Square } from 'lucide-react'
import { QuotaAlert } from '../quota/QuotaAlert'
import { Button } from '../ui/button'
import { DailyProgress } from './DailyProgress'
import type { BotState, BotStatus, Platform } from '../../types'

const PLATFORMS: { value: Platform; label: string }[] = [
  { value: 'linkedin', label: 'LinkedIn' },
  { value: 'seek', label: 'Seek' },
]

interface BotStatusCardProps {
  readonly children?: React.ReactNode
  readonly status: BotStatus | undefined
  readonly state: BotState
  readonly platform: Platform
  readonly onPlatformChange: (p: Platform) => void
  readonly startError: string | null
  readonly pendingReviewCount: number
  readonly manualReviewEnabled: boolean
  readonly isActive: boolean
  readonly isRunning: boolean
  readonly isPaused: boolean
  readonly onViewLogs?: () => void
  readonly onStart: () => void
  readonly onStop: () => void
  readonly onPause: () => void
  readonly onResume: () => void
  readonly startPending: boolean
  readonly stopPending: boolean
  readonly pausePending: boolean
  readonly resumePending: boolean
  readonly setupReady?: boolean
  readonly setupHint?: string
  readonly aiDisabled?: boolean
  readonly quotaHint?: string
}

function stateLabel(state: BotState, manualReviewEnabled: boolean): string {
  switch (state) {
    case 'idle': return 'Ready'
    case 'running': return 'Running'
    case 'paused': return 'Paused'
    case 'pending_review': return manualReviewEnabled ? 'Pending review' : 'Waiting'
    case 'stopped': return 'Stopped'
    case 'error': return 'Needs attention'
    case 'user_action_required': return 'Sign in required'
    default: return state
  }
}

function stateBadgeVariant(state: BotState): 'accent' | 'warn' | 'danger' | 'muted' {
  if (state === 'running') return 'accent'
  if (state === 'paused' || state === 'pending_review' || state === 'user_action_required') return 'warn'
  if (state === 'error') return 'danger'
  return 'muted'
}

function stateHeadline(state: BotState, manualReviewEnabled: boolean): string {
  switch (state) {
    case 'idle': return 'Automation is ready'
    case 'running': return 'Searching for your next strong match'
    case 'paused': return 'Automation is paused'
    case 'pending_review': return manualReviewEnabled ? 'Waiting for your review' : 'Automation is waiting'
    case 'error': return 'Automation needs attention'
    case 'stopped': return 'Automation has stopped'
    case 'user_action_required': return 'Sign in required to continue'
    default: return stateLabel(state, manualReviewEnabled)
  }
}

export function BotStatusCard(props: BotStatusCardProps) {
  const {
    status, state, platform, onPlatformChange, startError, pendingReviewCount, manualReviewEnabled,
    isActive, isRunning, isPaused,
    onViewLogs, onStart, onStop, onPause, onResume,
    startPending, stopPending, pausePending, resumePending,
    setupReady = true, setupHint,
    aiDisabled = false, quotaHint,
  } = props

  const stopping = status?.stopping === true
  const canStart = setupReady && !isActive && !aiDisabled && !stopping

  const todayCount = status?.today_count ?? 0
  const dailyLimit = status?.daily_limit ?? 0

  return (
    <section data-tone="sky" data-state={state} className="feature-panel automation-panel" aria-label="Automation controls">
      <div className="automation-top">
        <div className="automation-description">
          <span className="automation-status" data-status={stateBadgeVariant(state)}>{stopping ? 'Stopping' : stateLabel(state, manualReviewEnabled)}</span>
          <h2>{stopping ? 'Finishing the current run' : stateHeadline(state, manualReviewEnabled)}</h2>
          {state === 'idle' && <p>{setupReady ? 'Choose a platform, then start when you are ready.' : 'Complete setup first' + (setupHint ? ': ' + setupHint : '') + '.'}</p>}
          {status?.platform && isActive && <p>
            {status.platform === 'linkedin' ? 'LinkedIn' : 'SEEK'}
            {status.keyword && ' · ' + status.keyword}{status.location && ' · ' + status.location}
          </p>}
        </div>
        <div className="automation-actions">
          <div className="workspace-segmented" role="group" aria-label="Job board">
            {PLATFORMS.map(p => <button key={p.value} type="button" disabled={isActive}
              aria-pressed={(isActive ? status?.platform ?? platform : platform) === p.value}
              onClick={() => onPlatformChange(p.value)}>{p.label}</button>)}
          </div>
          <div className="automation-buttons">
            {isRunning && <Button size="sm" loading={pausePending} leftIcon={<Pause size={13} />} onClick={onPause}>Pause</Button>}
            {isPaused && <Button size="sm" loading={resumePending} leftIcon={<RotateCcw size={13} />} onClick={onResume}>Resume</Button>}
            <Button variant={isActive ? 'secondary' : 'primary'} size="sm"
              loading={isActive ? stopPending : startPending} disabled={!isActive && !canStart}
              title={aiDisabled && !isActive ? 'AI credits used up' : undefined}
              aria-label={isActive ? 'Stop automation' : status?.dry_run ? 'Start automation dry run' : 'Start automation'}
              leftIcon={isActive ? <Square size={12} /> : <Play size={12} />}
              onClick={isActive ? onStop : onStart}>{isActive ? 'Stop' : status?.dry_run ? 'Start dry run' : 'Start'}</Button>
          </div>
        </div>
      </div>
      {status?.current_job && isActive && <p className="automation-current"><span>Current role</span> {status.current_job.role} · {status.current_job.company}</p>}
      <div className="automation-notices">
        {manualReviewEnabled && state === 'pending_review' && pendingReviewCount > 0 && (
          <p className="text-sm text-[var(--color-text-muted)]">
            {pendingReviewCount} application{pendingReviewCount === 1 ? '' : 's'} need your review before submission.
            {' '}
            <Link to="/review" className="text-[var(--color-accent)] hover:underline font-medium">
              Review applications
            </Link>
          </p>
        )}
        {!manualReviewEnabled && state === 'pending_review' && (
          <p className="text-sm text-[var(--color-text-muted)]">
            Automation is waiting on previously queued applications.{' '}
            <Link to="/settings/application" className="text-[var(--color-accent)] hover:underline font-medium">Update application settings</Link>
            {' '}to resolve them, or stop automation.
          </p>
        )}

        {aiDisabled && !isActive && quotaHint && (
          <QuotaAlert message={quotaHint} title="Cannot start automation" />
        )}

        {(status?.error || startError) && (
          <div className="rounded-[var(--radius-md)] border border-[var(--color-danger)]/30 bg-[var(--color-danger-soft)] px-4 py-3">
            <p className="text-sm font-medium text-[var(--color-danger)]">Automation needs attention</p>
            <p className="text-sm text-[var(--color-text-muted)] mt-1">{status?.error ?? startError}</p>
          </div>
        )}

        {isPaused && (
          <p className="text-sm text-[var(--color-text-muted)]">
            Automation is paused. Your progress has been preserved.
          </p>
        )}

        {state === 'user_action_required' && (
          <div className="rounded-[var(--radius-md)] border border-[var(--color-warn)]/40 bg-[var(--color-warn-soft)] px-4 py-3">
            <p className="text-sm font-medium text-[var(--color-warn-text)]">Action needed</p>
            <p className="text-sm text-[var(--color-text-muted)] mt-1">
              SEEK needs you to sign in again.{' '}
              <Link to="/settings/platforms" className="font-medium text-[var(--color-accent)] hover:underline">
                Open Settings → Platforms → Connect SEEK
              </Link>
              . Jobifai will resume automatically after you reconnect.
            </p>
          </div>
        )}

      </div>
      <div className="automation-bottom">
        <DailyProgress count={todayCount} limit={dailyLimit} />
        <div className="automation-links">
          <Link className="workspace-text-action" to="/settings/application#daily-applications">Change limit</Link>
          {onViewLogs && <button type="button" className="workspace-text-action" onClick={onViewLogs}>View logs</button>}
        </div>
      </div>
      {(state === 'running' || (state === 'idle' && setupReady)) && <p className="automation-credit-note">
        Automation uses credits while Jobifai is actively working. Paused and user-wait time is not charged.
      </p>}
      {props.children}
    </section>
  )
}
