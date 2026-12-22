import { test, expect } from '@playwright/test'
import { registerAndInjectTokens } from './helpers/auth'

// The headless shell downloads PDFs; full Chromium has the native viewer.
test.use({ channel: 'chromium' })

test.describe('Documents page', () => {
  test.beforeEach(async ({ page, request }) => {
    await registerAndInjectTokens(page, request)
    await page.goto('/documents')
  })

  test('shows heading and description', async ({ page }) => {
    await expect(page.getByRole('heading', { name: 'Documents', level: 1, exact: true })).toBeVisible()
    await expect(page.getByRole('heading', { name: 'Saved documents (0)', level: 2, exact: true })).toBeVisible()
    await expect(page.getByText('Saved resume and cover letter versions')).toBeVisible()
  })

  test('checks a saved version on mobile and links to its exact missing role location', async ({ page, request }) => {
    const token = await page.evaluate(() => localStorage.getItem('access_token'))
    const headers = { Authorization: 'Bearer ' + token }
    const profile = await request.post('/api/settings/resume', { headers, data: {
      summary: 'Teacher', experience_details: [{ company: 'North School', position: 'Teacher', employment_period: '2021 - 2023' }],
    } })
    expect(profile.ok()).toBeTruthy()
    const created = await request.post('/api/documents/resume/from-profile', { headers, data: { title: 'Readiness fixture' } })
    expect(created.ok()).toBeTruthy()
    await page.setViewportSize({ width: 375, height: 780 })
    await page.emulateMedia({ colorScheme: 'dark' })
    await page.reload()
    const check = page.getByRole('button', { name: /Check readiness/ })
    await check.focus()
    await page.keyboard.press('Enter')
    const panel = page.getByRole('region', { name: 'Saved document checks' })
    await expect(panel.getByText(/Add work location/)).toBeVisible()
    await expect(panel.getByText(/Employer autofill is unverified/)).toBeVisible()
    expect(await panel.evaluate(el => el.scrollWidth <= el.clientWidth + 1)).toBe(true)
    await panel.getByRole('link', { name: 'Review entry' }).click()
    await expect(page.locator('[id^="experience-"]').first()).toBeFocused()
  })

  test('opens the authenticated PDF in a separate tab and leaves Documents in place', async ({ page, request }) => {
    const token = await page.evaluate(() => localStorage.getItem('access_token'))
    const headers = { Authorization: 'Bearer ' + token }
    const profile = await request.post('/api/settings/resume', { headers, data: { summary: 'Isolated document preview fixture' } })
    expect(profile.ok()).toBe(true)
    const created = await request.post('/api/documents/resume/from-profile', { headers, data: { title: 'Preview fixture' } })
    expect(created.ok()).toBe(true)
    expect((await created.json()).render_status).toBe('ok')
    await page.reload()
    const popupPromise = page.waitForEvent('popup')
    const pdfResponse = page.waitForResponse(response => response.url().includes('/pdf?inline=1'))
    await page.getByRole('button', { name: 'Preview PDF', exact: true }).click()
    const popup = await popupPromise
    const response = await pdfResponse
    expect(response.ok()).toBe(true)
    expect(response.headers()['content-type']).toContain('application/pdf')
    expect(response.request().headers()['authorization']).toBe('Bearer ' + token)
    await expect(popup).toHaveURL(/^blob:/)
    await expect(page).toHaveURL('/documents')
    await expect(page.getByRole('heading', { name: 'Documents', exact: true })).toBeVisible()
    await expect(page.getByTitle('PDF preview')).toHaveCount(0)
    expect(await popup.evaluate(() => window.opener === null)).toBe(true)
    await page.goto('/')
    await expect(popup).toHaveURL(/^blob:/)
    await popup.close()
  })

  test('shows empty state message for a fresh account', async ({ page }) => {
    await expect(page.getByText('No saved documents yet')).toBeVisible()
  })

  test('opens a fresh Generate draft with both resume choices', async ({ page, request }) => {
    const token = await page.evaluate(() => localStorage.getItem('access_token'))
    const response = await request.post('/api/settings/resume', { headers: { Authorization: 'Bearer ' + token }, data: { summary: 'My confirmed profile for document creation' } })
    expect(response.ok()).toBe(true)
    await page.getByRole('button', { name: 'Create resume', exact: true }).click()
    await expect(page.getByRole('heading', { name: 'Create resume', exact: true })).toBeVisible()
    await expect(page.getByRole('button', { name: 'Use profile as-is (no AI)' })).toHaveAttribute('aria-pressed', 'true')
    await page.getByRole('button', { name: 'Improve with AI' }).click()
    await expect(page.getByLabel('Additional Instructions (optional)')).toBeVisible()
    await page.getByLabel('Additional Instructions (optional)').fill('Keep my experience accurate and concise')
    const draft = page.url()
    await page.getByRole('link', { name: 'Back to Documents' }).click()
    await page.goto(draft)
    await expect(page.getByLabel('Additional Instructions (optional)')).toHaveValue('Keep my experience accurate and concise')
    await page.getByRole('button', { name: 'Use profile as-is (no AI)' }).click()
    await page.getByLabel('Document name (optional)').fill('Resume from confirmed profile')
    await page.getByRole('button', { name: 'Create PDF from profile' }).click()
    await expect(page.getByRole('heading', { name: 'Saved to Documents' })).toBeVisible()
    await expect(page.getByTitle('Generated document PDF')).toBeVisible()
    await page.getByRole('link', { name: 'Open saved document' }).click()
    await expect(page.getByRole('heading', { name: 'Resume from confirmed profile (resume)' })).toBeVisible()
  })

  test('offers manual and AI cover creation and preserves work across navigation and refresh', async ({ page }) => {
    await page.getByRole('button', { name: 'Create cover letter', exact: true }).click()
    await expect(page.getByRole('button', { name: 'Write my own (no AI)' })).toHaveAttribute('aria-pressed', 'true')
    await expect(page.getByRole('button', { name: 'Generate with AI' })).toBeVisible()
    await expect(page.getByRole('button', { name: 'Save cover letter', exact: true })).toBeDisabled()
    await page.getByLabel('Document name (optional)').fill('Manual cover letter')
    await page.getByLabel('Company (optional)').fill('Acme')
    await page.getByLabel('Job title (optional)').fill('Engineer')
    await page.getByLabel('Cover letter text').fill('I am interested in this role. This is my own complete cover letter.')
    const draft = page.url()
    await page.getByRole('button', { name: 'Save cover letter', exact: true }).click()
    await page.getByRole('link', { name: 'Back to Documents' }).click()
    await expect(page.getByRole('heading', { name: 'Saved documents (1)' })).toBeVisible()
    await page.getByRole('searchbox').fill('acme engineer')
    await expect(page.getByText('Showing 1 of 1 matching documents')).toBeVisible()
    await page.goto(draft)
    await page.reload()
    await expect(page.getByLabel('Cover letter text')).toHaveValue('I am interested in this role. This is my own complete cover letter.')
    await expect(page.getByRole('heading', { name: 'Saved to Documents' })).toBeVisible()
    await expect(page.getByTitle('Generated document PDF')).toBeVisible()
  })

  test('Documents link is visible in sidebar nav', async ({ page }) => {
    await page.goto('/')
    await expect(page.locator('aside').getByRole('link', { name: 'Documents' })).toBeVisible()
  })

  test('pages a real library, searches older job context and opens its deep link', async ({ page, request }) => {
    const token = await page.evaluate(() => localStorage.getItem('access_token'))
    const headers = { Authorization: 'Bearer ' + token }
    const saved = await request.post('/api/documents/cover-letter', { headers, data: { title: 'Older application cover', body: 'My own letter for an engineering role.', job_title: 'Engineer', company: 'Acme' } })
    expect(saved.ok()).toBe(true)
    const { content_version_id: version } = await saved.json()
    const detail = await request.get('/api/documents/versions/' + version, { headers })
    const { document_id: document } = await detail.json()
    // The library orders by updated_at (one-second resolution), then by random
    // id. Upload in a later second so the cover is reliably the oldest document
    // and therefore outside the first loaded page.
    await page.waitForTimeout(1100)
    for (let i = 0; i < 25; i++) {
      const upload = await request.post('/api/documents/originals', { headers, multipart: { file: { name: 'Library original ' + i + '.pdf', mimeType: 'application/pdf', buffer: Buffer.from('%PDF-1.4 test original') } } })
      expect(upload.ok()).toBe(true)
    }
    await page.reload()
    await expect(page.getByText('Showing 5 of 26 documents')).toBeVisible()
    await page.getByRole('button', { name: 'Load more' }).click()
    await expect(page.getByText('Showing 15 of 26 documents')).toBeVisible()
    await page.getByRole('button', { name: 'Load more' }).click()
    await expect(page.getByText('Showing 25 of 26 documents')).toBeVisible()
    await page.getByRole('searchbox').fill('acme engineer')
    await expect(page.getByText('Showing 1 of 1 matching documents')).toBeVisible()
    await expect(page.getByRole('heading', { name: 'Older application cover (cover letter)' })).toBeVisible()
    await expect(page.getByRole('button', { name: 'Load more' })).toHaveCount(0)
    await page.goto('/documents#document-' + document)
    await expect(page.getByRole('heading', { name: 'Linked document', exact: true })).toBeVisible()
    await expect(page.locator('#document-' + document)).toBeVisible()
  })

  test('keeps creation usable at mobile width', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 })
    await page.getByRole('button', { name: 'Create cover letter', exact: true }).click()
    await page.getByLabel('Cover letter text').fill('A mobile draft')
    await expect(page.getByRole('button', { name: 'Save cover letter', exact: true })).toBeEnabled()
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true)
  })

  test('navigates to documents from sidebar', async ({ page }) => {
    await page.goto('/')
    await page.locator('aside').getByRole('link', { name: 'Documents' }).click()
    await expect(page).toHaveURL('/documents')
    await expect(page.getByRole('heading', { name: 'Documents', level: 1, exact: true })).toBeVisible()
  })

  test('navigates to documents from the collapsed sidebar', async ({ page }) => {
    await page.goto('/')
    await page.getByRole('button', { name: 'Collapse sidebar' }).click()
    await page.locator('aside').getByRole('link', { name: 'Documents' }).click()
    await expect(page).toHaveURL('/documents')
    await expect(page.getByRole('heading', { name: 'Documents', level: 1, exact: true })).toBeVisible()
  })

  test('navigates to documents from the mobile Jobs menu', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 })
    await page.goto('/')
    await page.getByRole('button', { name: 'Jobs', exact: true }).click()
    const menu = page.getByRole('dialog', { name: 'Jobs' })
    await menu.getByRole('button', { name: 'Documents', exact: true }).click()
    await expect(page).toHaveURL('/documents')
    await expect(page.getByRole('heading', { name: 'Documents', level: 1, exact: true })).toBeVisible()
    await expect(menu).not.toBeVisible()
  })
})
