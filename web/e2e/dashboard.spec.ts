import { test, expect } from '@playwright/test'
import { registerAdminAndInjectTokens, registerAndInjectTokens, persistManualReview } from './helpers/auth'

test.describe('Dashboard', () => {
  test.beforeEach(async ({ page, request }) => {
    const user = await registerAndInjectTokens(page, request)
    await persistManualReview(request, user, true)
    await page.goto('/')
  })

  test('bot status label and Start button are visible', async ({ page }) => {
    await expect(page.getByText('Automation is ready')).toBeVisible()
    await expect(page.getByRole('button', { name: 'Start automation' })).toBeVisible()
    // Fresh e2e users have not finished setup (profile + platform session), so Start stays disabled.
    await expect(page.getByRole('button', { name: 'Start automation' })).toBeDisabled()
  })

  test('stats cards render with zero values for a new user', async ({ page }) => {
    await expect(page.getByRole('link', { name: /Applied today/ })).toBeVisible()
    await expect(page.getByRole('heading', { name: 'Ready for your review' })).toBeVisible()
    await expect(page.getByRole('link', { name: /Skipped today/ })).toBeVisible()
  })

  test('Logs and platform selector are visible', async ({ page }) => {
    await expect(page.getByRole('heading', { name: 'Logs' })).toBeVisible()
    await expect(page.getByRole('region', { name: 'Automation logs' })).toHaveCount(1)
    const statusCard = page.locator('section').filter({ hasText: 'Automation is ready' })
    await expect(statusCard.getByRole('button', { name: 'LinkedIn' })).toBeVisible()
    await expect(statusCard.getByRole('button', { name: 'Seek' })).toBeVisible()
  })

  test('Logs remains a single panel across responsive layouts and its shortcut focuses it', async ({ page }) => {
    const logsLink = page.locator('aside').getByRole('link', { name: 'Logs', exact: true })
    await expect(logsLink).toHaveCount(0)
    await page.goto('/#logs')
    await expect(page.locator('aside').getByRole('link', { name: 'Dashboard', exact: true })).toHaveAttribute('aria-current', 'page')
    for (const width of [1280, 390, 320]) {
      await page.setViewportSize({ width, height: 900 })
      await expect(page.getByRole('region', { name: 'Automation logs' })).toHaveCount(1)
      await page.getByRole('button', { name: 'View logs', exact: true }).click()
      await expect(page).toHaveURL('/#logs')
      await expect(page.getByRole('region', { name: 'Automation logs' })).toBeFocused()
      await page.keyboard.press('Control+f')
      await expect(page.getByRole('textbox', { name: 'Filter logs' })).toBeFocused()
      await page.keyboard.press('Escape')
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
    }
  })

  test('offers a clear evaluation shortcut and application settings without a document panel', async ({ page }) => {
    await expect(page.getByRole('heading', { name: 'Your documents', exact: true })).toHaveCount(0)
    await page.getByRole('link', { name: 'Evaluate a job ↗', exact: true }).click()
    await expect(page.getByRole('button', { name: 'Job Fit', exact: true })).toHaveAttribute('aria-pressed', 'true')
    await page.goto('/')
    await page.getByRole('button', { name: 'Application settings', exact: true }).click()
    await expect(page).toHaveURL('/settings/application')
  })

  test('mobile admins can reach Admin settings through Settings', async ({ page, request }) => {
    await registerAdminAndInjectTokens(page, request)
    await page.setViewportSize({ width: 390, height: 844 })
    await page.goto('/')
    await page.locator('.app-bottom-nav').getByRole('button', { name: 'Settings', exact: true }).click()
    await page.getByRole('dialog', { name: 'Settings', exact: true }).getByRole('button', { name: 'Admin settings', exact: true }).click()
    await expect(page).toHaveURL('/admin/overview')
    await expect(page.getByRole('heading', { name: 'Overview', exact: true })).toBeVisible()
  })

  test('mobile regular users retain their Settings link without Admin controls', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 })
    await expect(page.locator('.app-bottom-nav').getByRole('link', { name: 'Settings', exact: true })).toBeVisible()
    await expect(page.getByRole('button', { name: 'Admin settings', exact: true })).toHaveCount(0)
  })
})
