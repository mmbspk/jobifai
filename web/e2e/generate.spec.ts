import { test, expect } from '@playwright/test'
import { registerAndInjectTokens } from './helpers/auth'
import type { ApplyTask } from '../src/api/bot'

test.describe('Generate page', () => {
  test.beforeEach(async ({ page, request }) => {
    await registerAndInjectTokens(page, request)
    await page.goto('/generate')
  })

  test('all tabs are visible', async ({ page }) => {
    await expect(page.getByRole('button', { name: 'Job Fit' })).toBeVisible()
    await expect(page.getByRole('button', { name: 'Resume' })).toBeVisible()
    await expect(page.getByRole('button', { name: 'Cover Letter' })).toBeVisible()
    await expect(page.getByRole('button', { name: 'AI Apply' })).toHaveCount(0)
    await expect(page.getByRole('button', { name: 'Questions' })).toBeVisible()
  })

  test('Job Fit tab is active by default and shows its description', async ({ page }) => {
    await expect(page.getByText('Score how well a job matches your profile')).toBeVisible()
  })

  test('switching to Cover Letter tab shows its description', async ({ page }) => {
    await page.getByRole('button', { name: 'Cover Letter' }).click()
    await expect(page.getByText('Write a cover letter from your saved profile. Add a job posting to tailor it')).toBeVisible()
  })

  test('switching back to Job Fit tab shows its description', async ({ page }) => {
    await page.getByRole('button', { name: 'Cover Letter' }).click()
    await page.getByRole('button', { name: 'Job Fit' }).click()
    await expect(page.getByText('Score how well a job matches your profile')).toBeVisible()
  })

  test('generate button is disabled when no job input is provided', async ({ page }) => {
    await expect(page.getByRole('button', { name: /Evaluate|Generate/ })).toBeDisabled()
  })

  test('keeps application progress without resurrecting a cleared draft URL', async ({ page }) => {
    const url = 'https://www.seek.com.au/job/12345678'
    let task: ApplyTask | null = null
    let starts = 0
    await page.route('**/api/bot/apply-tasks/current', route => route.fulfill({ json: { task } }))
    await page.route('**/api/bot/apply-tasks', async route => {
      starts++
      const body = route.request().postDataJSON()
      task = { ...body, state: 'running', started_at: '2026-12-08T00:00:00Z' }
      await route.fulfill({ json: task })
    })
    await page.goto('/generate?tab=apply&url=' + encodeURIComponent(url))
    const input = page.getByPlaceholder('https://linkedin.com/jobs/view/… or https://seek.com.au/job/…')
    await expect(input).toHaveValue(url)
    await expect(page).toHaveURL('/')
    await page.getByRole('button', { name: 'Apply now' }).click()
    await expect(page.getByText('AI Apply is running', { exact: true })).toBeVisible()
    const toggle = page.locator('.ai-toggle')
    await toggle.click()
    await expect(toggle).toContainText('Running')
    await page.goto('/generate')
    await page.getByRole('button', { name: 'Resume', exact: true }).click()
    task = { ...task!, state: 'succeeded', response: { status: 'score_warning', score: 5, reasoning: 'Preserved application result', company: 'Test employer', role: 'Engineer' } }
    await page.goto('/')
    await toggle.click()
    await expect(page.getByText('Preserved application result')).toBeVisible()
    expect(starts).toBe(1)
    await input.fill('')
    await expect(input).toHaveValue('')
    await page.locator('aside').getByRole('link', { name: 'Dashboard', exact: true }).click()
    await page.goto('/generate')
    await page.goto('/?tab=apply')
    await expect(input).toHaveValue('')
    await page.reload()
    await toggle.click()
    await expect(input).toHaveValue('')
    await expect(page.getByText('Preserved application result')).toHaveCount(0)
    expect(starts).toBe(1)
  })

  test('returns to the last selected tab instead of an old AI Apply draft', async ({ page }) => {
    await page.goto('/?tab=apply')
    await page.getByPlaceholder('https://linkedin.com/jobs/view/… or https://seek.com.au/job/…').fill('https://www.seek.com.au/job/12345678')
    await page.goto('/generate')
    for (const tab of ['Resume', 'Cover Letter', 'Questions', 'Job Fit']) {
      await page.getByRole('button', { name: tab, exact: true }).click()
      await page.locator('aside').getByRole('link', { name: 'Dashboard', exact: true }).click()
      await page.locator('aside').getByRole('link', { name: 'Generate', exact: true }).click()
      await expect(page.getByRole('button', { name: tab, exact: true })).toHaveAttribute('aria-pressed', 'true')
    }
  })

  for (const [kind, tab] of [['resume', 'Resume'], ['cover letter', 'Cover Letter']]) {
    test('creating a ' + kind + ' preserves the ordinary Generate tab', async ({ page }) => {
      const sidebar = page.locator('aside')
      await page.getByRole('button', { name: 'Questions', exact: true }).click()
      await sidebar.getByRole('link', { name: 'Documents', exact: true }).click()
      await page.getByRole('button', { name: 'Create ' + kind, exact: true }).click()
      await expect(page.getByRole('heading', { name: 'Create ' + kind, exact: true })).toBeVisible()
      await sidebar.getByRole('link', { name: 'Dashboard', exact: true }).click()
      await sidebar.getByRole('link', { name: 'Generate', exact: true }).click()
      await expect(page.getByRole('button', { name: 'Questions', exact: true })).toHaveAttribute('aria-pressed', 'true')

      // Explicitly entering the ordinary tools still updates their last-tab memory.
      await sidebar.getByRole('link', { name: 'Documents', exact: true }).click()
      await page.getByRole('button', { name: 'Create ' + kind, exact: true }).click()
      await page.getByRole('link', { name: 'Other Generate tools', exact: true }).click()
      await expect(page.getByRole('button', { name: tab, exact: true })).toHaveAttribute('aria-pressed', 'true')
      await sidebar.getByRole('link', { name: 'Dashboard', exact: true }).click()
      await sidebar.getByRole('link', { name: 'Generate', exact: true }).click()
      await expect(page.getByRole('button', { name: tab, exact: true })).toHaveAttribute('aria-pressed', 'true')
    })
  }
})

test('Dashboard keeps bot controls and AI Apply cancellation independent', async ({ page, request }) => {
  await registerAndInjectTokens(page, request)
  let stops = 0
  let cancels = 0
  let task: ApplyTask | null = null
  await page.route('**/api/bot/status', route => route.fulfill({ json: { state: 'running', platform: 'seek', today_count: 1, daily_limit: 20 } }))
  await page.route('**/api/bot/stop', route => {
    stops++
    return route.fulfill({ json: {} })
  })
  await page.route('**/api/bot/apply-tasks/current', route => route.fulfill({ json: { task } }))
  await page.route('**/api/bot/apply-tasks', route => {
    task = { ...route.request().postDataJSON(), state: 'running', started_at: new Date().toISOString() }
    return route.fulfill({ json: task })
  })
  await page.route('**/api/bot/apply-tasks/*/cancel', route => {
    cancels++
    task = { ...task!, state: 'cancelled', error: 'AI Apply cancelled' }
    return route.fulfill({ json: {} })
  })
  await page.goto('/')
  const stop = page.getByRole('button', { name: 'Stop automation' })
  const toggle = page.locator('.ai-toggle')
  await expect(stop).toBeEnabled()
  await expect(toggle).toHaveAttribute('aria-expanded', 'false')
  await toggle.click()
  await page.getByLabel('Job posting URL').fill('https://www.seek.com.au/job/12345678')
  await page.getByRole('button', { name: 'Apply now' }).click()
  await expect(toggle).toContainText('Running')
  await expect(stop).toBeEnabled()
  await page.getByRole('button', { name: 'Cancel', exact: true }).click()
  await expect(toggle).toContainText('Cancelled')
  await expect(stop).toBeEnabled()
  expect(cancels).toBe(1)
  expect(stops).toBe(0)
  await page.setViewportSize({ width: 390, height: 844 })
  await expect(page.getByRole('button', { name: 'Apply now' })).toBeVisible()
  await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390)
})
