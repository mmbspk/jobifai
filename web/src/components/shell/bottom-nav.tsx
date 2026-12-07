import { useState } from 'react'
import { NavLink, useLocation, useNavigate } from 'react-router-dom'
import { LayoutDashboard, Briefcase, ClipboardCheck, Sparkles, Settings } from 'lucide-react'
import { cn } from '../../lib'
import { useManualReview, usePendingReviews } from '../../hooks/useManualReview'
import { DialogRoot, DialogTrigger, DialogContent } from '../ui/dialog'
import { featureToneForPath } from '../../lib/featureTheme'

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
  { to: '/#logs', label: 'Logs' },
] as const

export function AppBottomNav() {
  const [jobsOpen, setJobsOpen] = useState(false)
  const location = useLocation()
  const navigate = useNavigate()
  const review = useManualReview()
  const { data: pending } = usePendingReviews()
  const pendingCount = pending?.length ?? 0

  const logsActive = location.pathname === '/' && location.hash === '#logs'
  const jobsActive = logsActive || JOB_LINKS.some(j => location.pathname.startsWith(j.to))

  return (
    <nav
      className="app-bottom-nav fixed bottom-0 left-0 right-0 z-40 border-t border-[var(--color-border)] bg-[var(--color-surface)]/96 backdrop-blur-xl md:hidden"
      style={{ paddingBottom: 'max(10px, env(safe-area-inset-bottom))' }}
    >
      <div className="flex max-w-lg mx-auto">
        {TABS.filter(tab => !('to' in tab) || tab.to !== '/review' || review.enabled).map(tab => {
          if ('key' in tab && tab.key === 'jobs') {
            return (
              <DialogRoot key="jobs" open={jobsOpen} onOpenChange={setJobsOpen}>
                <DialogTrigger asChild>
                  <button
                    type="button"
                    className={cn(
                      'flex-1 flex flex-col items-center justify-center gap-1 py-2 min-h-[56px] text-[0.65rem] transition-colors',
                      jobsActive
                        ? 'text-[var(--color-accent)]'
                        : 'text-[var(--color-text-dim)]',
                    )}
                  >
                    <Briefcase size={20} strokeWidth={jobsActive ? 2.2 : 1.8} />
                    Jobs
                  </button>
                </DialogTrigger>
                <DialogContent title="Jobs" description="Application history, matches, and documents">
                  <ul className="space-y-1">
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
              aria-current={to === '/' && logsActive ? false : undefined}
              end={end}
              className={({ isActive }) =>
                cn(
                  'flex-1 flex flex-col items-center justify-center gap-1 py-2 min-h-[56px] text-[0.65rem] relative transition-colors',
                  isActive && !(to === '/' && logsActive)
                    ? 'text-[var(--color-accent)]'
                    : 'text-[var(--color-text-dim)]',
                )
              }
            >
              {({ isActive }) => (
                <>
                  <div className="relative">
                    <Icon size={20} strokeWidth={isActive && !(to === '/' && logsActive) ? 2.2 : 1.8} />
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
