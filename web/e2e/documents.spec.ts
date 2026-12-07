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

  test('Create section has resume and cover letter buttons', async ({ page }) => {
    await expect(page.getByRole('button', { name: 'Resume from profile (no AI)' })).toBeVisible()
    await expect(page.getByRole('button', { name: 'AI improve resume' })).toBeVisible()
    await expect(page.getByRole('button', { name: 'Save cover letter' })).toBeVisible()
    await expect(page.getByRole('button', { name: 'AI write cover letter' })).toBeVisible()
  })

  test('Save cover letter button is disabled when textarea is empty', async ({ page }) => {
    await expect(page.getByRole('button', { name: 'Save cover letter' })).toBeDisabled()
  })

  test('Save cover letter button enables when text is entered', async ({ page }) => {
    await page.getByPlaceholder('General cover letter text…').fill('I am interested in this role.')
    await expect(page.getByRole('button', { name: 'Save cover letter' })).toBeEnabled()
  })

  test('Documents link is visible in sidebar nav', async ({ page }) => {
    await page.goto('/')
    await expect(page.locator('aside').getByRole('link', { name: 'Documents' })).toBeVisible()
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
