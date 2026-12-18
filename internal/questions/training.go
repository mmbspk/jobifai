package questions

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"slices"

	"github.com/user/jobifai/internal/answerkit"
)

// TrainingSource lives only in the owner's deletion ledger. An application
// reuse decision is never a training grant.
type TrainingSource struct {
	Owner, ReviewID, ConfirmationID, GrantID string
	ReviewRevision, ConfirmationRevision     int64
}

func (TrainingSource) MarshalJSON() ([]byte, error) {
	return nil, errors.New("private training references cannot be exported")
}

// TrainingEventV1 describes a reviewed example without carrying its content.
// The shareable shape is structural. No free text, question hashes, option
// labels, selected values, identifiers or private qualifiers belong here.
type TrainingEventV1 struct {
	Version         int                   `json:"version"`
	SemanticVersion int                   `json:"semantic_version"`
	Concept         string                `json:"concept"`
	Control         answerkit.ControlKind `json:"control"`
	Prediction      string                `json:"prediction"`
	Verifier        string                `json:"verifier"`
	Correction      string                `json:"correction"`
	Reason          string                `json:"reason,omitempty"`
	Outcome         string                `json:"outcome"`
	Eligibility     string                `json:"eligibility"`
	ModelVersion    uint32                `json:"model_version,omitempty"`
	PromptVersion   uint32                `json:"prompt_version,omitempty"`
	PolicyVersion   uint32                `json:"policy_version"`
}

func (e TrainingEventV1) validate() error {
	validConcept := e.Concept == "unknown"
	for _, c := range answerkit.Concepts() {
		if c.ID == e.Concept {
			validConcept = true
			break
		}
	}
	if !slices.Contains([]string{"", "technical", "validation", "correction", "missing_profile", "llm_unavailable", "malformed_output", "limit_exceeded", "ambiguous", "invalid_option", "unsupported", "duplicate_control", "needs_permission", "unverified", "composition", "incomplete_date", "optional"}, e.Reason) || e.Version != 1 || e.SemanticVersion != SemanticVersion || e.PolicyVersion == 0 || !validConcept ||
		!slices.Contains([]answerkit.ControlKind{answerkit.TextControl, answerkit.TextareaControl, answerkit.NumberControl, answerkit.DateControl, answerkit.ChooseOne, answerkit.ChooseMany, answerkit.AutocompleteControl, answerkit.UploadControl}, e.Control) ||
		!slices.Contains([]string{"candidate", "model", "deterministic", "abstained"}, e.Prediction) ||
		!slices.Contains([]string{"unchecked", "approved", "disputed", "rejected"}, e.Verifier) ||
		!slices.Contains([]string{"none", "candidate", "reviewer"}, e.Correction) ||
		!slices.Contains([]string{"unanswered", "answered", "filled", "validation_rejected", "submitted", "unknown"}, e.Outcome) ||
		!slices.Contains([]string{"excluded", "quarantined", "synthetic", "authorized"}, e.Eligibility) ||
		(e.Prediction == "model" && (e.ModelVersion == 0 || e.PromptVersion == 0)) ||
		((e.Eligibility == "authorized" || e.Eligibility == "synthetic") && e.Verifier != "approved") {
		return errors.New("invalid training metadata")
	}
	return nil
}

type eventWire TrainingEventV1

func (e TrainingEventV1) MarshalJSON() ([]byte, error) {
	if err := e.validate(); err != nil {
		return nil, err
	}
	return json.Marshal(eventWire(e))
}

func (e *TrainingEventV1) UnmarshalJSON(raw []byte) error {
	var wire eventWire
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&wire) != nil || d.Decode(new(any)) != io.EOF {
		return errors.New("invalid training metadata")
	}
	next := TrainingEventV1(wire)
	if err := next.validate(); err != nil {
		return err
	}
	*e = next
	return nil
}
