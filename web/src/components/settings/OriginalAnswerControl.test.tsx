import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router-dom'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { beforeEach, expect, it, vi } from 'vitest'
import { ApplicationAnswerReviewRow } from './ApplicationAnswerReviews'
import { OriginalAnswerControl } from './OriginalAnswerControl'
import { settingsApi, type ApplicationAnswerReview } from '../../api/settings'
import { ApiError } from '../../api/client'

vi.mock('../../api/settings', () => ({ settingsApi: { applicationAnswers: { confirm: vi.fn(), review: vi.fn(), dismiss: vi.fn() } } }))
const item: ApplicationAnswerReview = { id: 'fixture', question: 'Do you consent to identity verification?', status: 'required', revision: 1, field: { version: 1, type: 'select', options: ['Yes, I consent', 'No, I do not consent'], option_values: ['Y', 'N'], required: true } }
function mount(review = item) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const tree = (current: ApplicationAnswerReview) => <QueryClientProvider client={client}><MemoryRouter><ApplicationAnswerReviewRow item={current} /></MemoryRouter></QueryClientProvider>
  const view = render(tree(review))
  return { ...view, update: (current: ApplicationAnswerReview) => view.rerender(tree(current)) }
}
beforeEach(() => { vi.clearAllMocks(); vi.mocked(settingsApi.applicationAnswers.confirm).mockResolvedValue({ value: {}, revision: 'saved' }) })

it('uses original consent choices and confirms the exact selected label', async () => {
  mount()
  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'Add answer' }))
  expect(screen.queryByRole('textbox')).not.toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Save and confirm for future use' })).toBeDisabled()
  await user.selectOptions(screen.getByLabelText('Answer for future use'), 'No, I do not consent')
  await user.click(screen.getByRole('button', { name: 'Save and confirm for future use' }))
  await waitFor(() => expect(settingsApi.applicationAnswers.confirm).toHaveBeenCalledWith('fixture', { answer: 'No, I do not consent', revision: 1 }))
})

it('renders radio choices and checkbox groups using the runtime CSV contract', async () => {
  const user = userEvent.setup()
  const view = mount({ ...item, field: { version: 1, type: 'radio', options: ['Now', 'Later'] } })
  await user.click(screen.getByRole('button', { name: 'Add answer' }))
  await user.click(screen.getByRole('radio', { name: 'Later' }))
  await user.click(screen.getByRole('button', { name: 'Save and confirm for future use' }))
  await waitFor(() => expect(settingsApi.applicationAnswers.confirm).toHaveBeenCalledWith('fixture', { answer: 'Later', revision: 1 }))
  view.unmount()
  mount({ ...item, field: { version: 1, type: 'checkbox', options: ['Finance, operations', 'Engineering'] } })
  await user.click(screen.getByRole('button', { name: 'Add answer' }))
  await user.click(screen.getByRole('checkbox', { name: 'Finance, operations' }))
  await user.click(screen.getByRole('checkbox', { name: 'Engineering' }))
  await user.click(screen.getByRole('button', { name: 'Save and confirm for future use' }))
  await waitFor(() => expect(settingsApi.applicationAnswers.confirm).toHaveBeenLastCalledWith('fixture', { answer: '"Finance, operations",Engineering', revision: 1 }))
})

it('keeps edit-time choices/revision until an explicit conflict refresh and preserves the draft', async () => {
  const view = mount()
  const user = userEvent.setup()
  await user.click(screen.getByRole('button', { name: 'Add answer' }))
  await user.selectOptions(screen.getByLabelText('Answer for future use'), 'Yes, I consent')
  const fresh = { ...item, question: 'Can we use the new verification process?', revision: 2, field: { version: 1, type: 'select', options: ['Allow verification', 'Decline'] } }
  view.update(fresh)
  expect(screen.getByRole('heading')).toHaveTextContent(item.question)
  expect(screen.getByRole('option', { name: 'Yes, I consent' })).toBeInTheDocument()
  vi.mocked(settingsApi.applicationAnswers.confirm).mockRejectedValueOnce(new ApiError(409, 'Review changed'))
  await user.click(screen.getByRole('button', { name: 'Save and confirm for future use' }))
  await waitFor(() => expect(settingsApi.applicationAnswers.confirm).toHaveBeenCalledWith('fixture', { answer: 'Yes, I consent', revision: 1 }))
  vi.mocked(settingsApi.applicationAnswers.review).mockResolvedValue(fresh)
  await user.click(await screen.findByRole('button', { name: 'Refresh review before retrying' }))
  expect(await screen.findByRole('option', { name: 'Allow verification' })).toBeInTheDocument()
  expect(screen.getByRole('heading')).toHaveTextContent(fresh.question)
  expect(screen.getByRole('button', { name: 'Save and confirm for future use' })).toBeDisabled()
  expect(screen.getByRole('status')).toHaveTextContent('Draft answer: Yes, I consent')
  expect(screen.queryByRole('option', { name: 'Yes, I consent' })).not.toBeInTheDocument()
})

it('exposes number/date/text constraints and prevents an out-of-range native form submission', async () => {
  const user = userEvent.setup()
  mount({ ...item, field: { version: 1, type: 'number', min_value: '2', max_value: '10', step_value: '2' } })
  await user.click(screen.getByRole('button', { name: 'Add answer' }))
  const number = screen.getByRole('spinbutton')
  expect(number).toHaveAttribute('min', '2')
  expect(number).toHaveAttribute('step', '2')
  await user.type(number, '11')
  await user.click(screen.getByRole('button', { name: 'Save and confirm for future use' }))
  expect(settingsApi.applicationAnswers.confirm).not.toHaveBeenCalled()
})

it('retains a legacy text fallback and explicitly blocks incomplete options', () => {
  const view = render(<OriginalAnswerControl value="Legacy answer" onChange={vi.fn()} />)
  expect(screen.getByRole('textbox')).toHaveValue('Legacy answer')
  expect(screen.getByText(/original control is unavailable/)).toBeInTheDocument()
  view.rerender(<OriginalAnswerControl field={{ version: 1, type: 'select', options: ['Partial'], truncated: true }} value="Retained" onChange={vi.fn()} />)
  expect(screen.getByRole('alert')).toHaveTextContent('Retained')
  expect(screen.queryByRole('combobox')).not.toBeInTheDocument()
})
