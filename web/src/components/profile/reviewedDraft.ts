import type { ProfileReviewItem } from '../../api/settings'
import type { ResumeProfile } from '../../types'

// Only the user can promote a reviewed answer into the existing profile editor.
// Its normal revision check and fact projection run when the profile is saved.
export function reviewedDraft(profile: ResumeProfile, item: ProfileReviewItem): ResumeProfile | null {
  const answer = item.response
  if (answer?.status !== 'answered' || !answer.text?.trim() || answer.answer_kind === 'confidential') return null
  const text = answer.text.trim()
  const roles = profile.experience_details ?? []
  const schools = profile.education_details ?? []
  if (!item.record_id) return null
  if (item.section === 'education' && item.kind === 'missing_location') {
    const matches = schools.filter(s => s.id === item.record_id)
    if (matches.length !== 1 || matches[0].location || matches[0].institution !== item.label) return null
    return { ...profile, education_details: schools.map(s => s === matches[0] ? { ...s, location: text } : s) }
  }
  const matches = roles.filter(r => r.id === item.record_id)
  if (item.section !== 'experience' || matches.length !== 1) return null
  const role = matches[0]
  if ([role.position, role.company].filter(Boolean).join(' at ') !== item.label) return null
  let updated = { ...role }
  if (item.kind === 'missing_location' && !role.location) updated.location = text
  else {
    const match = /^key_responsibilities\/(\d+)$/.exec(item.field)
    if (item.kind !== 'vague_responsibility' || !match || !item.original_line || !answer.answer_kind || !item.answer_kinds?.includes(answer.answer_kind)) return null
    const index = Number(match[1])
    const lines = role.key_responsibilities ?? []
    if (lines[index] !== item.original_line || lines.includes(text)) return null
    updated = { ...role, key_responsibilities: lines.map((line, i) => i === index ? text : line) }
  }
  return { ...profile, experience_details: roles.map(r => r === role ? updated : r) }
}
