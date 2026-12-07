import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter, useLocation } from 'react-router-dom'
import { Documents } from './Documents'
vi.mock('../contexts/AuthContext', () => ({ useAuth: () => ({ user: { id: 'test-user' }, loading: false }) }))
import { settingsApi } from '../api/settings'
import { documentsApi, fetchDocumentPdf } from '../api/documents'
import type { DocumentPage } from '../api/documents'
import type { ResumeProfile, ResumeStyle } from '../types'

beforeEach(() => vi.clearAllMocks())
afterEach(() => { vi.restoreAllMocks(); vi.unstubAllGlobals() })

vi.mock('../hooks/useQuota', () => ({
  useQuota: () => ({ aiDisabled: false, data: null }),
}))

vi.mock('../api/documents', () => ({
  documentsApi: {
    page: vi.fn(async (): Promise<DocumentPage> => ({ documents: [], defaults: {}, total: 0, matching_total: 0 })),
    getDocument: vi.fn(),
    getVersion: vi.fn(),
    deleteDocument: vi.fn(async () => ({ message: 'document deleted' })),
    createResumeFromProfile: vi.fn(),
    appendResumeVersion: vi.fn(),
    saveCoverLetter: vi.fn(),
    appendCoverVersion: vi.fn(),
    aiImproveResume: vi.fn(),
    aiGenerateCover: vi.fn(),
    setDefault: vi.fn(),
    setPreferredStyle: vi.fn(async () => undefined),
  },
  fetchDocumentPdf: vi.fn(),
  fetchDocumentOriginal: vi.fn(),
}))

vi.mock('../api/settings', () => ({
  settingsApi: {
    general: { get: vi.fn(async () => ({ default_resume_market: '' })) },
    styles: { list: vi.fn(async (): Promise<ResumeStyle[]> => []) },
  },
}))

describe('Documents page', () => {
  it('shows friendly style labels while sending the existing style value', async () => {
    vi.mocked(settingsApi.styles.list).mockResolvedValueOnce([
      { name: 'Au', display_name: 'Australia', css_file: 'style_au.css' },
      { name: 'My Design', css_file: 'style_my_design.css' },
    ])
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    mockSavedDocument('resume')
    render(<QueryClientProvider client={qc}><MemoryRouter><Documents /></MemoryRouter></QueryClientProvider>)
    fireEvent.click(await screen.findByRole('button', { name: 'Edit → new version' }))
    expect(await screen.findByRole('option', { name: 'Australia' })).toHaveValue('Au')
    expect(screen.getByRole('option', { name: 'My Design' })).toHaveValue('My Design')
    fireEvent.change(screen.getByRole('combobox'), { target: { value: 'Au' } })
    fireEvent.click(screen.getByRole('button', { name: 'Save new version' }))
    await waitFor(() => expect(documentsApi.appendResumeVersion).toHaveBeenCalledWith('doc1',
      expect.objectContaining({ style: 'Au' }),
    ))
  })

  it('renders empty state when documents list is empty', async () => {
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
    render(
      <QueryClientProvider client={qc}>
        <MemoryRouter><Documents /></MemoryRouter>
      </QueryClientProvider>,
    )

    expect(await screen.findByText(/No saved documents yet/i)).toBeInTheDocument()
  })
})

const savedProfile: ResumeProfile = {
  summary: 'Original summary', skills: ['Go', 'Operations'],
  personal_information: { name: 'Sam' },
  experience_details: [{ position: 'Lead', company: 'Acme', employment_period: '2020–2024',
    key_responsibilities: ['Delivered the project'], skills_acquired: ['Planning'] }],
  languages: [{ language: 'English', proficiency: 'Fluent' }],
  projects: [{ name: 'Unchanged project' }],
}

function mockSavedDocument(kind: 'resume' | 'cover_letter', isDefault = false) {
  vi.mocked(documentsApi.page).mockResolvedValueOnce({
    total: 1, matching_total: 1,
    documents: [{ id: 'doc1', kind, title: 'Saved document', created_at: '', updated_at: '', versions: [{
      id: 'v1', version_number: 1, source: 'user_edit', content_kind: kind === 'resume' ? 'resume_json' : 'cover_text',
      reconstructible: true, has_pdf: true, created_at: '',
    }] }], defaults: isDefault ? { resume_version_id: 'v1' } : {},
  })
  vi.mocked(documentsApi.getVersion).mockResolvedValueOnce({
    id: 'v1', document_id: 'doc1', content_kind: kind === 'resume' ? 'resume_json' : 'cover_text', version_number: 1,
    content_json: JSON.stringify(kind === 'resume' ? { profile: savedProfile } : { body: 'Complete original cover body' }),
  })
}

it('edits skills and role content in a new version, preserving untouched fields', async () => {
  mockSavedDocument('resume')
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(<QueryClientProvider client={qc}><MemoryRouter><Documents /></MemoryRouter></QueryClientProvider>)
  fireEvent.click(await screen.findByRole('button', { name: 'Edit → new version' }))
  expect(await screen.findByText('Edit content — saves as a new version')).toBeInTheDocument()
  expect(screen.getByLabelText('Summary')).toHaveValue('Original summary')
  expect(screen.getByLabelText(/Skills \(one per line\)/)).toHaveValue('Go\nOperations')
  expect(screen.getByLabelText(/Responsibilities and achievements/)).toHaveValue('Delivered the project')
  expect(screen.getByLabelText('Job title')).toHaveValue('Lead')
  fireEvent.change(screen.getByLabelText(/Skills \(one per line\)/), { target: { value: 'Go\nLeadership' } })
  fireEvent.change(screen.getByLabelText(/Responsibilities and achievements/), { target: { value: 'Delivered the project\nReduced costs by 20%' } })
  fireEvent.click(screen.getByRole('button', { name: 'Save new version' }))
  await waitFor(() => expect(documentsApi.appendResumeVersion).toHaveBeenCalledWith('doc1', expect.objectContaining({
    profile: { ...savedProfile, skills: ['Go', 'Leadership'], experience_details: [{ ...savedProfile.experience_details![0],
      key_responsibilities: ['Delivered the project', 'Reduced costs by 20%'] }] },
  })))
  expect(savedProfile.skills).toEqual(['Go', 'Operations'])
})

it('keeps the full cover body editor and saves a new cover version', async () => {
  mockSavedDocument('cover_letter')
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(<QueryClientProvider client={qc}><MemoryRouter><Documents /></MemoryRouter></QueryClientProvider>)
  fireEvent.click(await screen.findByRole('button', { name: 'Edit → new version' }))
  const body = await screen.findByDisplayValue('Complete original cover body')
  fireEvent.change(body, { target: { value: 'Updated full cover body' } })
  fireEvent.click(screen.getByRole('button', { name: 'Save new version' }))
  await waitFor(() => expect(documentsApi.appendCoverVersion).toHaveBeenCalledWith('doc1', expect.objectContaining({ body: 'Updated full cover body' })))
})


it('confirms deletion, warns about a default, and refreshes the saved count', async () => {
  mockSavedDocument('resume', true)
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(<QueryClientProvider client={qc}><MemoryRouter><Documents /></MemoryRouter></QueryClientProvider>)
  expect(await screen.findByText('Saved documents (1)')).toBeInTheDocument()
  fireEvent.click(screen.getByRole('button', { name: 'Delete Saved document' }))
  expect(await screen.findByRole('dialog', { name: 'Delete document?' })).toBeInTheDocument()
  expect(screen.getByText(/Deleting it clears that default/)).toBeInTheDocument()
  expect(documentsApi.deleteDocument).not.toHaveBeenCalled()
  fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
  expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  expect(documentsApi.deleteDocument).not.toHaveBeenCalled()
  fireEvent.click(screen.getByRole('button', { name: 'Delete Saved document' }))
  fireEvent.click(screen.getByRole('button', { name: 'Delete document' }))
  await waitFor(() => expect(documentsApi.deleteDocument).toHaveBeenCalledWith('doc1'))
  expect(await screen.findByText('Saved documents (0)')).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Delete Saved document' })).not.toBeInTheDocument()
})

it('keeps the document and shows deletion failures', async () => {
  mockSavedDocument('cover_letter')
  vi.mocked(documentsApi.deleteDocument).mockRejectedValueOnce(new Error('Could not delete document'))
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(<QueryClientProvider client={qc}><MemoryRouter><Documents /></MemoryRouter></QueryClientProvider>)
  fireEvent.click(await screen.findByRole('button', { name: 'Delete Saved document' }))
  fireEvent.click(screen.getByRole('button', { name: 'Delete document' }))
  await waitFor(() => expect(screen.getAllByRole('alert').some(el => el.textContent === 'Could not delete document')).toBe(true))
  expect(screen.getByText('Saved documents (1)')).toBeInTheDocument()
  expect(screen.getByRole('dialog')).toBeInTheDocument()
})

it('reserves a separate tab before fetching and keeps the PDF alive after leaving Documents', async () => {
  mockSavedDocument('resume')
  let resolvePdf!: (blob: Blob) => void
  vi.mocked(fetchDocumentPdf).mockReturnValueOnce(new Promise(resolve => { resolvePdf = resolve }))
  const tab = { closed: false, opener: window, document: document.implementation.createHTMLDocument(''), location: { replace: vi.fn() }, close: vi.fn() }
  const open = vi.spyOn(window, 'open').mockReturnValue(tab as unknown as Window)
  const create = vi.fn(() => 'blob:document-preview')
  const revoke = vi.fn()
  vi.stubGlobal('URL', Object.assign(class extends URL {}, { createObjectURL: create, revokeObjectURL: revoke }))
  const intervals = vi.spyOn(window, 'setInterval')
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const view = render(<QueryClientProvider client={qc}><MemoryRouter><Documents /></MemoryRouter></QueryClientProvider>)
  fireEvent.click(await screen.findByRole('button', { name: 'Preview PDF' }))
  expect(open).toHaveBeenCalledWith('about:blank', '_blank')
  expect(tab.opener).toBeNull()
  expect(tab.document.body.textContent).toBe('Loading PDF…')
  expect(fetchDocumentPdf).toHaveBeenCalledWith('v1')
  expect(tab.location.replace).not.toHaveBeenCalled()
  await act(async () => resolvePdf(new Blob(['PDF fixture'], { type: 'application/pdf' })))
  expect(tab.location.replace).toHaveBeenCalledWith('blob:document-preview')
  expect(screen.queryByTitle('PDF preview')).not.toBeInTheDocument()
  view.unmount()
  expect(revoke).not.toHaveBeenCalled()
  tab.closed = true
  const cleanup = intervals.mock.calls.find(([, delay]) => delay === 1000)![0] as () => void
  cleanup()
  expect(revoke).toHaveBeenCalledWith('blob:document-preview')
})

it('does not fetch or render a PDF when the browser blocks the new tab', async () => {
  mockSavedDocument('resume')
  vi.spyOn(window, 'open').mockReturnValue(null)
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(<QueryClientProvider client={qc}><MemoryRouter><Documents /></MemoryRouter></QueryClientProvider>)
  fireEvent.click(await screen.findByRole('button', { name: 'Preview PDF' }))
  expect(await screen.findByRole('alert')).toHaveTextContent('Your browser blocked the preview tab')
  expect(fetchDocumentPdf).not.toHaveBeenCalled()
})

it('closes the empty preview tab and shows PDF fetch failures on Documents', async () => {
  mockSavedDocument('resume')
  const tab = { closed: false, opener: window, document: document.implementation.createHTMLDocument(''), close: vi.fn() }
  vi.spyOn(window, 'open').mockReturnValue(tab as unknown as Window)
  vi.mocked(fetchDocumentPdf).mockRejectedValueOnce(new Error('PDF unavailable'))
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(<QueryClientProvider client={qc}><MemoryRouter><Documents /></MemoryRouter></QueryClientProvider>)
  fireEvent.click(await screen.findByRole('button', { name: 'Preview PDF' }))
  expect(await screen.findByRole('alert')).toHaveTextContent('PDF unavailable')
  expect(tab.close).toHaveBeenCalledOnce()
})

const libraryDocs = Array.from({ length: 26 }, (_, i) => ({ id: 'doc-' + i, kind: 'resume' as const, title: 'Resume ' + i, created_at: '', updated_at: '' }))

it('starts with five documents and appends ten per click', async () => {
 vi.mocked(documentsApi.page).mockResolvedValueOnce({ documents: libraryDocs.slice(0, 5), total: 26, matching_total: 26, defaults: {}, next_cursor: 'first' })
 vi.mocked(documentsApi.page).mockResolvedValueOnce({ documents: libraryDocs.slice(5, 15), total: 26, matching_total: 26, defaults: {}, next_cursor: 'second' })
 vi.mocked(documentsApi.page).mockResolvedValueOnce({ documents: libraryDocs.slice(15, 25), total: 26, matching_total: 26, defaults: {}, next_cursor: 'third' })
 const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
 render(<QueryClientProvider client={qc}><MemoryRouter><Documents /></MemoryRouter></QueryClientProvider>)
 expect(await screen.findByText('Showing 5 of 26 documents')).toBeInTheDocument()
 fireEvent.click(screen.getByRole('button', { name: 'Load more' }))
 expect(await screen.findByText('Showing 15 of 26 documents')).toBeInTheDocument()
 fireEvent.click(screen.getByRole('button', { name: 'Load more' }))
 expect(await screen.findByText('Showing 25 of 26 documents')).toBeInTheDocument()
 expect(documentsApi.page).toHaveBeenNthCalledWith(1, { limit: 5, cursor: undefined, q: '' })
 expect(documentsApi.page).toHaveBeenNthCalledWith(2, { limit: 10, cursor: 'first', q: '' })
 expect(documentsApi.page).toHaveBeenNthCalledWith(3, { limit: 10, cursor: 'second', q: '' })
})

it('searches the whole library and starts a changed query with five results', async () => {
 vi.mocked(documentsApi.page).mockImplementation(async ({ q }) => ({ documents: q ? [libraryDocs[25]] : libraryDocs.slice(0, 5), total: 26, matching_total: q ? 1 : 26, defaults: {}, next_cursor: q ? undefined : 'more' }))
 const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
 render(<QueryClientProvider client={qc}><MemoryRouter><Documents /></MemoryRouter></QueryClientProvider>)
 await screen.findByText('Showing 5 of 26 documents')
 fireEvent.change(screen.getByRole('searchbox'), { target: { value: 'Acme' } })
 expect(await screen.findByText('Showing 1 of 1 matching documents')).toBeInTheDocument()
 expect(screen.getByText('Resume 25')).toBeInTheDocument()
 expect(documentsApi.page).toHaveBeenLastCalledWith({ limit: 5, cursor: undefined, q: 'Acme' })
 expect(screen.queryByRole('button', { name: 'Load more' })).not.toBeInTheDocument()
 fireEvent.change(screen.getByRole('searchbox'), { target: { value: '' } })
 expect(await screen.findByText('Showing 5 of 26 documents')).toBeInTheDocument()
 expect(documentsApi.page).toHaveBeenLastCalledWith({ limit: 5, cursor: undefined, q: '' })
})

it('resolves a deep link outside the first page independently', async () => {
 vi.mocked(documentsApi.getDocument).mockResolvedValueOnce({ ...libraryDocs[25], title: 'Older linked resume' })
 const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
 render(<QueryClientProvider client={qc}><MemoryRouter initialEntries={['/documents#document-doc-25']}><Documents /></MemoryRouter></QueryClientProvider>)
 expect(await screen.findByText('Older linked resume')).toBeInTheDocument()
 expect(documentsApi.getDocument).toHaveBeenCalledWith('doc-25')
})

function Location() { const location = useLocation(); return <output data-testid="location">{location.pathname + location.search}</output> }
it('opens a fresh Generate flow for each creation option without starting requests', async () => {
 const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
 render(<QueryClientProvider client={qc}><MemoryRouter><Documents /><Location /></MemoryRouter></QueryClientProvider>)
 fireEvent.click(screen.getByRole('button', { name: 'Create resume' }))
 await waitFor(() => expect(screen.getByTestId('location').textContent).toContain('/generate?source=documents&tab=resume&flow='))
 const first = screen.getByTestId('location').textContent
 fireEvent.click(screen.getByRole('button', { name: 'Create cover letter' }))
 expect(screen.getByTestId('location').textContent).toContain('/generate?source=documents&tab=cover&flow=')
 expect(screen.getByTestId('location').textContent).not.toBe(first)
 expect(documentsApi.createResumeFromProfile).not.toHaveBeenCalled(); expect(documentsApi.aiGenerateCover).not.toHaveBeenCalled()
})
