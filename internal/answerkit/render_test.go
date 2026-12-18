package answerkit

import (
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func num(n float64) *float64 { return &n }
func boolean(b bool) *bool   { return &b }
func baseFact() Fact {
	return Fact{ID: "fact", Owner: "candidate", Concept: "skill.duration", Kind: "fact", Authority: "supplied", Status: "current", Qualifiers: map[string]string{"skill": "spreadsheets"}, Value: Value{Kind: Number, Numeric: num(4), Unit: "years"}, Evidence: []Evidence{{Source: "profile", Path: "/application_defaults/form_answers/experience", Revision: "v1"}}}
}
func baseReq() Requirement {
	return Requirement{Concept: "skill.duration", Kind: "fact", Qualifiers: map[string]string{"skill": "spreadsheets"}}
}
func today() time.Time { return time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC) }

func TestSameFactRendersIntoDifferentControls(t *testing.T) {
	fact, req := baseFact(), baseReq()
	for _, tc := range []struct {
		name        string
		control     ControlSpec
		threshold   *Value
		wantText    string
		wantOptions []string
	}{
		{"number", ControlSpec{Kind: NumberControl, Unit: "years"}, nil, "4", nil},
		{"numeric_text", ControlSpec{Kind: TextControl, Unit: "years"}, nil, "4", nil},
		{"range_option", ControlSpec{Kind: ChooseOne, Options: []Option{{ID: "range", Label: "Three to five years", Meaning: Value{Kind: Range, Unit: "years", Bounds: &Interval{Minimum: num(3), Maximum: num(5)}}}}}, nil, "", []string{"range"}},
		{"threshold", ControlSpec{Kind: ChooseOne, Options: []Option{{ID: "yes", Label: "Yes", Meaning: Value{Kind: Boolean, Bool: boolean(true)}}, {ID: "no", Label: "No", Meaning: Value{Kind: Boolean, Bool: boolean(false)}}}}, &Value{Kind: Number, Numeric: num(3), Unit: "years"}, "", []string{"yes"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := req
			r.Threshold = tc.threshold
			got := Render("candidate", fact, r, tc.control, today())
			require.Equal(t, Supported, got.Outcome)
			assert.Equal(t, tc.wantText, got.Text)
			assert.Equal(t, tc.wantOptions, got.Selected)
			assert.Equal(t, []string{"fact"}, got.FactIDs)
		})
	}
}

func TestConstraintsDoNotChangeCandidateFacts(t *testing.T) {
	for _, tc := range []struct {
		name    string
		control ControlSpec
	}{
		{"wrong_unit", ControlSpec{Kind: NumberControl, Unit: "months"}},
		{"maximum", ControlSpec{Kind: NumberControl, Unit: "years", Maximum: num(3)}},
		{"fractional_step", ControlSpec{Kind: NumberControl, Unit: "years", Minimum: num(0.5), Step: num(1)}},
		{"nonfinite", ControlSpec{Kind: NumberControl, Unit: "years", Maximum: num(math.NaN())}},
		{"pattern", ControlSpec{Kind: TextControl, Unit: "years", Pattern: "[0-3]"}},
		{"overlap", ControlSpec{Kind: ChooseOne, Options: []Option{{ID: "a", Label: "3-5", Meaning: Value{Kind: Range, Unit: "years", Bounds: &Interval{Minimum: num(3), Maximum: num(5)}}}, {ID: "b", Label: "4-6", Meaning: Value{Kind: Range, Unit: "years", Bounds: &Interval{Minimum: num(4), Maximum: num(6)}}}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := Render("candidate", baseFact(), baseReq(), tc.control, today())
			assert.Equal(t, Incompatible, got.Outcome)
			assert.Empty(t, got.Text)
			assert.Empty(t, got.Selected)
		})
	}
}

func TestUnknownScopeExpiryAndOwnershipFailClosed(t *testing.T) {
	for _, tc := range []struct {
		name    string
		change  func(*Fact)
		outcome Outcome
	}{
		{"unknown", func(f *Fact) { f.Value = Value{Kind: Unknown} }, MissingFact},
		{"other_owner", func(f *Fact) { f.Owner = "other" }, MissingFact},
		{"expired", func(f *Fact) { f.ValidUntil = "2026-12-09" }, MissingFact},
		{"bad_date", func(f *Fact) { f.ValidUntil = "next week" }, MissingFact},
		{"withdrawn", func(f *Fact) { f.Status = "withdrawn" }, MissingFact},
		{"conflict", func(f *Fact) { f.Status = "conflict" }, Conflict},
		{"question_only", func(f *Fact) { f.Scope.Question = "original" }, MissingFact},
		{"employer_only", func(f *Fact) { f.Scope.Employer = "Acme" }, MissingFact},
		{"conditions", func(f *Fact) { f.Scope.Conditions = "Only within walking distance" }, MissingFact},
		{"country", func(f *Fact) { f.Qualifiers["country"] = "AU" }, MissingFact},
		{"future", func(f *Fact) { f.Qualifiers["timing"] = "future" }, MissingFact},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := baseFact()
			tc.change(&f)
			got := Render("candidate", f, baseReq(), ControlSpec{Kind: NumberControl, Unit: "years"}, today())
			assert.Equal(t, tc.outcome, got.Outcome)
			assert.Empty(t, got.Text)
		})
	}
}

func TestIntervalsDoNotInventPointValuesOrThresholds(t *testing.T) {
	f := baseFact()
	f.Value = Value{Kind: Range, Unit: "years", Bounds: &Interval{Minimum: num(2), Maximum: num(5)}}
	r := baseReq()
	assert.Equal(t, Incompatible, Render("candidate", f, r, ControlSpec{Kind: NumberControl, Unit: "years"}, today()).Outcome)
	r.Threshold = &Value{Kind: Number, Numeric: num(3), Unit: "years"}
	assert.Equal(t, Incompatible, Render("candidate", f, r, ControlSpec{Kind: ChooseOne}, today()).Outcome)
	r.Threshold.Numeric = num(2)
	got := Render("candidate", f, r, ControlSpec{Kind: ChooseOne, Options: []Option{{ID: "yes", Label: "At least 2 years", Meaning: Value{Kind: Boolean, Bool: boolean(true)}}}}, today())
	assert.Equal(t, Supported, got.Outcome)
}

func TestUTF16LimitsAndDates(t *testing.T) {
	f := baseFact()
	f.Value = Value{Kind: Text, String: "A😀"}
	assert.Equal(t, Incompatible, Render("candidate", f, baseReq(), ControlSpec{Kind: TextControl, MaxChars: 2}, today()).Outcome)
	assert.Equal(t, Supported, Render("candidate", f, baseReq(), ControlSpec{Kind: TextControl, MaxChars: 3}, today()).Outcome)
	f.Value = Value{Kind: Date, String: "2027-01-05"}
	assert.Equal(t, "2027-01-05", Render("candidate", f, baseReq(), ControlSpec{Kind: DateControl}, today()).Text)
	f.Value.String = "2027-01"
	assert.Equal(t, MissingFact, Render("candidate", f, baseReq(), ControlSpec{Kind: DateControl}, today()).Outcome)
}

func TestPermissionsNeverComeFromOrdinaryFacts(t *testing.T) {
	f := baseFact()
	f.Concept = "verification.permission"
	f.Qualifiers = map[string]string{"method": "identity_document", "purpose": "employment"}
	f.Value = Value{Kind: Boolean, Bool: boolean(false)}
	r := Requirement{Kind: "permission", Concept: f.Concept, Qualifiers: f.Qualifiers}
	c := ControlSpec{Kind: ChooseOne, Options: []Option{{ID: "decline", Label: "No", Meaning: f.Value}}}
	assert.Equal(t, NeedsPermission, Render("candidate", f, r, c, today()).Outcome)
	f.Authority = "confirmed"
	f.Kind = "permission"
	assert.Equal(t, Supported, Render("candidate", f, r, c, today()).Outcome)
	r.Qualifiers = map[string]string{"method": "biometric", "purpose": "employment"}
	assert.NotEqual(t, Supported, Render("candidate", f, r, c, today()).Outcome)
}

func TestExplicitSetsAndCurrentOptions(t *testing.T) {
	f := baseFact()
	f.Value = Value{Kind: Set, Items: []string{"Arabic", "English"}}
	c := ControlSpec{Kind: ChooseMany, Options: []Option{{ID: "en", Label: "English", Meaning: Value{Kind: Text, String: "English"}}, {ID: "ar", Label: "Arabic", Meaning: Value{Kind: Text, String: "Arabic"}}}}
	got := Render("candidate", f, baseReq(), c, today())
	require.Equal(t, Supported, got.Outcome)
	assert.ElementsMatch(t, []string{"ar", "en"}, got.Selected)
	c.Options = append(c.Options, Option{ID: "other", Label: "Other", Meaning: Value{Kind: Unknown}})
	assert.Equal(t, CaptureRequired, Render("candidate", f, baseReq(), c, today()).Outcome)
}

func TestMalformedValuesAndMeaningKeys(t *testing.T) {
	for _, v := range []Value{{Kind: Boolean}, {Kind: Number, Numeric: num(math.Inf(1))}, {Kind: Text, String: ""}, {Kind: Range, Bounds: &Interval{Minimum: num(5), Maximum: num(2)}}, {Kind: Unknown, Bool: boolean(false)}, {Kind: Set, Items: []string{"a", "a"}}} {
		assert.Error(t, v.Validate())
	}
	a := baseReq()
	b := baseReq()
	assert.Equal(t, a.Key(), b.Key())
	b.Qualifiers["timing"] = "future"
	assert.NotEqual(t, a.Key(), b.Key())
	assert.True(t, KnownConcept("skill.duration", "fact"))
	assert.False(t, KnownConcept("skill.duration", "permission"))
	assert.Greater(t, len(Concepts()), 40)
}

func TestDeclineOptionsAreNeverSelected(t *testing.T) {
	fact, req := baseFact(), baseReq()
	decline := Option{ID: "decline", Label: "Prefer not to say", Meaning: Value{Kind: Unknown}, Decline: true}
	band := Option{ID: "band", Label: "3 to 5 years", Meaning: Value{Kind: Range, Unit: "years", Bounds: &Interval{Minimum: num(3), Maximum: num(5)}}}
	got := Render("candidate", fact, req, ControlSpec{Kind: ChooseOne, Options: []Option{band, decline}}, today())
	require.Equal(t, Supported, got.Outcome)
	assert.Equal(t, []string{"band"}, got.Selected)

	fact.Value = Value{Kind: Number, Numeric: num(8), Unit: "years"}
	got = Render("candidate", fact, req, ControlSpec{Kind: ChooseOne, Options: []Option{band, decline}}, today())
	assert.Equal(t, Incompatible, got.Outcome, "no band fits, and declining is never chosen instead")

	got = Render("candidate", baseFact(), req, ControlSpec{Kind: ChooseOne, Options: []Option{decline}}, today())
	assert.Equal(t, CaptureRequired, got.Outcome)
	unmarked := decline
	unmarked.Decline = false
	got = Render("candidate", baseFact(), req, ControlSpec{Kind: ChooseOne, Options: []Option{band, unmarked}}, today())
	assert.Equal(t, CaptureRequired, got.Outcome, "an unknown meaning must be marked as a decline")
}

func TestSingleAffirmativeCheckboxRequiresPositiveEvidence(t *testing.T) {
	fact := baseFact()
	fact.Concept = "relocation.willing"
	fact.Qualifiers = nil
	req := Requirement{Concept: fact.Concept, Kind: "fact"}
	fact.Value = Value{Kind: Boolean, Bool: boolean(true)}
	control := ControlSpec{Kind: ChooseMany, Options: []Option{{ID: "current", Label: "Yes", Meaning: fact.Value}}}
	require.Equal(t, []string{"current"}, Render("candidate", fact, req, control, today()).Selected)
	fact.Value.Bool = boolean(false)
	require.Equal(t, Incompatible, Render("candidate", fact, req, control, today()).Outcome)
	control.Validation = "Please check your response"
	require.Equal(t, CaptureRequired, Render("candidate", fact, req, control, today()).Outcome)
}
