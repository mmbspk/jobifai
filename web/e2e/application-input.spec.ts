import { test, expect, type Page } from '@playwright/test'

// Offline fixtures: the queue endpoints are stubbed, no backend or browser automation runs.
async function stub(page: Page, source: 'bot' | 'ai_apply' = 'bot') {
  const state = {
    answered: false,
    answers: [] as unknown[],
  }
  const request = () => ({
    id: 'req-1', review_id: 'rev-1', kind: 'permission', verification_method: 'reference_check', state: 'waiting', question: 'Do you consent to a reference check?', reason: 'This employer asks for your permission.',
    field: { version: 1, type: 'radio', options: ['Yes', 'No'] }, jobs: [{ job_id: 'j1', title: 'Store Manager', employer: 'Acme Foods', link: 'https://jobs.example.com/1', source }],
    live: true, deadline: new Date(Date.now() + 170_000).toISOString(), seconds_left: 170, revision: 3, created_at: '', updated_at: '',
  })
  await page.addInitScript(() => { localStorage.setItem('access_token', 'fixture-token') })
  await page.route('**/api/**', async route => {
    const path = new URL(route.request().url()).pathname
    if (path === '/api/bot/apply-tasks/current' && source === 'ai_apply') {
      return route.fulfill({ json: { task: { id: 'ai-task', url: 'https://www.seek.com.au/job/12345678', state: 'running',
        input_request_id: state.answered ? undefined : 'req-1', started_at: new Date().toISOString() } } })
    }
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

test('mobile keyboard: preview two applications, then correct only the stale answer', async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 700 })
  await stub(page)
  const answered = new Set<string>()
  const submitted: { id: string; answer: string; group?: { remember: boolean } }[] = []
  const rows = ['a', 'b'].map((id, i) => ({
    id, review_id: 'review-' + id, kind: 'missing_information', state: 'waiting', live: true,
    revision: 1, question: i ? 'Notice period' : 'What is your notice period?', seconds_left: i ? 90 : 150,
    field: { version: 1, type: i ? 'radio' : 'select', options: i ? ['3 months', '1 month'] : ['One month', 'Three months'] },
    jobs: [{ job_id: id, title: 'Engineer', employer: i ? 'Beta' : 'Alpha', source: 'bot' }],
    group: { key: 'notice', options: i ? ['three', 'one'] : ['one', 'three'], can_remember: true },
  }))
  await page.route('**/api/application-input/requests**', async route => {
    const path = new URL(route.request().url()).pathname
    if (path.endsWith('/requests')) return route.fulfill({ json: { items: rows.filter(row => !answered.has(row.id)) } })
    const id = path.split('/').at(-2)!
    const body = route.request().postDataJSON()
    submitted.push({ id, ...body })
    if (id === 'b' && body.group) return route.fulfill({ status: 409, json: { message: 'Changed' } })
    answered.add(id)
    return route.fulfill({ json: { ...rows.find(row => row.id === id), state: 'answered', live_at_answer: true, revision: 2 } })
  })
  await page.goto('/settings/application')
  await page.getByRole('button', { name: /^Jobs, 1 application needs your input/ }).click()
  await page.getByRole('button', { name: 'Needs your input · 1' }).click()
  const panel = page.getByRole('dialog', { name: 'Questions for your applications' })
  await panel.getByRole('combobox', { name: 'Your answer' }).selectOption('Three months')
  const beta = panel.getByRole('checkbox', { name: /Engineer at Beta/ })
  await beta.press('Space')
  await expect(beta).not.toBeChecked()
  await beta.press('Space')
  await expect(panel.getByText('radio · 3 months')).toBeVisible()
  expect(await panel.evaluate(el => el.scrollWidth)).toBeLessThanOrEqual(320)
  await panel.getByRole('button', { name: /Save for selected applications/ }).press('Enter')
  await expect(panel.getByText(/Saved 1 of 2.*Beta/)).toBeVisible()
  await expect(panel.getByRole('radio', { name: '3 months' })).toBeChecked()
  await panel.getByRole('radio', { name: '1 month' }).press('Space')
  await panel.getByRole('button', { name: 'Answer and continue' }).press('Enter')
  await expect(panel.getByText('Answer saved. The application is continuing.')).toBeVisible()
  expect(submitted.filter(r => r.id === 'a')).toHaveLength(1)
  expect(submitted.filter(r => r.id === 'b').map(r => r.answer)).toEqual(['3 months', '1 month'])
  expect(submitted.every(r => !r.group?.remember)).toBe(true)
})

test('dark mode keyboard: open, move through and close the panel without a pointer', async ({ page }) => {
  await page.addInitScript(() => { localStorage.setItem('theme', 'dark') })
  await stub(page)
  await page.goto('/settings/application')
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark')
  const header = page.getByRole('button', { name: 'Answers needed · 1' })
  await header.focus()
  await page.keyboard.press('Enter')
  const panel = page.getByRole('dialog', { name: 'Questions for your applications' })
  await expect(panel).toBeVisible()
  const luminance = await panel.evaluate(el => {
    const [r, g, b] = getComputedStyle(el).backgroundColor.match(/\d+(\.\d+)?/g)!.map(Number)
    return (0.299 * r + 0.587 * g + 0.114 * b) / 255
  })
  expect(luminance).toBeLessThan(0.5)
  for (let i = 0; i < 12; i++) {
    await page.keyboard.press('Tab')
    expect(await panel.evaluate(el => el.contains(document.activeElement))).toBe(true)
  }
  await page.keyboard.press('Escape')
  await expect(panel).toBeHidden()
  await expect(header).toBeFocused()
})

// AI Apply moved to Dashboard in #240. Its banner opens the shared queue,
// so exercise the current entry point rather than mounting a second form.
test('AI Apply: answer the running task from Dashboard by keyboard in dark mode', async ({ page }) => {
  await page.addInitScript(() => { localStorage.setItem('theme', 'dark') })
  const state = await stub(page, 'ai_apply')
  await page.goto('/?tab=apply')
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark')
  const apply = page.locator('.ai-apply')
  await expect(apply.getByText('AI Apply needs your answer')).toBeVisible()
  const opener = apply.getByRole('button', { name: 'View questions' })
  await opener.focus()
  await page.keyboard.press('Enter')
  const panel = page.getByRole('dialog', { name: 'Questions for your applications' })
  const yes = panel.getByRole('radio', { name: 'Yes' })
  await expect(yes).toBeVisible()
  await yes.focus()
  await page.keyboard.press('Space')
  await expect(yes).toBeChecked()
  await expect(panel.getByRole('combobox', { name: 'Where to use this decision' })).toHaveValue('question')
  await panel.getByRole('button', { name: 'Answer and continue' }).focus()
  await page.keyboard.press('Enter')
  await expect(panel.getByText('Answer saved. The application is continuing.')).toBeVisible()
  await page.keyboard.press('Escape')
  await expect(panel).toBeHidden()
  await expect(apply.getByText('AI Apply is running')).toBeVisible()
  expect(state.answers).toEqual([{ answer: 'Yes', revision: 3 }])
})
