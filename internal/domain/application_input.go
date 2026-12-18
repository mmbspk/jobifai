package domain

import (
	"context"
	"errors"
	"fmt"
)

// ApplicationInputKind says why an application needs the candidate.
type ApplicationInputKind string

const (
	ApplicationInputMissingInformation ApplicationInputKind = "missing_information"
	ApplicationInputPermission         ApplicationInputKind = "permission"
	ApplicationInputConflict           ApplicationInputKind = "conflict"
)

// ApplicationInputState is the lifecycle of a request for the candidate.
type ApplicationInputState string

const (
	// ApplicationInputWaiting holds at least one application's browser tab.
	ApplicationInputWaiting ApplicationInputState = "waiting"
	// ApplicationInputDeferred is still unanswered; no browser tab is held.
	ApplicationInputDeferred ApplicationInputState = "deferred"
	// ApplicationInputAnswered has a saved answer. A live application resumes;
	// a released one waits for an explicit retry.
	ApplicationInputAnswered ApplicationInputState = "answered"
	// ApplicationInputSkipped released its applications as skipped by the candidate.
	ApplicationInputSkipped ApplicationInputState = "skipped"
)

// Application input sources.
const (
	ApplicationInputSourceAIApply = "ai_apply"
	ApplicationInputSourceBot     = "bot"
)

type ApplicationInputJob struct {
	JobID    string `json:"job_id"`
	Title    string `json:"title"`
	Employer string `json:"employer"`
	Link     string `json:"link,omitempty"`
	Source   string `json:"source"`
}

type ApplicationInputGroup struct {
	Key         string   `json:"key"`
	Options     []string `json:"options,omitempty"`
	CanRemember bool     `json:"can_remember,omitempty"`
}

// ApplicationInputRequest asks the candidate for one required answer. It is
// linked to the existing application answer review, which stays the only
// authority for the saved answer.
type ApplicationInputRequest struct {
	Group               *ApplicationInputGroup  `json:"group,omitempty"`
	LiveAtAnswer        *bool                   `json:"live_at_answer,omitempty"`
	ReviewReason        string                  `json:"-"`
	EmployerScope       string                  `json:"-"`
	PermissionDecisions []string                `json:"permission_decisions,omitempty"`
	VerificationMethod  string                  `json:"verification_method,omitempty"`
	ID                  string                  `json:"id"`
	ReviewID            string                  `json:"review_id"`
	Kind                ApplicationInputKind    `json:"kind"`
	State               ApplicationInputState   `json:"state"`
	Question            string                  `json:"question"`
	Reason              string                  `json:"reason"`
	Field               *ApplicationAnswerField `json:"field,omitempty"`
	Country             string                  `json:"country,omitempty"`
	// Evidence quotes saved information relevant to the question, from the
	// linked review. Bounded and never secrets.
	Evidence []string              `json:"evidence,omitempty"`
	Jobs     []ApplicationInputJob `json:"jobs"`
	Live     bool                  `json:"live"`
	Deadline string                `json:"deadline,omitempty"`
	// SecondsLeft is computed by the server when the response is built, so
	// the countdown does not depend on the browser clock. Only when Live.
	SecondsLeft *int   `json:"seconds_left,omitempty"`
	Revision    int64  `json:"revision"`
	CreatedAt   string `json:"created_at"`
	UpdatedAt   string `json:"updated_at"`
}

type ApplicationInputSummary struct {
	Waiting      int  `json:"waiting"`
	Deferred     int  `json:"deferred"`
	IntakePaused bool `json:"intake_paused"`
}

// ApplicationInputSettings is owned by each user and stored under
// ApplicationInputSettingsKey in that user's settings.
type ApplicationInputSettings struct {
	ResponseMinutes int `json:"response_minutes"`
	MaxWaiting      int `json:"max_waiting"`
}

const (
	ApplicationInputSettingsKey     = "application_input_settings"
	DefaultInputResponseMinutes     = 3
	MinInputResponseMinutes         = 2
	MaxInputResponseMinutes         = 5
	DefaultInputMaxWaiting          = 3
	MinInputMaxWaiting              = 1
	MaxInputMaxWaiting              = 5
	MaxApplicationInputRequestsList = 50
)

var ErrInvalidApplicationInputSettings = errors.New("invalid application input settings")

// DefaultApplicationInputSettings returns the agreed defaults.
func DefaultApplicationInputSettings() ApplicationInputSettings {
	return ApplicationInputSettings{ResponseMinutes: DefaultInputResponseMinutes, MaxWaiting: DefaultInputMaxWaiting}
}

func (s ApplicationInputSettings) Validate() error {
	if s.ResponseMinutes < MinInputResponseMinutes || s.ResponseMinutes > MaxInputResponseMinutes {
		return fmt.Errorf("%w: response_minutes must be between %d and %d", ErrInvalidApplicationInputSettings, MinInputResponseMinutes, MaxInputResponseMinutes)
	}
	if s.MaxWaiting < MinInputMaxWaiting || s.MaxWaiting > MaxInputMaxWaiting {
		return fmt.Errorf("%w: max_waiting must be between %d and %d", ErrInvalidApplicationInputSettings, MinInputMaxWaiting, MaxInputMaxWaiting)
	}
	return nil
}

// Normalized replaces a missing or out-of-range stored value with the default.
func (s ApplicationInputSettings) Normalized() ApplicationInputSettings {
	d := DefaultApplicationInputSettings()
	if s.ResponseMinutes < MinInputResponseMinutes || s.ResponseMinutes > MaxInputResponseMinutes {
		s.ResponseMinutes = d.ResponseMinutes
	}
	if s.MaxWaiting < MinInputMaxWaiting || s.MaxWaiting > MaxInputMaxWaiting {
		s.MaxWaiting = d.MaxWaiting
	}
	return s
}

type applyTaskKey struct{}

func WithApplyTaskID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, applyTaskKey{}, id)
}
func ApplyTaskID(ctx context.Context) string {
	id, _ := ctx.Value(applyTaskKey{}).(string)
	return id
}
