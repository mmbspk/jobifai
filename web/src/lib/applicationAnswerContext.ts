import type { ApplicationAnswerReview, AnswerMeaningConfirmation } from '../api/settings'

export function answerJobContext(item: ApplicationAnswerReview) {
  const employer = item.job_company || (item.employer && !/^(linkedin|seek):(listing|issuer):/i.test(item.employer) ? item.employer : '')
  let url: string | undefined
  if (item.job_url) {
    try {
      const parsed = new URL(item.job_url)
      if (['http:', 'https:'].includes(parsed.protocol) && !parsed.username && !parsed.password) url = parsed.href
    } catch { /* Incomplete historical context has no external link. */ }
  } else if (item.job_id && /^[0-9]+$/.test(item.job_id)) {
    if (item.platform === 'linkedin') url = `https://www.linkedin.com/jobs/view/${item.job_id}/`
    if (item.platform === 'seek') url = `https://www.seek.com.au/job/${item.job_id}`
  }
  const platform = item.platform === 'linkedin' ? 'LinkedIn' : item.platform === 'seek' ? 'SEEK' : item.platform
  return { employer, url, label: [item.job_title, employer, item.country, platform].filter(Boolean).join(' · ') }
}

export function answerMeaningDraft(question: string, answer: string): AnswerMeaningConfirmation {
  // Employer-specific answers and permissions require a deliberate broader scope.
  // A draft is only a suggestion; the user reviews it before saving.
  const specific = /\b(consent|permission|agree|terms|privacy|referr(?:al|ed)|our company|this company|this role|this job|employed at)\b/i.test(question)
  return { scope: specific ? 'question' : 'equivalent', meaning: { kind: 'fact', statement: `Question: ${question}\nConfirmed answer: ${answer}` } }
}
