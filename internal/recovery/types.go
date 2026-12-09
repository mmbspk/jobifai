// Package recovery coordinates bounded recovery without owning page-specific
// selectors, candidate answers, credentials or submission authority.
package recovery

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
)

type Stage string

const (
	Search  Stage = "search"
	Listing Stage = "listing"
	Form    Stage = "form"
)

type Scope struct {
	Stage     Stage  `json:"stage"`
	Platform  string `json:"platform"`
	Origin    string `json:"origin"`
	UserID    string `json:"-"`
	RunID     string `json:"-"`
	AttemptID string `json:"-"`
}

func (s Scope) Key() string {
	raw, _ := json.Marshal([]string{string(s.Stage), s.Platform, s.Origin, s.UserID})
	return fmt.Sprintf("ars1:%x", sha256.Sum256(raw))
}
func (s Scope) Validate() error {
	if s.Stage != Search && s.Stage != Listing && s.Stage != Form {
		return Fail(InvalidScope, nil)
	}
	u, err := url.Parse(s.Origin)
	if err != nil || u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" {
		return Fail(InvalidScope, nil)
	}
	host := strings.ToLower(u.Hostname())
	valid := s.Platform == "linkedin" && (host == "www.linkedin.com" || host == "linkedin.com")
	if s.Platform == "seek" {
		for _, h := range []string{"au.seek.com", "www.seek.com.au", "seek.com.au", "www.seek.co.nz", "seek.co.nz", "www.seek.com", "seek.com"} {
			valid = valid || host == h
		}
	}
	if !valid || u.Port() != "" {
		return Fail(InvalidScope, nil)
	}
	return nil
}

type Code string

const (
	Unrecognized      Code = "structure_unrecognized"
	InvalidScope      Code = "scope_unverified"
	Stale             Code = "stale_observation"
	InvalidPlan       Code = "invalid_plan"
	InvalidVerdict    Code = "invalid_verdict"
	Rejected          Code = "plan_rejected"
	NoProgress        Code = "no_progress"
	Unchanged         Code = "unchanged_rejected_plan"
	Exhausted         Code = "recovery_exhausted"
	BudgetExceeded    Code = "recovery_budget_exceeded"
	AuthRequired      Code = "authentication_required"
	IdentityConflict  Code = "identity_conflict"
	SubmissionUnknown Code = "submission_unknown"
	PersistenceFailed Code = "recovery_persistence_failed"
	ProviderFailed    Code = "recovery_provider_failed"
)

type Error struct {
	Code       Code
	Cause      error
	Diagnostic json.RawMessage
}

func (e *Error) Error() string          { return "automation recovery: " + string(e.Code) }
func (e *Error) Unwrap() error          { return e.Cause }
func Fail(code Code, cause error) error { return &Error{Code: code, Cause: cause} }
func FailWithDiagnostic(code Code, diagnostic json.RawMessage) error {
	if len(diagnostic) > 4096 || !json.Valid(diagnostic) {
		return Fail(code, nil)
	}
	return &Error{Code: code, Diagnostic: append(json.RawMessage(nil), diagnostic...)}
}
func errorDiagnostic(err error) json.RawMessage {
	var e *Error
	if errors.As(err, &e) && len(e.Diagnostic) <= 4096 && json.Valid(e.Diagnostic) {
		return append(json.RawMessage(nil), e.Diagnostic...)
	}
	return nil
}
func ErrorCode(err error) Code {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}
func Recoverable(err error) bool {
	switch ErrorCode(err) {
	case Unrecognized, Stale, InvalidPlan, InvalidVerdict, Rejected, NoProgress, Unchanged:
		return true
	}
	return false
}

type Failure struct {
	Code       Code            `json:"code"`
	Previous   *Plan           `json:"previous_plan,omitempty"`
	Diagnostic json.RawMessage `json:"diagnostic,omitempty"`
}
type Request struct {
	Scope   Scope           `json:"scope"`
	Failure Failure         `json:"failure"`
	Context json.RawMessage `json:"context,omitempty"`
}

// Data is a bounded stage-specific projection, never raw HTML or browser state.
// Signature describes reusable structure. EvidenceKey also includes current
// observed content/status, excluding epoch refs, so recapture alone cannot
// reopen an unchanged rejected plan.
type Snapshot struct {
	ID          string          `json:"snapshot_id"`
	Scope       Scope           `json:"scope"`
	Signature   string          `json:"layout_signature"`
	EvidenceKey string          `json:"evidence_key"`
	Data        json.RawMessage `json:"data"`
}
type Plan struct {
	SnapshotID string          `json:"snapshot_id"`
	Data       json.RawMessage `json:"data"`
}
type Evidence struct {
	Progress  bool
	Learnable bool
	Output    json.RawMessage
}
type Method struct {
	UserID     string `json:"-"`
	ID         string
	ScopeKey   string
	Signature  string
	Version    int
	Definition json.RawMessage
	VerifiedAt time.Time
	seal       [32]byte
}
type Store interface {
	Lookup(context.Context, Scope, string) ([]Method, error)
	SaveVerified(context.Context, Method) error
	Invalidate(context.Context, Scope, string, Code) error
}
type Model interface {
	Propose(context.Context, Request, Snapshot) (Plan, error)
	Verify(context.Context, Request, Snapshot, Plan) error
}

// The adapter, rather than the model, checks ownership, exact node bindings,
// executable primitives and observed progress. Definition must contain only
// reusable structure. PlanKey identifies its meaning using current evidence.
type Adapter interface {
	Capture(context.Context, Request) (Snapshot, error)
	Bind(context.Context, Snapshot, Method) (Plan, error)
	Validate(context.Context, Snapshot, Plan) error
	PlanKey(context.Context, Snapshot, Plan) (string, error)
	ActionCount(context.Context, Snapshot, Plan) (int, error)
	Execute(context.Context, Snapshot, Plan) (Evidence, error)
	Verify(context.Context, Snapshot, Plan, Evidence) error
	Definition(context.Context, Snapshot, Plan) (json.RawMessage, error)
}

var ErrNotReusable = errors.New("verified result has no unambiguous reusable method")

type Limits struct {
	Rounds, Requests, Actions, SnapshotBytes int
	Duration                                 time.Duration
}

func DefaultLimits() Limits {
	return Limits{Rounds: 3, Requests: 6, Actions: 8, SnapshotBytes: 65536, Duration: 60 * time.Second}
}

type Metrics struct {
	Captures, Proposals, Verifications, Actions, MethodHits int
	Learned                                                 bool
	DurationMS                                              int64
}
type Result struct {
	Snapshot  Snapshot
	Plan      Plan
	Evidence  Evidence
	MethodID  string
	Metrics   Metrics
	candidate *Method
}

// Promote is called by a form caller only after its normal executor has
// independently observed accepted fills/progress. A discovery-only result never
// activates a control method without that additional witness.
func (r *Result) Promote(ctx context.Context, store Store, witness func(context.Context) error) error {
	if r == nil || r.candidate == nil || store == nil || witness == nil {
		return ErrNotReusable
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := witness(ctx); err != nil {
		return err
	}
	if err := store.SaveVerified(ctx, *r.candidate); err != nil {
		return Fail(PersistenceFailed, err)
	}
	r.MethodID = r.candidate.ID
	r.Metrics.Learned = true
	r.candidate = nil
	return nil
}
func Signature(value any) string {
	raw, _ := json.Marshal(value)
	return fmt.Sprintf("ar1:%x", sha256.Sum256(raw))
}
func methodSeal(m Method) [32]byte {
	raw, _ := json.Marshal([]any{m.UserID, m.ID, m.ScopeKey, m.Signature, m.Version, string(m.Definition), m.VerifiedAt})
	return sha256.Sum256(append([]byte("observed-stage-method-v1\n"), raw...))
}
func validMethod(m Method) bool {
	return m.Version == 1 && m.ID != "" && m.ScopeKey != "" && m.Signature != "" && len(m.Definition) > 0 && len(m.Definition) <= 32768 && json.Valid(m.Definition) && !m.VerifiedAt.IsZero() && m.seal == methodSeal(m)
}
