import { render, screen } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { describe, expect, it, vi } from 'vitest'
import { ProfileReviewPanel } from './ProfileReviewPanel'
import { settingsApi } from '../../api/settings'

function renderPanel() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(<QueryClientProvider client={qc}><ProfileReviewPanel /></QueryClientProvider>)
}

describe('ProfileReviewPanel', () => {
  it('shows optional suggestions with source and intended use', async () => {
    vi.spyOn(settingsApi.resume, 'review').mockResolvedValue({ prompts: [{
      id: 'pr_1', kind: 'vague_responsibility', section: 'experience', record_id: 'r1', field: 'key_responsibilities/0',
      label: 'Nurse at Clinic', requirement: 'optional', question: 'What was the result?', source: 'Your profile: Nurse at Clinic',
      intended_use: 'stronger statements', answer_kinds: ['qualitative', 'unknown'],
    }] })
    renderPanel()
    expect(await screen.findByRole('heading', { name: /strengthen your profile/i })).toBeInTheDocument()
    expect(screen.getByText(/apply without answering/i)).toBeInTheDocument()
    expect(screen.getByText(/Used for: stronger statements/)).toBeInTheDocument()
    expect(screen.getByText(/Describe the result, I don't know/)).toBeInTheDocument()
  })

  it('renders nothing when there are no gaps', async () => {
    vi.spyOn(settingsApi.resume, 'review').mockResolvedValue({ prompts: [] })
    const { container } = renderPanel()
    await vi.waitFor(() => expect(settingsApi.resume.review).toHaveBeenCalled())
    expect(container).toBeEmptyDOMElement()
  })
})
