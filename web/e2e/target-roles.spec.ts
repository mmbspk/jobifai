import { expect, test } from '@playwright/test'
import { registerAdminAndInjectTokens, registerAndInjectTokens } from './helpers/auth'

for (const account of ['admin', 'tester']) {
  test(account + ' can add and persist roles beyond the trial cap', async ({ page, request }) => {
    const admin = await registerAdminAndInjectTokens(page, request)
    const user = await registerAndInjectTokens(page, request)
    const me = await (await request.get('/api/me', { headers: { Authorization: 'Bearer ' + user.accessToken } })).json()
    const promoted = await request.put('/api/admin/users/' + me.id, { headers: { Authorization: 'Bearer ' + admin.accessToken }, data: account === 'admin' ? { is_admin: true } : { is_tester: true } })
    expect(promoted.ok()).toBe(true)
    await page.goto('/settings/preferences')
    await expect(page.getByText('0 roles · Unlimited')).toBeVisible()
    for (const title of ['Product Manager', 'Business Analyst', 'Operations Manager']) {
      await page.getByRole('textbox', { name: 'New Target Role' }).fill(title)
      await page.getByRole('button', { name: 'Add role', exact: true }).click()
    }
    await expect(page.getByText('3 roles · Unlimited')).toBeVisible()
    await page.getByRole('button', { name: 'Save changes', exact: true }).click()
    await expect(page.getByRole('button', { name: 'Saved', exact: true })).toBeVisible()
    await page.reload()
    await expect(page.getByText('3 roles · Unlimited')).toBeVisible()
    await expect(page.getByRole('textbox', { name: 'New Target Role' })).toBeEnabled()
    await expect(page.getByRole('link', { name: 'View plans', exact: true })).toHaveCount(0)
  })
}

test('role uploads persist exact versions and independent defaults across refresh', async ({ page, request }) => {
  const user = await registerAndInjectTokens(page, request)
  const headers = { Authorization: 'Bearer ' + user.accessToken }
  await page.goto('/settings/preferences')
  await expect(page.getByText('0 of 2 roles')).toBeVisible()
  await expect(page.getByRole('checkbox', { name: 'Remote', exact: true })).toBeChecked()
  await expect(page.getByRole('checkbox', { name: 'Hybrid', exact: true })).toBeChecked()
  for (const title of ['Product Manager', 'Business Analyst']) {
    await page.getByRole('textbox', { name: 'New Target Role' }).fill(title)
    await page.getByRole('button', { name: 'Add role', exact: true }).click()
  }
  await expect(page.getByRole('button', { name: 'Add role', exact: true })).toBeDisabled()
  await page.getByRole('button', { name: 'Save changes', exact: true }).click()
  await expect(page.getByRole('button', { name: 'Saved', exact: true })).toBeVisible()
  await page.getByPlaceholder('Add company…').fill('Preserved company')
  await page.getByPlaceholder('Add company…').press('Enter')
  const resume = 'Candidate resume for product leadership and client projects.'
  await page.getByLabel('Upload resume for Product Manager', { exact: true }).setInputFiles({ name: 'product-manager.txt', mimeType: 'text/plain', buffer: Buffer.from(resume) })
  await expect(page.getByRole('status')).toHaveText('Saved resume for Product Manager.')
  await page.getByLabel('Upload cover letter for Product Manager', { exact: true }).setInputFiles({ name: 'general-cover.txt', mimeType: 'text/plain', buffer: Buffer.from('Dear hiring team, I bring experience supporting clients and delivering successful projects.') })
  await expect(page.getByRole('status')).toHaveText('Saved cover letter for Product Manager.')
  const prefsResponse = await request.get('/api/settings/preferences', { headers })
  const prefs = await prefsResponse.json()
  expect(prefs.company_blacklist).toContain('Preserved company')
  expect(prefs.target_roles[0].resume_version_id).toBeTruthy()
  expect(prefs.target_roles[0].cover_version_id).toBeTruthy()
  expect(prefs.target_roles[1].resume_version_id).toBeUndefined()
  const original = await request.get('/api/documents/versions/' + prefs.target_roles[0].resume_version_id + '/original', { headers })
  expect(await original.text()).toBe(resume)
  const library = await request.get('/api/documents', { headers })
  expect((await library.json()).defaults.resume_version_id).toBeUndefined()
  await page.reload()
  await expect(page.getByText('product-manager.txt', { exact: true })).toBeVisible()
  await expect(page.getByText('general-cover.txt', { exact: true })).toBeVisible()
  await page.getByRole('button', { name: 'Rename Product Manager' }).click()
  await page.getByRole('textbox', { name: 'Rename Target Role' }).fill('Senior Product Manager')
  await page.getByRole('button', { name: 'Update role' }).click()
  await page.getByRole('button', { name: 'Move Senior Product Manager down' }).click()
  await page.getByRole('button', { name: /Save changes|Saved/ }).click()
  await page.reload()
  await expect(page.getByRole('button', { name: 'Preview resume for Senior Product Manager' })).toBeVisible()
  await page.getByRole('button', { name: 'Manage resume for Senior Product Manager' }).click()
  await page.getByRole('button', { name: 'Remove attachment', exact: true }).click()
  await expect(page.getByRole('status')).toHaveText('Removed resume for Senior Product Manager.')
  const final = await (await request.get('/api/settings/preferences', { headers })).json()
  expect(final.target_roles[1].id).toBe(prefs.target_roles[0].id)
  expect(final.target_roles[1].resume_version_id).toBeUndefined()
  expect(final.target_roles[1].cover_version_id).toBe(prefs.target_roles[0].cover_version_id)
})

test('role documents stay readable without mobile overflow', async ({ page }) => {
  const user = await registerAndInjectTokens(page, page.request)
  expect(user.accessToken).toBeTruthy()
  await page.setViewportSize({ width: 390, height: 844 })
  await page.goto('/settings/preferences')
  await page.getByRole('textbox', { name: 'New Target Role' }).fill('Senior Client Relationship Manager')
  await page.getByRole('button', { name: 'Add role', exact: true }).click()
  await expect(page.getByLabel('Upload resume for Senior Client Relationship Manager', { exact: true })).toBeVisible()
  await expect(page.getByLabel('Upload cover letter for Senior Client Relationship Manager', { exact: true })).toBeVisible()
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBeTruthy()
})

test('document action columns align across roles and adapt to narrow containers', async ({ page, request }, testInfo) => {
  await registerAndInjectTokens(page, request)
  await page.goto('/settings/preferences')
  const title = 'Senior Client Relationship Manager'
  await page.getByRole('textbox', { name: 'New Target Role' }).fill(title)
  await page.getByRole('button', { name: 'Add role', exact: true }).click()
  const resume = page.getByRole('group', { name: title + ' resume', exact: true })
  const cover = page.getByRole('group', { name: title + ' cover letter', exact: true })
  for (const theme of ['light', 'dark']) {
    await page.evaluate(theme => { document.documentElement.dataset.theme = theme; localStorage.setItem('theme', theme) }, theme)
    for (const width of [1280, 900, 390, 320]) {
      await page.setViewportSize({ width, height: 1000 })
      await resume.scrollIntoViewIfNeeded()
      const narrow = await page.locator('.target-role-card').evaluate(el => el.getBoundingClientRect().width <= 600)
      const positions = []
      for (const [group, kind] of [[resume, 'resume'], [cover, 'cover letter']] as const) {
        const upload = (await group.getByLabel('Upload ' + kind + ' for ' + title).locator('..').boundingBox())!
        const generate = (await group.getByRole('button', { name: 'Generate ' + kind + ' for ' + title }).boundingBox())!
        const saved = (await group.getByRole('button', { name: 'Choose saved ' + kind + ' for ' + title }).boundingBox())!
        positions.push({ upload, generate, saved })
        expect(upload.height).toBeGreaterThanOrEqual(44)
        expect(generate.height).toBeGreaterThanOrEqual(44)
        expect(saved.y).toBeCloseTo(generate.y, 0)
        if (narrow) {
          expect(upload.width).toBeGreaterThan(generate.width)
          expect(generate.width).toBeCloseTo(saved.width, 0)
        } else {
          expect(upload.y).toBeCloseTo(generate.y, 0)
        }
      }
      for (const action of ['upload', 'generate', 'saved'] as const) {
        expect(positions[0][action].x).toBeCloseTo(positions[1][action].x, 0)
        expect(positions[0][action].width).toBeCloseTo(positions[1][action].width, 0)
      }
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
      await page.locator('.target-role-card').evaluate(el => el.scrollIntoView({ block: 'center' }))
      await page.locator('.target-role-card').screenshot({ path: testInfo.outputPath('roles-' + theme + '-' + width + '.png') })
    }
  }
})
