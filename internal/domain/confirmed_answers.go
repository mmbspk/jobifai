package domain

// AnswerMeaning is an explicit candidate statement, separate from the physical
// answer. Verification preferences name each method the candidate approves.
type AnswerMeaning struct {
	Worldwide     bool     `json:"worldwide,omitempty"`
	PolicyVersion int      `json:"policy_version,omitempty"`
	Statement     string   `json:"statement"`
	Kind          string   `json:"kind"`               // fact|verification_consent|answer_only (server only)
	Decision      string   `json:"decision,omitempty"` // allow|decline
	Methods       []string `json:"methods,omitempty"`
	Conditions    string   `json:"conditions,omitempty"`
	ValidUntil    string   `json:"valid_until,omitempty"`
}

type AnswerReuseScope struct {
	ExactJobs []string `json:"exact_jobs,omitempty"`
	Level     string   `json:"level"` // question|employer|equivalent
	Country   string   `json:"country,omitempty"`
	Employer  string   `json:"employer,omitempty"`
	JobID     string   `json:"job_id,omitempty"`
	Platform  string   `json:"platform,omitempty"`
}

type ConfirmedAnswerOriginal struct {
	ReviewRevision int64                   `json:"review_revision,omitempty"`
	JobTitle       string                  `json:"job_title,omitempty"`
	Question       string                  `json:"question"`
	Answer         string                  `json:"answer"`
	Field          *ApplicationAnswerField `json:"field,omitempty"`
	FieldSignature string                  `json:"field_signature,omitempty"`
	ContextKey     string                  `json:"context_key,omitempty"`
	JobID          string                  `json:"job_id,omitempty"`
	Employer       string                  `json:"employer,omitempty"`
	Country        string                  `json:"country,omitempty"`
	Platform       string                  `json:"platform,omitempty"`
}

// These rows are authoritative only when loaded from the owned confirmation
// table. ResumeProfile excludes them from JSON/YAML import and profile writes.
type ConfirmedApplicationAnswer struct {
	ID        string                  `json:"id"`
	ReviewID  string                  `json:"review_id"`
	Revision  int64                   `json:"revision"`
	Status    string                  `json:"status"`
	Original  ConfirmedAnswerOriginal `json:"original"`
	Meaning   AnswerMeaning           `json:"meaning"`
	Scope     AnswerReuseScope        `json:"scope"`
	UpdatedAt string                  `json:"updated_at"`
}

type AnswerMeaningConfirmation struct {
	Meaning AnswerMeaning `json:"meaning"`
	Scope   string        `json:"scope"`
}

type ConfirmedAnswerUpdate struct {
	Revision int64          `json:"revision"`
	Meaning  *AnswerMeaning `json:"meaning,omitempty"`
	Scope    string         `json:"scope,omitempty"`
	Revoke   bool           `json:"revoke,omitempty"`
}
