import { Readiness } from '../components/documents/Readiness'
import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useEffect, useRef, useState } from 'react'
import { useLocation, useNavigate, useSearchParams } from 'react-router-dom'
import { AlertTriangle, FileText, Loader2, Star, Trash2 } from 'lucide-react'
import {
  documentsApi,
  fetchDocumentOriginal,
  fetchDocumentPdf,
  type DocumentVersionCreated,
  type UserDocument,
} from '../api/documents'
import { settingsApi } from '../api/settings'
import { useGeneralSettings } from '../hooks/useGeneralSettings'
import { PageHeader } from '../components/shell/PageHeader'
import { Button } from '../components/ui/button'
import { DialogRoot, DialogContent } from '../components/ui/dialog'
import { inputClassName } from '../components/ui/input'
import { downloadBlob } from '../lib'
import { useAuth } from '../contexts/AuthContext'
import { QuotaLimitNotice } from '../components/quota/QuotaLimitNotice'
import { ApiError } from '../api/client'
import type { ResumeProfile } from '../types'
import { ResumeVersionEditor } from '../components/documents/ResumeVersionEditor'

function actionError(e: unknown): string {
  if (e instanceof ApiError) return e.message
  if (e instanceof Error) return e.message
  return 'Something went wrong'
}

export function Documents() {
  const qc = useQueryClient()
  const { hash } = useLocation()
  const { user } = useAuth()
  const navigate = useNavigate()
  const [params] = useSearchParams()
  const [search, setSearch] = useState(params.get('q') || '')
  const [query, setQuery] = useState(search)
  useEffect(() => setSearch(params.get('q') || ''), [params])
  useEffect(() => {
    if (search === query) return
    const timer = window.setTimeout(() => {
      // Returning to a previous search also starts with five results.
      qc.removeQueries({ queryKey: ['documents', 'library', user?.id, search], exact: true })
      setQuery(search)
    }, 250)
    return () => window.clearTimeout(timer)
  }, [search, query, qc, user?.id])
  const { data, isLoading, error, hasNextPage, fetchNextPage, isFetchingNextPage } = useInfiniteQuery({
    queryKey: ['documents', 'library', user?.id, query],
    initialPageParam: '',
    queryFn: ({ pageParam }) => documentsApi.page({ limit: pageParam ? 10 : 5, cursor: pageParam || undefined, q: query }),
    getNextPageParam: page => page.next_cursor || undefined,
    enabled: !!user,
  })
  const { data: general } = useGeneralSettings()
  const { data: styles = [] } = useQuery({
    queryKey: ['styles'],
    queryFn: settingsApi.styles.list,
  })

  const market = general?.default_resume_market ?? ''
  const [style, setStyle] = useState('')
  const [actionErr, setActionErr] = useState<string | null>(null)
  const [deletingDocument, setDeletingDocument] = useState<UserDocument | null>(null)
  const [editingCover, setEditingCover] = useState<{ docId: string; body: string } | null>(null)
  const [editingResume, setEditingResume] = useState<{ docId: string; versionId: string; profile: ResumeProfile } | null>(null)

  const invalidate = () => qc.invalidateQueries({ queryKey: ['documents'] })

  const afterCreate = (res?: DocumentVersionCreated) => {
    invalidate()
    if (res?.render_status === 'failed') {
      setActionErr(`${res.message ?? 'PDF rendering failed'}. Use Create PDF on the saved version to retry without AI.`)
    }
  }

  const wrap = <TArgs extends readonly unknown[], T>(fn: (...args: TArgs) => Promise<T>) =>
    async (...args: TArgs) => {
      setActionErr(null)
      try {
        return await fn(...args)
      } catch (e: unknown) {
        setActionErr(actionError(e))
        throw e
      }
    }

  const saveResumeEdit = useMutation({
    mutationFn: wrap(() => {
      if (!editingResume) throw new Error('nothing to save')
      return documentsApi.appendResumeVersion(editingResume.docId, {
        market, style, title: 'Resume', profile: editingResume.profile,
      })
    }),
    onSuccess: (res: DocumentVersionCreated) => { setEditingResume(null); afterCreate(res) },
  })
  const saveCoverEdit = useMutation({
    mutationFn: wrap(() => {
      if (!editingCover) throw new Error('nothing to save')
      return documentsApi.appendCoverVersion(editingCover.docId, {
        market, style, title: 'Cover letter', body: editingCover.body,
      })
    }),
    onSuccess: (res: DocumentVersionCreated) => { setEditingCover(null); afterCreate(res) },
  })
  const setDefault = useMutation({
    mutationFn: wrap(({ kind, id }: { kind: 'resume' | 'cover_letter'; id: string }) =>
      documentsApi.setDefault(kind, id)),
    onSuccess: invalidate,
  })

  const deleteDocument = useMutation<{ message: string }, Error, UserDocument>({
    mutationFn: wrap((document: UserDocument) => documentsApi.deleteDocument(document.id)),
    onSuccess: (_, document) => {
      setDeletingDocument(null)
      if (editingResume?.docId === document.id) setEditingResume(null)
      if (editingCover?.docId === document.id) setEditingCover(null)
      void invalidate()
      void qc.invalidateQueries({ queryKey: ['review-documents'] })
    },
  })

  async function openPreview(versionId: string) {
    setActionErr(null)
    // Reserve the tab during the click; awaiting the authenticated fetch first
    // loses the user gesture and can make browsers block the preview.
    const tab = window.open('about:blank', '_blank')
    if (!tab) {
      setActionErr('Your browser blocked the preview tab. Allow pop-ups for Jobifai and try again.')
      return
    }
    let url: string | null = null
    try {
      tab.opener = null
      tab.document.title = 'Document preview'
      tab.document.body.textContent = 'Loading PDF…'
      const blob = await fetchDocumentPdf(versionId)
      if (tab.closed) return
      url = URL.createObjectURL(blob)
      tab.location.replace(url)
      const previewUrl = url
      // Keep the PDF available when navigating away from Documents, and
      // release it once its separate tab closes.
      const cleanup = window.setInterval(() => {
        if (tab.closed) {
          window.clearInterval(cleanup)
          URL.revokeObjectURL(previewUrl)
        }
      }, 1000)
    } catch (e: unknown) {
      if (url) URL.revokeObjectURL(url)
      tab.close()
      setActionErr(actionError(e))
    }
  }

  const documents: UserDocument[] = Array.from(new Map((data?.pages.flatMap(page => page.documents) || []).map(doc => [doc.id, doc])).values())
  const total = data?.pages[0]?.total ?? 0
  const matchingTotal = data?.pages[0]?.matching_total ?? 0
  const linkedId = hash.startsWith('#document-') ? hash.slice('#document-'.length) : ''
  const { data: linkedDocument, error: linkedError } = useQuery({ queryKey: ['documents', 'linked', user?.id, linkedId], queryFn: () => documentsApi.getDocument(linkedId), enabled: !!user && !!linkedId && !documents.some(doc => doc.id === linkedId) })
  const lastScroll = useRef('')
  useEffect(() => {
    if (!hash) { lastScroll.current = ''; return }
    const element = document.getElementById(hash.slice(1))
    if (element && lastScroll.current !== hash) { element.scrollIntoView({ block: 'start' }); lastScroll.current = hash }
  }, [hash, data, linkedDocument])
  const defaults = data?.pages[0]?.defaults
  const outdated = defaults?.resume_outdated || defaults?.cover_outdated

  const renderDocument = (doc: UserDocument) => (
    <DocumentCard
          key={doc.id}
          doc={doc}
          defaults={defaults}
          onPreview={openPreview}
          onDownloadOriginal={async (id) => {
            setActionErr(null)
            try {
              const b = await fetchDocumentOriginal(id)
              downloadBlob(b, doc.title || 'original')
            } catch (e: unknown) {
              setActionErr(actionError(e))
            }
          }}
          onEditResume={async (docId, versionId) => {
            setActionErr(null)
            try {
              const v = await documentsApi.getVersion(versionId)
              const parsed = JSON.parse(v.content_json) as { profile?: ResumeProfile }
              if (!parsed.profile) throw new Error('invalid resume version')
              setEditingResume({ docId, versionId, profile: parsed.profile })
            } catch (e: unknown) {
              setActionErr(actionError(e))
            }
          }}
          onEditCover={async (docId, versionId) => {
            setActionErr(null)
            try {
              const v = await documentsApi.getVersion(versionId)
              const parsed = JSON.parse(v.content_json) as { body?: string }
              setEditingCover({ docId, body: parsed.body ?? '' })
            } catch (e: unknown) {
              setActionErr(actionError(e))
            }
          }}
          onSetDefault={(kind, id) => setDefault.mutate({ kind, id })}
          settingDefault={setDefault.isPending}
          onDelete={() => { setActionErr(null); deleteDocument.reset(); setDeletingDocument(doc) }}
          deleting={deleteDocument.isPending}
        />
  )

  return (
    <div className="workspace-page documents-page">
      <PageHeader
        title="Documents"
        description="Saved resume and cover letter versions. Choose defaults explicitly. Uploaded originals can serve as your default resume until you generate a new one."
      />

      {outdated && (
        <div className="rounded-[var(--radius-lg)] border border-[var(--color-warn)]/30 bg-[var(--color-warn)]/10 p-4 flex gap-3 text-sm">
          <AlertTriangle className="shrink-0 text-[var(--color-warn)]" size={18} />
          <div>
            <p className="font-medium text-[var(--color-text)]">Defaults may need review</p>
            <p className="text-[var(--color-text-muted)]">{defaults?.outdated_reason ?? 'Profile or market changed since you last confirmed defaults.'}</p>
          </div>
        </div>
      )}

      <QuotaLimitNotice />

      {actionErr && (
        <p className="text-sm text-[var(--color-danger)]" role="alert">{actionErr}</p>
      )}

      <div className="documents-workspace">
      <section className="feature-panel document-create" data-tone="rose" aria-labelledby="create-documents-heading">
        <div className="workspace-panel-head"><h2 id="create-documents-heading">Create a document</h2><FileText size={16} /></div>
        <p className="text-sm text-[var(--color-text-muted)]">Choose AI or no-AI creation in Generate. Your existing drafts stay available.</p>
        <div className="flex flex-wrap gap-2 mt-4">
          <Button onClick={() => navigate('/generate?source=documents&tab=resume&flow=' + crypto.randomUUID())}>Create resume</Button>
          <Button variant="secondary" onClick={() => navigate('/generate?source=documents&tab=cover&flow=' + crypto.randomUUID())}>Create cover letter</Button>
        </div>
      </section>

      <div className="documents-library">
      <label className="block text-sm">Search documents<input type="search" maxLength={200} className={inputClassName + ' mt-1'} placeholder="Job title, company or document name" value={search} onChange={event => { const value = event.target.value; setSearch(value); const next = new URLSearchParams(); if (value) next.set('q', value); navigate({ pathname: '/documents', search: next.toString(), hash: '' }, { replace: true }) }} /></label>
        {(editingResume || editingCover) && styles.length > 0 && (
          <label className="block text-sm">
            <span className="text-[var(--color-text-dim)]">Style</span>
            <select
              className={inputClassName + ' mt-1'}
              value={style}
              onChange={e => {
                const next = e.target.value
                setStyle(next)
                void documentsApi
                  .setPreferredStyle(next)
                  .then(() => {
                    setActionErr(null)
                    return qc.invalidateQueries({ queryKey: ['documents'] })
                  })
                  .catch(err => setActionErr(actionError(err)))
              }}
            >
              <option value="">Default style</option>
              {styles.map(s => (
                <option key={s.name} value={s.name}>{s.display_name ?? s.name}</option>
              ))}
            </select>
          </label>
        )}

      {editingResume && (
        <section className="feature-panel document-editor p-4 space-y-3">
          <h3 className="font-medium">Edit content. Saves as a new version</h3>
          <ResumeVersionEditor
            key={editingResume.versionId}
            profile={editingResume.profile}
            onChange={profile => setEditingResume({ ...editingResume, profile })}
          />
          <div className="flex gap-2">
            <Button disabled={saveResumeEdit.isPending} onClick={() => saveResumeEdit.mutate()}>Save new version</Button>
            <Button variant="ghost" onClick={() => setEditingResume(null)}>Cancel</Button>
          </div>
        </section>
      )}

      {editingCover && (
        <section className="feature-panel document-editor p-4 space-y-3">
          <h3 className="font-medium">New cover version</h3>
          <textarea
            className={inputClassName + ' min-h-[160px]'}
            value={editingCover.body}
            onChange={e => setEditingCover({ ...editingCover, body: e.target.value })}
          />
          <div className="flex gap-2">
            <Button disabled={saveCoverEdit.isPending} onClick={() => saveCoverEdit.mutate()}>Save new version</Button>
            <Button variant="ghost" onClick={() => setEditingCover(null)}>Cancel</Button>
          </div>
        </section>
      )}

      {isLoading && <p className="text-[var(--color-text-dim)]">Loading…</p>}
      {error && <p className="text-[var(--color-danger)]">{actionError(error)}</p>}

      {!isLoading && !error && total === 0 && (
        <p className="text-[var(--color-text-muted)] text-sm">No saved documents yet. Create a resume from your profile or upload an original under Settings → Profile.</p>
      )}

      {!isLoading && !error && <h2 className="font-semibold">Saved documents ({total})</h2>}

      {linkedDocument && !documents.some(doc => doc.id === linkedDocument.id) && <section className="space-y-2"><h2 className="font-medium">Linked document</h2>{renderDocument(linkedDocument)}</section>}
      {linkedError && <p role="status" className="text-sm">The linked document is unavailable. You can still browse your library.</p>}
      {!isLoading && !error && total > 0 && documents.length === 0 && <p>No documents match your search.</p>}
      {documents.map(renderDocument)}
      {!isLoading && !error && <p className="text-sm text-[var(--color-text-dim)]">Showing {documents.length} of {matchingTotal}{query ? ' matching documents' : ' documents'}</p>}
      {hasNextPage && <Button variant="secondary" disabled={isFetchingNextPage} onClick={() => void fetchNextPage()}>{isFetchingNextPage ? 'Loading…' : 'Load more'}</Button>}

      <DialogRoot open={deletingDocument !== null} onOpenChange={open => {
        if (!open && !deleteDocument.isPending) setDeletingDocument(null)
      }}>
        <DialogContent title="Delete document?" description={`Remove “${deletingDocument?.title ?? 'this document'}” and all its versions from your saved documents. Global defaults and Target Role attachments are cleared. Copies used by applications remain available in application history.`}>
          {deletingDocument?.versions?.some(version => version.id === defaults?.resume_version_id || version.id === defaults?.cover_letter_version_id) && (
            <p className="text-sm text-[var(--color-warn)] mb-4">This document is a default. Deleting it clears that default; choose another document for future applications.</p>
          )}
          {deleteDocument.isError && <p role="alert" className="text-sm text-[var(--color-danger)] mb-4">{actionError(deleteDocument.error)}</p>}
          <div className="flex justify-end gap-2">
            <Button variant="ghost" disabled={deleteDocument.isPending} onClick={() => setDeletingDocument(null)}>Cancel</Button>
            <Button variant="danger" disabled={deleteDocument.isPending} onClick={() => deletingDocument && deleteDocument.mutate(deletingDocument)}>
              {deleteDocument.isPending ? <Loader2 size={16} className="animate-spin" /> : <Trash2 size={16} />}
              Delete document
            </Button>
          </div>
        </DialogContent>
      </DialogRoot>

      </div>
      </div>
    </div>
  )
}

function DocumentCard({
  doc,
  defaults,
  onPreview,
  onDownloadOriginal,
  onEditResume,
  onEditCover,
  onSetDefault,
  settingDefault,
  onDelete,
  deleting,
}: {
  doc: UserDocument
  defaults?: { resume_version_id?: string; cover_letter_version_id?: string }
  onPreview: (id: string) => void
  onDownloadOriginal: (versionId: string) => void
  onEditResume: (docId: string, versionId: string) => void
  onEditCover: (docId: string, versionId: string) => void
  onSetDefault: (kind: 'resume' | 'cover_letter', id: string) => void
  settingDefault: boolean
  onDelete: () => void
  deleting: boolean
}) {
  const [versionsOpen, setVersionsOpen] = useState(false)
  const defaultKind: 'resume' | 'cover_letter' | null =
    doc.kind === 'cover_letter' ? 'cover_letter' :
    doc.kind === 'resume' || doc.kind === 'original_upload' ? 'resume' : null
  const defaultVersion = doc.versions?.find(version => version.id === (defaultKind === 'cover_letter' ? defaults?.cover_letter_version_id : defaults?.resume_version_id))

  return (
    <section id={"document-" + doc.id} className="feature-panel document-library-card" data-surface="plain">
      <div className="workspace-panel-head document-title"><h3>{doc.title} <span className="text-[var(--color-text-dim)] text-sm">({doc.kind.replace(/_/g, ' ')})</span></h3>
        <Button size="sm" variant="ghost" aria-label={`Delete ${doc.title || 'document'}`} title="Delete document"
          disabled={deleting} onClick={onDelete} className="text-[var(--color-danger)] shrink-0">
          <Trash2 size={16} />
        </Button>
      </div>
      {(doc.job_title || doc.company) && <p className="text-sm text-[var(--color-text-muted)]">{[doc.job_title, doc.company].filter(Boolean).join(' · ')}</p>}
      {defaultVersion && <p className="text-xs text-[var(--color-accent)]">Default {defaultKind === 'cover_letter' ? 'cover letter' : 'resume'} · v{defaultVersion.version_number}</p>}
      <ul className="space-y-2 text-sm">
        {(versionsOpen ? doc.versions ?? [] : (doc.versions ?? []).slice(0, 1)).map(v => {
          const isDefault =
            (defaultKind === 'resume' && defaults?.resume_version_id === v.id) ||
            (defaultKind === 'cover_letter' && defaults?.cover_letter_version_id === v.id)
          return (
            <li key={v.id} className="document-version-row">
              <span>v{v.version_number} · {v.source}{v.market ? ` · ${v.market}` : ''}</span>
              {isDefault && <Star size={14} className="text-[var(--color-accent)] fill-[var(--color-accent)]" />}
              {v.content_kind === 'original_file_ref' && (
                <Button size="sm" variant="secondary" onClick={() => onDownloadOriginal(v.id)}>Download original</Button>
              )}
              {(v.has_pdf || v.reconstructible) && (
                <Button size="sm" variant="secondary" onClick={() => onPreview(v.id)}>
                  {v.has_pdf ? 'Preview PDF' : 'Create PDF'}
                </Button>
              )}
              {doc.kind === 'resume' && v.content_kind === 'resume_json' && (
                <Button size="sm" variant="ghost" onClick={() => onEditResume(doc.id, v.id)}>Edit → new version</Button>
              )}
              {doc.kind === 'cover_letter' && v.content_kind === 'cover_text' && (
                <Button size="sm" variant="ghost" onClick={() => onEditCover(doc.id, v.id)}>Edit → new version</Button>
              )}
              {v.content_kind !== 'original_file_ref' && (v.has_pdf || v.reconstructible) && <Readiness version={v.id} />}
              {defaultKind && !isDefault && (
                <Button size="sm" variant="ghost" disabled={settingDefault} onClick={() => onSetDefault(defaultKind, v.id)}>
                  Set as default
                </Button>
              )}
            </li>
          )
        })}
      </ul>
      {(doc.versions?.length ?? 0) > 1 && <Button size="sm" variant="ghost" aria-expanded={versionsOpen} onClick={() => setVersionsOpen(value => !value)}>{versionsOpen ? 'Hide older versions' : 'Show ' + (doc.versions!.length - 1) + ' older versions'}</Button>}
    </section>
  )
}
