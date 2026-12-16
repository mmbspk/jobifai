import { useInfiniteQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useSearchParams } from 'react-router-dom'
import { SkippedJobItem } from '../components/jobs/skipped-job-item'
import {
  ActiveFilterChip,
  FilterSelect,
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
import { jobsApi } from '../api/jobs'
import { useGeneralSettings } from '../hooks/useGeneralSettings'
import { useDebouncedValue } from '../hooks/useDebouncedValue'

const PAGE_SIZE = 50

const SKIP_REASONS = [
  '', 'Already applied', 'Blacklisted company', 'Blacklisted title',
  'Blacklisted location', 'Company re-apply limit', 'Below suitability threshold', 'Manual skip',
]

const PLATFORMS = [
  { value: '', label: 'All platforms' },
  { value: 'linkedin', label: 'LinkedIn' },
  { value: 'seek', label: 'Seek' },
]

export function JobsSkipped() {
  const qc = useQueryClient()
  const [searchParams, setSearchParams] = useSearchParams()
  const todayFilter = searchParams.get('today') === 'true'
  const [search, setSearch] = useState('')
  const [platform, setPlatform] = useState('')
  const [skipReason, setSkipReason] = useState('')
  const [score, setScore] = useState('')
  const [sort, setSort] = useState('latest')
  const debouncedSearch = useDebouncedValue(search)

  const { data: generalSettings } = useGeneralSettings()
  const halalEnabled = generalSettings?.halal_job_filter === true

  const { data, fetchNextPage, hasNextPage, isFetchingNextPage, isLoading } = useInfiniteQuery({
    queryKey: ['jobs-skipped', platform, skipReason, todayFilter, debouncedSearch, score, sort],
    queryFn: ({ pageParam = 0 }) =>
      jobsApi.skippedPage({
        platform: platform || undefined,
        skip_reason: skipReason || undefined,
        today: todayFilter || undefined,
        search: debouncedSearch,
        score,
        sort,
        limit: PAGE_SIZE,
        offset: pageParam,
      }),
    initialPageParam: 0,
    getNextPageParam: (last, all) =>
      all.reduce((count, page) => count + page.items.length, 0) < last.total ? all.reduce((count, page) => count + page.items.length, 0) : undefined,
  })

  const deleteMutation = useMutation({
    mutationFn: jobsApi.deleteSkipped,
    onSuccess: () => qc.invalidateQueries({ queryKey: ['jobs-skipped'] }),
  })

  const all = data?.pages.flatMap(page => page.items) ?? []
  const total = data?.pages[0]?.total ?? 0

  return (
    <JobListPage title="Skipped" description="Roles Jobifai viewed but did not apply to, with reasons.">
      <JobSearchBar value={search} onChange={setSearch}>
        <FilterSelect value={platform} onChange={setPlatform} aria-label="Platform">
          {PLATFORMS.map(p => <option key={p.value} value={p.value}>{p.label}</option>)}
        </FilterSelect>
        <FilterSelect value={skipReason} onChange={setSkipReason} aria-label="Skip reason">
          {SKIP_REASONS.map(r => <option key={r} value={r}>{r || 'All reasons'}</option>)}
        </FilterSelect>
        <ScoreFilter value={score} onChange={setScore} includeUnknown />
        <SortFilter value={sort} onChange={setSort} />
      </JobSearchBar>

      {todayFilter && <ActiveFilterChip label="Today only" onClear={() => setSearchParams({})} />}

      {!isLoading && <ListFooter shown={all.length} total={total} />}
      <JobListPanel>
        {isLoading && <JobListSkeleton />}
        {!isLoading && all.length === 0 && (
          <JobListEmpty message="No skipped roles in this view." />
        )}
        {all.map(job => (
          <SkippedJobItem
            key={job.id}
            job={job}
            halalEnabled={halalEnabled}
            onDelete={id => deleteMutation.mutate(id)}
            deletePending={deleteMutation.isPending}
          />
        ))}
      </JobListPanel>

      {hasNextPage && <LoadMoreButton loading={isFetchingNextPage} onClick={() => fetchNextPage()} />}
    </JobListPage>
  )
}
