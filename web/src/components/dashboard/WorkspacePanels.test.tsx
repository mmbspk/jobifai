import { render, screen } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { describe, expect, it } from 'vitest'
import { DashboardOverview } from './WorkspacePanels'
import type { PendingReview } from '../../types'

const pending = [{ job_id: 'job', role: 'Engineer', company: 'Company' }] as PendingReview[]
describe('dashboard overview', () => {
  it('keeps activity available without review navigation when review is disabled', () => {
    render(<MemoryRouter><DashboardOverview pending={pending} reviewEnabled={false} /></MemoryRouter>)
    expect(screen.queryByRole('heading', { name: 'Ready for your review' })).not.toBeInTheDocument()
    expect(screen.getByRole('heading', { name: "Today's activity" })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: '0 Top matches, all time' })).toHaveAttribute('href', '/jobs/top-matches')
  })
  it('links the queued application to review when enabled', () => {
    render(<MemoryRouter><DashboardOverview pending={pending} reviewEnabled /></MemoryRouter>)
    expect(screen.getByText('Engineer · Company')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Review application →' })).toHaveAttribute('href', '/review')
  })
})
