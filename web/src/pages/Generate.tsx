import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useState, useRef, useEffect, useLayoutEffect } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import { FileText, Download, Loader2, Upload, X, AlertTriangle, ChevronDown, ArrowRight, Plus, Trash2, Copy, Check } from 'lucide-react'
import { cn, downloadBlob } from '../lib'
import { useAuth } from '../contexts/AuthContext'
import { settingsApi } from '../api/settings'
import { useGeneralSettings } from '../hooks/useGeneralSettings'
import { botApi } from '../api/bot'
import { resumeApi } from '../api/resume'
import { ApiError } from '../api/client'
import type { ApplyURLResponse } from '../api/bot'
import type { ResumeMarket } from '../types'
import { ScorePill } from '../components/ScorePill'
import { PageHeader } from '../components/shell/PageHeader'
import { EthicsVerdict } from '../components/review/EthicsVerdict'
import { inputClassName } from '../components/ui/input'
import { Button } from '../components/ui/button'
import { generationStore, useGenerationState, STEPS, type GenTab } from '../state/generationStore'
import { useQuota } from '../hooks/useQuota'
import { QuotaLimitNotice } from '../components/quota/QuotaLimitNotice'
import { CopyProfileLinks } from '../components/profile/CopyProfileLinks'
import { roleGenerationStore, useRoleGenerationState, type RoleDocumentKind } from '../state/roleGenerationStore'
import { RoleAttachmentStatus, RoleGenerationContext } from '../components/generation/RoleGenerationContext'
import { DocumentCreation } from '../components/documents/DocumentCreation'
import { isGenerateTab, lastGenerateTab, rememberGenerateTab } from '../state/generateNavigation'
import { ApplicationInputBanner } from '../components/applicationInput/ApplicationInputBanner'
import { ApplicationInputInline } from '../components/applicationInput/ApplicationInputInline'
import { useApplicationInputSummary } from '../hooks/useApplicationInput'

type Tab = GenTab | 'apply'

const TABS: { key: Tab; label: string; desc: string }[] = [
  { key: 'evaluate',  label: 'Job Fit',      desc: 'Score how well a job matches your profile' },
  { key: 'resume',    label: 'Resume',        desc: '' },
  { key: 'cover',     label: 'Cover Letter',  desc: 'AI-written cover letter' },
  { key: 'questions', label: 'Questions',     desc: 'Answer application or interview questions for a job' },
  { key: 'apply',     label: 'AI Apply',      desc: 'Apply directly from a job URL using Easy Apply / Quick Apply' },
  { key: 'salary',    label: 'Suggested Salary', desc: 'Research posted salary and comparable market ranges' },
]

const TAB_ACTIVE = 'bg-[var(--color-accent-soft)] text-[var(--color-accent)] border border-[var(--color-accent)]/30'
const TAB_IDLE = 'text-[var(--color-text-dim)] hover:text-[var(--color-text-muted)] border border-transparent'
const CHIP_ACTIVE = 'border-[var(--color-accent)]/60 bg-[var(--color-accent-soft)] text-[var(--color-accent)]'

const REGION_GROUP_LABELS: Record<string, string> = {
  global: 'Global',
  americas: 'Americas',
  europe: 'Europe',
  asia_pacific: 'Asia Pacific',
}

function marketsByRegion(markets: ResumeMarket[]): { group: string; label: string; items: ResumeMarket[] }[] {
  const order = ['global', 'americas', 'europe', 'asia_pacific']
  const buckets = new Map<string, ResumeMarket[]>()
  for (const m of markets) {
    if (m.name === 'Generic') continue
    const g = m.region_group || 'global'
    buckets.set(g, [...(buckets.get(g) ?? []), m])
  }
  for (const [, list] of buckets) {
    list.sort((a, b) => a.name.localeCompare(b.name))
  }
  const out: { group: string; label: string; items: ResumeMarket[] }[] = []
  for (const g of order) {
    const items = buckets.get(g)
    if (items?.length) out.push({ group: g, label: REGION_GROUP_LABELS[g] ?? g, items })
  }
  return out
}
const LOADING_PANEL = 'rounded-[var(--radius-lg)] border border-[var(--color-accent)]/20 bg-[var(--color-accent-soft)]/50 p-6 text-center space-y-3'
const EMPTY_ROLE_FORM = { jobUrl: '', jobDesc: '', market: '', promptHint: '', linkedinUrl: '', githubUrl: '', resumeFile: null, questions: [], salaryLocation: '' }

export function Generate() {
  const [params] = useSearchParams()
  const { user } = useAuth()
  const requestedTab = params.get('tab')
  const documentCreation = params.get('source') === 'documents'
  useEffect(() => {
    if (!documentCreation && isGenerateTab(requestedTab)) rememberGenerateTab(user?.id, requestedTab)
  }, [documentCreation, requestedTab, user?.id])
  if (documentCreation) return <DocumentCreation flowId={params.get('flow') || ''} kind={params.get('tab') === 'cover' ? 'cover_letter' : 'resume'} />
  return <GenerateTools />
}

function GenerateTools() {
  const [searchParams, setSearchParams] = useSearchParams()
  const { user } = useAuth()
  const roleId = searchParams.get('role')
  const flowId = searchParams.get('flow')
  const roleKind: RoleDocumentKind | null = searchParams.get('tab') === 'resume' ? 'resume' : searchParams.get('tab') === 'cover' ? 'cover_letter' : null
  const roleRequested = !!(roleId && flowId && roleKind)
  const applyStorageKey = 'jobifai:ai-apply:' + user?.id
  const [tab, setTab] = useState<Tab>(() => {
    const urlTab = searchParams.get('tab') as Tab | null
    if (urlTab && TABS.some(t => t.key === urlTab)) return urlTab
    return lastGenerateTab(user?.id)
  })

  const state = useGenerationState()
  const roleState = useRoleGenerationState()
  const roleReady = !!(roleRequested && roleState.context?.userId === user?.id && roleState.context?.flowId === flowId && roleState.context?.roleId === roleId && roleState.context?.kind === roleKind)
  const f = roleRequested ? roleReady ? roleState.form : EMPTY_ROLE_FORM : state.form
  const formStore = roleRequested ? roleGenerationStore : generationStore
  const [roleEntryError, setRoleEntryError] = useState<string | null>(null)
  const genTab: GenTab | null = tab === 'apply' ? null : tab
  const loading = roleRequested ? roleReady && roleState.loading : genTab ? !!state.inFlight[genTab] : false
  let pdfUrl: string | null = null
  if (tab === 'resume') pdfUrl = state.outputs.resume?.pdfUrl ?? null
  else if (tab === 'cover') pdfUrl = state.outputs.cover?.pdfUrl ?? null
  if (roleRequested) pdfUrl = roleReady ? roleState.pdfUrl ?? null : null
  const scoreResult = tab === 'evaluate' ? state.outputs.evaluate?.scoreResult ?? null : null
  const halalResult = tab === 'evaluate' ? state.outputs.evaluate?.halalResult ?? null : null
  const questionAnswers = tab === 'questions' ? state.outputs.questions?.answers ?? null : null
  const salarySuggestion = tab === 'salary' ? state.outputs.salary ?? null : null
  const error = roleRequested ? roleEntryError ?? (roleReady ? roleState.error ?? null : null) : genTab ? state.errors[genTab] ?? null : null
  const urlAlert = genTab ? !!state.urlAlerts[genTab] : false

  const [copiedIdx, setCopiedIdx] = useState<number | null>(null)
  const nextQuestionId = useRef(Math.max(0, ...f.questions.map(q => q.id)) + 1)
  const [optionsOpen, setOptionsOpen] = useState(roleRequested)
  const fileRef = useRef<HTMLInputElement>(null)
  const instructionsRef = useRef<HTMLTextAreaElement>(null)
  useLayoutEffect(() => {
    const input = instructionsRef.current
    if (!input) return
    if (!roleRequested) { input.style.height = ''; return }
    const grow = () => { input.style.height = 'auto'; input.style.height = Math.max(128, input.scrollHeight + 2) + 'px' }
    grow()
    let width = input.clientWidth
    const observer = typeof ResizeObserver === 'undefined' ? undefined : new ResizeObserver(entries => {
      const nextWidth = entries[0]?.contentRect.width
      if (nextWidth !== undefined && Math.abs(nextWidth - width) > 0.5) { width = nextWidth; grow() }
    })
    observer?.observe(input)
    window.addEventListener('resize', grow)
    return () => { observer?.disconnect(); window.removeEventListener('resize', grow) }
  }, [roleRequested, f.promptHint, optionsOpen, roleReady])

  // AI Apply tab state — persisted to localStorage so it survives tab switches and refreshes
  const qc = useQueryClient()
  const resumePdf = state.outputs.resume?.pdfUrl
  const coverPdf = state.outputs.cover?.pdfUrl
  useEffect(() => {
    if (resumePdf || coverPdf) void qc.invalidateQueries({ queryKey: ['documents'] })
  }, [qc, resumePdf, coverPdf])
  const [applyStarting, setApplyStarting] = useState(false)
  const [applyRoleId, setApplyRoleId] = useState('')
  const restoredApplyRoleTask = useRef('')
  const { data: applyPreferences, isError: rolesUnavailable } = useQuery({ queryKey: ['settings-preferences'], queryFn: settingsApi.preferences.get, enabled: tab === 'apply' || roleRequested })
  useEffect(() => {
    if (!roleRequested) { roleGenerationStore.leave(); setRoleEntryError(null); return }
    if (!user || !roleId || !flowId || !roleKind) return
    if (rolesUnavailable) { setRoleEntryError('Could not load the Target Role. Return to Preferences and try again.'); return }
    if (!applyPreferences) return
    const role = applyPreferences.target_roles?.find(r => r.id === roleId)
    if (!role) { setRoleEntryError('This Target Role is no longer available. Your saved documents remain in Documents.'); return }
    setRoleEntryError(roleGenerationStore.enter(user.id, flowId, role, roleKind) ? null : 'This generation link belongs to another role or document kind. Open a new flow from Preferences.')
  }, [applyPreferences, flowId, roleId, roleKind, roleRequested, rolesUnavailable, user])
  useEffect(() => {
    if (roleRequested) { setOptionsOpen(true); window.scrollTo({ top: 0, left: 0, behavior: 'instant' }) }
  }, [flowId, roleKind, roleRequested])
  useEffect(() => {
    if (roleReady && roleState.attachment === 'attached') {
      void qc.invalidateQueries({ queryKey: ['settings-preferences'] })
      void qc.invalidateQueries({ queryKey: ['documents'] })
      void qc.invalidateQueries({ queryKey: ['quota-status'] })
    }
  }, [qc, roleReady, roleState.attachment, roleState.versionId])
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
    const urlTab = searchParams.get('tab') as Tab | null
    if (urlTab && TABS.some(t => t.key === urlTab)) setTab(urlTab)
    const incomingUrl = searchParams.get('url')
    if (incomingUrl) {
      applyDraftEdited.current = true
      freshApplyLink.current = true
      setApplyUrl(incomingUrl)
      setApplyResponse(null)
      setApplyError(null)
      const next = new URLSearchParams(searchParams)
      next.delete('url')
      setSearchParams(next, { replace: true })
    }
  }, [searchParams, setSearchParams])
  useEffect(() => {
    if (!applyTask) return
    if (restoredApplyRoleTask.current !== applyTask.id) {
      restoredApplyRoleTask.current = applyTask.id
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
      void qc.invalidateQueries({ queryKey: ['jobs-applied'] })
      void qc.invalidateQueries({ queryKey: ['jobs-cannot-apply'] })
      void qc.invalidateQueries({ queryKey: ['documents'] })
    }
  }, [applyTask?.id, applyTask?.state, qc])
  useEffect(() => {
    // An explicit empty draft must survive navigation, just like a populated one.
    try { localStorage.setItem(applyStorageKey, JSON.stringify({ response: applyResponse, url: applyUrl, draftEdited: applyDraftEdited.current, dismissedTaskId: dismissedApplyTask.current })) } catch { /* Live work remains available from the server. */ }
  }, [applyResponse, applyUrl, applyStorageKey])

  const { data: markets = [] } = useQuery({ queryKey: ['markets'], queryFn: settingsApi.markets.list })
  const { data: generalSettings } = useGeneralSettings()
  const { data: profile, isPending: profilePending, isError: profileUnavailable, error: profileError } = useQuery({ queryKey: ['settings-resume'], queryFn: settingsApi.resume.get })
  const missingProfile = profileError instanceof ApiError && profileError.status === 404
  const { aiDisabled, data: quotaData } = useQuota()
  const { data: roleEstimate } = useQuery({ queryKey: ['role-generation-estimate', roleKind], queryFn: () => resumeApi.estimateRole(roleKind!), enabled: roleRequested })
  const hasSavedProfile = !!(profile?.summary?.trim() || profile?.skills?.some(s => s.trim()) || profile?.experience_details?.length || profile?.education_details?.length || profile?.projects?.length)

  const [marketTouched, setMarketTouched] = useState(false)
  useEffect(() => {
    if ((!roleRequested || roleReady) && (roleRequested ? !roleState.marketChosen : !marketTouched) && !f.market && generalSettings?.default_resume_market) {
      formStore.setForm({ market: generalSettings.default_resume_market })
    }
  }, [generalSettings?.default_resume_market, marketTouched, f.market, formStore, roleReady, roleRequested, roleState.marketChosen])

  function changeTab(next: Tab) {
    if (next === tab) return
    setTab(next)
    rememberGenerateTab(user?.id, next)
    setSearchParams({ tab: next })
  }

  function cancelApply() {
    if (applyTask?.state === 'running' && !applyStarting) {
      void botApi.cancelApplyTask(applyTask.id).then(() => refreshApplyTask()).catch((e: unknown) => {
        setApplyError(e instanceof Error ? e.message : 'Cancellation failed')
      })
    }
  }

  async function runApply(force = false) {
    if (applyLoading) return
    setApplyStarting(true)
    freshApplyLink.current = false
    setApplyError(null)
    if (!force) setApplyResponse(null)
    const fingerprint = JSON.stringify([applyUrl, f.market, force, applyRoleId])
    const id = pendingApplyRequest.current?.fingerprint === fingerprint ? pendingApplyRequest.current.id : crypto.randomUUID()
    pendingApplyRequest.current = { id, fingerprint }
    try {
      const task = await botApi.startApplyTask(id, applyUrl, f.market, force, applyRoleId)
      pendingApplyRequest.current = null
      qc.setQueryData(applyTaskKey, { task })
      void refreshApplyTask()
    } catch (e: unknown) {
      setApplyError(e instanceof Error ? e.message : 'Apply failed')
      void refreshApplyTask()
    } finally {
      setApplyStarting(false)
    }
  }

  async function applyJob() {
    await runApply(false)
  }

  async function applyAnyway() {
    await runApply(true)
  }

  async function skipJob() {
    if (!applyResponse?.job_id) return
    try { await botApi.reviewReject(applyResponse.job_id) } catch { /* ignore */ }
    setApplyResponse(null)
  }

  function generate(skipUrlFetch = false) {
    if (tab === 'apply') return
    if (roleRequested) { if (roleReady) void roleGenerationStore.generate(); return }
    void generationStore.startGenerate(tab, skipUrlFetch, !!generalSettings?.halal_job_filter)
  }

  const needsUrl = tab === 'evaluate' || tab === 'questions' || tab === 'salary'
  const hasJobInput = f.jobUrl.trim().startsWith('http') || f.jobDesc.trim().length > 20
  const hasQuestions = f.questions.some(q => q.value.trim().length > 0)
  const canGenerate =
    !aiDisabled &&
    !loading &&
    tab !== 'apply' &&
    (!needsUrl || hasJobInput) &&
    (tab !== 'questions' || hasQuestions)
    && (!roleRequested || (roleReady && roleState.attachment !== 'attaching' && !roleEntryError && hasSavedProfile && !profilePending && !profileUnavailable))
  const applyInputRequestId = applyResponse?.input_request_id || (applyTask && applyTask.url === applyUrl.trim() ? applyTask.input_request_id || applyTask.response?.input_request_id : undefined) || undefined
  const { total: inputTotal } = useApplicationInputSummary()
  const canStartApply = !aiDisabled && !applyLoading && !applyTaskPending && !applyTaskUnavailable && applyUrl.trim().startsWith('http')
  const filename = tab === 'cover' ? 'cover-letter.pdf' : 'resume.pdf'

  let tabDesc: string
  if (roleRequested) {
    tabDesc = 'Create a reusable document from your confirmed profile for this Target Role.'
  } else if (tab === 'resume') {
    tabDesc = hasJobInput
      ? 'AI-tailored to a job posting'
      : 'Generate from your saved profile. Add a job URL or description to tailor it'
  } else if (tab === 'cover') {
    tabDesc = hasJobInput
      ? 'AI-written cover letter tailored to a job posting'
      : 'Write a cover letter from your saved profile. Add a job posting to tailor it'
  } else if (tab === 'apply') {
    tabDesc = 'Paste a LinkedIn or Seek job URL. AI will score it, check for Easy / Quick Apply, and submit on your behalf'
  } else {
    tabDesc = TABS.find(t => t.key === tab)?.desc ?? ''
  }

  // Count active optional fields to show a badge on the collapsed panel
  const activeOpts = [f.resumeFile, f.linkedinUrl, f.githubUrl, f.promptHint].filter(Boolean).length

  // The collapsible extra options block (shared by all tabs; for base it's always inline)
  const extraOptions = (
    <div className="space-y-4">
      {/* Resume File Override, not shown for evaluate tab */}
      {tab !== 'evaluate' && !roleRequested && (
        <div>
          <p className="text-xs text-[var(--color-text-dim)] mb-2">
            Resume File <span className="opacity-50">(optional, uses saved profile if omitted)</span>
          </p>
          <input ref={fileRef} type="file" accept=".pdf,.doc,.docx,.txt" className="hidden"
            onChange={e => formStore.setForm({ resumeFile: e.target.files?.[0] ?? null })} />
          {f.resumeFile ? (
            <div className="flex items-center gap-3 px-3 py-2 rounded-lg bg-[var(--color-surface-2)] border border-[var(--color-border)]">
              <Upload size={14} className="text-[var(--color-accent)] shrink-0" />
              <span className="text-sm text-[var(--color-text)] truncate flex-1">{f.resumeFile.name}</span>
              <button onClick={() => { formStore.setForm({ resumeFile: null }); if (fileRef.current) fileRef.current.value = '' }}
                className="text-[var(--color-text-dim)] hover:text-red-400 transition-colors shrink-0">
                <X size={13} />
              </button>
            </div>
          ) : (
            <button onClick={() => fileRef.current?.click()}
              className="w-full flex items-center gap-2 px-3 py-2 rounded-lg border border-dashed border-[var(--color-border)] hover:border-[var(--color-accent)]/40 hover:bg-[var(--color-accent-soft)] transition-all text-sm text-[var(--color-text-dim)] hover:text-[var(--color-text)]">
              <Upload size={14} /> Choose file
            </button>
          )}
        </div>
      )}

      {/* LinkedIn + GitHub, not shown for evaluate tab */}
      {tab !== 'evaluate' && !roleRequested && (
        <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
          <div>
            <p className="text-xs text-[var(--color-text-dim)] mb-2">LinkedIn URL <span className="opacity-50">(optional)</span></p>
            <input value={f.linkedinUrl} onChange={e => formStore.setForm({ linkedinUrl: e.target.value })}
              placeholder="https://linkedin.com/in/yourname" className={inputClassName} />
          </div>
          <div>
            <p className="text-xs text-[var(--color-text-dim)] mb-2">GitHub URL <span className="opacity-50">(optional)</span></p>
            <input value={f.githubUrl} onChange={e => formStore.setForm({ githubUrl: e.target.value })}
              placeholder="https://github.com/yourname" className={inputClassName} />
          </div>
        </div>
      )}

      {/* Additional Instructions, not shown for evaluate tab */}
      {tab !== 'evaluate' && (
        <div>
          <label htmlFor="generate-instructions" className="block text-xs text-[var(--color-text-dim)] mb-2">Additional Instructions <span className="opacity-50">(optional)</span></label>
          <textarea ref={instructionsRef} id="generate-instructions" value={f.promptHint} onChange={e => formStore.setForm({ promptHint: e.target.value })} rows={roleRequested ? 5 : 2}
            placeholder={tab === 'cover'
              ? 'e.g. Emphasise leadership experience, keep it under 300 words'
              : 'e.g. Highlight project management experience, downplay administrative work'}
            className={roleRequested ? 'role-generation-instructions' : cn(inputClassName, 'resize-none')} />
          {roleRequested && <p className="mt-2 text-xs text-[var(--color-text-dim)]">Edit or remove these instructions before generating.</p>}
        </div>
      )}
    </div>
  )

  const GENERATE_LABEL: Record<Tab, string> = { evaluate: 'Evaluate', questions: 'Answer Questions', salary: 'Suggest Salary', resume: hasJobInput ? 'Generate' : 'Generate Base', cover: hasJobInput ? 'Generate' : 'Generate Base', apply: 'AI Apply' }
  const generateLabel = roleRequested ? roleKind === 'resume' ? 'Generate resume' : 'Generate cover letter' : GENERATE_LABEL[tab]

  const inFlightHere = genTab ? state.inFlight[genTab] : undefined
  const activeStepKey = inFlightHere?.activeStepKey ?? tab
  const stepIdx = inFlightHere?.step ?? 0

  return (
    <div className="workspace-page generate-page">
      <PageHeader
        title="Generate"
        description="Evaluate fit, tailor documents, answer questions, explore salary ranges, or apply from a job URL."
        actions={<CopyProfileLinks linkedin={profile?.personal_information?.linkedin} github={profile?.personal_information?.github} />}
      />

      <QuotaLimitNotice />

      <section className="feature-panel generation-panel" data-tone="sky">
      <div className="space-y-6">
      {/* Tabs */}
      <div className="overflow-x-auto -mx-1 px-1 pb-1">
        <div className="workspace-segmented generation-tabs" role="group" aria-label="Generate tools">
          {TABS.map(t => (
            <button key={t.key} type="button" aria-pressed={tab === t.key} onClick={() => changeTab(t.key)} title={t.key === 'apply' && applyLoading ? 'AI Apply is running' : undefined}
              className={cn('inline-flex items-center gap-1.5 py-2 px-3 rounded-[var(--radius-md)] text-sm font-medium transition-all whitespace-nowrap min-h-[44px] sm:min-h-0',
                tab === t.key ? TAB_ACTIVE : TAB_IDLE)}
            >{t.label}{t.key === 'apply' && applyLoading && <Loader2 size={13} aria-hidden className="animate-spin" />}</button>
          ))}
        </div>
      </div>

      {roleReady && roleState.context && <RoleGenerationContext context={roleState.context} />}
      {roleRequested && (!hasSavedProfile || profileUnavailable) && !profilePending && <div className="rounded-[var(--radius-md)] border border-[var(--color-border)] p-4 text-sm text-[var(--color-text-muted)]" role="status">
        {profileUnavailable && !missingProfile ? 'Could not load your confirmed profile. Check it before generating.' : 'Save your confirmed profile before generating documents for this role.'}
        <Link to="/settings/resume" className="role-generation-link">Set up profile</Link>
      </div>}

      <div className="text-sm text-[var(--color-text-muted)]">{tabDesc}</div>
      {tab === 'salary' && <p className="text-xs text-[var(--color-text-dim)]">Estimates use the supplied job details and LLM knowledge; live web searches are not performed.</p>}

      {/* Target Market, not relevant for Job Fit evaluation */}
      {markets.length > 0 && (tab === 'resume' || tab === 'cover' || tab === 'apply') && (
        <div>
          <p className="text-xs text-[var(--color-text-dim)] mb-2">Target Market</p>
          <div className="flex flex-wrap gap-2">
            <button onClick={() => { formStore.setForm({ market: '' }); setMarketTouched(true) }}
              className={cn('px-3 py-1.5 rounded-lg text-xs border transition-all',
                f.market === ''
                  ? CHIP_ACTIVE
                  : 'border-[var(--color-border)] text-[var(--color-text-dim)] hover:text-[var(--color-text-muted)] bg-[var(--color-surface)]')}
            >Generic</button>
            {marketsByRegion(markets).map(({ group, label, items }) => (
              <div key={group} className="flex flex-wrap items-center gap-2">
                <span className="text-[0.65rem] uppercase tracking-wide text-[var(--color-text-dim)] w-full sm:w-auto">{label}</span>
                {items.map(m => (
                  <button key={m.yaml_file} type="button" onClick={() => { formStore.setForm({ market: m.name }); setMarketTouched(true) }}
                    className={cn('px-3 py-1.5 rounded-lg text-xs border transition-all',
                      f.market === m.name
                        ? CHIP_ACTIVE
                        : 'border-[var(--color-border)] text-[var(--color-text-dim)] hover:text-[var(--color-text-muted)] bg-[var(--color-surface)]')}
                  >{m.name}</button>
                ))}
              </div>
            ))}
          </div>
        </div>
      )}

      {(tab === 'resume' || tab === 'cover') && (
        <>
          {!roleRequested && <>
          {/* Job URL — optional for resume tab */}
          <div>
            <p className="text-xs text-[var(--color-text-dim)] mb-2">
              Job Posting URL <span className="opacity-50">(optional, for tailoring your resume)</span>
            </p>
            <input value={f.jobUrl} onChange={e => { formStore.setForm({ jobUrl: e.target.value }); generationStore.setUrlAlert(genTab ?? 'resume', false) }}
              placeholder="https://linkedin.com/jobs/view/…"
              className={inputClassName.replace('py-2', 'py-2.5')}
            />
          </div>

          {/* URL unreachable alert */}
          {urlAlert && (
            <div className="rounded-xl border border-amber-500/40 bg-amber-500/8 p-4 space-y-3">
              <div className="flex gap-2.5 items-start">
                <AlertTriangle size={16} className="text-amber-400 mt-0.5 shrink-0" />
                <div className="space-y-1">
                  <p className="text-sm font-medium text-amber-300">Could not access the job posting</p>
                  <p className="text-xs text-amber-400/80">The page may require login or be temporarily unavailable (e.g. LinkedIn, Indeed). Paste the job description below, or generate using your saved profile only.</p>
                </div>
              </div>
              <button onClick={() => generate(true)}
                className="px-3 py-1.5 rounded-lg text-xs border border-amber-500/40 text-amber-300 hover:bg-amber-500/10 transition-colors">
                Generate without job details
              </button>
            </div>
          )}

          {/* Job Description — optional */}
          <div>
            <p className="text-xs text-[var(--color-text-dim)] mb-2">
              Job Description <span className="opacity-50">(optional, if the URL is inaccessible)</span>
            </p>
            <textarea value={f.jobDesc} onChange={e => { formStore.setForm({ jobDesc: e.target.value }); generationStore.setUrlAlert(genTab ?? 'resume', false) }} rows={5}
              placeholder="Paste the full job description here…"
              className={cn(inputClassName, 'resize-none', urlAlert && 'border-amber-500/50 focus:border-amber-400')} />
          </div>

          </>}
          {/* Collapsible extra options */}
          <div className="rounded-xl border border-[var(--color-border)] overflow-hidden">
            <button
              onClick={() => setOptionsOpen(o => !o)}
              aria-expanded={optionsOpen}
              aria-controls="generate-more-options"
              className="w-full flex items-center justify-between px-4 py-3 bg-[var(--color-surface)] hover:bg-[var(--color-surface-2)] transition-colors text-sm"
            >
              <span className="text-[var(--color-text-muted)] font-medium flex items-center gap-2">
                More Options
                {activeOpts > 0 && (
                  <span className="px-1.5 py-0.5 rounded-md text-xs bg-[var(--color-accent-soft)] text-[var(--color-accent)] border border-[var(--color-accent)]/30">
                    {activeOpts} set
                  </span>
                )}
              </span>
              <ChevronDown size={15} className={cn('text-[var(--color-text-dim)] transition-transform', optionsOpen && 'rotate-180')} />
            </button>
            {optionsOpen && (
              <div id="generate-more-options" className="px-4 py-4 border-t border-[var(--color-border)] space-y-4">
                {extraOptions}
              </div>
            )}
          </div>
        </>
      )}

      {needsUrl && (
        <>
          {/* Job URL */}
          <div>
            <p className="text-xs text-[var(--color-text-dim)] mb-2">Job Posting URL</p>
            <input value={f.jobUrl} onChange={e => { formStore.setForm({ jobUrl: e.target.value }); generationStore.setUrlAlert(genTab ?? 'resume', false) }}
              placeholder="https://linkedin.com/jobs/view/…"
              className={inputClassName.replace('py-2', 'py-2.5')}
            />
          </div>

          {/* URL unreachable alert */}
          {urlAlert && (
            <div className="rounded-xl border border-amber-500/40 bg-amber-500/8 p-4 space-y-3">
              <div className="flex gap-2.5 items-start">
                <AlertTriangle size={16} className="text-amber-400 mt-0.5 shrink-0" />
                <div className="space-y-1">
                  <p className="text-sm font-medium text-amber-300">Could not access the job posting</p>
                  <p className="text-xs text-amber-400/80">{tab === 'salary' ? 'The page may require login or be temporarily unavailable. Paste the job description below to continue.' : 'The page may require login or be temporarily unavailable (e.g. LinkedIn, Indeed). Paste the job description below, or generate using your saved profile only.'}</p>
                </div>
              </div>
              {tab !== 'salary' && <button onClick={() => generate(true)}
                className="px-3 py-1.5 rounded-lg text-xs border border-amber-500/40 text-amber-300 hover:bg-amber-500/10 transition-colors">
                Generate without job details
              </button>}
            </div>
          )}

          {/* Job Description */}
          <div>
            <p className="text-xs text-[var(--color-text-dim)] mb-2">
              Job Description <span className="opacity-50">(optional, paste if URL is inaccessible)</span>
            </p>
            <textarea value={f.jobDesc} onChange={e => { formStore.setForm({ jobDesc: e.target.value }); generationStore.setUrlAlert(genTab ?? 'resume', false) }} rows={5}
              placeholder="Paste the full job description here…"
              className={cn(inputClassName, 'resize-none', urlAlert && 'border-amber-500/50 focus:border-amber-400')} />
          </div>

            {tab === 'salary' && (
              <>
                <label className="block text-xs text-[var(--color-text-dim)]">
                  Location for salary comparisons (optional)
                  <input value={f.salaryLocation} onChange={e => formStore.setForm({ salaryLocation: e.target.value })} maxLength={200}
                    placeholder="City, region, or country (e.g. Sydney, Australia)"
                    className={inputClassName + ' mt-2'} />
                </label>
                <label className="block text-xs text-[var(--color-text-dim)]">
                  Additional context (optional)
                  <textarea value={f.promptHint} onChange={e => formStore.setForm({ promptHint: e.target.value })} maxLength={8000} rows={3}
                    placeholder="Seniority, employment type, or other relevant details"
                    className={cn(inputClassName, 'mt-2 resize-y')} />
                </label>
              </>
            )}

            {/* Questions input — only shown for the questions tab */}
          {tab === 'questions' && (
            <div className="space-y-2">
              <p className="text-xs text-[var(--color-text-dim)]">Questions</p>
              {f.questions.map((q, i) => (
                <div key={q.id} className="flex gap-2 items-start">
                  <textarea
                    value={q.value}
                    onChange={e => {
                      const next = [...f.questions]
                      next[i] = { ...next[i], value: e.target.value }
                      formStore.setForm({ questions: next })
                    }}
                    rows={2}
                    placeholder={`Question ${i + 1}…`}
                    className={cn(inputClassName, 'resize-none flex-1')}
                  />
                  {f.questions.length > 1 && (
                    <button
                      onClick={() => formStore.setForm({ questions: f.questions.filter((_, idx) => idx !== i) })}
                      className="mt-1 text-[var(--color-text-dim)] hover:text-red-400 transition-colors shrink-0"
                    >
                      <Trash2 size={14} />
                    </button>
                  )}
                </div>
              ))}
              <button
                onClick={() => formStore.setForm({ questions: [...f.questions, { id: nextQuestionId.current++, value: '' }] })}
                className="flex items-center gap-1.5 text-xs text-[var(--color-accent)] hover:underline transition-colors mt-1"
              >
                <Plus size={13} /> Add question
              </button>
            </div>
          )}
        </>
      )}

      {/* AI Apply tab */}
      {tab === 'apply' && (
        <>
          <ApplicationInputBanner hidden={!!applyInputRequestId && inputTotal <= 1} />
          <label className="block text-sm text-[var(--color-text-muted)]">Target Role
            <select value={applyTask?.state === 'running' ? applyTask.target_role_id ?? '' : applyRoleId} disabled={applyLoading} onChange={e => setApplyRoleId(e.target.value)} className={cn(inputClassName, 'mt-2')}>
              <option value="">Use existing defaults</option>
              {applyPreferences?.target_roles?.map(role => <option key={role.id} value={role.id}>{role.title}</option>)}
            </select>
          </label>

          <div>
            <p className="text-xs text-[var(--color-text-dim)] mb-2">
              Job Posting URL <span className="text-red-400">*</span>
            </p>
            <input value={applyUrl} onChange={e => {
              applyDraftEdited.current = true
              dismissedApplyTask.current = applyTask?.id ?? ''
              setApplyUrl(e.target.value)
              setApplyResponse(null)
              setApplyError(null)
              pendingApplyRequest.current = null
            }} disabled={applyLoading}
              placeholder="https://linkedin.com/jobs/view/… or https://seek.com.au/job/…"
              className={inputClassName.replace('py-2', 'py-2.5')}
            />
          </div>

          <div className="flex gap-2">
            <Button
              variant="primary"
              size="lg"
              fullWidth
              disabled={!canStartApply || applyLoading}
              loading={applyLoading}
              leftIcon={!applyLoading ? <ArrowRight size={15} /> : undefined}
              onClick={() => applyJob()}
            >
              AI Apply
            </Button>
            {applyLoading && (
              <Button type="button" variant="secondary" size="lg" disabled={applyStarting || applyTask?.state !== 'running'} onClick={cancelApply} className="shrink-0">
                Cancel
              </Button>
            )}
          </div>

          {applyInputRequestId && <ApplicationInputInline requestId={applyInputRequestId} />}

          {applyLoading && !applyInputRequestId && (
            <div className={LOADING_PANEL}>
              <Loader2 size={24} className="mx-auto text-[var(--color-accent)] animate-spin" />
              <div className="text-sm text-[var(--color-text)]">AI Apply is running</div>
              {applyTask && <p className="text-xs break-all text-[var(--color-text-muted)]">{applyTask.url}</p>}
              <p className="text-xs text-[var(--color-text-dim)]">
                You can leave this page or refresh. Return here to see the result. Cancel requests a stop.
              </p>
            </div>
          )}

          {applyTaskUnavailable && (
            <div role="alert" className="text-sm text-[var(--color-warn)]">
              Could not restore AI Apply status. Check it before starting another application.
              <button type="button" onClick={() => void refreshApplyTask()} className="ml-2 underline">Refresh status</button>
            </div>
          )}

          {applyError && !applyLoading && !applyInputRequestId && (
            <div className="relative rounded-xl border border-red-500/30 bg-red-500/5 p-5">
              <button onClick={() => setApplyError(null)}
                className="absolute top-3 right-3 text-[var(--color-text-dim)] hover:text-[var(--color-text-muted)] transition-colors">
                <X size={14} />
              </button>
              <p className="text-sm font-medium text-red-400">Application failed</p>
              <p className="text-sm text-[var(--color-text-muted)] mt-1">{applyError}</p>
            </div>
          )}

          {applyResponse?.status === 'already_applied' && !applyLoading && (
            <div className="relative rounded-xl border border-sky-500/30 bg-sky-500/5 p-5">
              <button onClick={() => setApplyResponse(null)}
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
              <button onClick={() => setApplyResponse(null)}
                className="absolute top-3 right-3 text-[var(--color-text-dim)] hover:text-[var(--color-text-muted)] transition-colors">
                <X size={14} />
              </button>
              <p className="text-sm font-medium text-[var(--color-text-muted)]">No Easy Apply</p>
              <p className="text-sm text-[var(--color-text-dim)] mt-1">
                {applyResponse.role && applyResponse.company
                  ? <><strong>{applyResponse.role}</strong> at <strong>{applyResponse.company}</strong>. </>
                  : null}
                {applyResponse.message ?? 'This job does not support Easy Apply / Quick Apply. It has been added to your Top Matches for manual application.'}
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
                <Button variant="primary" fullWidth disabled={applyLoading || aiDisabled} loading={applyLoading} onClick={applyAnyway}>
                  Apply anyway
                </Button>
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
        </>
      )}

      {/* Generate / Evaluate button */}
      {tab !== 'apply' && (
        <div className="flex gap-2">
          <Button
            variant="primary"
            size="lg"
            fullWidth
            disabled={!canGenerate}
            loading={loading}
            leftIcon={<FileText size={15} />}
            onClick={() => generate()}
          >
            {generateLabel}
          </Button>
          {loading && genTab && (
            <Button type="button" variant="secondary" size="lg" disabled={roleRequested && roleState.attachment === 'attaching'} onClick={() => roleRequested ? roleGenerationStore.cancelGenerate() : generationStore.cancelGenerate(genTab)} className="shrink-0">
              Cancel
            </Button>
          )}
        </div>
      )}
      {roleRequested && <p className="text-xs text-[var(--color-text-dim)]">{roleEstimate?.credits_estimate != null ? 'Estimated ' + roleEstimate.credits_estimate.toLocaleString() + ' credits for AI generation and PDF rendering; actual AI use varies with your instructions.' : 'Generation uses AI credits and PDF rendering credits.'} {quotaData?.unlimited ? 'Your account has unlimited credits.' : quotaData ? quotaData.remaining_credits.toLocaleString() + ' credits available.' : 'Check your credit balance in Plan settings.'}</p>}

      {/* Loading */}
      {loading && (
        <div className={LOADING_PANEL}>
          <Loader2 size={24} className="mx-auto text-[var(--color-accent)] animate-spin" />
          <div className="text-sm text-[var(--color-text)]">{roleRequested ? 'Creating your role document…' : STEPS[activeStepKey]?.[stepIdx]}</div>
          <div className="flex justify-center gap-1">
            {STEPS[activeStepKey]?.map((label, i) => (
              <div key={label} className={cn('h-1 rounded-full transition-all',
                i <= stepIdx ? 'w-6 bg-[var(--color-accent)]' : 'w-2 bg-[var(--color-accent)]/20')} />
            ))}
          </div>
          <p className="text-[10px] text-[var(--color-text-dim)]">
            Cancel before tailoring starts to avoid LLM usage.
          </p>
        </div>
      )}

      {/* Generic error */}
      {error && tab !== 'apply' && (
        <div role="alert" className="rounded-xl border border-red-500/30 bg-red-500/5 px-4 py-3 text-sm text-red-400">
          {error}
        </div>
      )}

      {/* Score result */}
      {scoreResult && !loading && (
        <div className="rounded-xl border border-[var(--color-border)] bg-[var(--color-surface)] p-6 space-y-4">
          <p className="text-xs text-[var(--color-text-dim)] uppercase tracking-wider">Job Fit Score</p>
          <div className="flex items-center gap-4">
            <span className="text-5xl font-bold text-[var(--color-text)]">{scoreResult.score}</span>
            <div className="space-y-1">
              <ScorePill score={scoreResult.score} />
              <p className="text-xs text-[var(--color-text-dim)]">out of 10</p>
            </div>
          </div>
          <p className="text-sm text-[var(--color-text-muted)] leading-relaxed">{scoreResult.reasoning}</p>
          <button
            type="button"
            onClick={() => { changeTab('resume'); generationStore.clearOutput('evaluate') }}
            className="flex items-center gap-2 text-sm text-[var(--color-accent)] hover:underline transition-colors"
          >
            Generate tailored resume <ArrowRight size={14} />
          </button>
        </div>
      )}

      {halalResult && !loading && (
        <EthicsVerdict verdict={halalResult} defaultOpen={halalResult.verdict !== 'HALAL'} />
      )}

      {/* Question answers result */}
      {questionAnswers && !loading && (
        <div className="space-y-3">
          <p className="text-xs text-[var(--color-text-dim)] uppercase tracking-wider">Answers</p>
          {questionAnswers.map((qa, i) => (
            <div key={qa.question} className="rounded-xl border border-[var(--color-border)] bg-[var(--color-surface)] overflow-hidden">
              <div className="px-4 py-2.5 border-b border-[var(--color-border)] bg-[var(--color-surface-2)] flex items-start justify-between gap-3">
                <p className="text-sm font-medium text-[var(--color-text)]">{qa.question}</p>
                <button
                  onClick={() => {
                    navigator.clipboard.writeText(qa.answer)
                    setCopiedIdx(i)
                    setTimeout(() => setCopiedIdx(null), 2000)
                  }}
                  className="shrink-0 text-[var(--color-text-dim)] hover:text-[var(--color-accent)] transition-colors mt-0.5"
                  title="Copy answer"
                >
                  {copiedIdx === i ? <Check size={14} className="text-emerald-400" /> : <Copy size={14} />}
                </button>
              </div>
              <div className="px-4 py-3">
                <p className="text-sm text-[var(--color-text-muted)] leading-relaxed whitespace-pre-wrap">{qa.answer}</p>
              </div>
            </div>
          ))}
        </div>
      )}

      {salarySuggestion && !loading && (
        <section className="rounded-xl border border-[var(--color-border)] bg-[var(--color-surface)] p-6 space-y-4" aria-label="Suggested salary ranges">
          <div className="flex flex-wrap items-baseline justify-between gap-2">
            <h2 className="text-lg font-semibold text-[var(--color-text)]">Suggested salary ranges</h2>
            <span className="text-xs text-[var(--color-text-dim)]">Confidence: {salarySuggestion.confidence || 'not provided'}</span>
          </div>
          {(salarySuggestion.currency || salarySuggestion.pay_period) && <p className="text-xs text-[var(--color-text-dim)]">{[salarySuggestion.currency, salarySuggestion.pay_period].filter(Boolean).join(' / ')}</p>}
          <div className="grid gap-3 sm:grid-cols-3">
            <div className="rounded-lg bg-[var(--color-surface-2)] p-4"><h3 className="text-xs font-medium text-[var(--color-text-dim)]">Range in supplied posting</h3><p className="mt-2 text-sm text-[var(--color-text)]">{salarySuggestion.posted_range || 'Not enough evidence'}</p></div>
            <div className="rounded-lg bg-[var(--color-surface-2)] p-4"><h3 className="text-xs font-medium text-[var(--color-text-dim)]">Comparable roles at this company</h3><p className="mt-2 text-sm text-[var(--color-text)]">{salarySuggestion.company_comparison || 'Not enough evidence'}</p></div>
            <div className="rounded-lg bg-[var(--color-surface-2)] p-4"><h3 className="text-xs font-medium text-[var(--color-text-dim)]">Local market range</h3><p className="mt-2 text-sm text-[var(--color-text)]">{salarySuggestion.market_range || 'Not enough evidence'}</p></div>
          </div>
          <p className="text-sm text-[var(--color-text-muted)] leading-relaxed whitespace-pre-wrap">{salarySuggestion.reasoning}</p>
          <p className="text-xs text-[var(--color-text-dim)]">The posting range is based only on the supplied job details. Other ranges are LLM estimates, not live-verified listings; confirm current figures with the employer and local sources.</p>
        </section>
      )}

      {/* PDF result */}
      {roleReady && !loading && <RoleAttachmentStatus state={roleState} />}
      {pdfUrl && !loading && (
        <div className="space-y-3">
          <div className="flex items-center justify-between">
            <div className="text-sm">
              <span className="text-emerald-400 font-medium">{roleRequested ? 'Role document preview' : 'Generated successfully'}</span>
              <Link to="/documents" className="block text-[var(--color-accent)] underline">Saved to Documents</Link>
            </div>
            <button
              onClick={() => fetch(pdfUrl).then(r => r.blob()).then(b => downloadBlob(b, filename))}
              className="flex items-center gap-1.5 text-sm text-[var(--color-text-muted)] hover:text-[var(--color-text)] border border-[var(--color-border)] px-3 py-1.5 rounded-lg hover:bg-[var(--color-surface-2)]"
            >
              <Download size={13} /> Download
            </button>
          </div>
          <iframe src={pdfUrl} className="w-full rounded-xl border border-[var(--color-border)] bg-white"
            style={{ height: '60vh' }} title="PDF Preview" />
        </div>
      )}
      </div>
      </section>
    </div>
  )
}
