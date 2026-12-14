import { useEffect, useState, useSyncExternalStore } from 'react'
import { useQuery } from '@tanstack/react-query'
import { applicationInputApi } from '../api/applicationInput'
import { ApiError } from '../api/client'
import { useAuth } from '../contexts/AuthContext'

export const APPLICATION_INPUT_SUMMARY_KEY = ['application-input-summary'] as const
export const APPLICATION_INPUT_REQUESTS_KEY = ['application-input-requests'] as const

const unavailable = (error: unknown) => error instanceof ApiError && error.status === 404

export function useApplicationInputSummary() {
  const { user } = useAuth()
  const query = useQuery({
    queryKey: APPLICATION_INPUT_SUMMARY_KEY,
    queryFn: applicationInputApi.summary,
    enabled: !!user,
    retry: false,
    refetchInterval: q => unavailable(q.state.error) ? false : (q.state.data?.waiting ?? 0) > 0 ? 3_000 : 10_000,
  })
  const waiting = query.data?.waiting ?? 0
  const deferred = query.data?.deferred ?? 0
  return { ...query, waiting, deferred, total: waiting + deferred, intakePaused: !!query.data?.intake_paused }
}

// The full list polls only while the queue or an inline question is visible.
// poll=false reads it once, for the ready-to-retry link when nothing is waiting.
export function useApplicationInputRequests(enabled: boolean, poll = true) {
  const { user } = useAuth()
  return useQuery({
    queryKey: APPLICATION_INPUT_REQUESTS_KEY,
    queryFn: applicationInputApi.requests,
    enabled: enabled && !!user,
    retry: false,
    refetchInterval: enabled && poll ? 10_000 : false,
  })
}

const subscribeOnline = (l: () => void) => {
  window.addEventListener('online', l)
  window.addEventListener('offline', l)
  return () => { window.removeEventListener('online', l); window.removeEventListener('offline', l) }
}

export function useOnline() {
  return useSyncExternalStore(subscribeOnline, () => navigator.onLine, () => true)
}

// Seconds until the deadline, or null when there is no live countdown.
export function useCountdown(deadline?: string) {
  const end = deadline ? Date.parse(deadline) : NaN
  const [now, setNow] = useState(() => Date.now())
  useEffect(() => {
    if (Number.isNaN(end)) return
    setNow(Date.now())
    const timer = setInterval(() => {
      const t = Date.now()
      setNow(t)
      if (t >= end) clearInterval(timer)
    }, 1000)
    return () => clearInterval(timer)
  }, [end])
  if (Number.isNaN(end)) return null
  return Math.max(0, Math.ceil((end - now) / 1000))
}
