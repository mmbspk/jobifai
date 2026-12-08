import { Link } from 'react-router-dom'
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
