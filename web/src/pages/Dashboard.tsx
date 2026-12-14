import { useQuery } from '@tanstack/react-query'
import { useEffect, useLayoutEffect, useRef, useState, type CSSProperties } from 'react'
import { ChevronRight } from 'lucide-react'
import { Link, useLocation, useNavigate } from 'react-router-dom'
import { useBot } from '../hooks/useBot'
import { useLogs } from '../hooks/useLogs'
import { LogPanel } from '../components/LogPanel'
import { BotStatusCard } from '../components/automation/BotStatusCard'
import { PageHeader } from '../components/shell/PageHeader'
import { dashboardGreeting } from '../lib/dashboardGreeting'
import { Button } from '../components/Button'
import { jobsApi } from '../api/jobs'
import { useManualReview, usePendingReviews } from '../hooks/useManualReview'
import type { Platform } from '../types'
import { useAuth } from '../contexts/AuthContext'
import { ScorePill } from '../components/ScorePill'
import { DashboardOverview } from '../components/dashboard/WorkspacePanels'
import { SetupGuide } from '../components/onboarding/SetupGuide'
import { useSetupReadiness } from '../hooks/useSetupReadiness'
import { useQuota } from '../hooks/useQuota'
import { quotaBlockMessage } from '../lib/quotaMessages'
import { ApplicationInputBanner } from '../components/applicationInput/ApplicationInputBanner'

function focusLogs() {
  const panel = document.getElementById('logs')
  panel?.scrollIntoView({ block: 'start' })
  panel?.querySelector<HTMLElement>('[role="region"]')?.focus({ preventScroll: true })
}

export function Dashboard() {
  const navigate = useNavigate()
  const location = useLocation()
  const primaryRef = useRef<HTMLDivElement>(null)
  const [logsHeight, setLogsHeight] = useState<number>()
  useLayoutEffect(() => {
    const primary = primaryRef.current
    if (!primary) return
    const measure = () => {
      const height = primary.getBoundingClientRect().height
      if (height > 0) setLogsHeight(Math.ceil(height))
    }
    measure()
    const observer = typeof ResizeObserver === 'undefined' ? undefined : new ResizeObserver(measure)
    observer?.observe(primary)
    window.addEventListener('resize', measure)
    return () => { observer?.disconnect(); window.removeEventListener('resize', measure) }
  }, [])
  function viewLogs() { navigate('/#logs'); focusLogs() }
  useEffect(() => {
    if (location.hash === '#logs') focusLogs()
  }, [location.hash])
  const { user } = useAuth()
  const review = useManualReview()
  const { status, start, stop, pause, resume, startError } = useBot()
  const setup = useSetupReadiness()
  const { aiDisabled, data: quota } = useQuota()
  const quotaHint = aiDisabled ? quotaBlockMessage(quota?.block_code, quota?.plan) : undefined
  const { lines, connected, displayedRunId, clear, wipe } = useLogs(user?.id ?? '')
  const [platform, setPlatform] = useState<Platform>('linkedin')

  // Detect run transitions via status polling and clear old-run lines from the buffer.
  const prevRunIdRef = useRef(status?.automation_run_id ?? '')
  useEffect(() => {
    const cur = status?.automation_run_id ?? ''
    const prev = prevRunIdRef.current
    if (cur && cur !== prev) {
      // A new run started. clear() keeps any early WS lines for `cur` and
      // invalidates any in-flight seed for the old run.
      clear(cur)
    }
    prevRunIdRef.current = cur
  }, [status?.automation_run_id, clear])

  // hasHistory: lines in the buffer belong to a previous run (not the active one)
  const hasHistory = displayedRunId !== '' && displayedRunId !== (status?.automation_run_id ?? '')

  const state = status?.state ?? 'idle'
  const isActive = state === 'running' || state === 'paused' || state === 'pending_review'
  const isRunning = state === 'running' || (state === 'pending_review' && review.enabled)
  const isPaused = state === 'paused'

  const { data: stats } = useQuery({
    queryKey: ['jobs-stats'],
    queryFn: jobsApi.stats,
    staleTime: 10_000,
    refetchInterval: isActive ? 10_000 : false,
  })

  const { data: pending } = usePendingReviews(isActive ? 30_000 : false)
  const { data: topMatches = [] } = useQuery({
    queryKey: ['jobs-top-matches', 'dashboard-preview'],
    queryFn: () => jobsApi.topMatches({ limit: 3, offset: 0 }),
    staleTime: 60_000,
    refetchInterval: isActive ? 30_000 : false,
  })

  const pendingCount = pending?.length ?? 0
  const firstName = user?.display_name?.trim().split(/\s+/)[0]
  const greeting = `${dashboardGreeting()}${firstName ? `, ${firstName}` : ''}`

  const description = state === 'pending_review'
    ? review.enabled
      ? 'Automation is waiting for your review before submission.'
      : 'Automation is waiting on previously queued applications. Your progress is preserved.'
    : isRunning
    ? pendingCount > 0
      ? `Automation is working. ${pendingCount} application${pendingCount === 1 ? '' : 's'} need your review.`
      : 'Automation is working and your latest activity is shown below.'
    : pendingCount > 0
      ? `${pendingCount} application${pendingCount === 1 ? '' : 's'} need your review before submission.`
      : review.enabled ? 'Your search, applications, and review controls are ready.' : 'Your search and application controls are ready.'

  return (
    <div className="dashboard-page">
      <PageHeader
        eyebrow="Your workspace"
        title={greeting}
        description={description}
        actions={<Button variant="secondary" size="sm" onClick={() => navigate('/settings/application')}>Application settings</Button>}
      />

      <ApplicationInputBanner />

      <SetupGuide
        steps={setup.steps}
        ready={setup.ready}
        progress={setup.progress}
        nextStep={setup.nextStep}
        loading={setup.loading}
        onRefresh={setup.refresh}
      />

      <div className="dashboard-grid">
        <div className="dashboard-primary" ref={primaryRef}>
          <BotStatusCard
            onViewLogs={viewLogs}
            status={status}
            state={state}
            platform={platform}
            onPlatformChange={setPlatform}
            startError={startError}
            pendingReviewCount={pendingCount}
            manualReviewEnabled={review.enabled}
            isActive={isActive}
            isRunning={isRunning}
            isPaused={isPaused}
            setupReady={setup.ready}
            setupHint={setup.nextStep?.title}
            aiDisabled={aiDisabled}
            quotaHint={quotaHint}
            onStart={() => start.mutate(platform)}
            onStop={() => stop.mutate()}
            onPause={() => pause.mutate()}
            onResume={() => resume.mutate()}
            startPending={start.isPending}
            stopPending={stop.isPending}
            pausePending={pause.isPending}
            resumePending={resume.isPending}
          />

          <DashboardOverview stats={stats} pending={pending} reviewEnabled={review.enabled} />

          <section data-tone="lavender" className="feature-panel dashboard-matches" aria-labelledby="matches-heading">
            <div className="workspace-panel-head">
              <div>
                <h2 id="matches-heading">Your top matches</h2>
                <p>Roles worth a closer look.</p>
              </div>
              <Link to="/generate?tab=evaluate" className="workspace-control">Evaluate a job ↗</Link>
            </div>
            <table className="workspace-match-table">
              <thead><tr><th scope="col">Role &amp; employer</th><th scope="col" className="match-location">Location</th><th scope="col">Fit</th></tr></thead>
              <tbody>{topMatches.map(job => (
                <tr key={job.job_id}>
                  <td><Link to="/jobs/top-matches" className="workspace-match-role">
                    <span className="employer-initial" aria-hidden="true">{(job.company || '?').trim().charAt(0).toUpperCase()}</span>
                    <span><strong>{job.role}</strong><span>{job.company}</span></span>
                  </Link></td>
                  <td className="match-location">{job.location || 'Not available'}</td>
                  <td><>{job.suitability_score != null ? <ScorePill score={job.suitability_score} compact outOfTen className="workspace-score" /> : <span className="workspace-fit">Unscored</span>}</></td>
                </tr>
              ))}</tbody>
            </table>
            {topMatches.length === 0 && <div className="workspace-empty">
              <p>No strong manual matches yet.</p>
              <Link to="/generate?tab=evaluate">Evaluate a role</Link>
            </div>}
            {topMatches.length > 0 && <Link to="/jobs/top-matches" className="workspace-panel-footer">View all matches <ChevronRight size={12} /></Link>}
          </section>

        </div>

        <div className="dashboard-logs" data-tone="sky" id="logs" style={{ '--dashboard-log-height': logsHeight ? logsHeight + 'px' : undefined } as CSSProperties}>
          <LogPanel lines={lines} connected={connected} hasHistory={hasHistory} onClear={wipe} currentJob={status?.current_job} searchAlwaysVisible className="h-full" />
        </div>
      </div>
    </div>
  )
}
