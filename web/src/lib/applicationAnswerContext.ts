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
  }
  const platform = item.platform === 'linkedin' ? 'LinkedIn' : item.platform === 'seek' ? 'SEEK' : item.platform
  return { employer, url, label: [item.job_title, employer, item.country, platform].filter(Boolean).join(' · ') }
}

export function answerMeaningDraft(question: string, answer: string): AnswerMeaningConfirmation {
  // Broader reuse is a user decision, never inferred from question keywords.
  return { scope: 'question', meaning: { kind: 'fact', statement: `Question: ${question}\nConfirmed answer: ${answer}` } }
}
