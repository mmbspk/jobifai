import { useRef, useState } from 'react'
import { NavLink, useLocation, useNavigate } from 'react-router-dom'
import { LayoutDashboard, Briefcase, ClipboardCheck, Sparkles, Settings } from 'lucide-react'
import { cn } from '../../lib'
import { useManualReview, usePendingReviews } from '../../hooks/useManualReview'
import { DialogRoot, DialogTrigger, DialogContent } from '../ui/dialog'
import { featureToneForPath } from '../../lib/featureTheme'
import { useAuth } from '../../contexts/AuthContext'
import { useApplicationInputSummary } from '../../hooks/useApplicationInput'
import { applicationInputStore } from '../../state/applicationInputStore'

const TABS = [
  { to: '/', icon: LayoutDashboard, label: 'Dashboard', end: true },
  { key: 'jobs', icon: Briefcase, label: 'Jobs' },
  { to: '/review', icon: ClipboardCheck, label: 'Review', badge: true },
  { to: '/generate', icon: Sparkles, label: 'Generate' },
  { to: '/settings', icon: Settings, label: 'Settings' },
] as const

const JOB_LINKS = [
  { to: '/jobs/applied', label: 'Applied' },
  { to: '/jobs/top-matches', label: 'Top Matches' },
  { to: '/jobs/skipped', label: 'Skipped' },
  { to: '/jobs/cannot-apply', label: 'Cannot Apply' },
  { to: '/documents', label: 'Documents' },
] as const

export function AppBottomNav() {
  const [jobsOpen, setJobsOpen] = useState(false)
  const [settingsOpen, setSettingsOpen] = useState(false)
  const { user } = useAuth()
  const location = useLocation()
  const navigate = useNavigate()
  const review = useManualReview()
  const { data: pending } = usePendingReviews()
  const pendingCount = pending?.length ?? 0
  const { total: inputCount } = useApplicationInputSummary()
  const jobsButton = useRef<HTMLButtonElement>(null)

  const jobsActive = JOB_LINKS.some(j => location.pathname.startsWith(j.to))

  return (
    <nav
      className="app-bottom-nav fixed bottom-0 left-0 right-0 z-40 border-t border-[var(--color-border)] bg-[var(--color-surface)]/96 backdrop-blur-xl md:hidden"
      style={{ paddingBottom: 'max(10px, env(safe-area-inset-bottom))' }}
    >
      <div className="flex max-w-lg mx-auto">
        {TABS.filter(tab => !('to' in tab) || tab.to !== '/review' || review.enabled).map(tab => {
          if ('to' in tab && tab.to === '/settings' && user?.is_admin) {
            const active = location.pathname.startsWith('/settings') || location.pathname.startsWith('/admin')
            return <DialogRoot key="settings" open={settingsOpen} onOpenChange={setSettingsOpen}>
              <DialogTrigger asChild>
                <button type="button" data-tone={featureToneForPath('/settings')} aria-current={active ? 'page' : undefined}
                  className={cn('flex-1 flex flex-col items-center justify-center gap-1 py-2 min-h-[56px] text-[0.65rem] transition-colors', active ? 'text-[var(--color-accent)]' : 'text-[var(--color-text-dim)]')}>
                  <Settings size={20} strokeWidth={active ? 2.2 : 1.8} />Settings
                </button>
              </DialogTrigger>
              <DialogContent title="Settings" description="Your application settings and administration.">
                <ul className="space-y-1">{[
                  { to: '/settings/application', label: 'Application settings' },
                  { to: '/admin/overview', label: 'Admin settings' },
                ].map(link => <li key={link.to}>
                  <button type="button" className="w-full text-left px-3 py-3 rounded-[var(--radius-md)] text-sm font-medium text-[var(--color-text)] hover:bg-[var(--color-surface-2)]"
                    onClick={() => { setSettingsOpen(false); navigate(link.to) }}>{link.label}</button>
                </li>)}</ul>
              </DialogContent>
            </DialogRoot>
          }
          if ('key' in tab && tab.key === 'jobs') {
            return (
              <DialogRoot key="jobs" open={jobsOpen} onOpenChange={setJobsOpen}>
                <DialogTrigger asChild>
                  <button
                    ref={jobsButton}
                    type="button"
                    aria-label={inputCount > 0 ? `Jobs, ${inputCount} ${inputCount === 1 ? 'application needs' : 'applications need'} your input` : undefined}
                    className={cn(
                      'flex-1 flex flex-col items-center justify-center gap-1 py-2 min-h-[56px] text-[0.65rem] transition-colors',
                      jobsActive
                        ? 'text-[var(--color-accent)]'
                        : 'text-[var(--color-text-dim)]',
                    )}
                  >
                    <div className="relative">
                      <Briefcase size={20} strokeWidth={jobsActive ? 2.2 : 1.8} />
                      {inputCount > 0 && (
                        <span aria-hidden className="absolute -top-1 -right-2 text-[9px] bg-[var(--color-accent)] text-white rounded-full min-w-[14px] h-[14px] px-0.5 flex items-center justify-center font-bold">
                          {inputCount > 9 ? '9+' : inputCount}
                        </span>
                      )}
                    </div>
                    Jobs
                  </button>
                </DialogTrigger>
                <DialogContent title="Jobs" description="Application history, matches, and documents">
                  <ul className="space-y-1">
                    {inputCount > 0 && (
                      <li>
                        <button
                          type="button"
                          className="w-full flex items-center justify-between gap-2 text-left px-3 py-3 min-h-11 rounded-[var(--radius-md)] text-sm font-semibold text-[var(--color-accent)] bg-[var(--color-accent-soft)] hover:bg-[var(--color-surface-2)]"
                          onClick={() => {
                            setJobsOpen(false)
                            applicationInputStore.open(jobsButton.current)
                          }}
                        >
                          Needs your input · {inputCount}
                        </button>
                      </li>
                    )}
                    {JOB_LINKS.map(link => (
                      <li key={link.to}>
                        <button
                          type="button"
                          className="w-full text-left px-3 py-3 rounded-[var(--radius-md)] text-sm font-medium text-[var(--color-text)] hover:bg-[var(--color-surface-2)]"
                          onClick={() => {
                            setJobsOpen(false)
                            navigate(link.to)
                          }}
                        >
                          {link.label}
                        </button>
                      </li>
                    ))}
                  </ul>
                </DialogContent>
              </DialogRoot>
            )
          }

          const { to, icon: Icon, label, end, badge } = tab as {
            to: string
            icon: typeof LayoutDashboard
            label: string
            end?: boolean
            badge?: boolean
          }

          return (
            <NavLink
              key={to}
              to={to}
              data-tone={featureToneForPath(to)}
              end={end}
              className={({ isActive }) =>
                cn(
                  'flex-1 flex flex-col items-center justify-center gap-1 py-2 min-h-[56px] text-[0.65rem] relative transition-colors',
                  isActive
                    ? 'text-[var(--color-accent)]'
                    : 'text-[var(--color-text-dim)]',
                )
              }
            >
              {({ isActive }) => (
                <>
                  <div className="relative">
                    <Icon size={20} strokeWidth={isActive ? 2.2 : 1.8} />
                    {badge && pendingCount > 0 && (
                      <span className="absolute -top-1 -right-2 text-[9px] bg-[var(--color-accent)] text-white rounded-full min-w-[14px] h-[14px] px-0.5 flex items-center justify-center font-bold">
                        {pendingCount > 9 ? '9' : pendingCount}
                      </span>
                    )}
                  </div>
                  {label}
                </>
              )}
            </NavLink>
          )
        })}
      </div>
    </nav>
  )
}
