import { expect, test, type APIRequestContext, type Page } from '@playwright/test'
import { registerAndInjectTokens } from './helpers/auth'

async function setup(page: Page, request: APIRequestContext) {
  const user = await registerAndInjectTokens(page, request)
  const headers = { Authorization: 'Bearer ' + user.accessToken }
  const profile = await request.post('/api/settings/resume', { headers, data: { personal_information: { name: 'Role', surname: 'Candidate' }, summary: 'Experienced in client projects and product delivery.', skills: ['Planning', 'Client support'] } })
  expect(profile.ok()).toBeTruthy()
  await page.goto('/settings/preferences')
  await page.getByRole('textbox', { name: 'New Target Role' }).fill('Product Manager')
  await page.getByRole('button', { name: 'Add role', exact: true }).click()
  return headers
}

// The model response is deterministic; saved versions, rendering, preference
// updates and downloads go through the real server. Go tests cover AI rewriting.
async function fixtureGeneration(page: Page, request: APIRequestContext, headers: Record<string, string>, beforeReply?: (roleId: string) => Promise<void>) {
  let versionId = ''
  let instructions = ''
  await page.route('**/api/resume/generate-role', async route => {
    const body = route.request().postData() ?? ''
    instructions = body.match(/name="prompt_hint"\r\n\r\n([\s\S]*?)\r\n--/)?.[1] ?? ''
    const roleId = body.match(/name="target_role_id"\r\n\r\n([\s\S]*?)\r\n--/)?.[1] ?? ''
    const cover = body.includes('\r\n\r\ncover_letter\r\n')
    expect(body).not.toContain('name="job_url"'); expect(body).not.toContain('name="resume_file"')
    const saved = await request.post(cover ? '/api/documents/cover-letter' : '/api/documents/resume/from-profile', { headers, data: cover ? { title: 'Role cover fixture', body: 'Dear hiring team, I bring experience supporting clients and delivering successful projects.' } : { title: 'Role resume fixture' } })
    expect(saved.ok()).toBeTruthy()
    versionId = (await saved.json()).content_version_id
    expect(versionId).toBeTruthy()
    if (beforeReply) await beforeReply(roleId)
    const pdf = await request.get('/api/documents/versions/' + versionId + '/pdf', { headers })
    expect(pdf.ok()).toBeTruthy()
    await route.fulfill({ response: pdf, headers: { 'Content-Type': 'application/pdf', 'X-Jobifai-Document-Version': versionId } })
  })
  return { version: () => versionId, instructions: () => instructions }
}

for (const kind of ['resume', 'cover letter'] as const) {
  test('role ' + kind + ' generation uses final instructions and attaches the exact version on return', async ({ page, request }, testInfo) => {
    const headers = await setup(page, request)
    const generation = await fixtureGeneration(page, request, headers)
    await page.getByPlaceholder('Add company…').fill('Unsubmitted preference edit')
    await page.getByPlaceholder('Add company…').press('Enter')
    await page.getByRole('button', { name: 'Generate ' + kind + ' for Product Manager', exact: true }).click()
    await expect(page).toHaveURL(/\/generate\?tab=(resume|cover)&role=.+&flow=.+/)
    await expect(page.getByRole('heading', { name: (kind === 'resume' ? 'Resume' : 'Cover letter') + ' for Product Manager' })).toBeVisible()
    await expect(page.getByRole('button', { name: /More Options/ })).toHaveAttribute('aria-expanded', 'true')
    const instructions = page.getByRole('textbox', { name: 'Additional Instructions (optional)' })
    await expect(instructions).toHaveAttribute('rows', '5')
    await expect(instructions).toHaveValue(/Target Role: Product Manager/)
    if (kind === 'cover letter') await page.setViewportSize({ width: 390, height: 844 })
    const themeToggle = page.getByRole('button', { name: kind === 'resume' ? 'Switch to dark mode' : 'Switch to light mode', exact: true })
    if (await themeToggle.isVisible()) await themeToggle.click()
    await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBeTruthy()
    await expect.poll(() => instructions.evaluate(el => el.scrollHeight <= el.clientHeight + 3)).toBeTruthy()
    await page.screenshot({ path: testInfo.outputPath('role-generation-' + (kind === 'resume' ? 'desktop-dark' : 'mobile-light') + '.png'), fullPage: true })
    await instructions.fill('My edited instructions for product leadership.')
    await page.reload()
    await expect(instructions).toHaveValue('My edited instructions for product leadership.')
    await page.getByRole('button', { name: 'Generate ' + kind, exact: true }).click()
    await expect(page.getByText((kind === 'resume' ? 'Resume' : 'Cover letter') + ' attached to Product Manager', { exact: true })).toBeVisible()
    expect(generation.instructions()).toBe('My edited instructions for product leadership.')
    await page.getByRole('link', { name: 'View in Preferences', exact: true }).click()
    await expect(page.getByText('Role ' + (kind === 'resume' ? 'resume' : 'cover') + ' fixture', { exact: true })).toBeVisible()
    await expect(page.getByText('Unsubmitted preference edit', { exact: true })).toBeVisible()
    const prefs = await (await request.get('/api/settings/preferences', { headers })).json()
    expect(prefs.target_roles[0][kind === 'resume' ? 'resume_version_id' : 'cover_version_id']).toBe(generation.version())
    expect(prefs.target_roles[0][kind === 'resume' ? 'cover_version_id' : 'resume_version_id']).toBeUndefined()
    expect(prefs.company_blacklist ?? []).not.toContain('Unsubmitted preference edit')
    const library = await (await request.get('/api/documents', { headers })).json()
    expect(library.defaults.resume_version_id).toBeUndefined(); expect(library.defaults.cover_letter_version_id).toBeUndefined()
    await expect.poll(() => page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBeTruthy()
    await page.locator('[id^="target-role-"]').screenshot({ path: testInfo.outputPath('role-generation-preferences-' + (kind === 'resume' ? 'desktop' : 'mobile') + '.png') })
  })
}

test('role generation preserves a newer upload/selection and offers explicit conflict recovery', async ({ page, request }) => {
  const headers = await setup(page, request)
  let chosenVersion = ''
  const generated = await fixtureGeneration(page, request, headers, async roleId => {
    const chosen = await request.post('/api/documents/resume/from-profile', { headers, data: { title: 'Newer selected resume' } })
    expect(chosen.ok()).toBeTruthy(); chosenVersion = (await chosen.json()).content_version_id
    const selected = await request.put('/api/settings/preferences/roles/' + roleId + '/documents', { headers, data: { kind: 'resume', content_version_id: chosenVersion, expected_version_id: '' } })
    expect(selected.ok()).toBeTruthy()
  })
  await page.getByRole('button', { name: 'Generate resume for Product Manager' }).click()
  await expect(page.getByRole('heading', { name: 'Resume for Product Manager' })).toBeVisible()
  await page.getByRole('button', { name: 'Generate resume', exact: true }).click()
  await expect(page.getByText('Generated, but not attached', { exact: true })).toBeVisible()
  await expect(page.getByRole('alert').filter({ hasText: 'choose it explicitly in Preferences' })).toBeVisible()
  await expect(page.getByRole('button', { name: 'Retry attachment' })).toHaveCount(0)
  await expect(page.getByTitle('PDF Preview')).toBeVisible()
  const prefs = await (await request.get('/api/settings/preferences', { headers })).json()
  expect(prefs.target_roles[0].resume_version_id).toBe(chosenVersion)
  expect((await request.get('/api/documents/versions/' + generated.version(), { headers })).ok()).toBeTruthy()
})
