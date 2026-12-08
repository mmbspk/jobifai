import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useEffect, useState } from 'react'
import { ArrowDown, ArrowUp, FileText, Loader2, MoreHorizontal, Pencil, Plus, Trash2, Upload, WandSparkles } from 'lucide-react'
import { Link, useNavigate } from 'react-router-dom'
import { documentsApi, fetchDocumentOriginal, fetchDocumentPdf } from '../../api/documents'
import { settingsApi } from '../../api/settings'
import type { DocumentPolicies, TargetRole, WorkPreferences } from '../../types'
import { Button } from '../ui/button'
import { DialogContent, DialogRoot } from '../ui/dialog'
import { inputClassName } from '../ui/input'
import { downloadBlob } from '../../lib'
import './TargetRoleList.css'

type Kind = 'resume' | 'cover_letter'
const keyOf = (title: string) => title.trim().replace(/\s+/g, ' ').toLowerCase()
const kindLabel = (kind: Kind) => kind === 'resume' ? 'resume' : 'cover letter'

export function TargetRoleList({ preferences, policies, disabled, onChange, persist, persistForGeneration, refresh, onBusyChange }: {
  preferences: WorkPreferences
  policies?: DocumentPolicies
  disabled?: boolean
  onChange: (roles: TargetRole[]) => void
  persist: () => Promise<WorkPreferences>
  persistForGeneration?: () => Promise<WorkPreferences>
  refresh: () => Promise<void>
  onBusyChange: (busy: boolean) => void
}) {
  const qc = useQueryClient()
  const navigate = useNavigate()
  const { data: library } = useQuery({ queryKey: ['documents'], queryFn: documentsApi.list })
  const [title, setTitle] = useState('')
  const [editing, setEditing] = useState<string | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [status, setStatus] = useState('')
  const [busy, setBusy] = useState<string | null>(null)
  const [picker, setPicker] = useState<{ role: TargetRole; kind: Kind } | null>(null)
  const [preview, setPreview] = useState<{ url: string; title: string; text?: string } | null>(null)
  const [removeRole, setRemoveRole] = useState<TargetRole | null>(null)
  const roles = preferences.target_roles ?? []
  const limit = preferences.target_role_limit
  const unlimited = preferences.target_role_unlimited === true
  const locked = disabled || busy !== null
  const atLimit = !unlimited && limit !== undefined && roles.length >= limit
  const plan = preferences.target_role_plan ?? ''

  useEffect(() => { onBusyChange(busy !== null); return () => onBusyChange(false) }, [busy, onBusyChange])

  useEffect(() => () => { if (preview?.url) URL.revokeObjectURL(preview.url) }, [preview])

  function saveTitle() {
    const clean = title.trim().replace(/\s+/g, ' ')
    if (!clean) return
    if (roles.some(r => r.id !== editing && keyOf(r.title) === keyOf(clean))) { setError('This Target Role is already in your list.'); return }
    if (!editing && atLimit) return
    onChange(editing ? roles.map(r => r.id === editing ? { ...r, title: clean } : r) : [...roles, { id: crypto.randomUUID(), title: clean }])
    setTitle(''); setEditing(null); setError(null)
  }

  async function changeDocument(role: TargetRole, kind: Kind, versionId?: string, file?: File) {
    setBusy(`${role.id}:${kind}`); setError(null); setStatus('')
    try {
      const saved = await persist()
      const current = saved.target_roles?.find(r => r.id === role.id)
      if (!current) throw new Error('Save this Target Role before attaching a document.')
      const expected = kind === 'resume' ? current.resume_version_id ?? '' : current.cover_version_id ?? ''
      if (file) await settingsApi.preferences.uploadRoleDocument(role.id, kind, file, expected)
      else await settingsApi.preferences.attachRoleDocument(role.id, kind, versionId ?? '', expected)
      await refresh()
      await qc.invalidateQueries({ queryKey: ['documents'] })
      setStatus(`${file || versionId ? 'Saved' : 'Removed'} ${kindLabel(kind)} for ${current.title}.`)
      setPicker(null)
    } catch (e) { setError(e instanceof Error ? e.message : 'Could not save role document.'); if (file) void qc.invalidateQueries({ queryKey: ['documents'] }) }
    finally { setBusy(null) }
  }

  async function openPreview(versionId: string, name: string, original: boolean) {
    setBusy(versionId); setError(null)
    try {
      const blob = original ? await fetchDocumentOriginal(versionId) : await fetchDocumentPdf(versionId)
      if (blob.type.includes('pdf')) setPreview({ url: URL.createObjectURL(blob), title: name })
      else if (blob.type.startsWith('text/')) setPreview({ url: '', title: name, text: await blob.text() })
      else downloadBlob(blob, name)
    } catch (e) { setError(e instanceof Error ? e.message : 'Could not preview document.') }
    finally { setBusy(null) }
  }

  async function generateDocument(role: TargetRole, kind: Kind) {
    setBusy(role.id + ':' + kind); setError(null)
    try {
      const saved = await (persistForGeneration ?? persist)()
      const current = saved.target_roles?.find(r => r.id === role.id)
      if (!current) throw new Error('Save this Target Role before generating its document.')
      if (kind === 'resume' ? current.resume_version_id : current.cover_version_id) throw new Error('This document slot changed. Refresh before generating a replacement.')
      navigate('/generate?' + new URLSearchParams({ tab: kind === 'resume' ? 'resume' : 'cover', role: current.id, flow: crypto.randomUUID() }))
    } catch (e) { setError(e instanceof Error ? e.message : 'Could not open role generation.') }
    finally { setBusy(null) }
  }

  function move(index: number, offset: number) {
    const next = [...roles]
    ;[next[index], next[index + offset]] = [next[index + offset], next[index]]
    onChange(next)
  }

  return <div className="space-y-4">
    <div className="flex flex-wrap items-center justify-between gap-3">
      <p className="text-sm text-[var(--color-text-muted)]">
        <span className="font-semibold text-[var(--color-text)]">{unlimited ? roles.length + ' roles · Unlimited' : roles.length + ' of ' + (limit ?? '…') + ' roles'}</span>
        {plan && !unlimited && <span className="ml-2 capitalize">{plan === 'trial' ? 'Free trial' : plan}</span>}
      </p>
      {atLimit && <Link to="/settings/plan" className="text-sm text-[var(--color-accent)] underline">{plan === 'pro' ? 'View plan' : 'View plans'}</Link>}
    </div>
    <p className="text-xs leading-5 text-[var(--color-text-dim)]">Role documents take priority when their document policy is Default. Empty slots use your existing defaults and fallback settings.</p>
    <form onSubmit={e => { e.preventDefault(); saveTitle() }} className="flex flex-wrap gap-2">
      <input aria-label={editing ? 'Rename Target Role' : 'New Target Role'} maxLength={120} value={title} onChange={e => setTitle(e.target.value)} disabled={locked || (!editing && atLimit)} placeholder="Add a Target Role…" className={`${inputClassName} min-w-0 flex-1 basis-48`} />
      <Button type="submit" variant="secondary" disabled={locked || !title.trim() || (!editing && atLimit)} leftIcon={!editing ? <Plus size={14} /> : undefined}>{editing ? 'Update role' : 'Add role'}</Button>
      {editing && <Button type="button" variant="ghost" onClick={() => { setEditing(null); setTitle('') }}>Cancel</Button>}
    </form>
    {atLimit && <p className="text-xs text-[var(--color-text-muted)]">{limit !== undefined && roles.length > limit ? 'Your saved roles are preserved. Remove roles or upgrade before adding more.' : 'Your membership’s role limit is reached. You can still edit roles and their documents.'}</p>}
    {error && <p role="alert" className="text-sm text-[var(--color-danger)]">{error}</p>}
    {status && <p role="status" className="text-xs text-[var(--color-success)]">{status}</p>}
    {!roles.length && <p className="py-4 text-sm text-[var(--color-text-dim)]">Add a role to choose the documents you want to use for those applications.</p>}
    <div className="divide-y divide-[var(--color-border-subtle)]">
      {roles.map((role, index) => <div key={role.id} id={`target-role-${role.id}`} className="target-role-card space-y-3 py-4 first:pt-0 last:pb-0">
        <div className="flex items-center justify-between gap-3">
          <h3 className="min-w-0 break-words text-sm font-semibold text-[var(--color-text)]">{role.title}</h3>
          <div className="flex shrink-0 items-center">
            <Button variant="ghost" size="sm" className="min-h-11" aria-label={`Move ${role.title} up`} disabled={locked || index === 0} onClick={() => move(index, -1)}><ArrowUp size={14} /></Button>
            <Button variant="ghost" size="sm" className="min-h-11" aria-label={`Move ${role.title} down`} disabled={locked || index === roles.length - 1} onClick={() => move(index, 1)}><ArrowDown size={14} /></Button>
            <Button variant="ghost" size="sm" className="min-h-11" aria-label={`Rename ${role.title}`} disabled={locked} onClick={() => { setEditing(role.id); setTitle(role.title) }}><Pencil size={14} /></Button>
            <Button variant="ghost" size="sm" className="min-h-11" aria-label={`Remove role ${role.title}`} disabled={locked} onClick={() => setRemoveRole(role)}><Trash2 size={14} className="text-[var(--color-danger)]" /></Button>
          </div>
        </div>
        {(['resume', 'cover_letter'] as Kind[]).map(kind => {
          const versionId = kind === 'resume' ? role.resume_version_id : role.cover_version_id
          const doc = library?.documents.find(d => d.versions?.some(v => v.id === versionId))
          const version = doc?.versions?.find(v => v.id === versionId)
          const label = kindLabel(kind)
          const mode = kind === 'resume' ? policies?.resume_mode ?? 'default' : policies?.cover_mode ?? 'when_required'
          const active = kind === 'resume' ? mode === 'default' : mode === 'general_default'
          return <div key={kind} role="group" aria-label={role.title + ' ' + label} className="target-role-document-row">
            <div className="target-role-document-details min-w-0">
              <p className="text-xs font-medium capitalize text-[var(--color-text-muted)]">{label}</p>
              <p className="mt-1 flex min-w-0 items-center gap-2 text-sm"><FileText size={14} className="shrink-0 text-[var(--color-text-dim)]" /><span className="truncate" title={doc?.title}>{versionId ? doc?.title ?? 'Saved document' : 'No role ' + label}</span></p>
              <p className="mt-1 text-xs text-[var(--color-text-dim)]">{versionId ? (version ? 'Version ' + version.version_number + '. ' : '') + (active ? 'Used under Default policy' : 'Saved; current policy uses ' + mode.replaceAll('_', ' ')) : 'Uses your existing default when available'}</p>
            </div>
            <label className={'target-role-upload relative inline-flex items-center justify-center gap-1.5 rounded-[var(--radius-sm)] border border-[var(--color-border)] bg-[var(--color-surface)] px-3 text-xs font-medium focus-within:ring-2 focus-within:ring-[var(--color-accent)] ' + (locked ? 'opacity-50' : 'cursor-pointer hover:bg-[var(--color-surface-3)]')}>
              {busy === role.id + ':' + kind ? <Loader2 size={13} className="animate-spin" /> : <Upload size={13} />}
              {versionId ? 'Replace' : 'Upload ' + label}
              <input type="file" accept=".pdf,.docx,.txt" aria-label={'Upload ' + label + ' for ' + role.title} disabled={locked} className="absolute inset-0 h-full w-full cursor-pointer opacity-0" onChange={e => { const file = e.target.files?.[0]; e.target.value = ''; if (file) void changeDocument(role, kind, undefined, file) }} />
            </label>
            {versionId
              ? <Button size="sm" className="target-role-document-action target-role-generate" variant="ghost" disabled={locked} aria-label={'Preview ' + label + ' for ' + role.title} onClick={() => void openPreview(versionId, doc?.title ?? label + '.pdf', version?.content_kind === 'original_file_ref')}>Preview</Button>
              : <Button size="sm" className="target-role-document-action target-role-generate" variant="ghost" disabled={locked} aria-label={'Generate ' + label + ' for ' + role.title} leftIcon={<WandSparkles size={13} />} onClick={() => void generateDocument(role, kind)}>Generate {label}</Button>}
            <Button size="sm" className="target-role-document-action target-role-saved" variant="ghost" disabled={locked} aria-label={versionId ? 'Manage ' + label + ' for ' + role.title : 'Choose saved ' + label + ' for ' + role.title} onClick={() => setPicker({ role, kind })}>{versionId ? <MoreHorizontal size={16} /> : 'Choose saved'}</Button>
          </div>
        })}
      </div>)}
    </div>
    <DialogRoot open={picker !== null} onOpenChange={open => { if (!open) setPicker(null) }}>
      <DialogContent title={`Manage ${picker ? kindLabel(picker.kind) : 'document'}`} description={picker ? `Choose a saved version for ${picker.role.title}.` : undefined}>
        <div className="max-h-80 space-y-2 overflow-y-auto">
          {picker && library?.documents.filter(doc => doc.kind === picker.kind || (picker.kind === 'resume' && doc.kind === 'original_upload')).flatMap(doc => doc.versions?.map(version => <Button key={version.id} fullWidth variant="secondary" disabled={locked} onClick={() => void changeDocument(picker.role, picker.kind, version.id)}>{doc.title} · Version {version.version_number}</Button>) ?? [])}
          {!library?.documents.some(doc => doc.kind === picker?.kind || (picker?.kind === 'resume' && doc.kind === 'original_upload')) && <p className="text-sm text-[var(--color-text-dim)]">No saved documents of this kind. Upload one from the role row.</p>}
          {error && <p role="alert" className="text-sm text-[var(--color-danger)]">{error}</p>}
          {picker && (picker.kind === 'resume' ? picker.role.resume_version_id : picker.role.cover_version_id) && <div className="border-t border-[var(--color-border)] pt-3"><Button variant="ghost" disabled={locked} onClick={() => void changeDocument(picker.role, picker.kind, '')}>Remove attachment</Button><p className="mt-1 text-xs text-[var(--color-text-dim)]">This role will use your existing defaults. The file stays in Documents.</p></div>}
        </div>
      </DialogContent>
    </DialogRoot>
    <DialogRoot open={preview !== null} onOpenChange={open => { if (!open) setPreview(null) }}>
      <DialogContent title={preview?.title ?? 'Document preview'} description="The exact document attached to your Target Role." className="max-w-3xl">
        {preview?.text !== undefined ? <pre className="max-h-[70vh] overflow-auto whitespace-pre-wrap text-sm">{preview.text}</pre> : preview && <iframe title="Document preview" src={preview.url} className="h-[70vh] w-full rounded-[var(--radius-sm)] bg-white" />}
      </DialogContent>
    </DialogRoot>
    <DialogRoot open={removeRole !== null} onOpenChange={open => { if (!open) setRemoveRole(null) }}>
      <DialogContent title={`Remove ${removeRole?.title ?? 'role'}?`} description="Its documents stay in your library and application history.">
        <Button variant="danger" disabled={locked} onClick={() => { onChange(roles.filter(r => r.id !== removeRole?.id)); setRemoveRole(null) }}>Remove role</Button>
      </DialogContent>
    </DialogRoot>
  </div>
}
