// Package answerkit defines site-neutral question, evidence and control contracts.
// It has no browser, database or provider dependencies. A supported rendering is
// not fill authority: callers must still check current evidence and control
// identity, execute through their site adapter and verify actual use.
package answerkit

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"time"
)

type ValueKind string

const (
	Unknown ValueKind = "unknown"
	Boolean ValueKind = "boolean"
	Number  ValueKind = "number"
	Range   ValueKind = "range"
	Text    ValueKind = "text"
	Date    ValueKind = "date"
	Set     ValueKind = "set"
)

// Value is a tagged value. Absent booleans are unknown, not false. Unit denotes
// the supplied measurement; the renderer never guesses or converts units.
type Value struct {
	Kind    ValueKind `json:"kind"`
	Bool    *bool     `json:"bool,omitempty"`
	Numeric *float64  `json:"number,omitempty"`
	Bounds  *Interval `json:"range,omitempty"`
	String  string    `json:"text,omitempty"`
	Items   []string  `json:"items,omitempty"`
	Unit    string    `json:"unit,omitempty"`
}

type Interval struct {
	Minimum      *float64 `json:"minimum,omitempty"`
	Maximum      *float64 `json:"maximum,omitempty"`
	MinExclusive bool     `json:"min_exclusive,omitempty"`
	MaxExclusive bool     `json:"max_exclusive,omitempty"`
}

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

func (v Value) Validate() error {
	bad := errors.New("invalid typed answer value")
	if v.Bool != nil && v.Kind != Boolean || v.Numeric != nil && v.Kind != Number || v.Bounds != nil && v.Kind != Range || len(v.Items) > 0 && v.Kind != Set || v.String != "" && v.Kind != Text && v.Kind != Date {
		return bad
	}
	switch v.Kind {
	case Unknown:
		if v.Unit != "" {
			return bad
		}
	case Boolean:
		if v.Bool == nil || v.Unit != "" {
			return bad
		}
	case Number:
		if v.Numeric == nil || !finite(*v.Numeric) {
			return bad
		}
	case Range:
		if v.Bounds == nil || v.Bounds.Validate() != nil {
			return bad
		}
	case Text:
		if strings.TrimSpace(v.String) == "" || v.Unit != "" {
			return bad
		}
	case Date:
		if _, err := time.Parse("2006-01-02", v.String); err != nil || v.Unit != "" {
			return bad
		}
	case Set:
		if len(v.Items) == 0 || v.Unit != "" {
			return bad
		}
		seen := map[string]bool{}
		for _, s := range v.Items {
			if strings.TrimSpace(s) == "" || seen[s] {
				return bad
			}
			seen[s] = true
		}
	default:
		return bad
	}
	return nil
}

func (i Interval) Validate() error {
	if i.Minimum == nil && i.Maximum == nil || i.MinExclusive && i.Minimum == nil || i.MaxExclusive && i.Maximum == nil {
		return errors.New("interval has no usable bounds")
	}
	if i.Minimum != nil && !finite(*i.Minimum) || i.Maximum != nil && !finite(*i.Maximum) {
		return errors.New("interval bounds must be finite")
	}
	if i.Minimum != nil && i.Maximum != nil && (*i.Minimum > *i.Maximum || *i.Minimum == *i.Maximum && (i.MinExclusive || i.MaxExclusive)) {
		return errors.New("interval is empty")
	}
	return nil
}

// Scope is the conditions on a fact, not an approximate matching description.
// Conditions retain uninterpreted candidate wording; nonempty conditions must
// match exactly until independently interpreted. Question restricts exact
// question reuse; employer/job/recipient/method restrictions never disappear.
type Scope struct {
	Question   string `json:"question,omitempty"`
	Employer   string `json:"employer,omitempty"`
	Job        string `json:"job,omitempty"`
	Platform   string `json:"platform,omitempty"`
	Conditions string `json:"conditions,omitempty"`
}

// Qualifiers carry semantic distinctions such as country, timing, currency,
// pay_period, basis, skill, target_location, purpose, recipient and method.
// Unknown qualifiers are not wildcards. Matching requires equality of the full
// qualifier set; no employer-specific inference is hidden in the renderer.
type Requirement struct {
	Concept    string            `json:"concept"`
	Qualifiers map[string]string `json:"qualifiers,omitempty"`
	Scope      Scope             `json:"scope,omitempty"`
	Kind       string            `json:"kind"`                // fact|permission|narrative|document
	Threshold  *Value            `json:"threshold,omitempty"` // numeric minimum required by question
	// Unit the question asks in, e.g. "months". Empty uses the concept default.
	Unit string `json:"unit,omitempty"`
}

// Key identifies meaning, not form shape. It is useful for owned grouping, but
// does not establish that an interpretation is verified or safe to share.
func (r Requirement) Key() string {
	raw, _ := json.Marshal(r)
	h := sha256.Sum256(raw)
	return hex.EncodeToString(h[:])
}

type Evidence struct {
	Origin         string `json:"origin,omitempty"` // cv|linkedin|candidate for profile evidence
	Source         string `json:"source"`           // profile|preferences|confirmation
	Path           string `json:"path"`
	RecordID       string `json:"record_id,omitempty"`
	RecordRevision string `json:"record_revision,omitempty"`
	RecordPath     string `json:"record_path,omitempty"`
	Revision       string `json:"revision"`
	Quote          string `json:"quote,omitempty"`
}

type Fact struct {
	// The private vocabulary actually presented when a set was confirmed.
	OptionDomain []string `json:"option_domain,omitempty"`
	// Only typed confirmations require a matching versioned interpretation.
	SemanticKey  string            `json:"semantic_key,omitempty"`
	ID           string            `json:"id"`
	Owner        string            `json:"-"`
	Concept      string            `json:"concept"`
	Qualifiers   map[string]string `json:"qualifiers,omitempty"`
	Scope        Scope             `json:"scope,omitempty"`
	Value        Value             `json:"value"`
	Authority    string            `json:"authority"`             // supplied|confirmed|derived
	Kind         string            `json:"kind"`                  // fact|permission
	Status       string            `json:"status"`                // current|conflict|withdrawn
	ValidFrom    string            `json:"valid_from,omitempty"`  // ISO date, inclusive
	ValidUntil   string            `json:"valid_until,omitempty"` // ISO date, inclusive
	Evidence     []Evidence        `json:"evidence"`
	Dependencies []string          `json:"dependencies,omitempty"`
}

type ControlKind string

const (
	TextControl         ControlKind = "text"
	NumberControl       ControlKind = "number"
	TextareaControl     ControlKind = "textarea"
	ChooseOne           ControlKind = "choose_one"
	ChooseMany          ControlKind = "choose_many"
	DateControl         ControlKind = "date"
	UploadControl       ControlKind = "upload"
	AutocompleteControl ControlKind = "autocomplete"
)

// Option meaning is verified against the CURRENT label and control before use.
// Values/IDs are private mechanical data; never put them in a shared catalog.
// Decline marks a non-answer such as "Prefer not to say": its meaning is
// Unknown and it is never selected.
type Option struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Meaning Value  `json:"meaning"`
	Decline bool   `json:"decline,omitempty"`
}

type ControlSpec struct {
	Locale     string      `json:"locale,omitempty"`
	Kind       ControlKind `json:"kind"`
	Required   bool        `json:"required"`
	Validation string      `json:"validation,omitempty"`
	MaxChars   int         `json:"max_chars,omitempty"` // conservative UTF-16 code-unit bound
	Unit       string      `json:"unit,omitempty"`
	Minimum    *float64    `json:"minimum,omitempty"`
	Maximum    *float64    `json:"maximum,omitempty"`
	Step       *float64    `json:"step,omitempty"`
	Pattern    string      `json:"pattern,omitempty"` // requires adapter-side HTML pattern validation
	Options    []Option    `json:"options,omitempty"`
	// DateFormat is the exact representation a date control takes, such as
	// "DD/MM/YYYY", or one part ("DD", "MMMM", "YYYY") of a split control.
	// Empty means ISO (YYYY-MM-DD), as native date inputs take.
	DateFormat string `json:"date_format,omitempty"`
	// Inclusive ISO bounds on a date control.
	EarliestDate string `json:"earliest_date,omitempty"`
	LatestDate   string `json:"latest_date,omitempty"`
}

type Outcome string

const (
	Supported           Outcome = "supported"
	MissingFact         Outcome = "missing_fact"
	Conflict            Outcome = "conflict"
	NeedsPermission     Outcome = "needs_permission"
	Incompatible        Outcome = "incompatible_representation"
	CaptureRequired     Outcome = "capture_required"
	CompositionRequired Outcome = "composition_required"
)

type Result struct {
	Outcome  Outcome  `json:"outcome"`
	Text     string   `json:"text,omitempty"`
	Selected []string `json:"selected,omitempty"` // current option IDs, not CSV
	FactIDs  []string `json:"fact_ids,omitempty"`
	Reason   string   `json:"reason,omitempty"`
}
