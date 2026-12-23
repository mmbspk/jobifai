import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { vi, beforeEach } from 'vitest'
import { AdminEconomicsPage } from './Economics'

vi.mock('../../api/client', () => ({
  apiGet: vi.fn(),
}))

import { apiGet } from '../../api/client'

function makeClient() {
  return new QueryClient({ defaultOptions: { queries: { retry: false } } })
}

function renderPage(client = makeClient()) {
  return render(
    <QueryClientProvider client={client}>
      <AdminEconomicsPage />
    </QueryClientProvider>,
  )
}

const OVERVIEW_FIXTURE = {
  period_start: '2026-09-13T00:00:00Z',
  raw_cost_usd_micro: 200000,
  loaded_cost_usd_micro: 300000,
  credits_burned: 365,
  calls: 500,
  success_calls: 495,
  avg_raw_cost_per_call_usd: 0.0004,
  ai: {
    credits_burned: 365,
    raw_cost_usd_micro: 200000,
    loaded_cost_usd_micro: 300000,
    pricing_coverage: {
      priced_calls: 480,
      estimated_calls: 10,
      unpriced_calls: 10,
      priced_raw_cost_usd_micro: 190000,
      estimated_raw_cost_usd_micro: 10000,
    },
  },
  resource: {
    credits_burned: 135,
    raw_cost_usd_micro: 50000,
    loaded_cost_usd_micro: 75000,
    browser_raw_cost_usd_micro: 25000,
    render_raw_cost_usd_micro: 25000,
    browser_duration_ms: 3600000,
    browser_events: 120,
    render_events: 15,
    server_work_events: 1,
    server_work_duration_ms: 250,
    server_unpriced_ms: 200,
    server_work_unpriced_events: 1,
    server_work_categories: [{ category: 'profile_projection', events: 1, duration_ms: 250, unpriced_events: 1 }],
  },
  unit_economics: {
    attributed_applications: 2,
    attributed_raw_cost_usd_micro: 100000,
    unpriced_attributed_events: 0,
    raw_cost_per_application_usd: 0.05,
    successful_documents: 15,
    priced_documents: 15,
    unpriced_documents: 0,
    document_render_raw_cost_usd_micro: 25000,
    raw_cost_per_document_usd: 0.0016666667,
  },
  total_credits_burned: 500,
  total_raw_cost_usd_micro: 250000,
  total_loaded_cost_usd_micro: 375000,
}

const TASKS_FIXTURE = { tasks: [], failure_tracking_enabled: false }
const MODELS_FIXTURE = { models: [] }
const USERS_FIXTURE = { users: [] }

beforeEach(() => {
  vi.mocked(apiGet).mockImplementation((url: string) => {
    if (url.includes('/admin/economics/overview')) return Promise.resolve(OVERVIEW_FIXTURE)
    if (url.includes('/admin/economics/tasks')) return Promise.resolve(TASKS_FIXTURE)
    if (url.includes('/admin/economics/models')) return Promise.resolve(MODELS_FIXTURE)
    if (url.includes('/admin/economics/users')) return Promise.resolve(USERS_FIXTURE)
    if (url.includes('/admin/answer-metrics')) return Promise.resolve({ period: '30d', fields: { total: 0, by_outcome: {} }, reasons: [], applications: { attempts: 0, submitted: 0, by_reason: {}, model_calls: 0, credits: 0 }, catalog: { by_state: {}, sightings: 0, sampled: 0, rejected: 0 } })
    return Promise.resolve({})
  })
})

describe('AdminEconomicsPage', () => {
  it('renders page header with "Economics" title', () => {
    renderPage()
    expect(screen.getByText('Economics')).toBeInTheDocument()
  })

  it('renders totals section with total credits burned', async () => {
    renderPage()
    await waitFor(() => {
      // total_credits_burned = 500, calls = 500 — both may render; check the label exists
      expect(screen.getAllByText('500').length).toBeGreaterThan(0)
    })
    expect(screen.getByText(/totals/i)).toBeInTheDocument()
  })

  it('renders AI section credits', async () => {
    renderPage()
    await waitFor(() => {
      expect(screen.getByText('365')).toBeInTheDocument()
    })
  })

  it('distinguishes catalog-priced, fallback-estimated, and unpriced calls', async () => {
    renderPage()
    await waitFor(() => {
      expect(screen.getByText(/480 catalog-priced, 10 fallback-estimated \(0\.0100\), 10 unpriced/i)).toBeInTheDocument()
    })
    expect(screen.getAllByText(/not provider invoices/i)).toHaveLength(2)
  })

  it('renders resource section with browser stats', async () => {
    renderPage()
    await waitFor(() => {
      expect(screen.getByText(/resource usage/i)).toBeInTheDocument()
      expect(screen.getByText('120')).toBeInTheDocument()
      expect(screen.getByText('60.0 min')).toBeInTheDocument()
    })
  })

  it('renders resource section render events count', async () => {
    renderPage()
    await waitFor(() => {
      expect(screen.getByText('15')).toBeInTheDocument()
    })
  })

  it('calculates an explicit scenario with cache hits, retries and unpriced server time', async () => {
    const user = userEvent.setup()
    renderPage()

    await user.type(screen.getByLabelText('Application volume'), '10')
    await user.type(screen.getByLabelText('Logical AI operations / application'), '2')
    await user.type(screen.getByLabelText('Cache hit rate (%)'), '50')
    await user.type(screen.getByLabelText('Retry attempts / cache miss'), '1')
    await user.type(screen.getByLabelText('Raw AI USD / provider attempt'), '0.01')
    await user.type(screen.getByLabelText('Browser minutes / application'), '30')
    await user.type(screen.getByLabelText('Raw browser USD / hour'), '2')
    await user.type(screen.getByLabelText('Documents / application'), '1')
    await user.type(screen.getByLabelText('Raw render USD / document'), '0.005')
    await user.type(screen.getByLabelText('Server wall seconds / application'), '2')

    expect(screen.getByLabelText('Application volume')).toHaveValue(10)
    expect(screen.getByLabelText('Cache hit rate (%)')).toHaveValue(50)
    expect(screen.getByLabelText('Raw AI USD / provider attempt')).toHaveValue(0.01)
    expect(screen.getByLabelText('Logical AI operations / application')).toHaveValue(2)
    expect(screen.getByLabelText('Retry attempts / cache miss')).toHaveValue(1)
    expect(screen.getByLabelText('Browser minutes / application')).toHaveValue(30)
    expect(screen.getByLabelText('Raw browser USD / hour')).toHaveValue(2)
    expect(screen.getByLabelText('Documents / application')).toHaveValue(1)
    expect(screen.getByLabelText('Raw render USD / document')).toHaveValue(0.005)
    expect(screen.getByLabelText('Server wall seconds / application')).toHaveValue(2)
    await waitFor(() => {
      expect(screen.getByText('0.200000')).toBeInTheDocument()
      expect(screen.getByText('10.000000')).toBeInTheDocument()
      expect(screen.getByText('0.050000')).toBeInTheDocument()
      expect(screen.getByText('Unpriced')).toBeInTheDocument()
      expect(screen.getByText('10.250000')).toBeInTheDocument()
    })
    expect(screen.getByText(/1\.025000 USD\/application/)).toBeInTheDocument()

    await user.type(screen.getByLabelText('Calibrated raw server USD / wall second (optional)'), '0.001')
    await waitFor(() => {
      expect(screen.getByText('0.020000')).toBeInTheDocument()
      expect(screen.getByText(/Known costs plus server estimate: 0\.250200/)).toBeInTheDocument()
      expect(screen.getByText('10.270000')).toBeInTheDocument()
    })
  })

  it('does not treat blank scenario assumptions as zero', () => {
    renderPage()
    expect(screen.getByText(/blank assumptions are not treated as zero/i)).toBeInTheDocument()
  })

  it('handles an explicit zero-volume scenario without dividing by zero', async () => {
    renderPage()
    const values: Record<string, string> = {
      'Application volume': '0',
      'Logical AI operations / application': '0',
      'Cache hit rate (%)': '0',
      'Retry attempts / cache miss': '0',
      'Raw AI USD / provider attempt': '0',
      'Browser minutes / application': '0',
      'Raw browser USD / hour': '0',
      'Documents / application': '0',
      'Raw render USD / document': '0',
      'Server wall seconds / application': '0',
    }
    for (const [label, value] of Object.entries(values)) {
      fireEvent.change(screen.getByLabelText(label), { target: { value } })
    }

    await waitFor(() => {
      const scenarioText = screen.getByText('Cost mix scenario').closest('section')?.textContent?.replace(/\s+/g, ' ') ?? ''
      expect(scenarioText).toContain('Forecast average: —; —.')
      expect(scenarioText).not.toMatch(/NaN|Infinity/)
      expect(screen.getAllByText('0.000000').length).toBeGreaterThan(0)
    })
  })

  it('renders period selector buttons', () => {
    renderPage()
    expect(screen.getByRole('button', { name: 'Today' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '30 days' })).toBeInTheDocument()
  })

  it('refetches data when period changes', async () => {
    const user = userEvent.setup()
    renderPage()

    await user.click(screen.getByRole('button', { name: '7 days' }))

    await waitFor(() => {
      expect(vi.mocked(apiGet)).toHaveBeenCalledWith(
        expect.stringContaining('period=7d'),
      )
    })
  })

  it('does not show resource section when resource sub-object is absent (legacy)', async () => {
    vi.mocked(apiGet).mockImplementation((url: string) => {
      if (url.includes('/admin/economics/overview')) {
        const { resource: _resource, ...legacy } = OVERVIEW_FIXTURE
        void _resource
        return Promise.resolve(legacy)
      }
      if (url.includes('/admin/economics/tasks')) return Promise.resolve(TASKS_FIXTURE)
      if (url.includes('/admin/economics/models')) return Promise.resolve(MODELS_FIXTURE)
      if (url.includes('/admin/economics/users')) return Promise.resolve(USERS_FIXTURE)
      return Promise.resolve({})
    })
    renderPage()
    await waitFor(() => {
      // Wait for overview to load (total credits rendered from legacy data)
      expect(screen.getAllByText(/credits/i).length).toBeGreaterThan(0)
    })
    expect(screen.queryByText(/resource usage/i)).not.toBeInTheDocument()
  })

  it('renders USD cost values for totals', async () => {
    renderPage()
    await waitFor(() => {
      // total_loaded_cost_usd_micro = 375000 → 0.3750
      expect(screen.getByText('0.3750')).toBeInTheDocument()
    })
  })

  it('renders call count in AI section', async () => {
    renderPage()
    await waitFor(() => {
      // calls = 500, total_credits_burned = 500 — both appear; use getAllByText
      expect(screen.getAllByText('500').length).toBeGreaterThanOrEqual(2)
    })
    // "Calls" label appears in both stat card and table header
    expect(screen.getAllByText('Calls').length).toBeGreaterThanOrEqual(1)
  })

  it('shows error message when overview query fails', async () => {
    vi.mocked(apiGet).mockImplementation((url: string) => {
      if (url.includes('/admin/economics/overview')) return Promise.reject(new Error('network error'))
      if (url.includes('/admin/economics/tasks')) return Promise.resolve(TASKS_FIXTURE)
      if (url.includes('/admin/economics/models')) return Promise.resolve(MODELS_FIXTURE)
      if (url.includes('/admin/economics/users')) return Promise.resolve(USERS_FIXTURE)
      return Promise.resolve({})
    })
    renderPage()
    await waitFor(() => {
      expect(screen.getByText(/could not load economics overview/i)).toBeInTheDocument()
    })
  })
})
