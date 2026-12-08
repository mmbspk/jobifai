import { describe, expect, it } from 'vitest'
import { answerJobContext, answerMeaningDraft } from './applicationAnswerContext'
import type { ApplicationAnswerReview } from '../api/settings'

const item: ApplicationAnswerReview = { id: 'review', question: 'Experience?', revision: 1, status: 'required', platform: 'linkedin', employer: 'linkedin:listing:123', job_id: '123', job_title: 'Engineer' }

describe('application answer context', () => {
  it('uses readable employer context and the original listing URL', () => {
    expect(answerJobContext({ ...item, job_company: 'Example', job_url: 'https://www.linkedin.com/jobs/view/123/?source=original' })).toEqual({ employer: 'Example', label: 'Engineer · Example · LinkedIn', url: 'https://www.linkedin.com/jobs/view/123/?source=original' })
    expect(answerJobContext(item)).toEqual({ employer: '', label: 'Engineer · LinkedIn', url: 'https://www.linkedin.com/jobs/view/123/' })
    expect(answerJobContext({ ...item, platform: 'seek', employer: 'seek:issuer:/companies/123' }).label).toBe('Engineer · SEEK')
  })
  it('does not invent a link for internal IDs or expose unsafe URLs', () => {
    for (const job_url of ['javascript:alert(1)', 'data:text/html,test', 'https://user:password@example.test/job', 'not a URL']) {
      expect(answerJobContext({ ...item, job_url }).url).toBeUndefined()
    }
    expect(answerJobContext({ ...item, job_id: 'internal-uuid' }).url).toBeUndefined()
    expect(answerJobContext({ ...item, platform: 'other' }).url).toBeUndefined()
  })
  it('suggests broader fact reuse while keeping permissions and employer answers narrow', () => {
    expect(answerMeaningDraft('Do you have REST API experience?', 'Yes')).toEqual({ scope: 'equivalent', meaning: { kind: 'fact', statement: ['Question: Do you have REST API experience?', 'Confirmed answer: Yes'].join(String.fromCharCode(10)) } })
    for (const question of ['Do you consent to identity verification?', 'Were you referred by an employee?', 'Have you been employed at Example?', 'Why this role?']) {
      expect(answerMeaningDraft(question, 'Answer').scope).toBe('question')
    }
  })
})
