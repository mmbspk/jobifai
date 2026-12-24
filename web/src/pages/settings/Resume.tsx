import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState, useEffect, useRef, type SetStateAction } from 'react'
import { Check, Plus, Trash2, Upload, Download, FileText, X, Loader2, Sparkles } from 'lucide-react'
import { settingsApi } from '../../api/settings'
import { cn } from '../../lib'
import { Button } from '../../components/Button'
import { PageHeader } from '../../components/shell/PageHeader'
import { SettingsCollapsibleSection as Section } from '../../components/settings/settings-ui'
import { TagInput } from '../../components/TagInput'
import { ProfileReviewPanel } from '../../components/profile/ProfileReviewPanel'
import { OpenProfileLink } from '../../components/profile/OpenProfileLink'
import * as Tabs from '@radix-ui/react-tabs'
import { useSearchParams } from 'react-router-dom'
import { ApplicationAnswers } from '../../components/settings/ApplicationAnswers'
import type { CVAnswerPrefill } from '../../api/settings'
import { validateApplicationDefaults } from '../../lib/applicationDefaults'
import { mergeExtractedProfile } from '../../lib/profileDraft'
import { mergeApplicationFactDraft } from '../../lib/applicationFactDraft'
import type {
  ResumeProfile, EducationDetail, ExperienceDetail, Language,
  Project, Certification, Publication, Presentation, Grant,
} from '../../types'

function Field({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div className="flex flex-col gap-1">
      <label className="text-xs text-[var(--color-text-dim)]">{label}</label>
      {children}
    </div>
  )
}

function Input({ value, onChange, placeholder, type = 'text', ariaLabel }: { value: string; onChange: (v: string) => void; placeholder?: string; type?: string; ariaLabel?: string }) {
  return (
    <input type={type} aria-label={ariaLabel} value={value ?? ''} onChange={e => onChange(e.target.value)} placeholder={placeholder}
      className="workspace-input bg-[var(--color-surface-2)] border border-[var(--color-border)] rounded-lg px-3 py-1.5 text-sm text-[var(--color-text)] placeholder:text-[var(--color-text-dim)] outline-none focus:border-[var(--color-accent)] focus:ring-1 focus:ring-[var(--color-accent)]/20 transition-colors w-full"
    />
  )
}

function Textarea({ value, onChange, placeholder, rows = 3 }: { value: string; onChange: (v: string) => void; placeholder?: string; rows?: number }) {
  return (
    <textarea value={value ?? ''} onChange={e => onChange(e.target.value)} placeholder={placeholder} rows={rows}
      className="workspace-input bg-[var(--color-surface-2)] border border-[var(--color-border)] rounded-lg px-3 py-1.5 text-sm text-[var(--color-text)] placeholder:text-[var(--color-text-dim)] outline-none focus:border-[var(--color-accent)] focus:ring-1 focus:ring-[var(--color-accent)]/20 transition-colors w-full resize-none"
    />
  )
}

function AddButton({ label, onClick }: { label: string; onClick: () => void }) {
  return (
    <button onClick={onClick} className="flex items-center gap-1.5 text-sm text-[var(--color-accent)] hover:underline transition-colors">
      <Plus size={14} /> {label}
    </button>
  )
}

function CardHeader({ index, label, onRemove }: { index: number; label: string; onRemove: () => void }) {
  return (
    <div className="flex justify-between items-center">
      <span className="text-xs text-[var(--color-text-dim)]">{label} {index + 1}</span>
      <button onClick={onRemove} className="text-[var(--color-text-dim)] hover:text-red-400 transition-colors"><Trash2 size={13} /></button>
    </div>
  )
}

const EXTRACT_STEPS = ['Reading profile…', 'Sending to AI…', 'Parsing response…']

function genKeys(n: number): string[] {
  return Array.from({ length: n }, () => crypto.randomUUID())
}

export function Resume() {
  const qc = useQueryClient()
  const { data, isLoading: profileLoading } = useQuery({ queryKey: ['settings-resume'], queryFn: settingsApi.resume.get })
  const answersQuery = useQuery({ queryKey: ['application-answers'], queryFn: settingsApi.applicationAnswers.get })
  const [form, applyForm] = useState<ResumeProfile>({})
  const [saved, setSaved] = useState(false)
  const [profileRevision, setProfileRevision] = useState('')
  const [importId, setImportId] = useState<string | undefined>()
  const [importedDraft, setImportedDraft] = useState(false)
  const [factConflicts, setFactConflicts] = useState<string[]>([])
  const [loadedProfile, setLoadedProfile] = useState(false)
  const baseline = useRef<ResumeProfile>({})
  const rebasedRevision = useRef('')
  const [searchParams, setSearchParams] = useSearchParams()
  const entry = searchParams.get('entry') ?? ''
  useEffect(() => {
    if (entry && loadedProfile) document.getElementById(entry)?.focus()
  }, [entry, loadedProfile])
  const [profileView, setProfileView] = useState(searchParams.get('view') === 'application-answers' ? 'answers' : 'cv')
  useEffect(() => { setProfileView(searchParams.get('view') === 'application-answers' ? 'answers' : 'cv') }, [searchParams])
  function changeProfileView(value: string) {
    setProfileView(value)
    setSearchParams(current => { const next = new URLSearchParams(current); if (value === 'answers') next.set('view', 'application-answers'); else { next.delete('view'); next.delete('answers') }; return next }, { replace: true })
  }
  const initialized = useRef(false)
  const draftVersion = useRef(0)
  const appliedVersion = useRef(0)
  function setForm(next: SetStateAction<ResumeProfile>) { draftVersion.current++; applyForm(next) }
  const applicationErrors = validateApplicationDefaults(form.application_defaults)
  const profileDraftActive = importedDraft || (!loadedProfile && draftVersion.current > appliedVersion.current)

  // Stable keys for list sections — prevents React from misaligning input state on delete/reorder
  const [eduKeys, setEduKeys] = useState<string[]>([])
  const [expKeys, setExpKeys] = useState<string[]>([])
  const [projectKeys, setProjectKeys] = useState<string[]>([])
  const [certKeys, setCertKeys] = useState<string[]>([])
  const [pubKeys, setPubKeys] = useState<string[]>([])
  const [presKeys, setPresKeys] = useState<string[]>([])
  const [grantKeys, setGrantKeys] = useState<string[]>([])
  const [langKeys, setLangKeys] = useState<string[]>([])
  const [skillKeys, setSkillKeys] = useState<string[]>([])

  const [linkedIn, setLinkedIn] = useState('')
  const [profileText, setProfileText] = useState('')
  const [selectedFile, setSelectedFile] = useState<File | null>(null)
  const [extracting, setExtracting] = useState(false)
  const [extractStep, setExtractStep] = useState(0)
  const [extractError, setExtractError] = useState<string | null>(null)
  const [extractSuccess, setExtractSuccess] = useState(false)
  const [prefill, setPrefill] = useState<CVAnswerPrefill[]>([])
  const fileRef = useRef<HTMLInputElement>(null)
  const stepTimerRef = useRef<ReturnType<typeof setInterval> | null>(null)

  useEffect(() => {
    if (data && ((!initialized.current && draftVersion.current === 0) || draftVersion.current === appliedVersion.current)) {
      initialized.current = true
      const { profile_revision, ...profile } = data
      applyForm(profile)
      baseline.current = profile
      setLoadedProfile(true)
      setProfileRevision(profile_revision ?? '')
      setEduKeys(genKeys((data.education_details ?? []).length))
      setExpKeys(genKeys((data.experience_details ?? []).length))
      setProjectKeys(genKeys((data.projects ?? []).length))
      setCertKeys(genKeys((data.certifications ?? []).length))
      setPubKeys(genKeys((data.publications ?? []).length))
      setPresKeys(genKeys((data.presentations ?? []).length))
      setGrantKeys(genKeys((data.grants ?? []).length))
      setLangKeys(genKeys((data.languages ?? []).length))
      setSkillKeys(genKeys((data.skills ?? []).length))
    }
  }, [data])

  useEffect(() => {
    const latest = answersQuery.data
    if (!data && latest?.profile_revision) {
      // The initial empty profile also has a revision. Keep that snapshot for
      // the first save instead of allowing a later onboarding tab to overwrite.
      setProfileRevision(current => current || latest.profile_revision!)
    }
    if (!loadedProfile || !data || !latest || rebasedRevision.current === latest.revision) return
    rebasedRevision.current = latest.revision
    const remote = { ...baseline.current, ...latest.profile, application_defaults: latest.application_defaults }
    const facts = mergeApplicationFactDraft(baseline.current.application_defaults, form.application_defaults, latest.application_defaults)
    const next = mergeExtractedProfile(form, baseline.current, remote)
    applyForm({ ...next, application_defaults: facts.value })
    baseline.current = remote
    setProfileRevision(latest.profile_revision ?? data.profile_revision ?? '')
    setFactConflicts(facts.conflicts)
  }, [answersQuery.data, data, form, loadedProfile])

  const save = useMutation({
    mutationFn: async () => {
      const version = draftVersion.current
      await settingsApi.resume.set({ ...form, ...(profileRevision && { profile_revision: profileRevision }), ...(importId && { import_id: importId }) })
      return version
    },
    onSuccess: (version) => {
      appliedVersion.current = version
      void qc.invalidateQueries({ queryKey: ['settings-resume-review'] })
      void qc.invalidateQueries({ queryKey: ['document-readiness'], refetchType: 'none' })
      setImportId(undefined)
      if (draftVersion.current === version) { setImportedDraft(false); setPrefill([]) }
      qc.invalidateQueries({ queryKey: ['settings-resume'] })
      void qc.invalidateQueries({ queryKey: ['application-answers'] })
      setSaved(true)
      setTimeout(() => setSaved(false), 2000)
    },
  })
  const reload = useMutation({ mutationFn: async () => {
    const [profile, answers] = await Promise.all([settingsApi.resume.get(), settingsApi.applicationAnswers.get()])
    return { profile, answers }
  }, onSuccess: ({ profile: response, answers }) => {
    const { profile_revision, ...profile } = response
    const facts = mergeApplicationFactDraft(baseline.current.application_defaults, form.application_defaults, profile.application_defaults)
    applyForm({ ...mergeExtractedProfile(form, baseline.current, profile), application_defaults: facts.value })
    baseline.current = profile
    initialized.current = true
    rebasedRevision.current = answers.revision
    setLoadedProfile(true)
    setProfileRevision(profile_revision ?? answers.profile_revision ?? '')
    setFactConflicts(facts.conflicts)
    qc.setQueryData(['settings-resume'], response)
    qc.setQueryData(['application-answers'], answers)
    save.reset()
  } })

  // ── personal info ──────────────────────────────────────────────────────────
  function pi<K extends keyof NonNullable<ResumeProfile['personal_information']>>(key: K, value: string) {
    setForm(f => ({ ...f, personal_information: { ...f.personal_information, [key]: value } }))
  }
  const p = form.personal_information ?? {}

  // ── education ──────────────────────────────────────────────────────────────
  const edu = form.education_details ?? []
  function addEdu() {
    setForm(f => ({ ...f, education_details: [...(f.education_details ?? []), { id: crypto.randomUUID() }] }))
    setEduKeys(k => [...k, crypto.randomUUID()])
  }
  function removeEdu(i: number) {
    setForm(f => ({ ...f, education_details: (f.education_details ?? []).filter((_, j) => j !== i) }))
    setEduKeys(k => k.filter((_, j) => j !== i))
  }
  function setEdu(i: number, key: keyof EducationDetail, v: string) {
    setForm(f => { const a = [...(f.education_details ?? [])]; a[i] = { ...a[i], [key]: v }; return { ...f, education_details: a } })
  }

  // ── experience ────────────────────────────────────────────────────────────
  const exp = form.experience_details ?? []
  function addExp() {
    setForm(f => ({ ...f, experience_details: [...(f.experience_details ?? []), { id: crypto.randomUUID() }] }))
    setExpKeys(k => [...k, crypto.randomUUID()])
  }
  function removeExp(i: number) {
    setForm(f => ({ ...f, experience_details: (f.experience_details ?? []).filter((_, j) => j !== i) }))
    setExpKeys(k => k.filter((_, j) => j !== i))
  }
  function setExp(i: number, key: keyof ExperienceDetail, v: string) {
    setForm(f => { const a = [...(f.experience_details ?? [])]; a[i] = { ...a[i], [key]: v }; return { ...f, experience_details: a } })
  }
  function setExpBullets(i: number, raw: string) {
    const bullets = raw.split('\n').map(s => s.trim()).filter(Boolean)
    setForm(f => { const a = [...(f.experience_details ?? [])]; a[i] = { ...a[i], key_responsibilities: bullets }; return { ...f, experience_details: a } })
  }

  // ── projects ──────────────────────────────────────────────────────────────
  const projects = form.projects ?? []
  function addProject() {
    setForm(f => ({ ...f, projects: [...(f.projects ?? []), { id: crypto.randomUUID() }] }))
    setProjectKeys(k => [...k, crypto.randomUUID()])
  }
  function removeProject(i: number) {
    setForm(f => ({ ...f, projects: (f.projects ?? []).filter((_, j) => j !== i) }))
    setProjectKeys(k => k.filter((_, j) => j !== i))
  }
  function setProject(i: number, key: keyof Project, v: string) {
    setForm(f => { const a = [...(f.projects ?? [])]; a[i] = { ...a[i], [key]: v }; return { ...f, projects: a } })
  }
  function setProjectTags(i: number, tags: string[]) {
    setForm(f => { const a = [...(f.projects ?? [])]; a[i] = { ...a[i], technologies: tags }; return { ...f, projects: a } })
  }

  // ── certifications ────────────────────────────────────────────────────────
  const certs = form.certifications ?? []
  function addCert() {
    setForm(f => ({ ...f, certifications: [...(f.certifications ?? []), { id: crypto.randomUUID() }] }))
    setCertKeys(k => [...k, crypto.randomUUID()])
  }
  function removeCert(i: number) {
    setForm(f => ({ ...f, certifications: (f.certifications ?? []).filter((_, j) => j !== i) }))
    setCertKeys(k => k.filter((_, j) => j !== i))
  }
  function setCert(i: number, key: keyof Certification, v: string) {
    setForm(f => { const a = [...(f.certifications ?? [])]; a[i] = { ...a[i], [key]: v }; return { ...f, certifications: a } })
  }

  // ── publications ──────────────────────────────────────────────────────────
  const pubs = form.publications ?? []
  function addPub() {
    setForm(f => ({ ...f, publications: [...(f.publications ?? []), { id: crypto.randomUUID() }] }))
    setPubKeys(k => [...k, crypto.randomUUID()])
  }
  function removePub(i: number) {
    setForm(f => ({ ...f, publications: (f.publications ?? []).filter((_, j) => j !== i) }))
    setPubKeys(k => k.filter((_, j) => j !== i))
  }
  function setPub(i: number, key: keyof Publication, v: string) {
    setForm(f => { const a = [...(f.publications ?? [])]; a[i] = { ...a[i], [key]: v }; return { ...f, publications: a } })
  }

  // ── presentations ─────────────────────────────────────────────────────────
  const pres = form.presentations ?? []
  function addPres() {
    setForm(f => ({ ...f, presentations: [...(f.presentations ?? []), { id: crypto.randomUUID() }] }))
    setPresKeys(k => [...k, crypto.randomUUID()])
  }
  function removePres(i: number) {
    setForm(f => ({ ...f, presentations: (f.presentations ?? []).filter((_, j) => j !== i) }))
    setPresKeys(k => k.filter((_, j) => j !== i))
  }
  function setPres(i: number, key: keyof Presentation, v: string) {
    setForm(f => { const a = [...(f.presentations ?? [])]; a[i] = { ...a[i], [key]: v }; return { ...f, presentations: a } })
  }

  // ── grants ────────────────────────────────────────────────────────────────
  const grants = form.grants ?? []
  function addGrant() {
    setForm(f => ({ ...f, grants: [...(f.grants ?? []), { id: crypto.randomUUID() }] }))
    setGrantKeys(k => [...k, crypto.randomUUID()])
  }
  function removeGrant(i: number) {
    setForm(f => ({ ...f, grants: (f.grants ?? []).filter((_, j) => j !== i) }))
    setGrantKeys(k => k.filter((_, j) => j !== i))
  }
  function setGrant(i: number, key: keyof Grant, v: string) {
    setForm(f => { const a = [...(f.grants ?? [])]; a[i] = { ...a[i], [key]: v }; return { ...f, grants: a } })
  }

  // ── languages ────────────────────────────────────────────────────────────
  const lang = form.languages ?? []
  function addLang() {
    setForm(f => ({ ...f, languages: [...(f.languages ?? []), { id: crypto.randomUUID(), language: '', proficiency: '' }] }))
    setLangKeys(k => [...k, crypto.randomUUID()])
  }
  function removeLang(i: number) {
    setForm(f => ({ ...f, languages: (f.languages ?? []).filter((_, j) => j !== i) }))
    setLangKeys(k => k.filter((_, j) => j !== i))
  }
  function setLang(i: number, key: keyof Language, v: string) {
    setForm(f => { const a = [...(f.languages ?? [])]; a[i] = { ...a[i], [key]: v }; return { ...f, languages: a } })
  }

  // ── skills ────────────────────────────────────────────────────────────────
  const skills = form.skills ?? []
  function addSkill() {
    setForm(f => ({ ...f, skills: [...(f.skills ?? []), ''] }))
    setSkillKeys(k => [...k, crypto.randomUUID()])
  }
  function removeSkill(i: number) {
    setForm(f => ({ ...f, skills: (f.skills ?? []).filter((_, j) => j !== i) }))
    setSkillKeys(k => k.filter((_, j) => j !== i))
  }
  function setSkill(i: number, v: string) {
    setForm(f => { const a = [...(f.skills ?? [])]; a[i] = v; return { ...f, skills: a } })
  }

  // ── file extract ──────────────────────────────────────────────────────────
  function clearFile() {
    setSelectedFile(null); setExtractError(null); setExtractSuccess(false)
    if (fileRef.current) fileRef.current.value = ''
  }

  async function handleExtract() {
    if (!selectedFile && !linkedIn.trim()) return
    const started = form
    setExtracting(true); setExtractError(null); setExtractSuccess(false); setExtractStep(0)
    stepTimerRef.current = setInterval(() => { setExtractStep(s => Math.min(s + 1, EXTRACT_STEPS.length - 1)) }, 1200)
    try {
      const { application_answer_prefill, profile_revision, import_id, ...profile } = selectedFile
        ? await settingsApi.resume.upload(selectedFile)
        : await settingsApi.resume.linkedIn(linkedIn.trim(), profileText.trim())
      if (!selectedFile) { setLinkedIn(''); setProfileText('') }
      if (profile_revision) setProfileRevision(current => current || profile_revision)
      setImportId(import_id)
      setPrefill(application_answer_prefill ?? [])
      setForm(current => mergeExtractedProfile(current, started, profile))
      setImportedDraft(true)
      if (profile.education_details) setEduKeys(genKeys(profile.education_details.length))
      if (profile.experience_details) setExpKeys(genKeys(profile.experience_details.length))
      if (profile.projects) setProjectKeys(genKeys(profile.projects.length))
      if (profile.certifications) setCertKeys(genKeys(profile.certifications.length))
      if (profile.publications) setPubKeys(genKeys(profile.publications.length))
      if (profile.presentations) setPresKeys(genKeys(profile.presentations.length))
      if (profile.grants) setGrantKeys(genKeys(profile.grants.length))
      if (profile.languages) setLangKeys(genKeys(profile.languages.length))
      if (profile.skills) setSkillKeys(genKeys(profile.skills.length))
      setExtractSuccess(true); setSelectedFile(null)
      if (fileRef.current) fileRef.current.value = ''
    } catch (err: unknown) {
      setExtractError(err instanceof Error ? err.message : 'Extraction failed')
    } finally {
      if (stepTimerRef.current) clearInterval(stepTimerRef.current)
      setExtracting(false); setExtractStep(0)
    }
  }

  // Do not expose an empty editor before the initial saved profile is hydrated.
  // Existing drafts remain mounted during background refetches.
  if (draftVersion.current === 0 && (profileLoading || (!!data && !loadedProfile))) {
    return <div className="space-y-6"><PageHeader title="Profile" description="Your experience and contact details. Used for scoring, tailoring, and form filling." /><p role="status" className="text-sm text-[var(--color-text-dim)]">Loading your profile…</p></div>
  }

  return (
    <div className="space-y-6">
      <PageHeader
        title="Profile"
        description="Your experience and contact details. Used for scoring, tailoring, and form filling."
      />

      <Tabs.Root value={profileView} onValueChange={changeProfileView}>
        <Tabs.List aria-label="Profile views" className="mb-6 flex gap-6 border-b border-[var(--color-border)]">
          <Tabs.Trigger value="cv" className="min-h-11 border-b-2 border-transparent pb-3 text-sm text-[var(--color-text-dim)] outline-none focus-visible:ring-2 focus-visible:ring-[var(--color-accent)] data-[state=active]:border-[var(--color-accent)] data-[state=active]:text-[var(--color-text)]">CV &amp; profile</Tabs.Trigger>
          <Tabs.Trigger value="answers" className="min-h-11 border-b-2 border-transparent pb-3 text-sm text-[var(--color-text-dim)] outline-none focus-visible:ring-2 focus-visible:ring-[var(--color-accent)] data-[state=active]:border-[var(--color-accent)] data-[state=active]:text-[var(--color-text)]">Application answers</Tabs.Trigger>
        </Tabs.List>
        <Tabs.Content value="cv" forceMount hidden={profileView !== 'cv'} className="space-y-6 outline-none">
      <ProfileReviewPanel profile={form} onDraft={loadedProfile && !save.isPending && !importedDraft ? next => { setForm(next); setSaved(false) } : undefined} />
      {/* Import / Export */}
      <div className="rounded-[var(--radius-lg)] border border-[var(--color-border)] bg-[var(--color-surface)] p-4 space-y-3 shadow-[var(--shadow-sm)]">
        <div className="flex items-center justify-between">
          <span className="text-sm font-medium text-[var(--color-text)]">Import profile</span>
          <a href={settingsApi.resume.downloadUrl()} download="resume.yaml"
            className="flex items-center gap-1.5 text-xs text-[var(--color-text-dim)] hover:text-[var(--color-text)] transition-colors">
            <Download size={12} /> Export YAML
          </a>
        </div>
        {!selectedFile && !extracting && (
          <button onClick={() => fileRef.current?.click()}
            className="w-full flex flex-col items-center justify-center gap-2 py-6 rounded-lg border border-dashed border-[var(--color-border)] hover:border-[var(--color-accent)]/40 hover:bg-[var(--color-accent-soft)] transition-all text-[var(--color-text-dim)] hover:text-[var(--color-text)]">
            <Upload size={20} className="opacity-60" />
            <span className="text-sm">Choose file or drag &amp; drop</span>
            <span className="text-xs opacity-50">PDF, DOCX, TXT, YAML</span>
          </button>
        )}
        {!selectedFile && !extracting && (
          <div className="space-y-2">
            <label htmlFor="linkedin-import" className="text-sm font-medium">Or import your LinkedIn profile</label>
            <div className="flex flex-wrap gap-2">
              <input id="linkedin-import" type="url" placeholder="https://www.linkedin.com/in/your-name/"
                className="min-w-0 flex-auto rounded-lg border border-[var(--color-border)] bg-transparent px-3 py-2 text-sm"
                value={linkedIn} onChange={e => { setLinkedIn(e.target.value); setExtractError(null); setExtractSuccess(false) }} />
              <Button disabled={!linkedIn.trim()} onClick={handleExtract}>Import from LinkedIn</Button>
            </div>
            <p className="text-xs text-[var(--color-text-dim)]">AI reads your own profile using your connected LinkedIn account or public profile. Review the imported fields before saving.</p>
            {linkedIn.trim() && <textarea aria-label="LinkedIn profile text" rows={3} maxLength={50000}
              placeholder="If LinkedIn requires sign-in, paste your name, experience, education and skills here instead."
              className="w-full rounded-lg border border-[var(--color-border)] bg-transparent p-3 text-sm"
              value={profileText} onChange={e => setProfileText(e.target.value)} />}
          </div>
        )}
        <input ref={fileRef} type="file" accept=".pdf,.doc,.docx,.txt,.yaml,.yml" className="hidden"
          onChange={e => { const f = e.target.files?.[0]; if (f) { setSelectedFile(f); setExtractError(null); setExtractSuccess(false) } }} />
        {selectedFile && !extracting && (
          <div className="space-y-3">
            <div className="flex items-center gap-3 px-3 py-2 rounded-lg bg-[var(--color-surface-2)] border border-[var(--color-border)]">
              <FileText size={16} className="text-[var(--color-accent)] shrink-0" />
              <span className="text-sm text-[var(--color-text)] truncate flex-1">{selectedFile.name}</span>
              <span className="text-xs text-[var(--color-text-dim)] shrink-0">{(selectedFile.size / 1024).toFixed(0)} KB</span>
              <button onClick={clearFile} className="text-[var(--color-text-dim)] hover:text-red-400 shrink-0 transition-colors"><X size={14} /></button>
            </div>
            <button onClick={handleExtract}
              className="w-full flex items-center justify-center gap-2 py-2.5 rounded-lg bg-[var(--color-accent)] hover:bg-[var(--color-accent-hover)] text-white text-sm font-medium transition-all shadow-[var(--shadow-sm)]">
              <Sparkles size={14} /> Extract with AI
            </button>
          </div>
        )}
        {extracting && (
          <div className="flex flex-col items-center gap-3 py-4">
            <Loader2 size={20} className="text-[var(--color-accent)] animate-spin" />
            <div className="space-y-1 text-center">
              {EXTRACT_STEPS.map((step, i) => (
                <p key={step} className={cn('text-sm transition-all duration-300',
                  i < extractStep && 'text-[var(--color-text-dim)] line-through opacity-40',
                  i === extractStep && 'text-[var(--color-text)] font-medium',
                  i > extractStep && 'text-[var(--color-text-dim)] opacity-30')}>
                  {step}
                </p>
              ))}
            </div>
          </div>
        )}
        {extractSuccess && (
          <div className="flex items-center gap-2 rounded-lg border border-emerald-500/30 bg-emerald-500/5 px-3 py-2 text-sm text-emerald-400">
            <Check size={14} /> Profile extracted, review the fields below and save.
          </div>
        )}
        {extractError && (
          <div className="rounded-lg border border-red-500/30 bg-red-500/5 px-3 py-2 text-sm text-red-400">{extractError}</div>
        )}
        {extractSuccess && <div className="space-y-2"><p className="text-xs text-[var(--color-text-dim)]">Review common application answers before saving your profile. Missing or uncertain facts stay unspecified.</p><Button variant="secondary" onClick={() => changeProfileView('answers')}>Review application answers</Button></div>}
      </div>

      {/* Personal Information */}
      <Section title="Personal Information" defaultOpen>
        <div className="grid grid-cols-1 sm:grid-cols-2 gap-3 pt-3">
          <Field label="First Name"><Input value={p.name ?? ''} onChange={v => pi('name', v)} /></Field>
          <Field label="Last Name"><Input value={p.surname ?? ''} onChange={v => pi('surname', v)} /></Field>
          <div className="sm:col-span-2">
            <Field label="Professional Headline / Title"><Input value={p.headline ?? ''} onChange={v => pi('headline', v)} placeholder="e.g. Senior Accountant · CPA Certified" /></Field>
          </div>
          <Field label="Email"><Input value={p.email ?? ''} onChange={v => pi('email', v)} type="email" /></Field>
          <Field label="Phone"><Input value={p.phone ?? ''} onChange={v => pi('phone', v)} /></Field>
          <Field label="Phone calling code"><Input ariaLabel="Phone calling code" value={p.phone_prefix ?? ''} onChange={v => pi('phone_prefix', v)} placeholder="For example, +61" /></Field>
          <Field label="City"><Input value={p.city ?? ''} onChange={v => pi('city', v)} /></Field>
          <Field label="Country"><Input value={p.country ?? ''} onChange={v => pi('country', v)} /></Field>
          <Field label="Postal code"><Input ariaLabel="Postal code" value={p.zip_code ?? ''} onChange={v => pi('zip_code', v)} /></Field>
          <Field label="Street address"><Input ariaLabel="Street address" value={p.address ?? ''} onChange={v => pi('address', v)} /></Field>
          <Field label="LinkedIn URL"><Input value={p.linkedin ?? ''} onChange={v => pi('linkedin', v)} /><OpenProfileLink value={p.linkedin} /></Field>
          <Field label="GitHub URL"><Input value={p.github ?? ''} onChange={v => pi('github', v)} /><OpenProfileLink value={p.github} /></Field>
        </div>
      </Section>

      {/* Professional Summary */}
      <Section title="Professional Summary">
        <div className="pt-3">
          <Textarea
            value={form.summary ?? ''}
            onChange={v => setForm(f => ({ ...f, summary: v }))}
            placeholder="Brief professional summary, the AI will refine this for each application."
            rows={4}
          />
        </div>
      </Section>

      {/* Skills */}
      <Section title={`Skills / Expertise (${skills.length})`}>
        <div className="space-y-2 pt-3">
          <p className="text-xs text-[var(--color-text-dim)]">Each row: <span className="font-mono">Category: item1, item2, item3</span></p>
          {skills.map((s, i) => (
            <div key={skillKeys[i]} className="flex items-center gap-2">
              <Input value={s} onChange={v => setSkill(i, v)} placeholder="e.g. Cloud & Infrastructure: AWS, Docker, Kubernetes" />
              <button onClick={() => removeSkill(i)} className="text-[var(--color-text-dim)] hover:text-red-400 shrink-0 transition-colors"><Trash2 size={13} /></button>
            </div>
          ))}
          <AddButton label="Add Skill Category" onClick={addSkill} />
        </div>
      </Section>

      {/* Education */}
      <Section defaultOpen={entry.startsWith('education-')} title={`Education (${edu.length})`}>
        <div className="space-y-4 pt-3">
          {edu.map((e, i) => (
            <div key={eduKeys[i]} tabIndex={-1} id={e.id ? 'education-' + e.id : undefined} className="rounded-lg border border-[var(--color-border)] p-3 space-y-3">
              <CardHeader index={i} label="Entry" onRemove={() => removeEdu(i)} />
              <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
                <Field label="Institution"><Input value={e.institution ?? ''} onChange={v => setEdu(i, 'institution', v)} /></Field>
                <Field label="Institution location"><Input value={e.location ?? ''} onChange={v => setEdu(i, 'location', v)} placeholder="City, Country" /></Field>
                <Field label="Degree Level"><Input value={e.education_level ?? ''} onChange={v => setEdu(i, 'education_level', v)} placeholder="e.g. PhD, MSc, BEng" /></Field>
                <Field label="Field of Study"><Input value={e.field_of_study ?? ''} onChange={v => setEdu(i, 'field_of_study', v)} /></Field>
                <div className="grid grid-cols-2 gap-2">
                  <Field label="Start Year"><Input value={e.start_date ?? ''} onChange={v => setEdu(i, 'start_date', v)} placeholder="e.g. 2019" /></Field>
                  <Field label="Year Completed"><Input value={e.year_of_completion ?? ''} onChange={v => setEdu(i, 'year_of_completion', v)} placeholder="e.g. 2023" /></Field>
                </div>
              </div>
              <Field label="Thesis / Dissertation Title">
                <Input value={e.thesis ?? ''} onChange={v => setEdu(i, 'thesis', v)} placeholder="Optional, thesis or dissertation title" />
              </Field>
            </div>
          ))}
          <AddButton label="Add Education" onClick={addEdu} />
        </div>
      </Section>

      {/* Experience */}
      <Section defaultOpen={entry.startsWith('experience-')} title={`Experience (${exp.length})`}>
        <div className="space-y-4 pt-3">
          {exp.map((e, i) => (
            <div key={expKeys[i]} tabIndex={-1} id={e.id ? 'experience-' + e.id : undefined} className="rounded-lg border border-[var(--color-border)] p-3 space-y-3">
              <CardHeader index={i} label="Role" onRemove={() => removeExp(i)} />
              <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
                <Field label="Job Title / Position"><Input value={e.position ?? ''} onChange={v => setExp(i, 'position', v)} /></Field>
                <Field label="Company / Organisation"><Input value={e.company ?? ''} onChange={v => setExp(i, 'company', v)} /></Field>
                <Field label="Period"><Input value={e.employment_period ?? ''} onChange={v => setExp(i, 'employment_period', v)} placeholder="Jan 2022 to Present" /></Field>
                <Field label="Location"><Input value={e.location ?? ''} onChange={v => setExp(i, 'location', v)} /></Field>
              </div>
              <Field label="Key Responsibilities (one per line)">
                <Textarea
                  value={(e.key_responsibilities ?? []).join('\n')}
                  onChange={v => setExpBullets(i, v)}
                  placeholder="Coordinated a cross-functional team across 3 offices&#10;Reduced turnaround time by 40%&#10;…"
                  rows={4}
                />
              </Field>
            </div>
          ))}
          <AddButton label="Add Experience" onClick={addExp} />
        </div>
      </Section>

      {/* Projects / Portfolio */}
      <Section title={`Projects / Portfolio (${projects.length})`}>
        <div className="space-y-4 pt-3">
          {projects.map((pr, i) => (
            <div key={projectKeys[i]} className="rounded-lg border border-[var(--color-border)] p-3 space-y-3">
              <CardHeader index={i} label="Project" onRemove={() => removeProject(i)} />
              <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
                <Field label="Name"><Input value={pr.name ?? ''} onChange={v => setProject(i, 'name', v)} /></Field>
                <Field label="Link / URL"><Input value={pr.link ?? ''} onChange={v => setProject(i, 'link', v)} placeholder="https://…" /><OpenProfileLink value={pr.link} /></Field>
              </div>
              <Field label="Description">
                <Textarea value={pr.description ?? ''} onChange={v => setProject(i, 'description', v)} rows={2} />
              </Field>
              <Field label="Technologies / Tags">
                <TagInput
                  values={pr.technologies ?? []}
                  onChange={tags => setProjectTags(i, tags)}
                  placeholder="Add tag…"
                />
              </Field>
            </div>
          ))}
          <AddButton label="Add Project" onClick={addProject} />
        </div>
      </Section>

      {/* Certifications / Professional Development */}
      <Section title={`Certifications & Professional Development (${certs.length})`}>
        <div className="space-y-4 pt-3">
          {certs.map((c, i) => (
            <div key={certKeys[i]} className="rounded-lg border border-[var(--color-border)] p-3 space-y-3">
              <CardHeader index={i} label="Entry" onRemove={() => removeCert(i)} />
              <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
                <Field label="Name / Title"><Input value={c.name ?? ''} onChange={v => setCert(i, 'name', v)} /></Field>
                <Field label="Issuer / Organisation"><Input value={c.issuer ?? ''} onChange={v => setCert(i, 'issuer', v)} /></Field>
                <Field label="Date"><Input value={c.date ?? ''} onChange={v => setCert(i, 'date', v)} placeholder="e.g. 2023 or Mar 2023" /></Field>
                <Field label="Link / URL (optional)"><Input value={c.link ?? ''} onChange={v => setCert(i, 'link', v)} placeholder="https://…" /><OpenProfileLink value={c.link} /></Field>
              </div>
            </div>
          ))}
          <AddButton label="Add Certification" onClick={addCert} />
        </div>
      </Section>

      {/* Publications */}
      <Section title={`Publications (${pubs.length})`}>
        <div className="space-y-4 pt-3">
          {pubs.map((pub, i) => (
            <div key={pubKeys[i]} className="rounded-lg border border-[var(--color-border)] p-3 space-y-3">
              <CardHeader index={i} label="Publication" onRemove={() => removePub(i)} />
              <Field label="Title">
                <Input value={pub.title ?? ''} onChange={v => setPub(i, 'title', v)} />
              </Field>
              <Field label="Authors">
                <Input value={pub.authors ?? ''} onChange={v => setPub(i, 'authors', v)} placeholder="Surname A, Surname B, …" />
              </Field>
              <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
                <Field label="Journal / Venue"><Input value={pub.journal ?? ''} onChange={v => setPub(i, 'journal', v)} /></Field>
                <Field label="Year"><Input value={pub.year ?? ''} onChange={v => setPub(i, 'year', v)} placeholder="e.g. 2024" /></Field>
                <Field label="DOI / Link"><Input value={pub.doi ?? ''} onChange={v => setPub(i, 'doi', v)} placeholder="https://doi.org/…" /><OpenProfileLink value={pub.doi} doi /></Field>
                <Field label="Status"><Input value={pub.status ?? ''} onChange={v => setPub(i, 'status', v)} placeholder="Published / In Preparation / Submitted" /></Field>
              </div>
            </div>
          ))}
          <AddButton label="Add Publication" onClick={addPub} />
        </div>
      </Section>

      {/* Conference Presentations */}
      <Section title={`Conference Presentations (${pres.length})`}>
        <div className="space-y-4 pt-3">
          {pres.map((pr, i) => (
            <div key={presKeys[i]} className="rounded-lg border border-[var(--color-border)] p-3 space-y-3">
              <CardHeader index={i} label="Presentation" onRemove={() => removePres(i)} />
              <Field label="Title">
                <Input value={pr.title ?? ''} onChange={v => setPres(i, 'title', v)} />
              </Field>
              <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
                <Field label="Conference"><Input value={pr.conference ?? ''} onChange={v => setPres(i, 'conference', v)} /></Field>
                <Field label="Year"><Input value={pr.year ?? ''} onChange={v => setPres(i, 'year', v)} placeholder="e.g. 2023" /></Field>
                <Field label="Role"><Input value={pr.role ?? ''} onChange={v => setPres(i, 'role', v)} placeholder="Oral Presenter / Poster Presenter / Invited Speaker" /></Field>
              </div>
            </div>
          ))}
          <AddButton label="Add Presentation" onClick={addPres} />
        </div>
      </Section>

      {/* Research Grants & Funding */}
      <Section title={`Grants & Funding (${grants.length})`}>
        <div className="space-y-4 pt-3">
          {grants.map((g, i) => (
            <div key={grantKeys[i]} className="rounded-lg border border-[var(--color-border)] p-3 space-y-3">
              <CardHeader index={i} label="Grant" onRemove={() => removeGrant(i)} />
              <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
                <Field label="Funder / Body"><Input value={g.funder ?? ''} onChange={v => setGrant(i, 'funder', v)} /></Field>
                <Field label="Year / Period"><Input value={g.year ?? ''} onChange={v => setGrant(i, 'year', v)} placeholder="e.g. 2023 or 2021-2025" /></Field>
                <Field label="Project Title"><Input value={g.project ?? ''} onChange={v => setGrant(i, 'project', v)} /></Field>
                <Field label="Amount (optional)"><Input value={g.amount ?? ''} onChange={v => setGrant(i, 'amount', v)} placeholder="e.g. AUD 50,000" /></Field>
              </div>
            </div>
          ))}
          <AddButton label="Add Grant" onClick={addGrant} />
        </div>
      </Section>

      {/* Languages */}
      <Section title={`Languages (${lang.length})`}>
        <div className="space-y-3 pt-3">
          {lang.map((l, i) => (
            <div key={langKeys[i]} className="flex items-center gap-2">
              <Input value={l.language ?? ''} onChange={v => setLang(i, 'language', v)} placeholder="e.g. English" />
              <Input value={l.proficiency ?? ''} onChange={v => setLang(i, 'proficiency', v)} placeholder="e.g. Native / Fluent / Intermediate" />
              <button onClick={() => removeLang(i)} className="text-[var(--color-text-dim)] hover:text-red-400 shrink-0 transition-colors"><Trash2 size={13} /></button>
            </div>
          ))}
          <AddButton label="Add Language" onClick={addLang} />
        </div>
      </Section>

      {/* Interests / Research Interests */}
      <Section title="Interests / Research Interests">
        <div className="pt-3">
          <TagInput
            values={form.interests ?? []}
            onChange={tags => setForm(f => ({ ...f, interests: tags }))}
            placeholder="Add interest…"
          />
        </div>
      </Section>

      {/* Additional Instructions */}
      <Section title="Additional Instructions">
        <div className="pt-3 space-y-2">
          <p className="text-xs text-[var(--color-text-dim)]">
            Custom instructions included in every prompt when scoring jobs, building your resume, or writing cover letters.
          </p>
          <Textarea
            rows={4}
            value={form.prompt_instructions ?? ''}
            onChange={v => setForm(f => ({ ...f, prompt_instructions: v }))}
            placeholder="e.g. Always highlight my leadership experience. Avoid mentioning the gap in 2021."
          />
        </div>
      </Section>

      {applicationErrors.length > 0 && <p role="alert" className="text-sm text-red-400">Check Application answers before saving: {applicationErrors.join(' ')}</p>}
      {factConflicts.length > 0 && <div className="space-y-3"><p role="alert" className="text-sm text-red-400">Saved application answers also changed: {factConflicts.map(key => key.replaceAll('_', ' ')).join(', ')}. Your reviewed CV answers are still in this draft.</p><div className="flex flex-wrap gap-2"><Button variant="secondary" onClick={() => setFactConflicts([])}>Keep my reviewed CV answers</Button><Button variant="secondary" onClick={() => { setForm(current => ({ ...current, application_defaults: answersQuery.data?.application_defaults })); setFactConflicts([]) }}>Use the latest saved application answers</Button></div></div>}
      {save.isError && <div className="space-y-3"><p role="alert" className="text-sm text-red-400">{save.error instanceof Error ? save.error.message : 'Could not save profile.'} Your draft is still here.</p><Button variant="secondary" loading={reload.isPending} onClick={() => reload.mutate()}>Load latest profile and keep my edits</Button></div>}
      {reload.isError && <p role="alert" className="text-sm text-red-400">Could not load the latest profile. Your draft is still here.</p>}
      <Button
        variant="primary"
        fullWidth
        loading={save.isPending}
        disabled={applicationErrors.length > 0 || factConflicts.length > 0 || (!data && !profileRevision)}
        leftIcon={saved ? <Check size={14} /> : undefined}
        onClick={() => { if (applicationErrors.length === 0 && factConflicts.length === 0) save.mutate() }}
      >
        {saved ? 'Saved' : 'Save changes'}
      </Button>
        </Tabs.Content>
        <Tabs.Content value="answers" forceMount hidden={profileView !== 'answers'} className="outline-none">
          <ApplicationAnswers initialView={searchParams.get('answers') ?? 'common'} reviewId={searchParams.get('review') ?? undefined} onEditProfile={() => changeProfileView('cv')} onDraftChange={value => setForm(current => ({ ...current, application_defaults: value }))} profileDraft={profileDraftActive ? {
            value: form.application_defaults ?? {}, prefill, certifications: form.certifications,
            onSave: () => save.mutateAsync(), saving: save.isPending,
            disabled: applicationErrors.length > 0 || factConflicts.length > 0 || (!data && !profileRevision),
            error: factConflicts.length > 0 ? 'Saved application answers also changed. Review the competing facts in CV & profile before saving.' : save.isError ? 'Profile could not be saved. Review the error in CV & profile.' : undefined,
          } : undefined} />
        </Tabs.Content>
      </Tabs.Root>
    </div>
  )
}
