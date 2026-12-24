package domain

import (
	"slices"
	"time"
)

// Platform represents a supported job board.
type Platform string

const (
	PlatformLinkedIn Platform = "linkedin"
	PlatformSeek     Platform = "seek"
)

// SupportedPlatforms lists every platform the bot can run against.
// Add new platforms here, the rest of the system picks them up automatically.
var SupportedPlatforms = []Platform{PlatformLinkedIn, PlatformSeek}

// ─── Apply Engine ──────────────────────────────────────────────────────────

// ApplyEngineMode controls which application engine processes a queued attempt.
// Legacy is the production default; Shadow and Adaptive are gated by admin config.
type ApplyEngineMode string

const (
	// ApplyEngineLegacy runs the existing form-fill engine unchanged.
	// All fresh installs and existing installs start here.
	ApplyEngineLegacy ApplyEngineMode = "legacy"
	// ApplyEngineShadow runs Legacy and additionally captures a sanitized
	// application snapshot for offline analysis. No adaptive browser actions.
	ApplyEngineShadow ApplyEngineMode = "shadow"
	// ApplyEngineAdaptive replaces the legacy form-fill with the new adaptive
	// engine. Requires explicit admin opt-in; never the default.
	ApplyEngineAdaptive ApplyEngineMode = "adaptive"
)

// ApplyEngineConfig is the deployment-wide engine routing configuration stored
// under config key "apply_engine_config" for the system user.
type ApplyEngineConfig struct {
	// Mode is the global default for all users and platforms.
	// Zero value and unknown values are treated as Legacy.
	Mode ApplyEngineMode `json:"mode"`
	// PlatformOverrides narrows or overrides Mode for a specific platform.
	PlatformOverrides map[string]ApplyEngineMode `json:"platform_overrides,omitempty"`
	// PilotUserIDs is an allow-list of user IDs that receive Adaptive routing
	// when the global Mode or platform override is Adaptive. When empty, Adaptive
	// mode applies to all users.
	PilotUserIDs []string `json:"pilot_user_ids,omitempty"`
	// ExternalATSEnabled enables the external ATS (Greenhouse etc.) apply path.
	// Off by default; kept separate so it can be toggled independently.
	ExternalATSEnabled bool `json:"external_ats_enabled"`
}

// QuestionMeaningSettings is the deployment-wide shared question meaning
// configuration stored under config key "question_meaning_settings" for the
// system user.
type QuestionMeaningSettings struct {
	// SampleRate is the share of answers from shared meanings that are checked
	// again by the model and verifier. 0 turns the checks off.
	SampleRate float64 `json:"sample_rate"`
}

const (
	// DefaultQuestionSampleRate checks one answer from a shared meaning in twenty.
	DefaultQuestionSampleRate = 0.05
	// MaxQuestionSampleRate bounds the extra model cost of the checks.
	MaxQuestionSampleRate = 0.5
)

// ValidQuestionSampleRate reports whether rate is within 0 and
// MaxQuestionSampleRate. NaN is never valid.
func ValidQuestionSampleRate(rate float64) bool {
	return rate >= 0 && rate <= MaxQuestionSampleRate
}

// EffectiveModeFor returns the pinned engine mode for the given user and platform,
// resolving platform overrides and pilot user restrictions. The result must be
// stored with the attempt and must not change mid-flight.
func (c ApplyEngineConfig) EffectiveModeFor(userID string, platform Platform) ApplyEngineMode {
	mode := c.modeForPlatform(platform)
	if (mode == ApplyEngineAdaptive || mode == ApplyEngineShadow) && !c.inPilot(userID) {
		return ApplyEngineLegacy
	}
	return mode
}

func (c ApplyEngineConfig) modeForPlatform(platform Platform) ApplyEngineMode {
	if over, ok := c.PlatformOverrides[string(platform)]; ok && over != "" {
		if over == ApplyEngineLegacy || over == ApplyEngineShadow || over == ApplyEngineAdaptive {
			return over
		}
		return ApplyEngineLegacy
	}
	if c.Mode != ApplyEngineShadow && c.Mode != ApplyEngineAdaptive {
		return ApplyEngineLegacy
	}
	return c.Mode
}

func (c ApplyEngineConfig) inPilot(userID string) bool {
	if len(c.PilotUserIDs) == 0 {
		return true
	}
	return slices.Contains(c.PilotUserIDs, userID)
}

// ApplyEngineAuditEntry records a change to the engine configuration.
type ApplyEngineAuditEntry struct {
	ID        string            `json:"id"`
	AdminID   string            `json:"admin_id"`
	OldMode   ApplyEngineMode   `json:"old_mode"`
	NewMode   ApplyEngineMode   `json:"new_mode"`
	Reason    string            `json:"reason,omitempty"`
	Config    ApplyEngineConfig `json:"config"`
	CreatedAt time.Time         `json:"created_at"`
}

// BotState represents the current state of the automation bot.
type BotState string

const (
	BotStateIdle               BotState = "idle"
	BotStateRunning            BotState = "running"
	BotStatePaused             BotState = "paused"
	BotStatePendingReview      BotState = "pending_review"
	BotStateStopped            BotState = "stopped"
	BotStateError              BotState = "error"
	BotStateUserActionRequired BotState = "user_action_required"
)

// LoginMethod represents how a platform session was established.
type LoginMethod string

const (
	LoginMethodEmailPassword LoginMethod = "email_password"
	LoginMethodGoogleOAuth   LoginMethod = "google_oauth"
	LoginMethodProfileReuse  LoginMethod = "profile_reuse"
	LoginMethodManual        LoginMethod = "manual"
)

// ─── Auth ──────────────────────────────────────────────────────────────────

type PlatformSession struct {
	Platform    Platform    `json:"platform"`
	HasSession  bool        `json:"has_session"`
	LoginMethod LoginMethod `json:"login_method,omitempty"`
	CreatedAt   time.Time   `json:"created_at,omitempty"`
	UpdatedAt   time.Time   `json:"updated_at,omitempty"`
}

// ─── Jobs ──────────────────────────────────────────────────────────────────

type AppliedJob struct {
	TargetRoleID                string        `json:"target_role_id,omitempty"`
	TargetRoleTitle             string        `json:"target_role_title,omitempty"`
	ID                          string        `json:"id"`
	Platform                    Platform      `json:"platform"`
	Company                     string        `json:"company"`
	Role                        string        `json:"role"`
	Location                    string        `json:"location,omitempty"`
	Link                        string        `json:"link"`
	ResumePath                  string        `json:"resume_path,omitempty"`
	CoverLetterPath             string        `json:"cover_letter_path,omitempty"`
	ResumeContentVersionID      string        `json:"resume_content_version_id,omitempty"`
	CoverLetterContentVersionID string        `json:"cover_letter_content_version_id,omitempty"`
	ResumeArtifactEvicted       bool          `json:"resume_artifact_evicted,omitempty"`
	CoverLetterArtifactEvicted  bool          `json:"cover_letter_artifact_evicted,omitempty"`
	DocumentRefsJSON            string        `json:"document_refs_json,omitempty"`
	SuitabilityScore            int           `json:"suitability_score,omitempty"`
	HalalVerdict                *HalalVerdict `json:"halal_verdict,omitempty"`
	AppliedAt                   time.Time     `json:"applied_at"`
}

// HalalVerdict holds the result of an Islamic employment ethics evaluation.
type HalalVerdict struct {
	Verdict     string   `json:"verdict"`    // "HALAL" | "HARAM" | "DOUBTFUL"
	Confidence  string   `json:"confidence"` // "HIGH" | "MEDIUM" | "LOW"
	Summary     string   `json:"summary"`
	Reasons     []string `json:"reasons"`
	Caveats     *string  `json:"caveats"`
	ScholarNote *string  `json:"scholar_note"`
}

type SkippedJob struct {
	TargetRoleID         string        `json:"target_role_id,omitempty"`
	TargetRoleTitle      string        `json:"target_role_title,omitempty"`
	ID                   string        `json:"id"`
	Platform             Platform      `json:"platform"`
	Company              string        `json:"company"`
	Role                 string        `json:"role"`
	Location             string        `json:"location,omitempty"`
	Link                 string        `json:"link"`
	SkipReason           string        `json:"skip_reason"`
	SuitabilityScore     *int          `json:"suitability_score,omitempty"`
	SuitabilityReasoning string        `json:"suitability_reasoning,omitempty"`
	HalalVerdict         *HalalVerdict `json:"halal_verdict,omitempty"`
	ViewedAt             time.Time     `json:"viewed_at"`
}

type PendingReview struct {
	TargetRoleID                string        `json:"target_role_id,omitempty"`
	TargetRoleTitle             string        `json:"target_role_title,omitempty"`
	ResumeContentVersionID      string        `json:"resume_content_version_id,omitempty"`
	CoverLetterContentVersionID string        `json:"cover_letter_content_version_id,omitempty"`
	DocumentRefsJSON            string        `json:"document_refs_json,omitempty"` // frozen pack after prepare/approve
	JobID                       string        `json:"job_id"`
	Company                     string        `json:"company"`
	Role                        string        `json:"role"`
	Location                    string        `json:"location,omitempty"`
	Platform                    Platform      `json:"platform"`
	Link                        string        `json:"link,omitempty"`
	ResumePath                  string        `json:"resume_path,omitempty"`
	CoverLetterPath             string        `json:"cover_letter_path,omitempty"`
	SuitabilityScore            int           `json:"suitability_score,omitempty"`
	SuitabilityReasoning        string        `json:"suitability_reasoning,omitempty"`
	DueDate                     string        `json:"due_date,omitempty"`
	PostedDate                  string        `json:"posted_date,omitempty"`
	EasyApply                   bool          `json:"easy_apply"`
	HalalVerdict                *HalalVerdict `json:"halal_verdict,omitempty"`
	CreatedAt                   time.Time     `json:"created_at"`
	PrepareStatus               string        `json:"prepare_status,omitempty"`
	PrepareStartedAt            *time.Time    `json:"prepare_started_at,omitempty"`
	PrepareFinishedAt           *time.Time    `json:"prepare_finished_at,omitempty"`
}

type JobStats struct {
	TotalApplied    int `json:"total_applied"`
	AppliedToday    int `json:"applied_today"`
	TotalSkipped    int `json:"total_skipped"`
	SkippedToday    int `json:"skipped_today"`
	TopMatchesCount int `json:"top_matches_count"`
}

// JobScore is the result of an LLM suitability evaluation.
type JobScore struct {
	Score     int    `json:"score"`
	Reasoning string `json:"reasoning"`
}

// SalarySuggestion is a single suggested pay range for a role with its reasoning.
type SalarySuggestion struct {
	Range      string `json:"range"`
	Currency   string `json:"currency"`
	PayPeriod  string `json:"pay_period"`
	Reasoning  string `json:"reasoning"`
	Confidence string `json:"confidence"`
}

// ─── Bot ───────────────────────────────────────────────────────────────────

type JobSummary struct {
	JobID    string   `json:"job_id"`
	Company  string   `json:"company"`
	Role     string   `json:"role"`
	Platform Platform `json:"platform"`
}

type BotStatus struct {
	Stopping        bool        `json:"stopping,omitempty"`
	State           BotState    `json:"state"`
	AutomationRunID string      `json:"automation_run_id"` // "" when idle; always present
	Platform        Platform    `json:"platform,omitempty"`
	Location        string      `json:"location,omitempty"`
	Keyword         string      `json:"keyword,omitempty"`
	StartedAt       *time.Time  `json:"started_at,omitempty"`
	FinishedAt      *time.Time  `json:"finished_at,omitempty"`
	Error           string      `json:"error,omitempty"`
	CurrentJob      *JobSummary `json:"current_job,omitempty"`
	TodayCount      int         `json:"today_count"`
	DailyLimit      int         `json:"daily_limit"`
}

// BotRunLog is a single persisted log entry returned by GET /api/bot/run-logs.
type BotRunLog struct {
	ID        string `json:"id"`
	Level     string `json:"level"`
	Message   string `json:"message"`
	RawJSON   string `json:"raw_json"`
	CreatedAt string `json:"created_at"`
}

// BotRunLogs is the response envelope for GET /api/bot/run-logs.
type BotRunLogs struct {
	RunID string      `json:"run_id"`
	Lines []BotRunLog `json:"lines"`
}

// ─── Resume Profile ────────────────────────────────────────────────────────

type PersonalInformation struct {
	Name        string `json:"name,omitempty" yaml:"name,omitempty"`
	Surname     string `json:"surname,omitempty" yaml:"surname,omitempty"`
	Headline    string `json:"headline,omitempty" yaml:"headline,omitempty"`
	Email       string `json:"email,omitempty" yaml:"email,omitempty"`
	Phone       string `json:"phone,omitempty" yaml:"phone,omitempty"`
	PhonePrefix string `json:"phone_prefix,omitempty" yaml:"phone_prefix,omitempty"`
	Country     string `json:"country,omitempty" yaml:"country,omitempty"`
	City        string `json:"city,omitempty" yaml:"city,omitempty"`
	Address     string `json:"address,omitempty" yaml:"address,omitempty"`
	ZipCode     string `json:"zip_code,omitempty" yaml:"zip_code,omitempty"`
	GitHub      string `json:"github,omitempty" yaml:"github,omitempty"`
	LinkedIn    string `json:"linkedin,omitempty" yaml:"linkedin,omitempty"`
}

type EducationDetail struct {
	ID                   string `json:"id,omitempty" yaml:"id,omitempty"`
	EducationLevel       string `json:"education_level,omitempty" yaml:"education_level,omitempty"`
	Institution          string `json:"institution,omitempty" yaml:"institution,omitempty"`
	Location             string `json:"location,omitempty" yaml:"location,omitempty"`
	FieldOfStudy         string `json:"field_of_study,omitempty" yaml:"field_of_study,omitempty"`
	Thesis               string `json:"thesis,omitempty" yaml:"thesis,omitempty"`
	FinalEvaluationGrade string `json:"final_evaluation_grade,omitempty" yaml:"final_evaluation_grade,omitempty"`
	StartDate            string `json:"start_date,omitempty" yaml:"start_date,omitempty"`
	YearOfCompletion     string `json:"year_of_completion,omitempty" yaml:"year_of_completion,omitempty"`
}

type Publication struct {
	ID      string `json:"id,omitempty" yaml:"id,omitempty"`
	Authors string `json:"authors,omitempty" yaml:"authors,omitempty"`
	Title   string `json:"title,omitempty" yaml:"title,omitempty"`
	Journal string `json:"journal,omitempty" yaml:"journal,omitempty"`
	Year    string `json:"year,omitempty" yaml:"year,omitempty"`
	DOI     string `json:"doi,omitempty" yaml:"doi,omitempty"`
	Status  string `json:"status,omitempty" yaml:"status,omitempty"`
}

type Presentation struct {
	ID         string `json:"id,omitempty" yaml:"id,omitempty"`
	Year       string `json:"year,omitempty" yaml:"year,omitempty"`
	Conference string `json:"conference,omitempty" yaml:"conference,omitempty"`
	Title      string `json:"title,omitempty" yaml:"title,omitempty"`
	Role       string `json:"role,omitempty" yaml:"role,omitempty"`
}

type Grant struct {
	ID      string `json:"id,omitempty" yaml:"id,omitempty"`
	Year    string `json:"year,omitempty" yaml:"year,omitempty"`
	Funder  string `json:"funder,omitempty" yaml:"funder,omitempty"`
	Project string `json:"project,omitempty" yaml:"project,omitempty"`
	Amount  string `json:"amount,omitempty" yaml:"amount,omitempty"`
}

type ExperienceDetail struct {
	ID                  string   `json:"id,omitempty" yaml:"id,omitempty"`
	Position            string   `json:"position,omitempty" yaml:"position,omitempty"`
	Company             string   `json:"company,omitempty" yaml:"company,omitempty"`
	EmploymentPeriod    string   `json:"employment_period,omitempty" yaml:"employment_period,omitempty"`
	Location            string   `json:"location,omitempty" yaml:"location,omitempty"`
	Industry            string   `json:"industry,omitempty" yaml:"industry,omitempty"`
	KeyResponsibilities []string `json:"key_responsibilities,omitempty" yaml:"key_responsibilities,omitempty"`
	SkillsAcquired      []string `json:"skills_acquired,omitempty" yaml:"skills_acquired,omitempty"`
}

type Project struct {
	ID           string   `json:"id,omitempty" yaml:"id,omitempty"`
	Name         string   `json:"name,omitempty" yaml:"name,omitempty"`
	Description  string   `json:"description,omitempty" yaml:"description,omitempty"`
	Link         string   `json:"link,omitempty" yaml:"link,omitempty"`
	Technologies []string `json:"technologies,omitempty" yaml:"technologies,omitempty"`
}

type Certification struct {
	ID     string `json:"id,omitempty" yaml:"id,omitempty"`
	Name   string `json:"name,omitempty" yaml:"name,omitempty"`
	Issuer string `json:"issuer,omitempty" yaml:"issuer,omitempty"`
	Date   string `json:"date,omitempty" yaml:"date,omitempty"`
	Link   string `json:"link,omitempty" yaml:"link,omitempty"`
}

type Language struct {
	ID          string `json:"id,omitempty" yaml:"id,omitempty"`
	Language    string `json:"language,omitempty" yaml:"language,omitempty"`
	Proficiency string `json:"proficiency,omitempty" yaml:"proficiency,omitempty"`
}

// ApplicationDefaults stores answers to common job-application form questions
// (visa sponsorship, work authorisation, notice period, etc.).
// These are used by the form-filler before falling back to LLM.
type ApplicationDefaults struct {
	// FormAnswers are explicitly reviewed candidate facts, kept with the profile
	// rather than copied into the reusable form mapping cache.
	FormAnswers               map[string]string       `json:"form_answers,omitempty" yaml:"form_answers,omitempty"`
	RequiresSponsorship       *bool                   `json:"requires_sponsorship,omitempty" yaml:"requires_sponsorship,omitempty"`
	FutureRequiresSponsorship *bool                   `json:"future_requires_sponsorship,omitempty" yaml:"future_requires_sponsorship,omitempty"`
	NoticePeriod              string                  `json:"notice_period,omitempty" yaml:"notice_period,omitempty"`           // e.g. "2 weeks", "1 month", "Immediately"
	SalaryExpectation         string                  `json:"salary_expectation,omitempty" yaml:"salary_expectation,omitempty"` // e.g. "90000" or "90,000 AUD"
	Availability              string                  `json:"availability,omitempty" yaml:"availability,omitempty"`
	EarliestStartDate         string                  `json:"earliest_start_date,omitempty" yaml:"earliest_start_date,omitempty"`
	SalaryRange               *ApplicationSalaryRange `json:"salary_range,omitempty" yaml:"salary_range,omitempty"`
	WorkRights                []ApplicationWorkRight  `json:"work_rights,omitempty" yaml:"work_rights,omitempty"`
	Relocation                *ApplicationRelocation  `json:"relocation,omitempty" yaml:"relocation,omitempty"`
	AdditionalDetails         string                  `json:"additional_details,omitempty" yaml:"additional_details,omitempty"`
	CustomAnswers             []ApplicationAnswer     `json:"custom_answers,omitempty" yaml:"custom_answers,omitempty"`
	TravelConditions          string                  `json:"travel_conditions,omitempty" yaml:"travel_conditions,omitempty"`
	WorkingHours              string                  `json:"working_hours,omitempty" yaml:"working_hours,omitempty"`
	CommuteConditions         string                  `json:"commute_conditions,omitempty" yaml:"commute_conditions,omitempty"`
}

// ApplicationSalaryRange keeps pay units and benefits explicit; absent metadata
// must not be inferred from a candidate's location or converted between periods.
type ApplicationSalaryRange struct {
	ID               string   `json:"id,omitempty" yaml:"id,omitempty"`
	Minimum          *float64 `json:"minimum,omitempty" yaml:"minimum,omitempty"`
	Maximum          *float64 `json:"maximum,omitempty" yaml:"maximum,omitempty"`
	Currency         string   `json:"currency,omitempty" yaml:"currency,omitempty"`
	PayPeriod        string   `json:"pay_period,omitempty" yaml:"pay_period,omitempty"`
	Basis            string   `json:"basis,omitempty" yaml:"basis,omitempty"`
	IncludesBenefits *bool    `json:"includes_benefits,omitempty" yaml:"includes_benefits,omitempty"`
	BenefitsDetails  string   `json:"benefits_details,omitempty" yaml:"benefits_details,omitempty"`
	Details          string   `json:"details,omitempty" yaml:"details,omitempty"`
}

// ApplicationWorkRight belongs only to its named country. A missing sponsorship
// answer remains unknown, independently of the legacy general sponsorship fact.
type ApplicationWorkRight struct {
	ID                        string `json:"id,omitempty" yaml:"id,omitempty"`
	Country                   string `json:"country,omitempty" yaml:"country,omitempty"`
	Status                    string `json:"status,omitempty" yaml:"status,omitempty"`
	RequiresSponsorship       *bool  `json:"requires_sponsorship,omitempty" yaml:"requires_sponsorship,omitempty"`
	FutureRequiresSponsorship *bool  `json:"future_requires_sponsorship,omitempty" yaml:"future_requires_sponsorship,omitempty"`
	VisaType                  string `json:"visa_type,omitempty" yaml:"visa_type,omitempty"`
	VisaExpiryDate            string `json:"visa_expiry_date,omitempty" yaml:"visa_expiry_date,omitempty"`
	WorkRestrictions          string `json:"work_restrictions,omitempty" yaml:"work_restrictions,omitempty"`
	Details                   string `json:"details,omitempty" yaml:"details,omitempty"`
}

type ApplicationRelocation struct {
	Willing   *bool    `json:"willing,omitempty" yaml:"willing,omitempty"`
	Locations []string `json:"locations,omitempty" yaml:"locations,omitempty"`
	Details   string   `json:"details,omitempty" yaml:"details,omitempty"`
}

// ApplicationAnswer is a candidate-authored fact, not an approved browser mapping.
type ApplicationAnswer struct {
	ID       string `json:"id,omitempty" yaml:"id,omitempty"`
	Question string `json:"question,omitempty" yaml:"question,omitempty"`
	Answer   string `json:"answer,omitempty" yaml:"answer,omitempty"`
	Country  string `json:"country,omitempty" yaml:"country,omitempty"`
	Employer string `json:"employer,omitempty" yaml:"employer,omitempty"`
	JobID    string `json:"job_id,omitempty" yaml:"job_id,omitempty"`
}

type ResumeProfile struct {
	// GeneratedSectionPriority is an in-process rendering hint, never model input,
	// imported profile data or a persisted fact. Only the render snapshot stores it.
	GeneratedSectionPriority []string `json:"-" yaml:"-"`

	ConfirmedAnswers    []ConfirmedApplicationAnswer `json:"-" yaml:"-"`
	PersonalInformation PersonalInformation          `json:"personal_information,omitempty" yaml:"personal_information,omitempty"`
	EducationDetails    []EducationDetail            `json:"education_details,omitempty" yaml:"education_details,omitempty"`
	ExperienceDetails   []ExperienceDetail           `json:"experience_details,omitempty" yaml:"experience_details,omitempty"`
	Projects            []Project                    `json:"projects,omitempty" yaml:"projects,omitempty"`
	Certifications      []Certification              `json:"certifications,omitempty" yaml:"certifications,omitempty"`
	Publications        []Publication                `json:"publications,omitempty" yaml:"publications,omitempty"`
	Presentations       []Presentation               `json:"presentations,omitempty" yaml:"presentations,omitempty"`
	Grants              []Grant                      `json:"grants,omitempty" yaml:"grants,omitempty"`
	Languages           []Language                   `json:"languages,omitempty" yaml:"languages,omitempty"`
	Skills              []string                     `json:"skills,omitempty" yaml:"skills,omitempty"`
	Interests           []string                     `json:"interests,omitempty" yaml:"interests,omitempty"`
	Summary             string                       `json:"summary,omitempty" yaml:"summary,omitempty"`
	ApplicationDefaults ApplicationDefaults          `json:"application_defaults,omitempty" yaml:"application_defaults,omitempty"`
	PromptInstructions  string                       `json:"prompt_instructions,omitempty" yaml:"prompt_instructions,omitempty"`
}

// WithoutRecordIDs returns a copy without internal provenance identifiers.
// Those identifiers are metadata and must not affect document or profile
// content revisions.
func (p ResumeProfile) WithoutRecordIDs() ResumeProfile {
	p = p.Clone()
	for i := range p.EducationDetails {
		p.EducationDetails[i].ID = ""
	}
	for i := range p.ExperienceDetails {
		p.ExperienceDetails[i].ID = ""
	}
	for i := range p.Projects {
		p.Projects[i].ID = ""
	}
	for i := range p.Certifications {
		p.Certifications[i].ID = ""
	}
	for i := range p.Publications {
		p.Publications[i].ID = ""
	}
	for i := range p.Presentations {
		p.Presentations[i].ID = ""
	}
	for i := range p.Grants {
		p.Grants[i].ID = ""
	}
	for i := range p.Languages {
		p.Languages[i].ID = ""
	}
	if p.ApplicationDefaults.SalaryRange != nil {
		p.ApplicationDefaults.SalaryRange.ID = ""
	}
	for i := range p.ApplicationDefaults.WorkRights {
		p.ApplicationDefaults.WorkRights[i].ID = ""
	}
	for i := range p.ApplicationDefaults.CustomAnswers {
		p.ApplicationDefaults.CustomAnswers[i].ID = ""
	}
	return p
}

// Clone returns a copy of the profile's mutable collections.
func (p ResumeProfile) Clone() ResumeProfile {
	p.GeneratedSectionPriority = slices.Clone(p.GeneratedSectionPriority)
	p.EducationDetails = slices.Clone(p.EducationDetails)
	p.ExperienceDetails = slices.Clone(p.ExperienceDetails)
	p.Projects = slices.Clone(p.Projects)
	p.Certifications = slices.Clone(p.Certifications)
	p.Publications = slices.Clone(p.Publications)
	p.Presentations = slices.Clone(p.Presentations)
	p.Grants = slices.Clone(p.Grants)
	p.Languages = slices.Clone(p.Languages)
	p.Skills = slices.Clone(p.Skills)
	p.Interests = slices.Clone(p.Interests)
	p.ApplicationDefaults.WorkRights = slices.Clone(p.ApplicationDefaults.WorkRights)
	p.ApplicationDefaults.CustomAnswers = slices.Clone(p.ApplicationDefaults.CustomAnswers)
	if p.ApplicationDefaults.FormAnswers != nil {
		formAnswers := make(map[string]string, len(p.ApplicationDefaults.FormAnswers))
		for key, value := range p.ApplicationDefaults.FormAnswers {
			formAnswers[key] = value
		}
		p.ApplicationDefaults.FormAnswers = formAnswers
	}
	if p.ApplicationDefaults.SalaryRange != nil {
		salary := *p.ApplicationDefaults.SalaryRange
		p.ApplicationDefaults.SalaryRange = &salary
	}
	return p
}

// ─── Settings ──────────────────────────────────────────────────────────────

// TaskModel overrides the model and token limit for a specific LLM task.
// Keys: "scoring", "halal", "tailoring", "cover_letter", "form_filling", "form_vision", "questions".
type TaskModel struct {
	Provider       string   `json:"provider,omitempty"`
	Model          string   `json:"model,omitempty"`
	MaxTokens      int      `json:"max_tokens,omitempty"`
	Effort         string   `json:"effort,omitempty"`
	FallbackModels []string `json:"fallback_models,omitempty"`
	Mode           string   `json:"mode,omitempty"` // pinned | recommended
	MaxCostUSD     float64  `json:"max_cost_usd,omitempty"`
	TimeoutSec     int      `json:"timeout_sec,omitempty"`
}

type LLMConfig struct {
	Provider   string               `json:"provider"`
	Model      string               `json:"model"`
	UseProxy   bool                 `json:"use_proxy"`
	ProxyURL   string               `json:"proxy_url,omitempty"`
	MaxTokens  int                  `json:"max_tokens,omitempty"` // 0 = use model default (8192 for Claude)
	TaskModels map[string]TaskModel `json:"task_models,omitempty"`
}

type BrowserConfig struct {
	ShowBrowser       bool   `json:"show_browser"`
	UseChromeProfile  bool   `json:"use_chrome_profile"`
	ChromeProfilePath string `json:"chrome_profile_path,omitempty"`
	RemoteDebugPort   int    `json:"remote_debug_port,omitempty"`
}

type HumanBehaviorConfig struct {
	DailyApplicationLimit int     `json:"daily_application_limit,omitempty"`
	JobReadTimeMin        int     `json:"job_read_time_min,omitempty"`
	JobReadTimeMax        int     `json:"job_read_time_max,omitempty"`
	PauseBetweenJobsMin   int     `json:"pause_between_jobs_min,omitempty"`
	PauseBetweenJobsMax   int     `json:"pause_between_jobs_max,omitempty"`
	InteractionPauseMin   float64 `json:"interaction_pause_min,omitempty"`
	InteractionPauseMax   float64 `json:"interaction_pause_max,omitempty"`
	TypingSpeedMin        float64 `json:"typing_speed_min,omitempty"`
	TypingSpeedMax        float64 `json:"typing_speed_max,omitempty"`
	BusinessHoursStart    int     `json:"business_hours_start,omitempty"`
	BusinessHoursEnd      int     `json:"business_hours_end,omitempty"`
}

// AIApplyReviewRequired inherits the legacy review switch until explicitly set.
func (s GeneralSettings) AIApplyReviewRequired() bool {
	if s.RequireAIApplyReview != nil {
		return *s.RequireAIApplyReview
	}
	return s.RequireReview
}

type GeneralSettings struct {
	RequireAIApplyReview  *bool               `json:"require_ai_apply_review_before_submit,omitempty"`
	LLM                   LLMConfig           `json:"llm,omitempty"`
	Browser               BrowserConfig       `json:"browser,omitempty"`
	HumanBehavior         HumanBehaviorConfig `json:"human_behavior,omitempty"`
	DefaultResumeMarket   string              `json:"default_resume_market,omitempty"`
	RequireReview         bool                `json:"require_review_before_submit,omitempty"`
	JobSuitabilityScore   int                 `json:"job_suitability_score,omitempty"`
	MaxJobsPerKeyword     int                 `json:"max_jobs_per_keyword,omitempty"`
	HalalJobFilter        bool                `json:"halal_job_filter,omitempty"`
	GenerateNewResumeDocs bool                `json:"generate_new_resume_docs,omitempty"`
	CoverLetterTone       string              `json:"cover_letter_tone,omitempty"`
	DocumentPolicies      DocumentPolicies    `json:"document_policies,omitempty"`
}

// AnswerQuestionsRequest is the payload for POST /api/resume/answer-questions.
type AnswerQuestionsRequest struct {
	JobURL    string   `json:"job_url"`
	JobDesc   string   `json:"job_description"`
	Questions []string `json:"questions"`
}

// QuestionAnswer holds a single question and its LLM-generated answer.
type QuestionAnswer struct {
	Question string `json:"question"`
	Answer   string `json:"answer"`
}

type ExperienceLevelConfig struct {
	Internship bool `json:"internship,omitempty"`
	Entry      bool `json:"entry,omitempty"`
	Associate  bool `json:"associate,omitempty"`
	MidSenior  bool `json:"mid_senior_level,omitempty"`
	Senior     bool `json:"senior,omitempty"`
	Director   bool `json:"director,omitempty"`
	Executive  bool `json:"executive,omitempty"`
}

type JobTypeConfig struct {
	FullTime   bool `json:"full_time,omitempty"`
	Contract   bool `json:"contract,omitempty"`
	PartTime   bool `json:"part_time,omitempty"`
	Temporary  bool `json:"temporary,omitempty"`
	Internship bool `json:"internship,omitempty"`
	Other      bool `json:"other,omitempty"`
	Volunteer  bool `json:"volunteer,omitempty"`
}

type DateFilterConfig struct {
	AllTime bool `json:"all_time,omitempty"`
	Month   bool `json:"month,omitempty"`
	Week    bool `json:"week,omitempty"`
	Hours24 bool `json:"hours_24,omitempty"`
}

// SearchTarget bundles a location with per-location work arrangement filters.
// Job titles (Positions) are shared across all targets.
type SearchTarget struct {
	Location string `json:"location,omitempty"`
	Remote   bool   `json:"remote,omitempty"`
	Hybrid   bool   `json:"hybrid,omitempty"`
	Onsite   bool   `json:"onsite,omitempty"`
}

type TargetRole struct {
	ID              string `json:"id"`
	Title           string `json:"title"`
	ResumeVersionID string `json:"resume_version_id,omitempty"`
	CoverVersionID  string `json:"cover_version_id,omitempty"`
}

type WorkPreferences struct {
	TargetRoles         []TargetRole          `json:"target_roles,omitempty"`
	TargetRolesRevision string                `json:"target_roles_revision,omitempty"`
	TargetRoleLimit     int                   `json:"target_role_limit"`
	TargetRoleUnlimited bool                  `json:"target_role_unlimited"`
	TargetRolePlan      string                `json:"target_role_plan,omitempty"`
	Remote              bool                  `json:"remote,omitempty"`
	Hybrid              bool                  `json:"hybrid,omitempty"`
	Onsite              bool                  `json:"onsite,omitempty"`
	ExperienceLevel     ExperienceLevelConfig `json:"experience_level,omitempty"`
	JobTypes            JobTypeConfig         `json:"job_types,omitempty"`
	Date                DateFilterConfig      `json:"date_filters,omitempty"`
	Positions           []string              `json:"positions,omitempty"`
	SearchTargets       []SearchTarget        `json:"search_targets,omitempty"`
	Locations           []string              `json:"locations,omitempty"`
	Distance            int                   `json:"distance,omitempty"`
	CompanyBlacklist    []string              `json:"company_blacklist,omitempty"`
	TitleBlacklist      []string              `json:"title_blacklist,omitempty"`
	LocationBlacklist   []string              `json:"location_blacklist,omitempty"`
}

type SecretsConfig struct {
	LLMAPIKey           string     `json:"llm_api_key,omitempty"`
	CredentialPlatforms []Platform `json:"credential_platforms,omitempty"`
}

type ResumeStyle struct {
	Name        string `json:"name"`
	DisplayName string `json:"display_name,omitempty"`
	CSSFile     string `json:"css_file"`
}

type ResumeMarket struct {
	Name             string `json:"name"`
	YAMLFile         string `json:"yaml_file"`
	HasCSS           bool   `json:"has_css"`
	Locale           string `json:"locale,omitempty"`
	DocumentLanguage string `json:"document_language,omitempty"`
	RegionGroup      string `json:"region_group,omitempty"`
	PageSize         string `json:"page_size,omitempty"`
}

// SessionUsage holds LLM token usage accumulated during the current server session.
type SessionUsage struct {
	InputTokens      int64    `json:"input_tokens"`
	OutputTokens     int64    `json:"output_tokens"`
	Calls            int      `json:"calls"`
	EstimatedCostUSD *float64 `json:"estimated_cost_usd"`
}

// EmailConfig holds admin-configurable email delivery settings.
// Stored in config under SystemUserID / keyEmailSettings.
// The SMTP password is stored separately in SecretsStore.
type EmailConfig struct {
	Provider  string `json:"email_provider,omitempty"` // "smtp" (default)
	SMTPHost  string `json:"smtp_host,omitempty"`
	SMTPPort  int    `json:"smtp_port,omitempty"` // 0 → default 587
	SMTPUser  string `json:"smtp_user,omitempty"`
	EmailFrom string `json:"email_from,omitempty"` // e.g. "Jobifai <noreply@jobifai.com.au>"
}

// ApplicationSettings holds deployment-level configuration persisted in the admin config store.
// Stored in config under SystemUserID / keyAppSettings.
type ApplicationSettings struct {
	PublicAppURL string `json:"public_app_url"`
}
