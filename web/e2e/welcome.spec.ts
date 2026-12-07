import { test, expect } from '@playwright/test'

test('welcome preserves the approved layout, live plans and accessible navigation', async ({ page }) => {
  await page.route('**/api/public/plans', route => route.fulfill({ json: { plans: [
    { id: 'trial', name: 'Trial', credits: 650, trial_days: 9, target_role_limit: 3, unit_amount: 0, configured: true },
    { id: 'starter', name: 'Starter', credits: 4200, target_role_limit: 6, unit_amount: 1900, currency: 'EUR', interval: 'month', configured: true },
    { id: 'pro', name: 'Pro', credits: 9000, target_role_limit: 12, configured: false },
  ] } }))
  await page.goto('/welcome')
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Your Job Search,Automated')
  await expect(page.locator('.walk-step')).toHaveCount(6)
  await expect(page.getByText('650 trial credits')).toBeVisible()
  await expect(page.getByText(/Free for 9 days/)).toBeVisible()
  await expect(page.getByText(/6 target roles with individual documents/)).toBeVisible()
  await expect(page.locator('.plan-desc').filter({ hasText: '€19' })).toBeVisible()
  await expect(page.getByText('Price at checkout')).toBeVisible()
  await expect(page.getByRole('heading', { name: 'Halal job filter' })).toBeVisible()

  const faq = page.getByRole('button', { name: 'Can I control what gets submitted?' })
  await faq.click()
  await expect(faq).toHaveAttribute('aria-expanded', 'true')
  await expect(page.getByRole('region', { name: 'Can I control what gets submitted?' })).toBeVisible()
  await faq.press('Enter')
  await expect(faq).toHaveAttribute('aria-expanded', 'false')
  await expect(page.getByRole('region', { name: 'Can I control what gets submitted?' })).toHaveCount(0)

  const frame = page.frameLocator('iframe')
  await expect(frame.getByRole('heading', { name: 'Logs', exact: true })).toBeVisible()
  // A narrow iframe previously selected the stacked layout and cropped out Logs.
  const previewLayout = await frame.locator('body').evaluate(() => {
    const logs = document.querySelector('.logs-panel')!.getBoundingClientRect()
    const search = document.querySelector('.search-panel')!.getBoundingClientRect()
    return { beside: logs.left >= search.right, fits: logs.bottom <= innerHeight }
  })
  expect(previewLayout).toEqual({ beside: true, fits: true })
  await expect(page.locator('iframe')).toHaveAttribute('sandbox', 'allow-scripts allow-same-origin')
  await expect(page.getByRole('link', { name: 'Start your trial' })).toHaveCSS('color', 'rgb(255, 255, 255)')
  await page.getByRole('link', { name: 'Start your trial' }).click()
  await expect(page).toHaveURL(/[/]register$/)
})

test('welcome stays light without changing theme and fits small screens', async ({ page }) => {
  await page.addInitScript(() => localStorage.setItem('theme', 'dark'))
  await page.emulateMedia({ reducedMotion: 'reduce' })
  for (const width of [1280, 390, 320]) {
    await page.setViewportSize({ width, height: 900 })
    await page.goto('/welcome')
    await expect(page.locator('.welcome-page')).toHaveCSS('background-color', 'rgb(255, 255, 255)')
    await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark')
    expect(await page.evaluate(() => localStorage.getItem('theme'))).toBe('dark')
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
    await expect(page.getByRole('link', { name: 'Start your trial' })).toBeVisible()
  }
  await page.getByRole('link', { name: 'Sign in', exact: true }).first().click()
  await expect(page).toHaveURL(/[/]login$/)
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark')
})
