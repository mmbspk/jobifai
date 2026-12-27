import { apiGet, apiPost, apiPostForm, apiPut, apiPatch, apiDelete } from './client'
import type { GeneralSettings, WorkPreferences, ResumeProfile, SecretsConfig, ResumeStyle, ResumeMarket, AIProviderStatus, ApplicationDefaults, Certification } from '../types'

export interface AIProviderTestResult {
  success: boolean
  latency_ms: number
  provider: string
  model: string
  error?: string
}

export interface CVAnswerPrefill {
  topic_id: string
  binding: string
  value: unknown
  source: string
  review_state: string
  needs_confirmation?: boolean
  warning?: string
  evidence: { quote: string; start: number; end: number; page?: number }[]
}

export interface ProfileReviewPrompt {
  source_revision?: string
  id: string
  kind: string
  section: string
  record_id: string
  field: string
  label: string
  requirement: 'optional'
  question: string
  source: string
  intended_use: string
  original_line?: string
  original_value?: string
  answer_kinds?: string[]
  confirmed_statements?: string[]
}

export interface ProfileReviewResponse {
  source_revision?: string
  status: 'answered' | 'skipped' | 'unknown'
  answer_kind?: string
  text?: string
  updated_at?: string
}
export type ProfileReviewItem = ProfileReviewPrompt & { response?: ProfileReviewResponse }

export type ResumeSettingsProfile = ResumeProfile & { profile_revision?: string }
export type ResumeUploadResponse = ResumeProfile & { application_answer_prefill?: CVAnswerPrefill[]; profile_revision?: string; import_id?: string }

export interface ApplicationAnswerSource {
  source: 'cv' | 'linkedin' | 'profile' | 'preferences' | 'candidate' | 'confirmed'
  label?: string
  evidence?: string[]
}

export interface ApplicationAnswerTopic {
  id: string
  label: string
  core: boolean
  summary?: string
}

export interface ApplicationAnswersResponse {
  application_defaults: ApplicationDefaults
  revision: string
  profile_revision?: string
  sources: Record<string, ApplicationAnswerSource>
  catalog: ApplicationAnswerTopic[]
  profile?: ResumeProfile
  preferences?: WorkPreferences
  certifications?: Certification[]
}

export interface ApplicationAnswerReview {
  verification_method?: string
  source?: string
  confirmation?: ConfirmedApplicationAnswer
  confirmed_answer?: string
  field?: ApplicationAnswerField
  id: string
  question: string
  status: 'used' | 'suggested' | 'required'
  answer_used?: string
  suggested_answer?: string
  revision: number
  topic_id?: string
  country?: string
  employer?: string
  platform?: string
  job_title?: string
  job_id?: string
  job_url?: string
  job_company?: string
  profile_revision?: string
  use_status?: 'not_used' | 'filled' | 'replaced' | 'submitted' | 'submission_unknown'
  lifecycle?: string
  evidence?: string[]
  occurrence_count?: number
  created_at?: string
  reason?: string
  category?: ApplicationAnswerReviewCategory
}

/** What a review asking for input needs; derived on the server from its reason. */
export type ApplicationAnswerReviewCategory = 'missing_information' | 'permission' | 'conflict' | 'composition' | 'verification'

export interface AnswerMeaning {
  statement: string
  kind: 'fact' | 'verification_consent' | 'privacy_consent'
  worldwide?: boolean
  policy_version?: number
  decision?: 'allow' | 'decline'
  methods?: string[]
  conditions?: string
  valid_until?: string
}
export interface AnswerMeaningConfirmation { meaning: AnswerMeaning; scope: 'question' | 'employer' | 'equivalent' }
export interface ConfirmedApplicationAnswer {
  id: string
  revision: number
  status: 'active' | 'revoked'
  meaning: AnswerMeaning | { kind: 'answer_only'; statement: '' }
  scope: { level: AnswerMeaningConfirmation['scope']; exact_jobs?: string[]; employer?: string; country?: string; job_id?: string }
  original: { question: string; answer: string; country?: string }
}

export interface ApplicationAnswerField {
  version: number
  type: string
  options?: string[]
  option_values?: string[]
  required?: boolean
  truncated?: boolean
  max_chars?: number
  min_value?: string
  max_value?: string
  step_value?: string
  pattern?: string
  input_type?: string
  group?: string
  help_text?: string
  date_format?: string
}

export type ApplicationAnswerReviewState = 'active' | 'history' | 'optional'

export interface ApplicationAnswerReviewsResponse {
  items: ApplicationAnswerReview[]
  unresolved_count: number
  unread_count: number
  next_cursor?: string
}

export type TrainingAction = 'consent' | 'withdraw' | 'approve' | 'reject'
export interface TrainingChoice {
  id: string
  state: 'available' | 'pending' | 'approved' | 'withdrawn' | 'rejected'
  expires_at: string
  event: { concept: string; control: string; prediction: string; correction: string; outcome: string; policy_version: number; model_version?: number; prompt_version?: number }
}

const trainingPath = (review: boolean) => review ? '/admin/answer-training' : '/settings/application-answers/training'

export const settingsApi = {
  training: {
    list: (review: boolean) => apiGet<TrainingChoice[]>(trainingPath(review)),
    decide: (review: boolean, id: string, action: TrainingAction) => apiPost<void>(trainingPath(review), { id, action, purpose: 'qa_metadata_v1' }),
  },
  applicationAnswers: {
    get: () => apiGet<ApplicationAnswersResponse>('/settings/application-answers'),
    set: (body: { topics: Record<string, unknown>; revision: string }) => apiPatch<ApplicationAnswersResponse>('/settings/application-answers', body),
    reviews: (cursor?: string, state: ApplicationAnswerReviewState = 'active') => apiGet<ApplicationAnswerReviewsResponse>('/settings/application-answers/reviews' + (cursor || state !== 'active' ? '?' + [cursor ? 'cursor=' + encodeURIComponent(cursor) : '', state !== 'active' ? 'state=' + state : ''].filter(Boolean).join('&') : '')),
    review: (id: string) => apiGet<ApplicationAnswerReview>('/settings/application-answers/reviews/' + encodeURIComponent(id)),
    confirm: (id: string, body: { answer: string; revision: number; profile_revision?: string; reuse?: AnswerMeaningConfirmation }) => apiPost<{ value: ApplicationDefaults; revision: string }>('/settings/application-answers/reviews/' + encodeURIComponent(id) + '/confirm', body),
    updateMeaning: (id: string, body: { revision: number; meaning?: AnswerMeaning; scope?: AnswerMeaningConfirmation['scope']; revoke?: boolean }) => apiPatch<ConfirmedApplicationAnswer>('/settings/application-answers/confirmed/' + encodeURIComponent(id), body),
    adoptMeaning: (id: string, body: { revision: number; reuse: AnswerMeaningConfirmation }) => apiPost<ConfirmedApplicationAnswer>('/settings/application-answers/reviews/' + encodeURIComponent(id) + '/meaning', body),
    dismiss: (id: string, revision: number) => apiPost<void>('/settings/application-answers/reviews/' + encodeURIComponent(id) + '/dismiss', { revision }),
    markRead: () => apiPost<void>('/settings/application-answers/reviews/read', {}),
  },
  formMappings: {
    list: () => apiGet<{ entries: FormMappingReview[] }>('/settings/form-mappings'),
    confirm: (id: string, body: { confirmed: true; binding_key?: string; answer?: string }) => apiPost<void>('/settings/form-mappings/' + encodeURIComponent(id) + '/confirm', body),
    invalidate: (id: string) => apiDelete<void>('/settings/form-mappings/' + encodeURIComponent(id)),
  },
  general: {
    get: () => apiGet<GeneralSettings>('/settings/general'),
    set: (body: GeneralSettings) => apiPost<void>('/settings/general', body),
  },
  preferences: {
    get: () => apiGet<WorkPreferences>('/settings/preferences'),
    set: (body: WorkPreferences) => apiPost<void>('/settings/preferences', body),
    attachRoleDocument: (roleId: string, kind: 'resume' | 'cover_letter', contentVersionId: string, expectedVersionId?: string) =>
      apiPut<void>(`/settings/preferences/roles/${encodeURIComponent(roleId)}/documents`, { kind, content_version_id: contentVersionId, expected_version_id: expectedVersionId }),
    uploadRoleDocument: (roleId: string, kind: 'resume' | 'cover_letter', file: File, expectedVersionId: string) => {
      const form = new FormData()
      form.set('kind', kind)
      form.set('file', file)
      form.set('expected_version_id', expectedVersionId)
      return apiPostForm<{ content_version_id: string }>(`/settings/preferences/roles/${encodeURIComponent(roleId)}/upload`, form)
    },
  },
  resume: {
    get: () => apiGet<ResumeSettingsProfile>('/settings/resume'),
    review: () => apiGet<{ prompts: ProfileReviewItem[]; resolved: ProfileReviewItem[] }>('/settings/resume/review'),
    respondToReview: (id: string, body: ProfileReviewResponse) => apiPut<ProfileReviewResponse>(`/settings/resume/review/${id}`, body),
    withdrawReview: (id: string) => apiDelete<void>(`/settings/resume/review/${id}`),
    set: (body: ResumeSettingsProfile & { import_id?: string }) => apiPost<void>('/settings/resume', body),
    linkedIn: (url: string, text: string) => apiPost<ResumeUploadResponse>('/settings/resume/linkedin', { url, text }),
    upload: (file: File) => {
      const form = new FormData()
      form.set('resume_file', file)
      return apiPostForm<ResumeUploadResponse>('/settings/resume/upload', form)
    },
    downloadUrl: () => '/api/settings/resume/download',
  },
  secrets: {
    get: () => apiGet<SecretsConfig>('/settings/secrets'),
    setApiKey: (keyType: string, value: string) => apiPost<void>('/settings/secrets/api-key', { key_type: keyType, value }),
    deleteApiKey: () => apiDelete<void>('/settings/secrets/api-key'),
    setCredentials: (platform: string, email: string, password: string) =>
      apiPost<void>('/settings/secrets/credentials', { platform, email, password }),
    deleteCredentials: (platform: string) =>
      apiDelete<void>(`/settings/secrets/credentials?platform=${encodeURIComponent(platform)}`),
  },
  aiProvider: {
    get: () => apiGet<AIProviderStatus>('/settings/ai-provider'),
    set: (cfg: { provider: string; model: string }) => apiPut<void>('/settings/ai-provider', cfg),
    test: () => apiPost<AIProviderTestResult>('/settings/ai-provider/test', {}),
  },
  styles: {
    list: () => apiGet<ResumeStyle[]>('/settings/styles'),
  },
  markets: {
    list: () => apiGet<ResumeMarket[]>('/settings/markets'),
  },
  locations: {
    suggest: (q: string) => apiGet<string[]>(`/settings/locations/suggest?q=${encodeURIComponent(q)}`),
  },
}

export interface FormMappingReview {
  id: string
  field: { label: string; group?: string; help_text?: string; type: string; options?: string[]; job_title?: string; job_location?: string; max_chars?: number; min_value?: string; max_value?: string; step_value?: string; pattern?: string; locale?: string; input_type?: string }
  platform: string
  employer_key: string
  binding_key: string
  provenance: string
}
