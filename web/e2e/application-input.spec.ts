import { test, expect, type Page } from '@playwright/test'

// Offline fixtures: the queue endpoints are stubbed, no backend or browser automation runs.
async function stub(page: Page) {
  const state = {
    answered: false,
    answers: [] as unknown[],
  }
  const request = () => ({
    id: 'req-1', review_id: 'rev-1', kind: 'permission', verification_method: 'reference_check', state: 'waiting', question: 'Do you consent to a reference check?', reason: 'This employer asks for your permission.',
    field: { version: 1, type: 'radio', options: ['Yes', 'No'] }, jobs: [{ job_id: 'j1', title: 'Store Manager', employer: 'Acme Foods', link: 'https://jobs.example.com/1', source: 'bot' }],
    live: true, deadline: new Date(Date.now() + 170_000).toISOString(), seconds_left: 170, revision: 3, created_at: '', updated_at: '',
  })
  await page.addInitScript(() => { localStorage.setItem('access_token', 'fixture-token') })
  await page.route('**/api/**', async route => {
    const path = new URL(route.request().url()).pathname
    if (path === '/api/me') return route.fulfill({ json: { id: 'fixture', email: 'candidate@example.com', display_name: 'Candidate', email_verified: true, has_password: true } })
    if (path === '/api/quota/status') return route.fulfill({ json: { unlimited: true, allowance_credits: 0, used_credits: 0 } })
    if (path === '/api/application-input/summary') return route.fulfill({ json: { waiting: state.answered ? 0 : 1, deferred: 0, intake_paused: false } })
    if (path === '/api/application-input/requests') return route.fulfill({ json: { items: state.answered ? [] : [request()] } })
    if (path === '/api/application-input/requests/req-1/answer') {
      state.answers.push(route.request().postDataJSON())
      state.answered = true
      return route.fulfill({ json: { ...request(), state: 'answered', revision: 4 } })
    }
    if (path.startsWith('/api/jobs') || path.includes('review') || path.includes('logs') || path.endsWith('/markets')) return route.fulfill({ json: [] })
    return route.fulfill({ json: {} })
  })
  return state
}

test('desktop: answer a waiting question from the header without leaving the page', async ({ page }) => {
  const state = await stub(page)
  await page.goto('/settings/application')
  const header = page.getByRole('button', { name: 'Answers needed · 1' })
  await header.click()
  const panel = page.getByRole('dialog', { name: 'Questions for your applications' })
  await expect(panel.getByText('Permission needed')).toBeVisible()
  await expect(panel.getByText(/only for this question in this application/)).toBeVisible()
  await panel.getByRole('radio', { name: 'Yes' }).check()
  await panel.getByRole('button', { name: 'Close questions' }).click()
  await expect(header).toBeFocused()
  await header.click()
  await expect(panel.getByRole('radio', { name: 'Yes' })).toBeChecked()
  const scope = panel.getByRole('combobox', { name: 'Where to use this decision' })
  await expect(scope).toHaveValue('question')
  await scope.selectOption('employer')
  await panel.getByRole('button', { name: 'Answer and continue' }).click()
  await expect(panel.getByText('Answer saved. The application is continuing.')).toBeVisible()
  expect(state.answers).toEqual([expect.objectContaining({ answer: 'Yes', revision: 3, reuse: expect.objectContaining({ scope: 'employer', meaning: expect.objectContaining({ kind: 'verification_consent', decision: 'allow', methods: ['reference_check'] }) }) })])
  await panel.getByRole('button', { name: 'Close questions' }).click()
  await expect(page.getByRole('button', { name: /Answers needed/ })).toHaveCount(0)
})

test('mobile: Jobs menu opens the full-screen queue', async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 640 })
  await stub(page)
  await page.goto('/settings/application')
  await page.getByRole('button', { name: /^Jobs, 1 application needs your input/ }).click()
  await page.getByRole('button', { name: 'Needs your input · 1' }).click()
  const panel = page.getByRole('dialog', { name: 'Questions for your applications' })
  await expect(panel).toBeVisible()
  await panel.getByRole('radio', { name: 'Yes' }).check()
  await panel.getByRole('combobox', { name: 'Where to use this decision' }).selectOption('equivalent')
  const box = await panel.boundingBox()
  expect(box?.width).toBe(320)
  const action = await panel.getByRole('button', { name: 'Answer and continue' }).boundingBox()
  expect(action?.height).toBeGreaterThanOrEqual(44)
  const scrollWidth = await page.evaluate(() => document.documentElement.scrollWidth)
  expect(scrollWidth).toBeLessThanOrEqual(320)
})
