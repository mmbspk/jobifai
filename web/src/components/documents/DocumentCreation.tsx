import { useEffect } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Link } from 'react-router-dom'
import { useAuth } from '../../contexts/AuthContext'
import { settingsApi } from '../../api/settings'
import { documentsApi } from '../../api/documents'
import { documentCreationStore, useDocumentCreation, type CreationForm, type DocumentKind } from '../../state/documentCreationStore'
import { PageHeader } from '../shell/PageHeader'
import { Button } from '../ui/button'
import { inputClassName } from '../ui/input'
import { useQuota } from '../../hooks/useQuota'
import { QuotaLimitNotice } from '../quota/QuotaLimitNotice'

export function DocumentCreation({ flowId, kind }: { flowId: string; kind: DocumentKind }) {
  const { user } = useAuth()
  const userId = user?.id || ''
  const state = useDocumentCreation(userId, flowId, kind)
  const qc = useQueryClient()
  const { aiDisabled } = useQuota()
  const { data: general } = useQuery({ queryKey: ['settings-general'], queryFn: settingsApi.general.get })
  const { data: styles = [] } = useQuery({ queryKey: ['styles'], queryFn: settingsApi.styles.list })
  const { data: profile, isPending: profilePending, isError: profileError } = useQuery({ queryKey: ['settings-resume', userId], queryFn: settingsApi.resume.get, enabled: !!userId })
  const { data: savedVersion } = useQuery({ queryKey: ['documents', 'version', userId, state.versionId], queryFn: () => documentsApi.getVersion(state.versionId!), enabled: !!state.versionId && !!userId })
  const form = state.form
  const aiMode = form.mode === 'improve' || form.mode === 'ai'
  const validFlow = /^[a-zA-Z0-9_-]{1,80}$/.test(flowId)
  const needsProfile = kind === 'resume' || aiMode
  const hasProfile = !!(profile?.summary?.trim() || profile?.skills?.length || profile?.experience_details?.length || profile?.education_details?.length || profile?.personal_information?.name)
  const modes: { mode: CreationForm['mode']; label: string }[] = kind === 'resume' ? [{ mode: 'profile', label: 'Use profile as-is (no AI)' }, { mode: 'improve', label: 'Improve with AI' }] : [{ mode: 'manual', label: 'Write my own (no AI)' }, { mode: 'ai', label: 'Generate with AI' }]
  const canCreate = !state.loading && validFlow && !!userId && !(needsProfile && (profilePending || profileError || !hasProfile)) && !(aiMode && aiDisabled) && !(form.mode === 'manual' && !form.body.trim())
  const change = (patch: Partial<CreationForm>) => documentCreationStore.setForm(userId, flowId, kind, patch)

  useEffect(() => { if (userId && validFlow && general) documentCreationStore.setDefaults(userId, flowId, kind, general.default_resume_market || '') }, [userId, flowId, kind, general, validFlow])
  useEffect(() => { if (userId && validFlow && state.versionId && !state.needsPdfRetry) void documentCreationStore.restorePreview(userId, flowId, kind) }, [userId, flowId, kind, state.versionId, state.needsPdfRetry, validFlow])
  useEffect(() => { if (state.versionId) void qc.invalidateQueries({ queryKey: ['documents', 'library'] }) }, [state.versionId, qc])

  return <div className="workspace-page generate-page space-y-5">
    <PageHeader title={kind === 'resume' ? 'Create resume' : 'Create cover letter'} description="Create a saved document from your profile or your own text. Choose whether to use AI." />
    <div className="flex flex-wrap gap-4 text-sm"><Link className="text-[var(--color-accent)]" to="/documents">Back to Documents</Link><Link className="text-[var(--color-accent)]" to={'/generate?tab=' + (kind === 'resume' ? 'resume' : 'cover')}>Other Generate tools</Link></div>
    {!validFlow && <p role="alert">Open a fresh creation draft from Documents.</p>}
    <QuotaLimitNotice />
    <form className="feature-panel p-5 space-y-5" onSubmit={event => { event.preventDefault(); if (canCreate) void documentCreationStore.start(userId, flowId, kind) }}>
      <fieldset disabled={state.loading} className="space-y-5">
        <legend className="mb-3 text-sm font-medium">{kind === 'resume' ? 'Resume creation' : 'Cover letter creation'}</legend>
        <div className="workspace-segmented flex flex-wrap gap-2" role="group" aria-label="Creation method">{modes.map(({ mode, label }) => <Button key={mode} type="button" variant={form.mode === mode ? 'primary' : 'secondary'} aria-pressed={form.mode === mode} disabled={aiDisabled && (mode === 'improve' || mode === 'ai')} onClick={() => change({ mode })}>{label}</Button>)}</div>
        <p className="text-sm text-[var(--color-text-muted)]">{form.mode === 'profile' ? 'Your saved profile is rendered as-is. This option makes no AI request.' : form.mode === 'manual' ? 'Your text is saved as a PDF. This option makes no AI request.' : 'AI uses your saved profile and instructions. Add a job posting or description to tailor the document.'} PDF rendering uses rendering credits.</p>
        {needsProfile && !hasProfile && !profilePending && <p role="status" className="text-sm">{profileError ? 'Could not load your profile.' : 'Save your profile before creating this document.'} <Link className="text-[var(--color-accent)]" to="/settings/resume">Open profile</Link></p>}
        <label className="block text-sm">Document name (optional)<input className={inputClassName + ' mt-1'} value={form.title} maxLength={200} onChange={event => change({ title: event.target.value })} /></label>
        <div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
          <label className="block text-sm">Job title (optional)<input className={inputClassName + ' mt-1'} value={form.jobTitle} maxLength={200} onChange={event => change({ jobTitle: event.target.value })} /></label>
          <label className="block text-sm">Company (optional)<input className={inputClassName + ' mt-1'} value={form.company} maxLength={200} onChange={event => change({ company: event.target.value })} /></label>
        </div>
        {styles.length > 0 && <label className="block text-sm">Style<select className={inputClassName + ' mt-1'} value={form.style} onChange={event => change({ style: event.target.value })}><option value="">Default style</option>{styles.map(style => <option key={style.name} value={style.name}>{style.display_name || style.name}</option>)}</select></label>}
        <label className="block text-sm">Target market (optional)<input className={inputClassName + ' mt-1'} value={form.market} maxLength={100} onChange={event => change({ market: event.target.value })} /></label>
        {aiMode && <>
          <label className="block text-sm">Additional Instructions (optional)<textarea className={inputClassName + ' mt-1 min-h-32'} value={form.instructions} maxLength={8000} onChange={event => change({ instructions: event.target.value })} /></label>
          <label className="block text-sm">Job posting URL (optional)<input type="url" className={inputClassName + ' mt-1'} value={form.jobUrl} maxLength={2048} onChange={event => change({ jobUrl: event.target.value })} /></label>
          <label className="block text-sm">Job description (optional)<textarea className={inputClassName + ' mt-1 min-h-32'} value={form.jobDescription} maxLength={50000} onChange={event => change({ jobDescription: event.target.value })} /></label>
        </>}
        {form.mode === 'manual' && <label className="block text-sm">Cover letter text<textarea required className={inputClassName + ' mt-1 min-h-48'} value={form.body} maxLength={20000} onChange={event => change({ body: event.target.value })} /></label>}
      </fieldset>
      <div className="flex flex-wrap gap-2"><Button type="submit" disabled={state.loading || !validFlow || !userId || needsProfile && (profilePending || profileError || !hasProfile) || aiMode && aiDisabled || form.mode === 'manual' && !form.body.trim()}>{state.loading ? 'Creating document…' : form.mode === 'profile' ? 'Create PDF from profile' : form.mode === 'manual' ? 'Save cover letter' : kind === 'resume' ? 'Generate resume' : 'Generate cover letter'}</Button>{state.loading && <Button type="button" variant="secondary" onClick={() => documentCreationStore.cancel(userId, flowId, kind)}>Cancel</Button>}</div>
      {state.error && <p role="alert" className="text-sm text-[var(--color-danger)]">{state.error}</p>}
    </form>
    {state.versionId && <section className="feature-panel p-5 space-y-3"><h2 className="font-medium">Saved to Documents</h2><Link className="text-[var(--color-accent)]" to={savedVersion ? '/documents#document-' + savedVersion.document_id : '/documents'}>Open saved document</Link>{state.needsPdfRetry && <Button disabled={state.loading} variant="secondary" onClick={() => void documentCreationStore.restorePreview(userId, flowId, kind, true)}>Create PDF from saved content</Button>}{state.pdfUrl && <iframe title="Generated document PDF" src={state.pdfUrl} className="w-full h-[70vh] rounded-xl border border-[var(--color-border)] bg-white" />}</section>}
  </div>
}
