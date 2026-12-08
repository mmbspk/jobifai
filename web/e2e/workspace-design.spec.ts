import { test, expect } from '@playwright/test'
import { registerAndInjectTokens, persistManualReview } from './helpers/auth'

test('the real workspace retains the approved preview geometry with review on and off', async ({ page, request, context }, testInfo) => {
  await page.setViewportSize({ width: 1280, height: 1148 })
  await page.emulateMedia({ reducedMotion: 'reduce' })
  await page.addInitScript(() => {
    localStorage.setItem('theme', 'light')
    localStorage.setItem('jobifai:setup-guide-dismissed', 'true')
  })
  const user = await registerAndInjectTokens(page, request)
  const jobs = [{ job_id: 'review-1', role: 'Operations Manager', company: 'Example employer', platform: 'linkedin', suitability_score: 8.8, easy_apply: true }]
  await page.route('**/api/bot/review/pending', route => route.fulfill({ json: jobs }))
  await page.route('**/api/jobs/top-matches?*', route => route.fulfill({ json: jobs }))
  const documents = { defaults: { resume_version_id: 'v1' }, documents: [
    { id: 'doc1', kind: 'resume', title: 'Operations resume', updated_at: '2026-12-01', versions: [{ id: 'v1', version_number: 3, source: 'user_edit', has_pdf: true }] },
    { id: 'doc2', kind: 'cover_letter', title: 'General cover letter', updated_at: '2026-12-02', versions: [{ id: 'v2', version_number: 2, source: 'user_edit', has_pdf: true }] },
  ] }
  await page.route(url => url.pathname === '/api/documents', route => route.fulfill({
    json: new URL(route.request().url()).searchParams.has('limit')
      ? { ...documents, total: documents.documents.length, matching_total: documents.documents.length }
      : documents,
  }))
  // Deep-link resolution can run before the library page finishes loading.
  for (const document of documents.documents) {
    await page.route('**/api/documents/' + document.id, route => route.fulfill({ json: document }))
  }

  const reference = await context.newPage()
  await reference.setViewportSize({ width: 1280, height: 1148 })
  await reference.goto('/product-preview/dashboard.html?preview=1')
  const approved = await reference.evaluate(() => {
    function style(selector: string) {
      const el = document.querySelector(selector)!
      const css = getComputedStyle(el)
      return { width: el.getBoundingClientRect().width, font: css.fontFamily, size: css.fontSize, radius: css.borderRadius, background: css.backgroundImage }
    }
    return { sidebar: style('.dash-sidebar'), nav: style('.dash-nav-item'), search: style('.search-panel'), logs: style('.logs-panel') }
  })
  await reference.close()

  for (const enabled of [true, false]) {
    await persistManualReview(request, user, enabled)
    await page.goto('/')
    await expect(page.locator('.dashboard-overview')).toHaveAttribute('data-review', String(enabled))
    await expect(page.locator('.dashboard-documents')).toHaveCount(0)
    await expect(page.locator('.dashboard-matches tbody tr')).toHaveCount(1)
    const actual = await page.evaluate(() => {
      const box = (selector: string) => document.querySelector(selector)!.getBoundingClientRect()
      const search = box('.automation-panel'), overview = box('.dashboard-overview'), matches = box('.dashboard-matches'), logs = box('.dashboard-logs')
      const nav = getComputedStyle(document.querySelector('.app-nav-link')!)
      const panel = getComputedStyle(document.querySelector('.automation-panel')!)
      return {
        sidebarWidth: box('.app-sidebar').width, navFont: nav.fontFamily, navSize: nav.fontSize,
        panelRadius: panel.borderRadius, panelBackground: panel.backgroundImage,
        logWidth: logs.width, beside: logs.left >= search.right, topAligned: Math.abs(logs.top - search.top) < 1,
        gaps: [overview.top - search.bottom, matches.top - overview.bottom],
      }
    })
    expect(actual.sidebarWidth).toBe(approved.sidebar.width)
    expect(actual.navFont).toBe(approved.nav.font)
    expect(actual.navSize).toBe(approved.nav.size)
    expect(actual.panelRadius).toBe(approved.search.radius)
    expect(actual.panelBackground).toBe(approved.search.background)
    expect(actual.logWidth).toBe(approved.logs.width)
    expect(actual.beside && actual.topAligned).toBe(true)
    await expect.poll(async () => page.evaluate(() => {
      const logs = document.querySelector('.dashboard-logs')!.getBoundingClientRect()
      const matches = document.querySelector('.dashboard-matches')!.getBoundingClientRect()
      return Math.abs(logs.bottom - matches.bottom)
    })).toBeLessThan(1)
    for (const gap of actual.gaps) expect(gap).toBeCloseTo(18, 0)
    if (enabled) {
      const review = await page.locator('.dashboard-review').boundingBox()
      const activity = await page.locator('.dashboard-activity').boundingBox()
      expect(activity!.x).toBeGreaterThan(review!.x + review!.width)
      expect(activity!.y).toBeCloseTo(review!.y, 0)
    } else {
      await expect(page.locator('.dashboard-review')).toHaveCount(0)
    }
    await page.screenshot({ path: testInfo.outputPath('dashboard-review-' + enabled + '.png'), fullPage: true })
  }

  await page.goto('/documents#document-doc1')
  await expect(page).toHaveURL('/documents#document-doc1')
  await expect(page.locator('#document-doc1')).toBeInViewport()
  await expect(page.getByRole('button', { name: 'Preview PDF' })).toHaveCount(2)

  await page.goto('/settings/security')
  await expect(page.locator('.app-sidebar').getByRole('link', { name: 'Settings', exact: true })).toHaveAttribute('aria-current', 'page')
  await page.setViewportSize({ width: 390, height: 844 })
  await expect(page.locator('.app-bottom-nav').getByRole('link', { name: 'Settings', exact: true })).toHaveAttribute('aria-current', 'page')
  await page.locator('.app-bottom-nav').getByRole('button', { name: 'Jobs', exact: true }).click()
  await expect(page.getByRole('button', { name: 'Logs', exact: true })).toHaveCount(0)
  await page.keyboard.press('Escape')
  await page.locator('.app-bottom-nav').getByRole('link', { name: 'Dashboard', exact: true }).click()
  await page.getByRole('button', { name: 'View logs', exact: true }).click()
  await expect(page.getByRole('region', { name: 'Automation logs', exact: true })).toBeInViewport()
  await expect(page.locator('.app-bottom-nav').getByRole('link', { name: 'Dashboard', exact: true })).toHaveAttribute('aria-current', 'page')
})

test('welcome entry points open the app and account plans for signed-in users', async ({ page, request }) => {
  await registerAndInjectTokens(page, request)
  await page.goto('/welcome')
  await expect(page).toHaveURL('/welcome')
  await expect(page.getByRole('link', { name: 'Open your dashboard', exact: true })).toHaveAttribute('href', '/')
  await expect(page.locator('.btn-plan').first()).toHaveAttribute('href', '/settings/plan')
  await page.getByRole('link', { name: 'Open the Jobifai app', exact: true }).click()
  await expect(page).toHaveURL('/')
  await expect(page.getByRole('heading', { name: 'Automation is ready' })).toBeVisible()
})

test('welcome gives returning visitors a visible sign-in route at every size', async ({ page }) => {
  for (const width of [1280, 390, 320]) {
    await page.setViewportSize({ width, height: 900 })
    await page.goto('/welcome')
    await expect(page.locator('header').getByRole('link', { name: 'Sign in' })).toBeVisible()
    await expect(page.getByRole('link', { name: 'Open the Jobifai app' })).toHaveAttribute('href', '/login')
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  }
  await page.getByRole('link', { name: 'Open the Jobifai app' }).click()
  await expect(page).toHaveURL('/login')
})
