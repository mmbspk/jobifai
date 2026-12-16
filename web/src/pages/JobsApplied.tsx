import { useInfiniteQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useSearchParams } from 'react-router-dom'
import { AppliedJobItem } from '../components/jobs/applied-job-item'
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
import { useDebouncedValue } from '../hooks/useDebouncedValue'

const PAGE_SIZE = 50

const PLATFORMS: { value: string; label: string }[] = [
  { value: '', label: 'All platforms' },
  { value: 'linkedin', label: 'LinkedIn' },
  { value: 'seek', label: 'Seek' },
]

export function JobsApplied() {
  const qc = useQueryClient()
  const [searchParams, setSearchParams] = useSearchParams()
  const todayFilter = searchParams.get('today') === 'true'
  const [search, setSearch] = useState('')
  const [platform, setPlatform] = useState('')
  const [score, setScore] = useState('')
  const [sort, setSort] = useState('latest')
  const debouncedSearch = useDebouncedValue(search)

  const { data, fetchNextPage, hasNextPage, isFetchingNextPage, isLoading } = useInfiniteQuery({
    queryKey: ['jobs-applied', platform, todayFilter, debouncedSearch, score, sort],
    queryFn: ({ pageParam = 0 }) =>
      jobsApi.appliedPage({ platform: platform || undefined, today: todayFilter || undefined, search: debouncedSearch, score, sort, limit: PAGE_SIZE, offset: pageParam }),
    initialPageParam: 0,
    getNextPageParam: (last, all) =>
      all.reduce((count, page) => count + page.items.length, 0) < last.total ? all.reduce((count, page) => count + page.items.length, 0) : undefined,
    staleTime: 60_000,
  })

  const deleteMutation = useMutation({
    mutationFn: jobsApi.deleteApplied,
    onSuccess: () => qc.invalidateQueries({ queryKey: ['jobs-applied'] }),
  })

  const all = data?.pages.flatMap(page => page.items) ?? []
  const total = data?.pages[0]?.total ?? 0

  return (
    <JobListPage
      title="Applied"
      description="Applications submitted by Jobifai."
    >
      <JobSearchBar value={search} onChange={setSearch}>
        <FilterSelect value={platform} onChange={setPlatform} aria-label="Platform filter">
          {PLATFORMS.map(p => <option key={p.value} value={p.value}>{p.label}</option>)}
        </FilterSelect>
        <ScoreFilter value={score} onChange={setScore} />
        <SortFilter value={sort} onChange={setSort} />
      </JobSearchBar>

      {todayFilter && (
        <ActiveFilterChip label="Today only" onClear={() => setSearchParams({})} />
      )}

      {!isLoading && <ListFooter shown={all.length} total={total} />}
      <JobListPanel>
        {isLoading && <JobListSkeleton />}
        {!isLoading && all.length === 0 && (
          <JobListEmpty
            message="No applications yet. Start automation or prepare an application manually."
            action={{ label: 'Go to dashboard', to: '/' }}
          />
        )}
        {all.map(job => (
          <AppliedJobItem
            key={job.id}
            job={job}
            onDelete={id => deleteMutation.mutate(id)}
            deletePending={deleteMutation.isPending}
          />
        ))}
      </JobListPanel>

      {hasNextPage && <LoadMoreButton loading={isFetchingNextPage} onClick={() => fetchNextPage()} />}
    </JobListPage>
  )
}
