package bot

// interpreter_test.go — unit tests for Story #131 (step interpreter).
//
// Three-pass resolution coverage:
//   - Deterministic (profile lookups, file upload, unsupported)
//   - Mapping (no-op hook, mapping hit)
//   - LLM batch (success, error, nil LLM)
//   - Validation (invalid action, bad option, missing ref)
//   - Integration (mixed fields, paused on pending)

import (
	"context"
	"encoding/hex"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/domain"
)

// ── helpers ──────────────────────────────────────────────────────────────────

func basicProfile() *domain.ResumeProfile {
	sponsorship := false
	return &domain.ResumeProfile{
		PersonalInformation: domain.PersonalInformation{
			Name:    "Fatima",
			Surname: "Malik",
			Email:   "fatima@example.com",
			Phone:   "+61400000001",
			City:    "Sydney",
			Country: "Australia",
			ZipCode: "2000",
			Address: "10 Bridge St",
		},
		ApplicationDefaults: domain.ApplicationDefaults{
			FormAnswers:         fixtureFormAnswers(),
			NoticePeriod:        "2 weeks",
			SalaryExpectation:   "90000",
			RequiresSponsorship: &sponsorship,
		},
	}
}

func textField(ref, label string) SnapField {
	return SnapField{Ref: ref, Label: label, Type: SnapTypeText, Required: true}
}

func selectField(ref, label string, opts ...string) SnapField {
	return SnapField{Ref: ref, Label: label, Type: SnapTypeSelect, Options: opts}
}

func radioField(ref, label string, opts ...string) SnapField {
	return SnapField{Ref: ref, Label: label, Type: SnapTypeRadio, Options: opts}
}

func fileField(ref, label string) SnapField {
	return SnapField{Ref: ref, Label: label, Type: SnapTypeFile}
}

func unsupportedField(ref, label string) SnapField {
	return SnapField{Ref: ref, Label: label, Type: SnapTypeUnsupported}
}

func makeSnap(fields ...SnapField) StepSnapshot {
	return StepSnapshot{
		V:         SnapshotSchemaV1,
		Platform:  "linkedin",
		StepTitle: "Test Step",
		Fields:    fields,
	}
}

// stubLLM returns a canned list of proposals for every call.
type stubLLM struct {
	proposals []LLMFieldProposal
	err       error
	calls     int
	lastRefs  []string
}

func (s *stubLLM) InterpretFields(_ context.Context, _ *domain.ResumeProfile, _ StepSnapshot, refs []string) ([]LLMFieldProposal, error) {
	s.calls++
	s.lastRefs = append([]string(nil), refs...)
	return s.proposals, s.err
}

// stubMapping returns a fixed resolution for fields whose sig matches.
// Use SnapField.FieldSignature(platform) to compute the sig to match against.
// Pass an empty sig to match nothing (always miss).
type stubMapping struct {
	fieldSig string
	res      FieldResolution
}

func (s *stubMapping) LookupField(fieldSig, _ string) (FieldResolution, bool) {
	if s.fieldSig != "" && s.fieldSig == fieldSig {
		return s.res, true
	}
	return FieldResolution{}, false
}

// resFor finds a FieldResolution by ref in a StepInterpretation.
func resFor(t *testing.T, interp StepInterpretation, ref string) FieldResolution {
	t.Helper()
	for _, r := range interp.Fields {
		if r.Ref == ref {
			return r
		}
	}
	t.Fatalf("ref %q not found in interpretation", ref)
	return FieldResolution{}
}

// ── deterministic ─────────────────────────────────────────────────────────────

func TestInterpreter_FileFieldAlwaysUpload(t *testing.T) {
	si := &StepInterpreter{}
	snap := makeSnap(fileField("f0", "Resume"))
	interp, err := si.InterpretStep(context.Background(), snap, basicProfile())
	require.NoError(t, err)
	r := resFor(t, interp, "f0")
	assert.Equal(t, ActionUpload, r.Action)
	assert.Equal(t, SourceDeterministic, r.Source)
	assert.False(t, r.Pending)
}

func TestInterpreter_UnsupportedFieldPending(t *testing.T) {
	si := &StepInterpreter{}
	snap := makeSnap(unsupportedField("f0", "CAPTCHA"))
	interp, err := si.InterpretStep(context.Background(), snap, basicProfile())
	require.NoError(t, err)
	r := resFor(t, interp, "f0")
	assert.True(t, r.Pending)
	assert.Equal(t, PendingUnsupported, r.Reason)
}

func TestInterpreter_FirstNameFromProfile(t *testing.T) {
	si := &StepInterpreter{}
	snap := makeSnap(textField("f0", "First Name"))
	interp, err := si.InterpretStep(context.Background(), snap, basicProfile())
	require.NoError(t, err)
	r := resFor(t, interp, "f0")
	assert.Equal(t, "Fatima", r.Value)
	assert.Equal(t, SourceProfile, r.Source)
	assert.Equal(t, ActionFill, r.Action)
}

func TestInterpreter_QualifiedQuestionsCannotReuseSimpleCandidateFacts(t *testing.T) {
	for _, label := range []string{"Previous employer email address", "Emergency contact phone number", "Do you not require sponsorship?", "Country of citizenship", "Previous salary", "Availability for night shifts", "Recruiter first name"} {
		t.Run(label, func(t *testing.T) {
			field := textField("f0", label)
			if label == "Do you not require sponsorship?" {
				field = radioField("f0", label, "Yes", "No")
			}
			interp, err := (&StepInterpreter{}).InterpretStep(context.Background(), makeSnap(field), basicProfile())
			require.NoError(t, err)
			require.True(t, interp.Paused)
			assert.Empty(t, interp.Fields[0].Value)
		})
	}
}

func TestInterpreter_ModelCannotOverrideFactQualifiersOrRepurposeQuestionAnswers(t *testing.T) {
	for _, tc := range []struct{ label, binding string }{
		{"Expected monthly salary", "application_defaults.salary_expectation"},
		{"Salary in AUD", "application_defaults.salary_expectation"},
		{"Emergency contact email address", "personal_information.email"},
		{"Country of citizenship", "personal_information.country"},
		{"Do you not require sponsorship?", "application_defaults.requires_sponsorship"},
		{"Are you legally allowed to work in Australia?", "application_defaults.requires_sponsorship"},
		{"Are you legally entitled to work here?", "application_defaults.requires_sponsorship"},
		{"Are you eligible to work in New Zealand?", "application_defaults.requires_sponsorship"},
		{"Are you authorised to work in a different country?", "application_defaults.form_answers.mapping_unrelated"},
	} {
		t.Run(tc.label, func(t *testing.T) {
			profile := basicProfile()
			profile.ApplicationDefaults.FormAnswers["mapping_unrelated"] = "Yes"
			field := textField("f0", tc.label)
			delegate := &stubLLM{proposals: []LLMFieldProposal{{Ref: "f0", Action: "fill", IntentType: FieldIntentProfile, BindingKey: tc.binding}}}
			result, err := (&StepInterpreter{LLM: delegate}).InterpretStep(context.Background(), makeSnap(field), profile)
			require.NoError(t, err)
			require.True(t, result.Paused)
			assert.Empty(t, result.Fields[0].Value)
		})
	}
}

func TestInterpreter_LastNameFromProfile(t *testing.T) {
	si := &StepInterpreter{}
	snap := makeSnap(textField("f0", "Last Name"))
	interp, err := si.InterpretStep(context.Background(), snap, basicProfile())
	require.NoError(t, err)
	r := resFor(t, interp, "f0")
	assert.Equal(t, "Malik", r.Value)
}

func TestInterpreter_EmailFromProfile(t *testing.T) {
	si := &StepInterpreter{}
	snap := makeSnap(textField("f0", "Email Address"))
	interp, err := si.InterpretStep(context.Background(), snap, basicProfile())
	require.NoError(t, err)
	r := resFor(t, interp, "f0")
	assert.Equal(t, "fatima@example.com", r.Value)
}

func TestInterpreter_PhoneFromProfile(t *testing.T) {
	si := &StepInterpreter{}
	snap := makeSnap(textField("f0", "Mobile Number"))
	interp, err := si.InterpretStep(context.Background(), snap, basicProfile())
	require.NoError(t, err)
	r := resFor(t, interp, "f0")
	assert.Equal(t, "+61400000001", r.Value)
}

func TestInterpreter_NoticePeriodFromDefaults(t *testing.T) {
	si := &StepInterpreter{}
	snap := makeSnap(textField("f0", "Notice Period"))
	interp, err := si.InterpretStep(context.Background(), snap, basicProfile())
	require.NoError(t, err)
	r := resFor(t, interp, "f0")
	assert.Equal(t, "2 weeks", r.Value)
}

func TestInterpreter_SalaryFromDefaults(t *testing.T) {
	si := &StepInterpreter{}
	snap := makeSnap(textField("f0", "Expected Salary"))
	interp, err := si.InterpretStep(context.Background(), snap, basicProfile())
	require.NoError(t, err)
	r := resFor(t, interp, "f0")
	assert.Equal(t, "90000", r.Value)
}

// The general sponsorship answer covers a vacancy in a country where the
// candidate has saved work rights, and nowhere else.
func australianSponsorshipField() SnapField {
	field := radioField("f0", "Require Sponsorship", "Yes", "No")
	field.JobLocation = "Sydney, Australia"
	return field
}

func withAustralianRights(p *domain.ResumeProfile) *domain.ResumeProfile {
	p.ApplicationDefaults.WorkRights = []domain.ApplicationWorkRight{{Country: "Australia", Status: "Citizen"}}
	return p
}

func TestInterpreter_SponsorshipNo(t *testing.T) {
	si := &StepInterpreter{}
	snap := makeSnap(australianSponsorshipField())
	interp, err := si.InterpretStep(context.Background(), snap, withAustralianRights(basicProfile()))
	require.NoError(t, err)
	r := resFor(t, interp, "f0")
	assert.Equal(t, "No", r.Value)
	assert.Equal(t, SourceProfile, r.Source)

	interp, err = si.InterpretStep(context.Background(), snap, basicProfile())
	require.NoError(t, err)
	assert.Empty(t, resFor(t, interp, "f0").Value, "without work rights for the vacancy country the general answer is not used")
}

func TestInterpreter_UnknownSponsorshipRequiresCandidateFact(t *testing.T) {
	profile := basicProfile()
	profile.ApplicationDefaults.RequiresSponsorship = nil
	delegate := &stubLLM{}
	field := radioField("f0", "Require Sponsorship", "Yes", "No")
	field.Required = true
	result, err := (&StepInterpreter{LLM: delegate}).InterpretStep(context.Background(), makeSnap(field), profile)
	require.NoError(t, err)
	require.True(t, result.Paused)
	require.Equal(t, PendingMissingProfile, result.Fields[0].Reason)
	require.Empty(t, result.Fields[0].Value)
	require.Zero(t, delegate.calls)
	b := New(Config{Profile: profile})
	answer, err := b.answerFormQuestion(context.Background(), nil, "Do you require sponsorship?", []string{"Yes", "No"})
	require.ErrorIs(t, err, errAdaptiveQuestionReview)
	require.Empty(t, answer, "missing facts must not fall back to the first choice")
}

func TestInterpreter_SponsorshipYes(t *testing.T) {
	si := &StepInterpreter{}
	p := basicProfile()
	sponsorship := true
	p.ApplicationDefaults.RequiresSponsorship = &sponsorship
	snap := makeSnap(australianSponsorshipField())
	interp, err := si.InterpretStep(context.Background(), snap, withAustralianRights(p))
	require.NoError(t, err)
	r := resFor(t, interp, "f0")
	assert.Equal(t, "Yes", r.Value)
}

func TestInterpreter_SponsorshipOptionMissing_FallsToLLM(t *testing.T) {
	// Options don't have Yes/No — deterministic can't resolve, field goes to LLM.
	llm := &stubLLM{proposals: []LLMFieldProposal{{Ref: "f0", Action: "fill", IntentType: FieldIntentProfile, BindingKey: fixtureBinding("Absolutely"), Value: "Absolutely"}}}
	si := &StepInterpreter{LLM: llm}
	snap := makeSnap(radioField("f0", "Require Sponsorship", "Absolutely", "Never"))
	snap.Fields[0].Required = true
	interp, err := si.InterpretStep(context.Background(), snap, basicProfile())
	require.NoError(t, err)
	assert.Equal(t, 1, llm.calls, "LLM must be called for unresolved sponsorship")
	r := resFor(t, interp, "f0")
	assert.Equal(t, SourceLLM, r.Source)
}

func TestInterpreter_MissingProfilePending(t *testing.T) {
	si := &StepInterpreter{}
	p := basicProfile()
	p.PersonalInformation.Email = ""
	snap := makeSnap(textField("f0", "Email Address"))
	snap.Fields[0].Required = true
	interp, err := si.InterpretStep(context.Background(), snap, p)
	require.NoError(t, err)
	// Deterministic handler doesn't match because value is empty; field goes to LLM (nil) → pending.
	r := resFor(t, interp, "f0")
	assert.True(t, r.Pending)
}

func TestInterpreter_NilProfileNameField_Pending(t *testing.T) {
	si := &StepInterpreter{}
	snap := makeSnap(textField("f0", "First Name"))
	interp, err := si.InterpretStep(context.Background(), snap, nil)
	require.NoError(t, err)
	r := resFor(t, interp, "f0")
	assert.True(t, r.Pending)
	assert.Equal(t, PendingMissingProfile, r.Reason)
}

// ── mapping pass ──────────────────────────────────────────────────────────────

func TestInterpreter_MappingHit_NoLLMCall(t *testing.T) {
	field := selectField("f0", "Job Title", "Engineer", "Manager")
	fixedRes := FieldResolution{Ref: "f0", Source: SourceMapping, Action: ActionFill, IntentType: FieldIntentProfile, BindingKey: fixtureBinding("Engineer")}
	llm := &stubLLM{proposals: []LLMFieldProposal{{Ref: "f0", Action: "fill", IntentType: FieldIntentProfile, BindingKey: fixtureBinding("wrong"), Value: "wrong"}}}
	si := &StepInterpreter{
		LLM:     llm,
		Mapping: &stubMapping{fieldSig: field.FieldSignature("linkedin"), res: fixedRes},
	}
	// Use a non-profile field so deterministic pass misses.
	snap := makeSnap(field)
	interp, err := si.InterpretStep(context.Background(), snap, basicProfile())
	require.NoError(t, err)
	assert.Equal(t, 0, llm.calls, "LLM must not be called when mapping hits")
	r := resFor(t, interp, "f0")
	assert.Equal(t, SourceMapping, r.Source)
	assert.Equal(t, "Engineer", r.Value)
}

func TestInterpreter_MappingMiss_FallsToLLM(t *testing.T) {
	llm := &stubLLM{proposals: []LLMFieldProposal{{Ref: "f0", Action: "fill", IntentType: FieldIntentProfile, BindingKey: fixtureBinding("Manager"), Value: "Manager"}}}
	si := &StepInterpreter{
		LLM:     llm,
		Mapping: &stubMapping{}, // empty fieldSig → always miss
	}
	snap := makeSnap(selectField("f0", "Job Title", "Engineer", "Manager"))
	snap.Fields[0].Required = true
	interp, err := si.InterpretStep(context.Background(), snap, basicProfile())
	require.NoError(t, err)
	assert.Equal(t, 1, llm.calls)
	r := resFor(t, interp, "f0")
	assert.Equal(t, SourceLLM, r.Source)
}

// ── LLM pass ──────────────────────────────────────────────────────────────────

func TestInterpreter_LLMBatch_Success(t *testing.T) {
	llm := &stubLLM{proposals: []LLMFieldProposal{
		{Ref: "f0", Action: "fill", IntentType: FieldIntentProfile, BindingKey: fixtureBinding("5 years"), Value: "5 years"},
		{Ref: "f1", Action: "skip"},
	}}
	si := &StepInterpreter{LLM: llm}
	snap := makeSnap(
		textField("f0", "Years of Experience"),
		textField("f1", "Portfolio URL"),
	)
	interp, err := si.InterpretStep(context.Background(), snap, basicProfile())
	require.NoError(t, err)
	assert.True(t, interp.LLMUsed)
	assert.Equal(t, 1, llm.calls)

	r0 := resFor(t, interp, "f0")
	assert.Equal(t, "5 years", r0.Value)
	assert.Equal(t, SourceLLM, r0.Source)

	r1 := resFor(t, interp, "f1")
	assert.Equal(t, ActionSkip, r1.Action)
}

func TestInterpreter_LLMNil_AllPending(t *testing.T) {
	si := &StepInterpreter{} // no LLM
	snap := makeSnap(
		textField("f0", "Years of Experience"),
		textField("f1", "Cover Letter"),
	)
	interp, err := si.InterpretStep(context.Background(), snap, basicProfile())
	require.NoError(t, err)
	assert.False(t, interp.LLMUsed)
	for _, r := range interp.Fields {
		assert.True(t, r.Pending, "field %s should be pending", r.Ref)
		assert.Equal(t, PendingLLMUnavailable, r.Reason)
	}
	assert.True(t, interp.Paused)
}

func TestInterpreter_LLMError_RemainsOperational(t *testing.T) {
	llm := &stubLLM{err: ErrLLMUnavailable}
	si := &StepInterpreter{LLM: llm}
	snap := makeSnap(textField("f0", "Cover Letter"))
	interp, err := si.InterpretStep(context.Background(), snap, basicProfile())
	require.ErrorIs(t, err, ErrLLMUnavailable)
	assert.Empty(t, interp.Fields)
	assert.False(t, interp.LLMUsed)
}

func TestInterpreter_LLMLimitExceeded(t *testing.T) {
	llm := &stubLLM{err: ErrLLMLimitExceeded}
	si := &StepInterpreter{LLM: llm}
	snap := makeSnap(textField("f0", "Cover Letter"))
	interp, err := si.InterpretStep(context.Background(), snap, basicProfile())
	require.ErrorIs(t, err, ErrLLMLimitExceeded)
	assert.Empty(t, interp.Fields)
}

func TestInterpreter_LLMWrappedError_Preserved(t *testing.T) {
	llm := &stubLLM{err: errors.New("connection reset")}
	si := &StepInterpreter{LLM: llm}
	snap := makeSnap(textField("f0", "Cover Letter"))
	interp, err := si.InterpretStep(context.Background(), snap, basicProfile())
	require.ErrorIs(t, err, llm.err)
	assert.Empty(t, interp.Fields)
}

// ── validation ────────────────────────────────────────────────────────────────

func TestInterpreter_LLMInvalidAction_Pending(t *testing.T) {
	llm := &stubLLM{proposals: []LLMFieldProposal{
		{Ref: "f0", Action: "delete", Value: "oops"},
	}}
	si := &StepInterpreter{LLM: llm}
	snap := makeSnap(textField("f0", "Cover Letter"))
	interp, err := si.InterpretStep(context.Background(), snap, basicProfile())
	require.NoError(t, err)
	r := resFor(t, interp, "f0")
	assert.True(t, r.Pending)
	assert.Equal(t, PendingMalformedOutput, r.Reason)
}

func TestInterpreter_LLMBadOptionForSelect_Pending(t *testing.T) {
	llm := &stubLLM{proposals: []LLMFieldProposal{
		{Ref: "f0", Action: "fill", IntentType: FieldIntentProfile, BindingKey: fixtureBinding("Purple"), Value: "Purple"},
	}}
	si := &StepInterpreter{LLM: llm}
	snap := makeSnap(selectField("f0", "Preferred Shift", "Morning", "Afternoon", "Night"))
	snap.Fields[0].Required = true
	interp, err := si.InterpretStep(context.Background(), snap, basicProfile())
	require.NoError(t, err)
	r := resFor(t, interp, "f0")
	assert.True(t, r.Pending)
	assert.Equal(t, PendingInvalidOption, r.Reason)
}

func TestInterpreter_LLMValidOptionForSelect(t *testing.T) {
	llm := &stubLLM{proposals: []LLMFieldProposal{
		{Ref: "f0", Action: "fill", IntentType: FieldIntentProfile, BindingKey: fixtureBinding("Morning"), Value: "Morning"},
	}}
	si := &StepInterpreter{LLM: llm}
	snap := makeSnap(selectField("f0", "Preferred Shift", "Morning", "Afternoon", "Night"))
	snap.Fields[0].Required = true
	interp, err := si.InterpretStep(context.Background(), snap, basicProfile())
	require.NoError(t, err)
	r := resFor(t, interp, "f0")
	assert.False(t, r.Pending)
	assert.Equal(t, "Morning", r.Value)
}

func TestInterpreter_LLMOptionCaseInsensitiveMatch(t *testing.T) {
	// LLM returns "morning" (lowercase), field has "Morning"
	llm := &stubLLM{proposals: []LLMFieldProposal{
		{Ref: "f0", Action: "fill", IntentType: FieldIntentProfile, BindingKey: fixtureBinding("morning"), Value: "morning"},
	}}
	si := &StepInterpreter{LLM: llm}
	snap := makeSnap(selectField("f0", "Preferred Shift", "Morning", "Afternoon"))
	interp, err := si.InterpretStep(context.Background(), snap, basicProfile())
	require.NoError(t, err)
	r := resFor(t, interp, "f0")
	assert.False(t, r.Pending, "case-insensitive match should succeed")
}

func TestInterpreter_LLMMissingRef_Pending(t *testing.T) {
	// LLM returns a proposal for f1 but we asked for f0 — f0 becomes malformed.
	llm := &stubLLM{proposals: []LLMFieldProposal{
		{Ref: "f1", Action: "fill", IntentType: FieldIntentProfile, BindingKey: fixtureBinding("something"), Value: "something"},
	}}
	si := &StepInterpreter{LLM: llm}
	snap := makeSnap(textField("f0", "Cover Letter"))
	interp, err := si.InterpretStep(context.Background(), snap, basicProfile())
	require.NoError(t, err)
	r := resFor(t, interp, "f0")
	assert.True(t, r.Pending)
	assert.Equal(t, PendingMalformedOutput, r.Reason)
}

// ── integration ───────────────────────────────────────────────────────────────

func TestInterpreter_MixedFields_OneFieldPendingPausesStep(t *testing.T) {
	llm := &stubLLM{proposals: []LLMFieldProposal{
		{Ref: "f2", Action: "fill", IntentType: FieldIntentProfile, BindingKey: fixtureBinding("5 years"), Value: "5 years"},
	}}
	si := &StepInterpreter{LLM: llm}
	snap := makeSnap(
		textField("f0", "First Name"),                      // deterministic
		fileField("f1", "Resume"),                          // deterministic (upload)
		textField("f2", "Years of Experience"),             // LLM
		unsupportedField("f3", "Secret validation widget"), // unsupported → pending
	)
	interp, err := si.InterpretStep(context.Background(), snap, basicProfile())
	require.NoError(t, err)
	assert.True(t, interp.Paused, "step must be paused when any field is pending")

	r0 := resFor(t, interp, "f0")
	assert.Equal(t, "Fatima", r0.Value)

	r1 := resFor(t, interp, "f1")
	assert.Equal(t, ActionUpload, r1.Action)

	r2 := resFor(t, interp, "f2")
	assert.Equal(t, SourceLLM, r2.Source)

	r3 := resFor(t, interp, "f3")
	assert.True(t, r3.Pending)
}

func TestInterpreter_AlreadyFilledFieldSkipped(t *testing.T) {
	si := &StepInterpreter{}
	// Build a snapshot; the captureStepSnapshot ignores Filled — we set it manually.
	snap := makeSnap(textField("f0", "First Name"))
	// Mark the field as already filled.
	snap.Fields[0].Filled = true

	interp, err := si.InterpretStep(context.Background(), snap, basicProfile())
	require.NoError(t, err)
	// No resolutions — already-filled field is skipped.
	assert.Empty(t, interp.Fields)
}

func TestInterpreter_AllResolved_NoPause(t *testing.T) {
	si := &StepInterpreter{}
	snap := makeSnap(
		textField("f0", "First Name"),
		textField("f1", "Last Name"),
		textField("f2", "Email Address"),
	)
	interp, err := si.InterpretStep(context.Background(), snap, basicProfile())
	require.NoError(t, err)
	assert.False(t, interp.Paused)
	assert.Equal(t, 3, len(interp.Fields))
}

// ── pendingReasonFromErr ──────────────────────────────────────────────────────

func TestPendingReasonFromErr_LimitExceeded(t *testing.T) {
	assert.Equal(t, PendingLimitExceeded, pendingReasonFromErr(ErrLLMLimitExceeded))
}

func TestPendingReasonFromErr_Unavailable(t *testing.T) {
	assert.Equal(t, PendingLLMUnavailable, pendingReasonFromErr(ErrLLMUnavailable))
}

func TestPendingReasonFromErr_WrappedLimit(t *testing.T) {
	wrapped := errors.New("some wrapper: " + ErrLLMLimitExceeded.Error())
	// wrapped is NOT %w-wrapped so it won't match errors.Is; confirms behavior.
	assert.Equal(t, PendingLLMUnavailable, pendingReasonFromErr(wrapped))
}

func TestPendingReasonFromErr_Unknown(t *testing.T) {
	assert.Equal(t, PendingLLMUnavailable, pendingReasonFromErr(errors.New("network hiccup")))
}

// ── matchesAny / containsOptionIgnoreCase ────────────────────────────────────

func TestMatchesAny_HitsSubstring(t *testing.T) {
	assert.True(t, matchesAny("your first name here", "first name"))
}

func TestMatchesAny_Miss(t *testing.T) {
	assert.False(t, matchesAny("years of experience", "first name", "surname"))
}

func TestContainsOptionIgnoreCase_Hit(t *testing.T) {
	assert.True(t, containsOptionIgnoreCase([]string{"Yes", "No"}, "yes"))
	assert.True(t, containsOptionIgnoreCase([]string{"Yes", "No"}, "YES"))
}

func TestContainsOptionIgnoreCase_Miss(t *testing.T) {
	assert.False(t, containsOptionIgnoreCase([]string{"Yes", "No"}, "Maybe"))
}

// ── profileValueForLabel ──────────────────────────────────────────────────────

func TestProfileValueForLabel_NilProfile(t *testing.T) {
	assert.Equal(t, "", profileValueForLabel("first name", nil))
}

func TestProfileValueForLabel_KnownLabels(t *testing.T) {
	p := basicProfile()
	cases := []struct {
		label string
		want  string
	}{
		{"first name", "Fatima"},
		{"given name", "Fatima"},
		{"last name", "Malik"},
		{"email", "fatima@example.com"},
		{"mobile", "+61400000001"},
		{"city", "Sydney"},
		{"country", "Australia"},
		{"notice", "2 weeks"},
		{"salary", "90000"},
	}
	for _, tc := range cases {
		t.Run(tc.label, func(t *testing.T) {
			got := profileValueForLabel(strings.ToLower(tc.label), p)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestProfileValueForLabel_Unknown(t *testing.T) {
	assert.Equal(t, "", profileValueForLabel("years of experience", basicProfile()))
}

// These are explicit candidate-approved facts for synthetic fixtures. The LLM
// returns only a key into this profile; no model-generated value is replayed.
func fixtureFormAnswers() map[string]string {
	answers := map[string]string{"experience_years": "7", "drivers_licence": "No", "current_title": "Registered Nurse", "earliest_start": "immediately", "software_years": "5", "medical_years": "3", "ten_years": "10", "five_years": "5", "education": "Bachelor's degree", "portfolio": "https://portfolio.example.com"}
	for _, value := range []string{"Engineer", "Manager", "Morning", "morning", "Purple", "Absolutely", "5 years", "5", "Yes", "No", "10", "3", "immediately", "something", "Healthcare"} {
		answers["test_"+hex.EncodeToString([]byte(value))] = value
	}
	return answers
}
func fixtureBinding(value string) string {
	return "application_defaults.form_answers.test_" + hex.EncodeToString([]byte(value))
}
