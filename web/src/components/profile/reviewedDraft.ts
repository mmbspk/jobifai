import type { ProfileReviewItem } from '../../api/settings'
import type { ResumeProfile } from '../../types'

const isBlank = (value?: string) => !value?.trim()

// Only the user can promote a reviewed answer into the existing profile editor.
// Its normal revision check and fact projection run when the profile is saved.
export function reviewedDraft(profile: ResumeProfile, item: ProfileReviewItem): ResumeProfile | null {
  const answer = item.response
  if (answer?.status !== 'answered' || !answer.text?.trim() || answer.answer_kind === 'confidential') return null
  const text = answer.text.trim()
  const roles = profile.experience_details ?? []
  const schools = profile.education_details ?? []
  const certifications = profile.certifications ?? []
  if (!item.record_id) return null
  if (item.section === 'education') {
    const matches = schools.filter(s => s.id === item.record_id)
    if (matches.length !== 1) return null
    const school = matches[0]
    const label = school.institution?.trim() || school.education_level?.trim() || 'education entry'
    if (label !== item.label) return null
    if (item.kind === 'missing_institution' && isBlank(school.institution)) {
      return { ...profile, education_details: schools.map(s => s === school ? { ...s, institution: text } : s) }
    }
    if (item.kind === 'missing_location' && !isBlank(school.institution) && isBlank(school.location)) {
      return { ...profile, education_details: schools.map(s => s === school ? { ...s, location: text } : s) }
    }
    if (item.kind === 'missing_completion' && isBlank(school.year_of_completion)) {
      return { ...profile, education_details: schools.map(s => s === school ? { ...s, year_of_completion: text } : s) }
    }
    return null
  }
  if (item.section === 'certifications') {
    const matches = certifications.filter(c => c.id === item.record_id)
    if (matches.length !== 1 || (matches[0].name ?? '').trim() !== item.label) return null
    const certification = matches[0]
    if (item.kind === 'missing_credential_date' && isBlank(certification.date)) {
      return { ...profile, certifications: certifications.map(c => c === certification ? { ...c, date: text } : c) }
    }
    if (item.kind === 'missing_issuer' && isBlank(certification.issuer)) {
      return { ...profile, certifications: certifications.map(c => c === certification ? { ...c, issuer: text } : c) }
    }
    return null
  }
  const matches = roles.filter(r => r.id === item.record_id)
  if (item.section !== 'experience' || matches.length !== 1) return null
  const role = matches[0]
  if ([role.position, role.company].filter(Boolean).join(' at ') !== item.label) return null
  let updated = { ...role }
  if (item.kind === 'missing_location' && isBlank(role.location)) updated.location = text
  else if (item.kind === 'partial_dates' && item.original_value && role.employment_period === item.original_value) updated.employment_period = text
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
