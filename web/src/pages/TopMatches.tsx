import { useInfiniteQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import { useMemo, useState } from 'react'
import { TrendingUp } from 'lucide-react'
import { TopMatchJobItem } from '../components/jobs/top-match-job-item'
import {
  InfoBanner,
  JobListEmpty,
  JobListPage,
  JobListPanel,
  JobListSkeleton,
  JobSearchBar,
  ListFooter,
  LoadMoreButton,
  FilterSelect,
  ScoreFilter,
  SortFilter,
} from '../components/jobs/job-list-shared'
import { jobsApi } from '../api/jobs'
import { useGeneralSettings } from '../hooks/useGeneralSettings'
import type { PendingReview } from '../types'
import { useDebouncedValue } from '../hooks/useDebouncedValue'

const PAGE_SIZE = 50

export function TopMatches() {
  const qc = useQueryClient()
  const [search, setSearch] = useState('')
  const [platform, setPlatform] = useState('')
  const [score, setScore] = useState('')
  const [sort, setSort] = useState('score_desc')
  const debouncedSearch = useDebouncedValue(search)

  const { data, fetchNextPage, hasNextPage, isFetchingNextPage, isLoading } = useInfiniteQuery({
    queryKey: ['jobs-top-matches', platform, debouncedSearch, score, sort],
    queryFn: ({ pageParam = 0 }) =>
      jobsApi.topMatchesPage({ platform: platform || undefined, search: debouncedSearch, score, sort, limit: PAGE_SIZE, offset: pageParam }),
    initialPageParam: 0,
    getNextPageParam: (last, all) =>
      all.reduce((count, page) => count + page.items.length, 0) < last.total ? all.reduce((count, page) => count + page.items.length, 0) : undefined,
    staleTime: 60_000,
  })
  const { data: generalSettings } = useGeneralSettings(300_000)
  const halalEnabled = generalSettings?.halal_job_filter === true

  const all = useMemo(() => data?.pages.flatMap(page => page.items) ?? [], [data?.pages])
  const total = data?.pages[0]?.total ?? 0

  const deleteMutation = useMutation({
    mutationFn: jobsApi.deletePendingReview,
    onSuccess: () => qc.invalidateQueries({ queryKey: ['jobs-top-matches'] }),
  })
  const applyMutation = useMutation({
    mutationFn: jobsApi.markApplied,
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['jobs-top-matches'] })
      qc.invalidateQueries({ queryKey: ['jobs-stats'] })
    },
  })
  const blacklistMutation = useMutation({
    mutationFn: jobsApi.blacklistCompany,
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['jobs-top-matches'] })
      qc.invalidateQueries({ queryKey: ['settings-preferences'] })
    },
  })
  const blacklistAndClearMutation = useMutation({
    mutationFn: async (job: PendingReview) => {
      await jobsApi.blacklistCompany(job.job_id)
      const others = all.filter(j => j.company.toLowerCase() === job.company.toLowerCase() && j.job_id !== job.job_id)
      await Promise.all(others.map(j => jobsApi.deletePendingReview(j.job_id)))
    },
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['jobs-top-matches'] })
      qc.invalidateQueries({ queryKey: ['settings-preferences'] })
    },
  })

  const pending = deleteMutation.isPending || applyMutation.isPending || blacklistMutation.isPending || blacklistAndClearMutation.isPending

  return (
    <JobListPage
      title="Top Matches"
      description="Strong matches for manual application."
    >
      <InfoBanner variant="accent">
        <TrendingUp size={18} className="shrink-0 text-[var(--color-accent)] mt-0.5" />
        <span>Only roles at or above your suitability threshold appear here. Apply manually or mark applied when done.</span>
      </InfoBanner>


      <JobSearchBar value={search} onChange={setSearch}>
        <FilterSelect value={platform} onChange={setPlatform} aria-label="Platform">
          <option value="">All platforms</option>
          <option value="linkedin">LinkedIn</option>
          <option value="seek">Seek</option>
        </FilterSelect>
        <ScoreFilter value={score} onChange={setScore} />
        <SortFilter value={sort} onChange={setSort} />
      </JobSearchBar>

      {!isLoading && <ListFooter shown={all.length} total={total} />}
      <JobListPanel>
        {isLoading && <JobListSkeleton />}
        {!isLoading && all.length === 0 && (
          <JobListEmpty
            message="No strong manual matches yet. Jobifai will add high-scoring roles here when automated application isn't available."
          />
        )}
        {all.map(job => (
          <TopMatchJobItem
            key={job.job_id}
            job={job}
            halalEnabled={halalEnabled}
            pending={pending}
            onMarkApplied={id => applyMutation.mutate(id)}
            onDelete={id => deleteMutation.mutate(id)}
            onBlacklist={id => blacklistMutation.mutate(id)}
            onBlacklistAndClear={j => blacklistAndClearMutation.mutate(j)}
          />
        ))}
      </JobListPanel>

      {hasNextPage && <LoadMoreButton loading={isFetchingNextPage} onClick={() => fetchNextPage()} />}
    </JobListPage>
  )
}
