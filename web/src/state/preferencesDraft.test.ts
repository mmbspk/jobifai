import { beforeEach, expect, it } from 'vitest'
import { restorePreferencesDraft, savePreferencesDraft } from './preferencesDraft'

beforeEach(() => sessionStorage.clear())

it('restores local edits while retaining the server-owned role entitlement', () => {
  savePreferencesDraft('user', { target_role_unlimited: true, target_role_limit: 100, company_blacklist: ['Draft company'] })
  const saved = { target_role_unlimited: false, target_role_limit: 2, target_role_plan: 'trial', target_roles: [{ id: 'role', title: 'Engineer' }] }
  expect(restorePreferencesDraft('user', saved)).toEqual({ ...saved, company_blacklist: ['Draft company'] })
  expect(restorePreferencesDraft('other-user', saved)).toEqual(saved)
})
