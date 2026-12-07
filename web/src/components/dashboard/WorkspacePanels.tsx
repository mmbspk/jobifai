import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router-dom'
import { FileText } from 'lucide-react'
import { documentsApi } from '../../api/documents'
import type { JobStats, PendingReview } from '../../types'

export function DashboardOverview({ stats, pending, reviewEnabled }: {
  stats?: JobStats
  pending?: PendingReview[]
  reviewEnabled: boolean
}) {
  const first = pending?.[0]
  const count = pending?.length ?? 0
  return <div className="dashboard-overview" data-review={reviewEnabled}>
    {reviewEnabled && <section className="feature-panel dashboard-review" data-tone="peach" aria-labelledby="review-heading">
      <div className="workspace-panel-head">
        <h2 id="review-heading">Ready for your review</h2>
        <span className="workspace-tag" aria-label={'Awaiting review: ' + count}>{count} pending</span>
      </div>
      <div className="workspace-review-content">
        <div>
          <p className="workspace-review-title">{first ? first.role + ' · ' + first.company : 'Nothing waiting'}</p>
          <p className="workspace-panel-sub">{first
            ? (first.suitability_score != null ? 'Score ' + first.suitability_score + ' / 10 · ' : '') + 'Check documents before submission'
            : 'Applications will appear here before submission.'}</p>
        </div>
        <Link className="workspace-control workspace-control-primary" to="/review">{count ? 'Review application →' : 'Open review queue →'}</Link>
      </div>
    </section>}
    <section className="feature-panel dashboard-activity" data-tone="mint" aria-labelledby="activity-heading">
      <div className="workspace-panel-head"><h2 id="activity-heading">Today's activity</h2></div>
      <div className="workspace-stats">
        <Link to="/jobs/applied?today=true" data-tone="mint" aria-label={(stats?.applied_today ?? 0) + ' Applied today'}>
          <strong>{stats?.applied_today ?? 0}</strong><span>Applied</span>
        </Link>
        <Link to="/jobs/top-matches" data-tone="lavender" aria-label={(stats?.top_matches_count ?? 0) + ' Top matches, all time'}>
          <strong>{stats?.top_matches_count ?? 0}</strong><span>Top matches</span><small>All time</small>
        </Link>
        <Link to="/jobs/skipped?today=true" data-tone="peach" aria-label={(stats?.skipped_today ?? 0) + ' Skipped today'}>
          <strong>{stats?.skipped_today ?? 0}</strong><span>Skipped</span>
        </Link>
      </div>
    </section>
  </div>
}

export function DashboardDocuments() {
  const { data, isPending, isError } = useQuery({ queryKey: ['documents'], queryFn: documentsApi.list, staleTime: 60_000 })
  const defaults = [data?.defaults.resume_version_id, data?.defaults.cover_letter_version_id].filter(Boolean)
  // Prefer the user's explicitly selected defaults, then their most recent work.
  const documents = [...(data?.documents ?? [])].sort((a, b) => {
    const aDefault = a.versions?.some(v => defaults.includes(v.id)) ? 1 : 0
    const bDefault = b.versions?.some(v => defaults.includes(v.id)) ? 1 : 0
    return bDefault - aDefault || b.updated_at.localeCompare(a.updated_at)
  }).slice(0, 2)
  return <section className="feature-panel dashboard-documents" data-tone="rose" aria-labelledby="documents-heading">
    <div className="workspace-panel-head">
      <h2 id="documents-heading">Your documents</h2>
      <Link to="/documents" className="workspace-text-action">View library →</Link>
    </div>
    {documents.map(doc => {
      const selected = doc.versions?.find(v => defaults.includes(v.id))
      const latest = selected ?? doc.versions?.slice().sort((a, b) => b.version_number - a.version_number)[0]
      return <div className="workspace-document-row" key={doc.id}>
        <span className="workspace-document-icon" aria-hidden="true"><FileText size={15} strokeWidth={1.75} /></span>
        <div><strong>{doc.title || 'Untitled document'}</strong><span>{latest ? 'Version ' + latest.version_number : doc.kind.replaceAll('_', ' ')}{selected ? ' · Default' : ''}</span></div>
        <Link to={'/documents#document-' + doc.id} className="workspace-control" aria-label={'View ' + (doc.title || 'document')}>View</Link>
      </div>
    })}
    {documents.length === 0 && <p className="workspace-empty">{isPending ? 'Loading documents…' : isError ? 'Could not load documents. Open your library to retry.' : 'Your saved resumes and cover letters will appear here.'}</p>}
  </section>
}
