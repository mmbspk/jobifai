import { useState } from 'react'
import { Sidebar } from './Sidebar'
import { BottomNav } from './BottomNav'
import { Link, Outlet, useLocation } from 'react-router-dom'
import type { ReactNode } from 'react'
import { cn } from '../lib'
import { Bell, Moon, Sun } from 'lucide-react'
import { JobifaiLogo } from './brand/JobifaiLogo'
import { useTheme } from '../hooks/useTheme'
import { EmailVerificationBanner } from './auth/EmailVerificationBanner'
import { ApplicationAnswerNotice } from './settings/ApplicationAnswerNotice'
import { useManualReview } from '../hooks/useManualReview'
import { featureToneForPath } from '../lib/featureTheme'

export function Layout({ children }: { readonly children?: ReactNode }) {
  const review = useManualReview()
  const location = useLocation()
  const isAdmin = location.pathname.startsWith('/admin')
  const { theme, toggle } = useTheme()
  const [collapsed, setCollapsed] = useState(
    () => localStorage.getItem('sidebar-collapsed') === 'true',
  )

  function toggleCollapsed() {
    setCollapsed(c => {
      const next = !c
      localStorage.setItem('sidebar-collapsed', String(next))
      return next
    })
  }

  return (
    <div className="app-layout min-h-dvh bg-[var(--color-background)]">
      <Sidebar collapsed={collapsed} onToggle={toggleCollapsed} showBrand={false} />
      <BottomNav />
      <header className="app-topbar">
        <Link to="/" aria-label="Jobifai home"><JobifaiLogo markSize={25} className="text-xl" /></Link>
        <div className="app-topbar-actions">
          <Link to="/settings/plan" className="text-[var(--color-accent)]">Plan &amp; credits</Link>
          <button type="button" onClick={toggle} aria-label={theme === 'dark' ? 'Switch to light mode' : 'Switch to dark mode'} className="flex h-11 w-11 items-center justify-center text-[var(--color-text-muted)]">
            {theme === 'dark' ? <Sun size={18} /> : <Moon size={18} />}
          </button>
          {review.enabled && <Link to="/review" aria-label="Open review queue" className="flex h-11 w-11 items-center justify-center text-[var(--color-text-muted)]">
            <Bell size={18} />
          </Link>}
        </div>
      </header>
      <main
        className={cn(
          'app-content',
          !collapsed && 'app-content-expanded',
        )}
      >
        <div className={cn('app-content-inner', isAdmin && 'is-admin')} data-tone={featureToneForPath(location.pathname)}>
          <EmailVerificationBanner />
          <ApplicationAnswerNotice enabled={!isAdmin} />
          {children ?? <Outlet />}
        </div>
      </main>
    </div>
  )
}
