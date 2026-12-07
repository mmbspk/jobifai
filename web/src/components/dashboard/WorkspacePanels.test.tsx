import { render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router-dom'
import { describe, expect, it } from 'vitest'
import { DashboardDocuments } from './WorkspacePanels'
import type { DocumentsListResponse } from '../../api/documents'

function renderDocuments(data: DocumentsListResponse) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  client.setQueryData(['documents'], data)
  return render(<QueryClientProvider client={client}><MemoryRouter><DashboardDocuments /></MemoryRouter></QueryClientProvider>)
}

describe('dashboard document shortcuts', () => {
  it('keeps the explicitly selected default version ahead of newer documents', () => {
    const version = { source: 'user_edit', content_kind: 'resume_json', reconstructible: true, has_pdf: true, created_at: '' }
    renderDocuments({ defaults: { resume_version_id: 'selected-v1' }, documents: [
      { id: 'recent', kind: 'cover_letter', title: 'Recent letter', created_at: '', updated_at: '2026-12-07', versions: [] },
      { id: 'default', kind: 'resume', title: 'My chosen resume', created_at: '', updated_at: '2026-12-01', versions: [
        { ...version, id: 'new-v2', version_number: 2 }, { ...version, id: 'selected-v1', version_number: 1 },
      ] },
      { id: 'old', kind: 'resume', title: 'Older draft', created_at: '', updated_at: '2026-11-01', versions: [] },
    ] })
    expect(screen.getByText('Version 1 · Default')).toBeInTheDocument()
    expect(screen.queryByText('Version 2 · Default')).not.toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'View My chosen resume' })).toHaveAttribute('href', '/documents#document-default')
    expect(screen.getByRole('link', { name: 'View Recent letter' })).toBeInTheDocument()
    expect(screen.queryByText('Older draft')).not.toBeInTheDocument()
  })

  it('keeps the library reachable when there are no saved documents', () => {
    renderDocuments({ defaults: {}, documents: [] })
    expect(screen.getByText('Your saved resumes and cover letters will appear here.')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'View library →' })).toHaveAttribute('href', '/documents')
  })
})
