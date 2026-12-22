export { apiPost } from './client'
import { apiGet, apiPost, apiPostForm, apiPostPdfForm, type ApiRequestOpts } from './client'
import type { HalalVerdict, QuestionAnswer } from '../types'

export interface TailoredOptions {
  onVersion?: (versionId: string) => void
  documentTitle?: string
  style?: string
  jobTitle?: string
  company?: string
  jobUrl?: string
  jobDescription?: string
  skipUrlFetch?: boolean
  promptHint?: string
  linkedinUrl?: string
  githubUrl?: string
  resumeFile?: File
  market?: string
  signal?: AbortSignal
  /** Stable idempotency key for billing deduplication. Generate once per user action (e.g. on
   *  component mount) and reuse on retries so the server does not double-bill. */
  idempotencyKey?: string
}

export interface SalarySuggestion {
  range: string
  currency: string
  pay_period: string
  reasoning: string
  confidence: 'low' | 'medium' | 'high' | string
}

function buildTailoredForm(opts: TailoredOptions): FormData {
  const form = new FormData()
  if (opts.documentTitle) form.set('document_title', opts.documentTitle)
  if (opts.style) form.set('style', opts.style)
  if (opts.jobTitle) form.set('job_title', opts.jobTitle)
  if (opts.company) form.set('company', opts.company)
  if (opts.jobUrl) form.set('job_url', opts.jobUrl)
  if (opts.jobDescription) form.set('job_description', opts.jobDescription)
  if (opts.skipUrlFetch) form.set('skip_url_fetch', 'true')
  if (opts.promptHint) form.set('prompt_hint', opts.promptHint)
  if (opts.linkedinUrl) form.set('linkedin_url', opts.linkedinUrl)
  if (opts.githubUrl) form.set('github_url', opts.githubUrl)
  if (opts.resumeFile) form.set('resume_file', opts.resumeFile)
  if (opts.market) form.set('market', opts.market)
  return form
}

function formOpts(signal?: AbortSignal, idempotencyKey?: string): ApiRequestOpts | undefined {
  if (!signal && !idempotencyKey) return undefined
  return { signal, idempotencyKey }
}

async function generatedPDF(path: string, form: FormData, opts: TailoredOptions) {
  const result = await apiPostPdfForm(path, form, formOpts(opts.signal, opts.idempotencyKey))
  opts.onVersion?.(result.versionId)
  return result.blob
}

export const resumeApi = {
  generateDocument: (kind: 'resume' | 'cover_letter', opts: TailoredOptions) =>
    apiPostPdfForm(kind === 'resume' ? '/resume/generate-tailored' : '/resume/generate-cover-letter', buildTailoredForm(opts), formOpts(opts.signal, opts.idempotencyKey)),
  estimateRole: (kind: 'resume' | 'cover_letter') => apiGet<{ ai_credits: number | null; render_credits: number | null; credits_estimate: number | null }>('/resume/role-generation-estimate?kind=' + kind),
  generateRole: (roleId: string, kind: 'resume' | 'cover_letter', opts: TailoredOptions, recoverVersionId?: string) => {
    // Only saved-profile instructions/optional presentation fields belong here.
    const form = buildTailoredForm({ promptHint: opts.promptHint, market: opts.market, linkedinUrl: opts.linkedinUrl, githubUrl: opts.githubUrl })
    form.set('target_role_id', roleId)
    form.set('kind', kind)
    if (recoverVersionId) form.set('recover_version_id', recoverVersionId)
    return apiPostPdfForm('/resume/generate-role', form, formOpts(opts.signal, opts.idempotencyKey))
  },
  generate: (resumeFile?: File, promptHint?: string, linkedinUrl?: string, githubUrl?: string, market?: string, signal?: AbortSignal, idempotencyKey?: string, onVersion?: TailoredOptions['onVersion']) => {
    const form = new FormData()
    if (resumeFile) form.set('resume_file', resumeFile)
    if (promptHint) form.set('prompt_hint', promptHint)
    if (linkedinUrl) form.set('linkedin_url', linkedinUrl)
    if (githubUrl) form.set('github_url', githubUrl)
    if (market) form.set('market', market)
    return generatedPDF('/resume/generate', form, { signal, idempotencyKey, onVersion })
  },
  generateTailored: (opts: TailoredOptions) =>
    generatedPDF('/resume/generate-tailored', buildTailoredForm(opts), opts),

  generateCoverLetter: (opts: TailoredOptions) =>
    generatedPDF('/resume/generate-cover-letter', buildTailoredForm(opts), opts),

  evaluate: (opts: TailoredOptions) =>
    apiPostForm<{ score: number; reasoning: string }>('/resume/evaluate', buildTailoredForm(opts), formOpts(opts.signal, opts.idempotencyKey)),

  checkHalal: (opts: { jobUrl?: string; jobDescription?: string; skipUrlFetch?: boolean; title?: string; company?: string; signal?: AbortSignal }) => {
    const form = new FormData()
    if (opts.jobUrl) form.set('job_url', opts.jobUrl)
    if (opts.jobDescription) form.set('job_description', opts.jobDescription)
    if (opts.skipUrlFetch) form.set('skip_url_fetch', 'true')
    if (opts.title) form.set('title', opts.title)
    if (opts.company) form.set('company', opts.company)
    return apiPostForm<HalalVerdict>('/resume/check-halal', form, formOpts(opts.signal))
  },

  answerQuestions: (opts: { jobUrl?: string; jobDescription?: string; questions: string[]; signal?: AbortSignal }) =>
    apiPost<QuestionAnswer[]>('/resume/answer-questions', {
      job_url: opts.jobUrl ?? '',
      job_description: opts.jobDescription ?? '',
      questions: opts.questions,
    }, formOpts(opts.signal)),

  suggestSalary: (opts: { jobUrl?: string; jobDescription?: string; market?: string; promptHint?: string; signal?: AbortSignal }) => {
    const form = new FormData()
    if (opts.jobUrl) form.set('job_url', opts.jobUrl)
    if (opts.jobDescription) form.set('job_description', opts.jobDescription)
    if (opts.market) form.set('market', opts.market)
    if (opts.promptHint) form.set('prompt_hint', opts.promptHint)
    return apiPostForm<SalarySuggestion>('/resume/suggest-salary', form, formOpts(opts.signal))
  },
}
