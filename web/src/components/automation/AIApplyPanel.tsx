import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useEffect, useRef, useState } from 'react'
import { useSearchParams } from 'react-router-dom'
import { ArrowRight, ChevronDown, Loader2, Sparkles, X } from 'lucide-react'
import { useAuth } from '../../contexts/AuthContext'
import { settingsApi } from '../../api/settings'
import { useGeneralSettings } from '../../hooks/useGeneralSettings'
import { botApi, type ApplyURLResponse } from '../../api/bot'
import { ScorePill } from '../ScorePill'
import { inputClassName } from '../ui/input'
import { Button } from '../ui/button'
import { useQuota } from '../../hooks/useQuota'
import { ApplicationInputBanner } from '../applicationInput/ApplicationInputBanner'
import { useApplicationInputRequests } from '../../hooks/useApplicationInput'
import { mergeApplicationInput, useApplicationInputOutcomes } from '../../state/applicationInputStore'

function supportedApplySite(raw: string): 'seek' | 'linkedin' | null {
  try {
    const url = new URL(raw.trim())
    if (url.protocol !== 'https:' || url.username || url.password || url.port) return null
    const host = url.hostname.toLowerCase()
    if ((host === 'seek.com' || host.endsWith('.seek.com') || host === 'seek.com.au' || host.endsWith('.seek.com.au')) && /^\/job\/[0-9]+\/?$/.test(url.pathname)) return 'seek'
    if ((host === 'linkedin.com' || host.endsWith('.linkedin.com')) && /^\/jobs\/view\/(?:[0-9]+|[^/]+-[0-9]+)\/?$/.test(url.pathname)) return 'linkedin'
    return null
  } catch {
    return null
  }
}

export function AIApplyPanel({ dryRun = false }: { dryRun?: boolean } = {}) {
  const [searchParams, setSearchParams] = useSearchParams()
  const [open, setOpen] = useState(searchParams.get('tab') === 'apply')
  const { user } = useAuth()
  const { aiDisabled } = useQuota()
  const { data: general } = useGeneralSettings()
  const [selectedMarket, setMarket] = useState<string>()
  const market = selectedMarket ?? general?.default_resume_market ?? ''
  const { data: markets = [] } = useQuery({ queryKey: ['markets'], queryFn: settingsApi.markets.list, enabled: open })
  const { data: applyPreferences } = useQuery({ queryKey: ['settings-preferences'], queryFn: settingsApi.preferences.get, enabled: open })
  const applyStorageKey = 'jobifai:ai-apply:' + user?.id
  const qc = useQueryClient()
  const [cancelError, setCancelError] = useState('')
  const [applyStarting, setApplyStarting] = useState(false)
  const [applyRoleId, setApplyRoleId] = useState('')
  const restoredApplyRoleTask = useRef('')
  const [applyError, setApplyError] = useState<string | null>(null)
  const [savedApplyDraft] = useState(() => {
    try { return JSON.parse(localStorage.getItem(applyStorageKey) ?? 'null') as { url?: string; response?: ApplyURLResponse; dismissedTaskId?: string; draftEdited?: boolean } | null } catch { return null }
  })
  const applyDraftEdited = useRef((savedApplyDraft?.draftEdited !== false && typeof savedApplyDraft?.url === 'string') || !!searchParams.get('url'))
  const dismissedApplyTask = useRef(savedApplyDraft?.dismissedTaskId ?? '')
  const freshApplyLink = useRef(!!searchParams.get('url'))
  const [applyUrl, setApplyUrl] = useState<string>(() => {
    if (searchParams.get('url')) return searchParams.get('url')!
    return typeof savedApplyDraft?.url === 'string' ? savedApplyDraft.url : ''
  })
  const [applyResponse, setApplyResponse] = useState<ApplyURLResponse | null>(() => {
    return savedApplyDraft?.response ?? null
  })
  const applyTaskKey = ['ai-apply-task', user?.id]
  const { data: applyTaskData, isPending: applyTaskPending, isError: applyTaskUnavailable, refetch: refreshApplyTask } = useQuery({
    queryKey: applyTaskKey,
    queryFn: botApi.currentApplyTask,
    enabled: !!user,
    refetchInterval: query => query.state.data?.task?.state === 'running' ? 2000 : false,
    refetchOnWindowFocus: true,
  })
  const applyTask = applyTaskData?.task
  const applyLoading = applyStarting || applyTask?.state === 'running'
  const pendingApplyRequest = useRef<{ id: string; fingerprint: string } | null>(null)
  useEffect(() => {
    if (searchParams.get('tab') !== 'apply') return
    setOpen(true)
    const incomingUrl = searchParams.get('url')
    if (incomingUrl) {
      applyDraftEdited.current = true
      freshApplyLink.current = true
      setApplyError(null)
      setApplyUrl(incomingUrl)
      setApplyResponse(null)
    }
    const next = new URLSearchParams(searchParams)
    next.delete('url')
    next.delete('tab')
    setSearchParams(next, { replace: true })
  }, [searchParams, setSearchParams])
  useEffect(() => {
    if (!applyTask) return
    if (restoredApplyRoleTask.current !== applyTask.id) {
      restoredApplyRoleTask.current = applyTask.id
      if (applyTask.market) setMarket(applyTask.market)
      setApplyRoleId(applyTask.target_role_id ?? '')
    }
    if (freshApplyLink.current && applyTask.state !== 'running') {
      dismissedApplyTask.current = applyTask.id
      freshApplyLink.current = false
    }
    if (applyTask.state === 'running' && !applyDraftEdited.current && !searchParams.get('url')) {
      applyDraftEdited.current = true
      setApplyUrl(applyTask.url)
    }
    if (dismissedApplyTask.current !== applyTask.id && applyTask.url === applyUrl.trim()) {
      setApplyResponse(applyTask.response ?? null)
      setApplyError(applyTask.error ?? null)
    }
  }, [applyTask, applyUrl, searchParams])
  useEffect(() => {
    if (applyTask?.state && applyTask.state !== 'running') {
      void qc.invalidateQueries({ queryKey: ['bot-status'] })
      void qc.invalidateQueries({ queryKey: ['review-pending'] })
      void qc.invalidateQueries({ queryKey: ['jobs-stats'] })
      void qc.invalidateQueries({ queryKey: ['jobs-applied'] })
      void qc.invalidateQueries({ queryKey: ['jobs-cannot-apply'] })
      void qc.invalidateQueries({ queryKey: ['documents'] })
    }
  }, [applyTask?.id, applyTask?.state, qc])
  useEffect(() => {
    // An explicit empty draft must survive navigation, just like a populated one.
    try { localStorage.setItem(applyStorageKey, JSON.stringify({ response: applyResponse, url: applyUrl, draftEdited: applyDraftEdited.current, dismissedTaskId: dismissedApplyTask.current })) } catch { /* Live work remains available from the server. */ }
  }, [applyResponse, applyUrl, applyStorageKey])
  function cancelApply() {
    if (applyTask?.state === 'running' && !applyStarting) {
      setCancelError('')
      void botApi.cancelApplyTask(applyTask.id).then(() => refreshApplyTask()).catch((e: unknown) => {
        setCancelError(e instanceof Error ? e.message : 'Cancellation failed')
      })
    }
  }

  async function runApply(force = false) {
    if (applyLoading || !supportedApplySite(applyUrl)) return
    setCancelError('')
    setApplyStarting(true)
    freshApplyLink.current = false
    setApplyError(null)
    if (!force) setApplyResponse(null)
    const fingerprint = JSON.stringify([applyUrl, market, force, applyRoleId, dryRun])
    const id = pendingApplyRequest.current?.fingerprint === fingerprint ? pendingApplyRequest.current.id : crypto.randomUUID()
    pendingApplyRequest.current = { id, fingerprint }
    try {
      const task = dryRun
        ? await botApi.startApplyTask(id, applyUrl, market, false, applyRoleId, true)
        : await botApi.startApplyTask(id, applyUrl, market, force, applyRoleId)
      pendingApplyRequest.current = null
      qc.setQueryData(applyTaskKey, { task })
      void qc.invalidateQueries({ queryKey: ['bot-status'] })
      void refreshApplyTask()
    } catch (e: unknown) {
      setApplyError(e instanceof Error ? e.message : 'Apply failed')
      void refreshApplyTask()
    } finally {
      setApplyStarting(false)
    }
  }

  async function applyAnyway() {
    await runApply(true)
  }

  async function skipJob() {
    if (!applyResponse?.job_id) return
    try { await botApi.reviewReject(applyResponse.job_id) } catch { /* ignore */ }
    setApplyResponse(null)
  }
  const taskInput = applyTask?.input_request_id || applyTask?.response?.input_request_id
  const taskMatchesDraft = applyTask?.url === applyUrl.trim() && dismissedApplyTask.current !== applyTask?.id
  const resultStatus = applyLoading ? applyTask?.response?.status
    : applyResponse?.status ?? (taskMatchesDraft ? applyTask?.response?.status : undefined)
  const inputCandidate = applyLoading ? taskInput
    : applyResponse?.input_request_id || (taskMatchesDraft ? taskInput : undefined)
  const pendingQuestionId = (applyLoading || resultStatus === 'awaiting_input' || resultStatus === 'input_deferred') && resultStatus !== 'skipped'
    ? inputCandidate : undefined
  const questions = useApplicationInputRequests(!!pendingQuestionId)
  const questionOutcomes = useApplicationInputOutcomes(user?.id ?? '')
  const currentQuestion = mergeApplicationInput(questions.data?.items ?? [], questionOutcomes).find(entry => entry.item.id === pendingQuestionId)
  const questionNeedsAnswer = currentQuestion && !currentQuestion.outcome && (currentQuestion.item.state === 'waiting' || currentQuestion.item.state === 'deferred')
  const applyInputRequestId = pendingQuestionId && !questions.isError && questionNeedsAnswer ? pendingQuestionId : undefined
  const inputSkipped = resultStatus === 'skipped' || currentQuestion?.item.state === 'skipped' || currentQuestion?.outcome?.kind === 'skipped'
  const readyToRetry = currentQuestion?.item.state === 'answered' && currentQuestion.outcome?.kind !== 'retried'
  const applySite = supportedApplySite(applyUrl)
  const canStartApply = !aiDisabled && !applyLoading && !applyTaskPending && !applyTaskUnavailable && !!applySite

  const status = inputSkipped ? 'Skipped' : pendingQuestionId && questions.isPending ? 'Checking questions'
    : applyInputRequestId ? 'Action needed' : applyLoading ? 'Running'
    : resultStatus === 'input_deferred' ? readyToRetry ? 'Ready to retry' : 'Deferred'
    : applyError && applyTask?.state === 'cancelled' ? 'Cancelled'
    : applyError ? 'Failed' : applyResponse?.status === 'applied' ? 'Applied'
    : applyResponse?.status === 'dry_run' ? 'Dry run complete'
    : applyResponse?.status === 'pending_review' ? 'Awaiting review'
    : applyResponse?.status === 'score_warning' ? 'Review score' : ''
  return (
    <div className="ai-apply">
      <ApplicationInputBanner />
      <button type="button" className="ai-toggle" aria-label={status ? `AI Apply ${status}` : 'AI Apply'} aria-expanded={open} aria-controls="ai-apply-form" onClick={() => setOpen(!open)}>
        <Sparkles size={15} /> AI Apply
        {status && <span role="status">{status}</span>}
        <ChevronDown size={15} className={open ? 'rotate-180' : ''} />
      </button>
      <div id="ai-apply-form" hidden={!open} className="space-y-3">
        <p id="ai-apply-supported-sites" className="text-sm text-[var(--color-text-muted)]">
          AI Apply supports only Seek Quick Apply and LinkedIn Easy Apply jobs. We check the listing's application type before evaluating the job or preparing documents.
        </p>
        {applyLoading ? (
          <div className="flex items-center gap-3">
            <div className="min-w-0 flex-1 text-sm">
              {applyInputRequestId
                ? <p>AI Apply needs your answer</p>
                : <p className="flex items-center gap-2"><Loader2 size={14} className="animate-spin" />AI Apply is running</p>}
              <p className="truncate text-xs">{applyTask?.url ?? applyUrl}</p>
            </div>
            <Button type="button" variant="secondary" disabled={applyStarting || applyTask?.state !== 'running'} onClick={cancelApply}>Cancel</Button>
          </div>
        ) : (
          <form className="ai-fields" onSubmit={e => { e.preventDefault(); if (canStartApply) void runApply() }}>
            <label>Job posting URL
              <input value={applyUrl} onChange={e => {
                applyDraftEdited.current = true
                dismissedApplyTask.current = applyTask?.id ?? ''
                setApplyUrl(e.target.value)
                setApplyResponse(null)
                setApplyError(null)
                pendingApplyRequest.current = null
              }} disabled={applyLoading}
                aria-describedby="ai-apply-supported-sites"
                aria-invalid={!!applyUrl.trim() && !applySite}
                placeholder="https://linkedin.com/jobs/view/… or https://seek.com.au/job/…"
                className={inputClassName.replace('py-2', 'py-2.5')}
              />
            </label>
            <label>Target Role
              <select value={applyRoleId} onChange={e => setApplyRoleId(e.target.value)} className={inputClassName}>
                <option value="">Use existing defaults</option>
                {applyPreferences?.target_roles?.map(role => <option key={role.id} value={role.id}>{role.title}</option>)}
              </select>
            </label>
            <label>Market
              <select value={market} onChange={e => setMarket(e.target.value)} className={inputClassName}>
                <option value="">Default</option>
                {markets.map(m => <option key={m.yaml_file} value={m.name}>{m.name}</option>)}
              </select>
            </label>
            <button type="submit" className="ai-submit" disabled={!canStartApply}>{dryRun ? 'Run without submitting' : 'Apply now'}</button>
          </form>
        )}
        {!!applyUrl.trim() && !applySite && !applyLoading && <p role="alert" className="text-sm text-[var(--color-warn)]">Enter a direct HTTPS Seek job URL or LinkedIn job URL. Other sites and search-page URLs are not supported.</p>}
        {cancelError && applyLoading && <p role="alert">{cancelError}</p>}
        {aiDisabled && !applyLoading && <p className="text-sm">AI credits used up.</p>}
        {pendingQuestionId && questions.isError && <div role="alert" className="text-sm text-[var(--color-warn)]">
          Could not check this application's question status.
          <button type="button" onClick={() => void questions.refetch()} className="ml-2 underline">Refresh questions</button>
        </div>}
        {applyTaskUnavailable && (
          <div role="alert" className="text-sm text-[var(--color-warn)]">
            Could not restore AI Apply status. Check it before starting another application.
            <button type="button" onClick={() => void refreshApplyTask()} className="ml-2 underline">Refresh status</button>
          </div>
        )}

        {applyError && !applyLoading && !applyInputRequestId && (
          <div className="relative rounded-xl border border-red-500/30 bg-red-500/5 p-5">
            <button aria-label="Dismiss result" onClick={() => setApplyError(null)}
              className="absolute top-3 right-3 text-[var(--color-text-dim)] hover:text-[var(--color-text-muted)] transition-colors">
              <X size={14} />
            </button>
            <p className="text-sm font-medium text-red-400">{applyTask?.state === 'cancelled' ? 'Application cancelled' : 'Application failed'}</p>
            <p className="text-sm text-[var(--color-text-muted)] mt-1">{applyError}</p>
          </div>
        )}

        {inputSkipped && !applyLoading && (
          <div className="rounded-xl border border-slate-500/30 bg-slate-500/5 p-5">
            <p className="text-sm font-medium">Application skipped</p>
            <p className="mt-1 text-sm text-[var(--color-text-muted)]">You skipped this application. No answer is needed.</p>
          </div>
        )}
        {applyResponse?.status === 'input_deferred' && !inputSkipped && !applyLoading && (
          <p className="text-sm text-[var(--color-text-muted)]">{readyToRetry
            ? 'Your answer is saved. Open View questions to retry this application.'
            : 'This application is deferred. Open View questions to review it.'}</p>
        )}
        {applyResponse?.status === 'dry_run' && !applyLoading && <p>Final review reached. No application submitted.</p>}
        {applyResponse?.status === 'pending_review' && !applyLoading && (
          <p role="status">Saved for review. No application was submitted. <a className="underline" href="/review">Open review queue</a></p>
        )}
        {applyResponse?.status === 'already_applied' && !applyLoading && (
          <div className="relative rounded-xl border border-sky-500/30 bg-sky-500/5 p-5">
            <button aria-label="Dismiss result" onClick={() => setApplyResponse(null)}
              className="absolute top-3 right-3 text-[var(--color-text-dim)] hover:text-[var(--color-text-muted)] transition-colors">
              <X size={14} />
            </button>
            <p className="text-sm font-medium text-sky-400">Already applied</p>
            <p className="text-sm text-[var(--color-text-muted)] mt-1">
              You've already applied to <strong>{applyResponse.role}</strong> at <strong>{applyResponse.company}</strong>.
            </p>
          </div>
        )}

        {applyResponse?.status === 'not_easy_apply' && !applyLoading && (
          <div className="relative rounded-xl border border-slate-500/30 bg-slate-500/5 p-5">
            <button aria-label="Dismiss result" onClick={() => setApplyResponse(null)}
              className="absolute top-3 right-3 text-[var(--color-text-dim)] hover:text-[var(--color-text-muted)] transition-colors">
              <X size={14} />
            </button>
            <p className="text-sm font-medium text-[var(--color-text-muted)]">{applySite === 'seek' ? 'Seek Quick Apply required' : 'LinkedIn Easy Apply required'}</p>
            <p className="text-sm text-[var(--color-text-dim)] mt-1">
              {applyResponse.role && applyResponse.company
                ? <><strong>{applyResponse.role}</strong> at <strong>{applyResponse.company}</strong>. </>
                : null}
              {applyResponse.message ?? (applySite === 'seek' ? 'AI Apply works only with Seek Quick Apply jobs.' : 'AI Apply works only with LinkedIn Easy Apply jobs.')}
            </p>
          </div>
        )}

        {applyResponse?.status === 'score_warning' && !applyLoading && (
          <div className="rounded-xl border border-amber-500/40 bg-amber-500/8 p-5 space-y-4">
            <div className="flex items-start justify-between gap-3">
              <div className="space-y-1">
                <p className="text-sm font-medium text-amber-300">Score below your threshold</p>
                <p className="text-xs text-amber-400/80">
                  <strong>{applyResponse.role}</strong> at <strong>{applyResponse.company}</strong>
                </p>
              </div>
              <ScorePill score={applyResponse.score!} />
            </div>
            {applyResponse.reasoning && (
              <p className="text-sm text-[var(--color-text-muted)] leading-relaxed">{applyResponse.reasoning}</p>
            )}
            <div className="flex gap-3">
              {!dryRun && <Button variant="primary" fullWidth disabled={applyLoading || aiDisabled} loading={applyLoading} onClick={applyAnyway}>
                Apply anyway
              </Button>}
              <Button variant="secondary" fullWidth disabled={applyLoading} onClick={skipJob}>
                Skip
              </Button>
            </div>
          </div>
        )}

        {applyResponse?.status === 'applied' && !applyLoading && (
          <div className="rounded-xl border border-emerald-500/30 bg-emerald-500/5 p-5 space-y-3">
            <p className="text-sm font-medium text-emerald-400">Applied ✓</p>
            <p className="text-sm text-[var(--color-text-muted)]">
              Successfully applied to <strong>{applyResponse.role}</strong> at <strong>{applyResponse.company}</strong>.
            </p>
            <a href="/jobs/applied" className="flex items-center gap-1.5 text-sm text-[var(--color-accent)] hover:underline transition-colors">
              View Applied Jobs <ArrowRight size={14} />
            </a>
          </div>
        )}
      </div>
    </div>
  )
}
