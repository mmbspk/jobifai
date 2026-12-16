import { useInfiniteQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { AlertCircle, Play } from 'lucide-react'
import { CannotApplyJobItem } from '../components/jobs/cannot-apply-job-item'
import {
  FilterSelect,
  InfoBanner,
  JobListEmpty,
  JobListPage,
  JobListPanel,
  JobListSkeleton,
  JobSearchBar,
  ListFooter,
  LoadMoreButton,
  ScoreFilter,
  SortFilter,
} from '../components/jobs/job-list-shared'
import { Button } from '../components/Button'
import { jobsApi } from '../api/jobs'
import { useGeneralSettings } from '../hooks/useGeneralSettings'
import { useDebouncedValue } from '../hooks/useDebouncedValue'

const PAGE_SIZE = 50

const PLATFORMS = [
  { value: '', label: 'All platforms' },
  { value: 'linkedin', label: 'LinkedIn' },
  { value: 'seek', label: 'Seek' },
]

export function JobsCannotApply() {
  const qc = useQueryClient()
  const navigate = useNavigate()
  const [search, setSearch] = useState('')
  const [platform, setPlatform] = useState('')
  const [score, setScore] = useState('')
  const [sort, setSort] = useState('latest')
  const debouncedSearch = useDebouncedValue(search)

  const { data: generalSettings } = useGeneralSettings()
  const halalEnabled = generalSettings?.halal_job_filter === true

  const { data, fetchNextPage, hasNextPage, isFetchingNextPage, isLoading } = useInfiniteQuery({
    queryKey: ['jobs-cannot-apply', platform, debouncedSearch, score, sort],
    queryFn: ({ pageParam = 0 }) =>
      jobsApi.cannotApplyPage({ platform: platform || undefined, search: debouncedSearch, score, sort, limit: PAGE_SIZE, offset: pageParam }),
    initialPageParam: 0,
    getNextPageParam: (last, all) =>
      all.reduce((count, page) => count + page.items.length, 0) < last.total ? all.reduce((count, page) => count + page.items.length, 0) : undefined,
  })

  const retryAll = useMutation({
    mutationFn: () => jobsApi.retryAllCannotApply(platform || undefined),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['jobs-cannot-apply'] }),
  })
  const markApplied = useMutation({
    mutationFn: jobsApi.markAppliedFromCannotApply,
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['jobs-cannot-apply'] })
      qc.invalidateQueries({ queryKey: ['jobs-stats'] })
    },
  })
  const deleteMutation = useMutation({
    mutationFn: jobsApi.deleteSkipped,
    onSuccess: () => qc.invalidateQueries({ queryKey: ['jobs-cannot-apply'] }),
  })

  const all = data?.pages.flatMap(page => page.items) ?? []
  const total = data?.pages[0]?.total ?? 0

  const actionPending = markApplied.isPending || deleteMutation.isPending

  return (
    <JobListPage
      title="Cannot Apply"
      description="These jobs need a step Jobifai cannot complete automatically."
    >
      <InfoBanner variant="warn">
        <AlertCircle size={18} className="shrink-0 text-[var(--color-warn)] mt-0.5" />
        <span>
          Automation could not complete or verify these listings. The reason on each job explains what happened.
          Re-evaluate opens this listing in AI Apply. It stays here until you complete a new attempt.
          Check uncertain submissions manually before retrying. Retry all queues listings for the next automation run.
        </span>
      </InfoBanner>

      <div className="flex flex-col sm:flex-row gap-2 sm:items-start">
        <Button
          variant="secondary"
          size="sm"
          leftIcon={<Play size={14} />}
          disabled={retryAll.isPending}
          title="Queues all Cannot Apply jobs on the selected platform, including jobs hidden by filters"
          onClick={() => retryAll.mutate()}
          className="shrink-0"
        >
          {retryAll.isPending ? 'Queuing…' : 'Retry all'}
        </Button>
        <div className="flex flex-col sm:flex-row gap-2 flex-1 min-w-0">
          <JobSearchBar value={search} onChange={setSearch} />
          <FilterSelect value={platform} onChange={setPlatform} aria-label="Platform">
            {PLATFORMS.map(p => <option key={p.value} value={p.value}>{p.label}</option>)}
          </FilterSelect>
          <ScoreFilter value={score} onChange={setScore} includeUnknown />
          <SortFilter value={sort} onChange={setSort} />
        </div>
      </div>

      {!isLoading && <ListFooter shown={all.length} total={total} />}
      <JobListPanel>
        {isLoading && <JobListSkeleton />}
        {!isLoading && all.length === 0 && (
          <JobListEmpty message="No manual-step jobs right now." action={{ label: 'View top matches', to: '/jobs/top-matches' }} />
        )}
        {all.map(job => (
          <CannotApplyJobItem
            key={job.id}
            job={job}
            halalEnabled={halalEnabled}
            onRetry={() => navigate('/generate?' + new URLSearchParams({ tab: 'apply', url: job.link }).toString())}
            onMarkApplied={id => markApplied.mutate(id)}
            onDelete={id => deleteMutation.mutate(id)}
            actionPending={actionPending}
          />
        ))}
      </JobListPanel>

      {hasNextPage && <LoadMoreButton loading={isFetchingNextPage} onClick={() => fetchNextPage()} />}
    </JobListPage>
  )
}

