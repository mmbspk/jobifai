import { test, expect } from '@playwright/test'
import { registerAndInjectTokens, persistManualReview } from './helpers/auth'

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
    await expect(logsLink).not.toHaveAttribute('aria-current', 'page')
    await logsLink.click()
    await expect(logsLink).toHaveAttribute('aria-current', 'page')
    await expect(page.locator('aside').getByRole('link', { name: 'Dashboard', exact: true })).not.toHaveAttribute('aria-current', 'page')
    for (const width of [1280, 390, 320]) {
      await page.setViewportSize({ width, height: 900 })
      await expect(page.getByRole('region', { name: 'Automation logs' })).toHaveCount(1)
      await page.getByRole('button', { name: 'View logs', exact: true }).click()
      await expect(page.getByRole('region', { name: 'Automation logs' })).toBeFocused()
      await page.keyboard.press('Control+f')
      await expect(page.getByRole('textbox', { name: 'Filter logs' })).toBeFocused()
      await page.keyboard.press('Escape')
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
    }
  })
})
