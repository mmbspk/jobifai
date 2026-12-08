import type { WorkPreferences } from '../types'

const key = (userId: string) => 'jobifai:preferences-generation-draft:' + userId
export function savePreferencesDraft(userId: string, preferences: WorkPreferences, baseline?: WorkPreferences) {
  const delta = Object.fromEntries(Object.entries(preferences).filter(([field, value]) => !['target_roles', 'positions', 'target_roles_revision', 'target_role_limit', 'target_role_unlimited', 'target_role_plan'].includes(field) && (!baseline || JSON.stringify(value) !== JSON.stringify(baseline[field as keyof WorkPreferences]))))
  try { sessionStorage.setItem(key(userId), JSON.stringify(delta)) } catch { /* optional draft persistence */ }
}
export function clearPreferencesDraft(userId: string) {
  try { sessionStorage.removeItem(key(userId)) } catch { /* optional draft persistence */ }
}
export function restorePreferencesDraft(userId: string, saved: WorkPreferences): WorkPreferences {
  try {
    const draft = JSON.parse(sessionStorage.getItem(key(userId)) ?? 'null') as WorkPreferences | null
    if (draft) return { ...saved, ...draft, target_roles: saved.target_roles, positions: saved.positions, target_roles_revision: saved.target_roles_revision, target_role_limit: saved.target_role_limit, target_role_unlimited: saved.target_role_unlimited, target_role_plan: saved.target_role_plan }
  } catch { /* use server preferences when a draft is unavailable */ }
  return saved
}
