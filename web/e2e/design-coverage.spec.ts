import { readFileSync } from 'node:fs'
import { test, expect } from '@playwright/test'
import { registerAdminAndInjectTokens, registerAndInjectTokens, persistManualReview } from './helpers/auth'
import { seedJobFixtures } from './helpers/fixtures'

const publicRoutes = ['/', '/welcome', '/pricing', '/login', '/register', '/forgot-password', '/reset-password', '/verify-email', '/verify-email-change']
const appRoutes = [
  ['/', 'Automation is ready'], ['/logs', 'Run logs'], ['/review', 'Review'], ['/jobs/applied', 'Applied'],
  ['/jobs/skipped', 'Skipped'], ['/jobs/cannot-apply', 'Cannot Apply'], ['/jobs/top-matches', 'Top Matches'],
  ['/documents', 'Documents'], ['/generate', 'Generate'],
  ['/settings/account', 'Account'], ['/settings/application', 'Application'],
  ['/settings/preferences', 'Preferences'], ['/settings/resume', 'Profile'],
  ['/settings/platforms', 'Platforms'], ['/settings/plan', 'Plan & credits'],
  ['/settings/usage', 'Usage'], ['/settings/security', 'Security'],
  ['/admin/overview', 'Overview'], ['/admin/ai-provider', 'Provider & task defaults'],
  ['/admin/defaults', 'Application & email'], ['/admin/automation', 'Automation'],
  ['/admin/users', 'Users'], ['/admin/quota', 'Credits, Stripe & metering'],
  ['/admin/retention', 'Document retention'], ['/admin/economics', 'Economics'],
  ['/admin/models', 'Models'], ['/admin/llm-usage', 'AI usage'],
  ['/admin/resource-usage', 'Resource usage'], ['/admin/audit', 'Audit & operations'],
] as const

test('the design audit covers every canonical route', () => {
  const source = readFileSync(new URL('../src/App.tsx', import.meta.url), 'utf8')
  const sections = [
    ['', source.slice(source.indexOf('function AppRoutes'))],
    ['/settings/', source.slice(source.indexOf('function SettingsLayout'), source.indexOf('function AdminLayout'))],
    ['/admin/', source.slice(source.indexOf('function AdminLayout'), source.indexOf('// Protected URLs'))],
  ]
  const canonical = sections.flatMap(([prefix, section]) => section.split('\n')
    .filter(line => /<Route\b/.test(line) && /\bpath\s*=/.test(line) && !line.includes('<Navigate'))
    .map(line => {
      // Accept quoted JSX attributes and literal expressions, including templates.
      const match = line.match(/\bpath\s*=\s*(["'])(.*?)\1/)
        ?? line.match(/\bpath\s*=\s*\{\s*(["'`])(.*?)\1\s*\}/)
      if (!match || (match[1] === '`' && match[2].includes('${'))) {
        throw new Error('Design audit cannot resolve this route path; update the audit for dynamic paths: ' + line.trim())
      }
      return prefix + match[2]
    })
    .filter(path => !path.includes('*')))
  expect(new Set([...publicRoutes, ...appRoutes.map(([path]) => path)])).toEqual(new Set(canonical))
})

for (const theme of ['light', 'dark']) {
  test('app route coverage in ' + theme + ' mode', async ({ page, request }, testInfo) => {
    test.setTimeout(180_000)
    await page.addInitScript(theme => localStorage.setItem('theme', theme), theme)
    await page.emulateMedia({ reducedMotion: 'reduce' })
    const user = await registerAndInjectTokens(page, request)
    await persistManualReview(request, user, true)
    await seedJobFixtures(request, user.accessToken)
    const errors: string[] = []
    let adminOpened = false
    page.on('pageerror', error => errors.push(error.message))
    for (const [path, heading] of appRoutes) {
      if (path.startsWith('/admin/') && !adminOpened) {
        await page.setViewportSize({ width: 1280, height: 900 })
        const admin = await registerAdminAndInjectTokens(page, request)
        await persistManualReview(request, admin, true)
        adminOpened = true
      }
      await test.step(path, async () => {
        for (const width of [1280, 390]) {
          await page.setViewportSize({ width, height: 900 })
          await page.goto(path)
          await expect(page.getByRole('heading', { name: heading, exact: true }).first()).toBeVisible()
          await expect(page.getByText(/^Loading(?:[ .…]|$)/i)).toHaveCount(0)
          if (path === '/settings/resume') await expect(page.getByRole('button', { name: 'Save changes', exact: true })).toBeVisible()
          await page.evaluate(() => document.fonts.ready)
          expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), path + ' at ' + width).toBe(true)
          if (process.env.JOBIFAI_DESIGN_SCREENSHOTS === '1') {
            await page.screenshot({ path: testInfo.outputPath((path.replaceAll('/', '-') || 'home') + '-' + width + '.png'), fullPage: true })
          }
        }
      })
    }
    expect(errors).toEqual([])
  })
}

test('public pages retain readable layouts in both themes', async ({ page }, testInfo) => {
  test.setTimeout(120_000)
  for (const theme of ['light', 'dark']) {
    await page.addInitScript(theme => localStorage.setItem('theme', theme), theme)
    for (const path of publicRoutes) {
      for (const width of [1280, 390]) {
        await page.setViewportSize({ width, height: 900 })
        await page.goto(path)
        await expect(page.getByRole('heading', { level: 1 }).first()).toBeVisible()
        await expect(page.getByText(/^Loading(?:[ .…]|$)/i)).toHaveCount(0)
        expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
        if (process.env.JOBIFAI_DESIGN_SCREENSHOTS === '1') {
          await page.screenshot({ path: testInfo.outputPath(theme + '-' + path.replaceAll('/', '-') + '-' + width + '.png'), fullPage: true })
        }
      }
    }
  }
})
