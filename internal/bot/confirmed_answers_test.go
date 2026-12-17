package bot

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/applicationanswers"
	"github.com/user/jobifai/internal/applicationinput"
	"github.com/user/jobifai/internal/browser"
	"github.com/user/jobifai/internal/config"
	"github.com/user/jobifai/internal/domain"
)

func confirmedFixtureProfile() *domain.ResumeProfile {
	p := basicProfile()
	p.ConfirmedAnswers = []domain.ConfirmedApplicationAnswer{{ID: "confirmed", ReviewID: "review", Revision: 1, Status: "active", Original: domain.ConfirmedAnswerOriginal{Question: "Do you consent to government-issued ID and facial verification?", Answer: "Yes, I consent"}, Meaning: domain.AnswerMeaning{Kind: "verification_consent", Statement: "I allow government-issued ID and facial biometric checks for hiring identity verification.", Decision: "allow", Methods: []string{"identity_document", "facial_biometrics"}, Conditions: "Hiring identity verification only."}, Scope: domain.AnswerReuseScope{Level: "equivalent"}}}
	return p
}

func confirmedProposal(value string) string {
	raw, _ := json.Marshal([]LLMFieldProposal{{Ref: "f0", Action: "fill", IntentType: FieldIntentLLM, Value: value, Evidence: []ProfileEvidence{{Path: "/confirmed_answers/0/meaning/statement", Quote: confirmedFixtureProfile().ConfirmedAnswers[0].Meaning.Statement}}}})
	return string(raw)
}

func TestConfirmedMeaningConsentParaphrasesTypesColdWarmAndNegation(t *testing.T) {
	for _, tc := range []struct {
		kind            SnapFieldType
		question, value string
		options         []string
	}{
		{SnapTypeRadio, "Do you consent to government-issued ID and biometric verification for hiring?", "I agree", []string{"I agree", "I decline"}},
		{SnapTypeSelect, "Do you refuse government-issued ID and facial verification for hiring?", "No", []string{"Yes", "No"}},
		{SnapTypeTextarea, "Are you willing to provide a government-issued ID and selfie for hiring identity verification?", "I consent to these hiring identity checks.", nil},
		{SnapTypeCheckbox, "Do you consent to government-issued ID and facial biometric hiring verification?", "I consent", []string{"I consent"}},
	} {
		t.Run(string(tc.kind), func(t *testing.T) {
			p := confirmedFixtureProfile()
			snap := makeSnap(SnapField{Ref: "f0", Type: tc.kind, Label: tc.question, Options: tc.options, Required: true})
			snap.EmployerKey = "Employer"
			server := newGroundedCountingServer(t, func(body []byte) string {
				require.Contains(t, string(body), "confirmed_answers")
				require.Contains(t, string(body), "Hiring identity verification only.")
				return confirmedProposal(tc.value)
			})
			store := &DBMappingStore{DB: openMappingDB(t), UserID: "candidate"}
			cold, err := (&StepInterpreter{Mapping: store, LLM: NewLLMFormInterpreter(server.newClient(t))}).InterpretStep(context.Background(), snap, p)
			require.NoError(t, err)
			require.False(t, cold.Paused, "%+v", cold.Fields)
			require.Equal(t, tc.value, cold.Fields[0].Value)
			require.Equal(t, int32(2), server.requests.Load())
			writeVerifiedFilledStep(context.Background(), store, snap, cold, StepExecResult{FilledRefs: []string{"f0"}})
			warm, err := (&StepInterpreter{Mapping: store}).InterpretStep(context.Background(), snap, p)
			require.NoError(t, err)
			require.False(t, warm.Paused)
			require.Equal(t, SourceMapping, warm.Fields[0].Source)
			p.ConfirmedAnswers[0].Revision++
			p.ConfirmedAnswers[0].Meaning.Decision = "decline"
			p.ConfirmedAnswers[0].Meaning.Statement = "I decline these checks."
			stale, err := (&StepInterpreter{Mapping: store}).InterpretStep(context.Background(), snap, p)
			require.NoError(t, err)
			require.True(t, stale.Paused)
			require.NotEqual(t, SourceMapping, stale.Fields[0].Source)
			require.Equal(t, int32(2), server.requests.Load())
		})
	}
}

func TestConfirmedMeaningNonConsentFactsRespectCurrentUnitsScopeAndConstraints(t *testing.T) {
	for _, tc := range []struct {
		name, question, statement, value string
		kind                             SnapFieldType
		options                          []string
		reject                           bool
	}{
		{"notice", "When are you available to start?", "My notice period is two weeks.", "Two weeks", SnapTypeSelect, []string{"Immediately", "Two weeks"}, false},
		{"pay", "What annual base salary do you expect in AUD?", "My salary expectation is AUD 120000 per year as base salary, excluding superannuation.", "120000", SnapTypeNumber, nil, false},
		{"changed units", "What monthly salary do you expect in EUR?", "My salary expectation is AUD 120000 per year as base salary, excluding superannuation.", "120000", SnapTypeNumber, nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := basicProfile()
			p.ApplicationDefaults = domain.ApplicationDefaults{}
			p.ConfirmedAnswers = []domain.ConfirmedApplicationAnswer{{ID: "fact", Revision: 1, Status: "active", Meaning: domain.AnswerMeaning{Kind: "fact", Statement: tc.statement}, Scope: domain.AnswerReuseScope{Level: "equivalent"}}}
			snap := makeSnap(SnapField{Ref: "f0", Label: tc.question, Type: tc.kind, Options: tc.options, Required: true})
			server := newCountingServer(t, func(body []byte) string {
				if strings.Contains(string(body), "VERIFY_GROUNDED_FORM_ANSWERS_V1") {
					return fixtureGroundedVerdicts(body, !tc.reject)
				}
				raw, _ := json.Marshal([]LLMFieldProposal{{Ref: "f0", Action: "fill", IntentType: FieldIntentLLM, Value: tc.value, Evidence: []ProfileEvidence{{Path: "/confirmed_answers/0/meaning/statement", Quote: tc.statement}}}})
				return string(raw)
			})
			result, err := (&StepInterpreter{LLM: NewLLMFormInterpreter(server.newClient(t))}).InterpretStep(context.Background(), snap, p)
			require.NoError(t, err)
			require.Equal(t, tc.reject, result.Paused, "%+v", result.Fields)
			if !tc.reject {
				require.Equal(t, tc.value, result.Fields[0].Value)
				require.Equal(t, int32(2), server.requests.Load())
			}
		})
	}
}

func TestConfirmedMeaningQuickConfirmationReusesOnlyOriginalConsentScope(t *testing.T) {
	ctx := context.Background()
	db := openMappingDB(t)
	_, err := db.Exec("INSERT INTO users(id,email,password_hash) VALUES('candidate','scope@fixture.test','fixture')")
	require.NoError(t, err)
	cfg := config.NewStore(db)
	p := basicProfile()
	require.NoError(t, cfg.Set("candidate", "resume_profile", p))
	svc := applicationanswers.NewService(db, cfg)
	svc.ConfirmMapping = ConfirmFormMappingTx
	f := SnapField{Ref: "f0", Label: "Do you consent to government-issued ID verification?", JobID: "original-job", Type: SnapTypeSelect, Options: []string{"Yes, I consent", "No, I do not consent"}, Required: true}
	snap := makeSnap(f)
	snap.EmployerKey = "Employer"
	store := &DBMappingStore{DB: db, UserID: "candidate"}
	require.NoError(t, store.RecordProposals(ctx, snap, StepInterpretation{Fields: []FieldResolution{{Ref: "f0", Source: SourceReview, Pending: true}}}))
	var mappingID string
	require.NoError(t, db.QueryRow("SELECT id FROM form_field_mappings WHERE user_id='candidate'").Scan(&mappingID))
	e := reviewEncounterIdentity(nil, snap, f, p, true)
	e.ID = "original"
	e.Status = "required"
	e.MappingID = mappingID
	e.JobID = f.JobID
	id, err := svc.RecordEncounter(ctx, "candidate", e)
	require.NoError(t, err)
	_, err = svc.Confirm(ctx, "candidate", id, domain.ApplicationAnswerConfirmation{Answer: "Yes, I consent", Revision: 1})
	require.NoError(t, err)
	require.NoError(t, cfg.Get("candidate", "resume_profile", p))
	p.ConfirmedAnswers, err = svc.LoadConfirmedAnswers(ctx, "candidate")
	require.NoError(t, err)
	original, err := (&StepInterpreter{Mapping: store}).InterpretStep(ctx, snap, p)
	require.NoError(t, err)
	require.False(t, original.Paused)
	require.Equal(t, "Yes, I consent", original.Fields[0].Value)
	snap.Fields[0].JobID = "other-job"
	different, err := (&StepInterpreter{Mapping: store}).InterpretStep(ctx, snap, p)
	require.NoError(t, err)
	require.True(t, different.Paused)
	p.ConfirmedAnswers[0].Scope.Level = "equivalent"
	snap.Fields[0].JobID = "original-job"
	// The same exact question at the same employer and vacancy is the
	// candidate's own decision, whatever reuse scope was chosen later.
	sameQuestion, err := (&StepInterpreter{Mapping: store}).InterpretStep(ctx, snap, p)
	require.NoError(t, err)
	require.False(t, sameQuestion.Paused)
	require.Equal(t, "Yes, I consent", sameQuestion.Fields[0].Value)
	// A broad fact scope cannot promote an old consent string into a policy
	// for another employer.
	snap.EmployerKey = "Other employer"
	broadFact, err := (&StepInterpreter{Mapping: store}).InterpretStep(ctx, snap, p)
	require.NoError(t, err)
	require.True(t, broadFact.Paused)
	p.ConfirmedAnswers[0].Meaning = domain.AnswerMeaning{Kind: "verification_consent", Statement: "I allow government-issued ID for hiring verification.", Decision: "allow", Methods: []string{"identity_document"}}
	server := newGroundedCountingServer(t, func([]byte) string {
		raw, _ := json.Marshal([]LLMFieldProposal{{Ref: "f0", Action: "fill", IntentType: FieldIntentLLM, Value: "Yes, I consent", Evidence: []ProfileEvidence{{Path: "/confirmed_answers/0/meaning/statement", Quote: p.ConfirmedAnswers[0].Meaning.Statement}}}})
		return string(raw)
	})
	verified, err := (&StepInterpreter{Mapping: store, LLM: NewLLMFormInterpreter(server.newClient(t))}).InterpretStep(ctx, snap, p)
	require.NoError(t, err)
	require.False(t, verified.Paused)
	require.Equal(t, ProvenanceVerifiedByModel, verified.Fields[0].Provenance)
	require.Equal(t, int32(2), server.requests.Load())
}

func TestConfirmedMeaningUsesAreRecordedWithoutAnotherConfirmation(t *testing.T) {
	ctx := context.Background()
	db := openMappingDB(t)
	_, err := db.Exec("INSERT INTO users(id,email,password_hash) VALUES('candidate','history@fixture.test','fixture')")
	require.NoError(t, err)
	cfg := config.NewStore(db)
	p := basicProfile()
	require.NoError(t, cfg.Set("candidate", "resume_profile", p))
	svc := applicationanswers.NewService(db, cfg)
	original := SnapField{Ref: "f0", Label: "Do you consent to government-issued ID and facial verification?", Type: SnapTypeSelect, Options: []string{"Yes, I consent", "No, I do not consent"}, Required: true}
	snap := makeSnap(original)
	snap.EmployerKey = "Original employer"
	e := reviewEncounterIdentity(nil, snap, original, p, true)
	e.ID = "original-confirmation"
	e.Status = "required"
	id, err := svc.RecordEncounter(ctx, "candidate", e)
	require.NoError(t, err)
	_, err = svc.Confirm(ctx, "candidate", id, domain.ApplicationAnswerConfirmation{Answer: "Yes, I consent", Revision: 1, Reuse: &domain.AnswerMeaningConfirmation{Scope: "equivalent", Meaning: confirmedFixtureProfile().ConfirmedAnswers[0].Meaning}})
	require.NoError(t, err)
	p.ConfirmedAnswers, err = svc.LoadConfirmedAnswers(ctx, "candidate")
	require.NoError(t, err)
	snap = makeSnap(SnapField{Ref: "f0", Label: "Do you consent to government-issued ID and biometric verification for hiring?", Type: SnapTypeRadio, Options: []string{"I agree", "I decline"}, Required: true})
	snap.EmployerKey = "New employer"
	server := newGroundedCountingServer(t, func([]byte) string { return confirmedProposal("I agree") })
	store := &DBMappingStore{DB: db, UserID: "candidate"}
	b := New(Config{DB: db, Profile: p, UserID: "candidate", ApplicationAnswers: svc, AdaptiveMapping: store})
	cold, err := (&StepInterpreter{Mapping: store, LLM: NewLLMFormInterpreter(server.newClient(t))}).InterpretStep(ctx, snap, p)
	require.NoError(t, err)
	require.False(t, cold.Paused)
	recordUse := func(interp StepInterpretation) {
		lazy := &lazyDocGen{b: b}
		ids, err := b.prepareAnswerReviews(ctx, lazy, snap, interp, p)
		require.NoError(t, err)
		require.Len(t, ids, 1)
		require.NoError(t, b.answerFillRecorder(ids)(ctx, snap.Fields[0], interp.Fields[0]))
		writeVerifiedFilledStep(ctx, store, snap, interp, StepExecResult{FilledRefs: []string{"f0"}})
	}
	recordUse(cold)
	warm, err := (&StepInterpreter{Mapping: store}).InterpretStep(ctx, snap, p)
	require.NoError(t, err)
	require.False(t, warm.Paused)
	recordUse(warm)
	active, err := svc.ListReviews(ctx, "candidate", "", "active", 20)
	require.NoError(t, err)
	require.Zero(t, active.UnresolvedCount)
	history, err := svc.ListReviews(ctx, "candidate", "", "history", 20)
	require.NoError(t, err)
	require.Len(t, history.Items, 2)
	for _, item := range history.Items {
		if item.Source != "confirmed_information" {
			continue
		}
		detail, err := svc.GetReview(ctx, "candidate", item.ID)
		require.NoError(t, err)
		require.Len(t, detail.Encounters, 2)
		for _, encounter := range detail.Encounters {
			require.Equal(t, "I agree", encounter.AnswerUsed)
			require.Equal(t, "filled", encounter.UseStatus)
		}
	}
	require.Equal(t, int32(2), server.requests.Load(), "warm recorded use needs no provider request")
	// Legacy shares the same confirmed evidence, verification and use recorder.
	b.cfg.Platform = domain.PlatformSeek
	b.cfg.AdaptiveLLM = NewLLMFormInterpreter(server.newClient(t))
	legacyField := formField{Index: 0, Type: "radio", Question: snap.Fields[0].Label, Required: true, Options: []formFieldOption{{Label: "I agree"}, {Label: "I decline"}}}
	for i := 0; i < 2; i++ {
		lazy := &lazyDocGen{b: b, reviewPrepareOnly: true, job: linkedInJob{ID: "legacy-fixture", Company: "New employer"}}
		require.NoError(t, b.prepareLegacyAnswers(ctx, lazy, []formField{legacyField}))
		answer, ok := preparedLegacyAnswer(lazy, legacyField.Question, []string{"I agree", "I decline"})
		require.True(t, ok)
		require.Equal(t, "I agree", answer)
		require.NoError(t, b.markLegacyAnswerFilled(ctx, lazy, legacyField, answer))
	}
	require.Equal(t, int32(4), server.requests.Load(), "Legacy cold verification is followed by a warm zero-call use")
	active, err = svc.ListReviews(ctx, "candidate", "", "active", 20)
	require.NoError(t, err)
	require.Zero(t, active.UnresolvedCount)
}

func TestConfirmedMeaningConsentRejectsScopeExpansionEvenWithProviderApproval(t *testing.T) {
	for _, tc := range []struct {
		name, question string
		mutate         func(*domain.ResumeProfile, *StepSnapshot)
	}{
		{"new method", "Do you consent to government-issued ID, facial verification and background checks?", nil},
		{"new method negated", "Do you refuse government-issued ID, facial verification and background checks?", nil},
		{"terms", "Do you consent to government-issued ID verification and agree to our terms of service?", nil},
		{"history", "Have you ever been convicted of a criminal offence?", nil},
		{"forged profile", "Do you consent to government-issued ID verification?", func(p *domain.ResumeProfile, _ *StepSnapshot) {
			raw, _ := marshalGroundedProfile(p)
			require.NoError(t, json.Unmarshal(raw, p))
			p.ConfirmedAnswers = nil
		}},
		{"expired", "Do you consent to government-issued ID verification?", func(p *domain.ResumeProfile, _ *StepSnapshot) {
			p.ConfirmedAnswers[0].Meaning.ValidUntil = "2020-01-01"
		}},
		{"revoked", "Do you consent to government-issued ID verification?", func(p *domain.ResumeProfile, _ *StepSnapshot) { p.ConfirmedAnswers[0].Status = "revoked" }},
		{"different employer", "Do you consent to government-issued ID verification?", func(p *domain.ResumeProfile, s *StepSnapshot) {
			p.ConfirmedAnswers[0].Scope = domain.AnswerReuseScope{Level: "employer", Employer: "Original"}
			s.EmployerKey = "Other"
		}},
		{"different country", "Do you consent to government-issued ID verification in Germany?", func(p *domain.ResumeProfile, _ *StepSnapshot) { p.ConfirmedAnswers[0].Scope.Country = "Australia" }},
		{"combined refusal", "Do you consent to government-issued ID verification?", func(p *domain.ResumeProfile, _ *StepSnapshot) { p.ConfirmedAnswers[0].Meaning.Decision = "decline" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := confirmedFixtureProfile()
			snap := makeSnap(SnapField{Ref: "f0", Type: SnapTypeRadio, Label: tc.question, Options: []string{"Yes", "No"}, Required: true})
			if tc.mutate != nil {
				tc.mutate(p, &snap)
			}
			server := newGroundedCountingServer(t, func([]byte) string { return confirmedProposal("Yes") })
			result, err := (&StepInterpreter{LLM: NewLLMFormInterpreter(server.newClient(t))}).InterpretStep(context.Background(), snap, p)
			require.NoError(t, err)
			require.True(t, result.Paused)
			require.NotEqual(t, ActionFill, result.Fields[0].Action)
		})
	}
}

func TestConfirmedMeaningIndependentVerifierRejectsChangedPurpose(t *testing.T) {
	p := confirmedFixtureProfile()
	snap := makeSnap(SnapField{Ref: "f0", Label: "Do you consent to government-issued ID verification for identity research?", Type: SnapTypeRadio, Options: []string{"Yes", "No"}, Required: true})
	server := newCountingServer(t, func(body []byte) string {
		if strings.Contains(string(body), "VERIFY_GROUNDED_FORM_ANSWERS_V1") {
			require.Contains(t, string(body), "Hiring identity verification only.")
			require.Contains(t, string(body), "purpose")
			return fixtureGroundedVerdicts(body, false)
		}
		return confirmedProposal("Yes")
	})
	result, err := (&StepInterpreter{LLM: NewLLMFormInterpreter(server.newClient(t))}).InterpretStep(context.Background(), snap, p)
	require.NoError(t, err)
	require.True(t, result.Paused)
	require.NotEqual(t, ActionFill, result.Fields[0].Action)
	require.Equal(t, int32(2), server.requests.Load())
}

func TestConfirmedMeaningManagerReloadStopsStaleUsesAndMissingSuppression(t *testing.T) {
	ctx := context.Background()
	db := openMappingDB(t)
	_, err := db.Exec("INSERT INTO users(id,email,password_hash) VALUES('candidate','candidate@fixture.test','fixture'),('other','other@fixture.test','fixture')")
	require.NoError(t, err)
	cfg := config.NewStore(db)
	p := basicProfile()
	require.NoError(t, cfg.Set("candidate", "resume_profile", p))
	svc := applicationanswers.NewService(db, cfg)
	snap := makeSnap(SnapField{Ref: "f0", Label: "Preferred weekly hours?", Type: SnapTypeText, Required: true})
	snap.EmployerKey = "Employer"
	b := New(Config{Profile: p, UserID: "candidate", ApplicationAnswers: svc})
	e := reviewEncounterIdentity(nil, snap, snap.Fields[0], p, true)
	e.ID = "missing"
	e.Status = "required"
	e.Reason = domain.ApplicationAnswerMissingFactReason
	id, err := svc.RecordEncounter(ctx, "candidate", e)
	require.NoError(t, err)
	known, err := svc.KnownMissing(ctx, "candidate", e)
	require.NoError(t, err)
	require.True(t, known)
	_, err = svc.Confirm(ctx, "candidate", id, domain.ApplicationAnswerConfirmation{Answer: "40", Revision: 1, Reuse: &domain.AnswerMeaningConfirmation{Scope: "equivalent", Meaning: domain.AnswerMeaning{Kind: "fact", Statement: "I prefer a 40-hour work week."}}})
	require.NoError(t, err)
	secrets := config.NewSecretsStore(db, "fixture")
	m := NewManager(ctx, db, cfg, secrets, browser.NewSessionStore(db, secrets), nil, nil, nil, nil, "")
	m.SetApplicationAnswers(svc)
	worker, _, err := m.setupBot("candidate", domain.PlatformSeek, "")
	require.NoError(t, err)
	current := worker.currentProfile()
	require.Len(t, current.ConfirmedAnswers, 1)
	foreign := m.enrichConfirmedProfile("other", p)
	require.Empty(t, foreign.ConfirmedAnswers)
	require.Equal(t, profileDigest(p), profileDigest(current), "profile review revision excludes runtime authority")
	require.NotEqual(t, answerEvidenceDigest(p), answerEvidenceDigest(current))
	lazy := &lazyDocGen{b: worker, answerProfileDigest: answerEvidenceDigest(current)}
	require.NoError(t, worker.ensureAnswerFactsCurrent(lazy))
	a := current.ConfirmedAnswers[0]
	_, err = svc.UpdateConfirmedAnswer(ctx, "candidate", a.ID, domain.ConfirmedAnswerUpdate{Revision: 1, Revoke: true})
	require.NoError(t, err)
	require.Error(t, worker.ensureAnswerFactsCurrent(lazy))
	require.Empty(t, worker.currentProfile().ConfirmedAnswers)
	// An unrelated current confirmation changes the suppression evidence, even
	// when it does not add a literal profile answer.
	changed := *p
	changed.ConfirmedAnswers = current.ConfirmedAnswers
	next := reviewEncounterIdentity(nil, snap, snap.Fields[0], &changed, true)
	require.NotEmpty(t, next.ConfirmedRevision)
	known, err = svc.KnownMissing(ctx, "candidate", next)
	require.NoError(t, err)
	require.False(t, known)
	_ = b
}

func TestConfirmedMeaningFreshNativeControlFillRecordsActualValue(t *testing.T) {
	for _, platform := range []string{"seek", "linkedin"} {
		t.Run(platform, func(t *testing.T) {
			ctx := context.Background()
			p := confirmedFixtureProfile()
			page := adaptiveControlTestPage(t, `<html><body><form data-testid="quick-apply-form"><label for="consent">Do you consent to government-issued ID and facial verification for hiring?</label><select id="consent" required><option value="">Choose</option><option value="opaque-allow">I agree</option><option value="opaque-decline">I decline</option></select></form></body></html>`)
			b := newTestBot(t)
			b.cfg.Profile = p
			fields, _, err := b.scanAdaptiveStep(ctx, page)
			require.NoError(t, err)
			snap := captureStepSnapshot(fields, nil, platform, 0, "")
			snap.EmployerKey = "Fixture"
			require.Len(t, snap.Fields, 1)
			server := newGroundedCountingServer(t, func([]byte) string { return confirmedProposal("I agree") })
			store := &DBMappingStore{DB: openMappingDB(t), UserID: "candidate"}
			interp, err := (&StepInterpreter{LLM: NewLLMFormInterpreter(server.newClient(t)), Mapping: store}).InterpretStep(ctx, snap, p)
			require.NoError(t, err)
			require.False(t, interp.Paused, fmt.Sprintf("%+v", interp.Fields))
			filled := fillAdaptiveControl(ctx, page, snap.Fields[0], interp.Fields[0].Value, p)
			require.NoError(t, filled.Err)
			require.True(t, filled.Filled)
			value, err := page.Eval(`()=>document.getElementById('consent').value`)
			require.NoError(t, err)
			require.Equal(t, "opaque-allow", value.Value.String())
			writeVerifiedFilledStep(ctx, store, snap, interp, StepExecResult{FilledRefs: []string{"f0"}})
			warm, err := (&StepInterpreter{Mapping: store}).InterpretStep(ctx, snap, p)
			require.NoError(t, err)
			require.False(t, warm.Paused)
			require.Equal(t, SourceMapping, warm.Fields[0].Source)
			_, err = page.Eval(`()=>document.querySelector('option[value="opaque-allow"]').value='replaced'`)
			require.NoError(t, err)
			stale := fillAdaptiveControl(ctx, page, snap.Fields[0], "I agree", p)
			require.Error(t, stale.Err)
			require.False(t, stale.Filled)
		})
	}
}

func TestApplicationOnlyAnswerIsLiteralAndJobBound(t *testing.T) {
	for _, label := range []string{"Do you agree to our privacy policy?", "I certify the information is accurate", "Do you decline a reference check?", "Do you consent to a reference check?"} {
		t.Run(label, func(t *testing.T) {
			f := SnapField{Ref: "f0", Label: label, Type: SnapTypeRadio, Options: []string{"Yes", "No"}, Required: true, JobID: "j1"}
			snap := makeSnap(f)
			snap.EmployerKey = "Acme"
			p := basicProfile()
			db := openMappingDB(t)
			_, err := db.Exec("INSERT INTO users(id,email,password_hash) VALUES('candidate','literal@fixture.test','fixture')")
			require.NoError(t, err)
			cfg := config.NewStore(db)
			require.NoError(t, cfg.Set("candidate", "resume_profile", p))
			svc := applicationanswers.NewService(db, cfg)
			coord := applicationinput.NewCoordinator(&applicationinput.Store{DB: db}, svc, cfg)
			e := reviewEncounterIdentity(nil, snap, f, p, true)
			e.ID, e.Status, e.JobID, e.Reason = "original", "required", f.JobID, domain.ApplicationAnswerPermissionReason
			reviewID, err := svc.RecordEncounter(t.Context(), "candidate", e)
			require.NoError(t, err)
			item := applicationinput.Item{ReviewID: reviewID, Kind: domain.ApplicationInputPermission, Question: label, Field: e.Field, Platform: snap.Platform, EmployerScope: snap.EmployerKey}
			for _, jobID := range []string{"j1", "j2"} {
				job := applicationinput.JobRef{JobID: jobID, Platform: snap.Platform, Employer: "Acme", Source: domain.ApplicationInputSourceBot}
				_, err = coord.Await(t.Context(), applicationinput.WaitRequest{UserID: "candidate", Job: job, Items: []applicationinput.Item{item}})
				require.NoError(t, err)
			}
			requests, err := coord.List(t.Context(), "candidate")
			require.NoError(t, err)
			require.Len(t, requests, 1)
			_, err = coord.Answer(t.Context(), "candidate", requests[0].ID, applicationinput.AnswerRequest{Answer: "No", Revision: requests[0].Revision})
			require.NoError(t, err)
			p.ConfirmedAnswers, err = svc.LoadConfirmedAnswers(t.Context(), "candidate")
			require.NoError(t, err)
			require.Len(t, p.ConfirmedAnswers, 1)
			raw, err := marshalGroundedProfile(p)
			require.NoError(t, err)
			require.NotContains(t, string(raw), label)
			for _, id := range []string{"j1", "j2"} {
				snap.Fields[0].JobID = id
				result, err := (&StepInterpreter{}).InterpretStep(t.Context(), snap, p)
				require.NoError(t, err)
				require.Len(t, result.Fields, 1)
				require.False(t, result.Paused)
				require.Equal(t, "No", result.Fields[0].Value)
				require.Equal(t, p.ConfirmedAnswers[0].ID, result.Fields[0].confirmedID)
			}
			retry := snap
			retry.listingAliases = []listingAlias{{JobID: "j1", EmployerKey: "Acme"}}
			retried := f
			retried.JobID = "new-id"
			_, ok := priorExactConfirmation(p, retry, retried)
			require.True(t, ok)
			retried.OptionValues = []string{"different", "values"}
			_, ok = priorExactConfirmation(p, retry, retried)
			require.False(t, ok)
			for _, change := range []func(*SnapField){
				func(v *SnapField) { v.JobID = "j3" },
				func(v *SnapField) { v.JobID = "" },
				func(v *SnapField) { v.HelpText = "new terms" },
				func(v *SnapField) { v.Options = []string{"Yes", "Maybe"} },
				func(v *SnapField) { v.ValidationErr = "rejected" },
			} {
				other := f
				change(&other)
				_, ok := priorExactConfirmation(p, snap, other)
				require.False(t, ok)
			}
			snap.EmployerKey = "Other"
			_, ok = priorExactConfirmation(p, snap, f)
			require.False(t, ok)
		})
	}
}

func TestStandingPermissionReplayAndRevocation(t *testing.T) {
	for _, tc := range []struct{ question, method, kind, terms string }{
		{"Do you consent to a background check?", "background_check", "verification_consent", ""},
		{"Do you agree to our privacy policy?", domain.PrivacyMethod, "privacy_consent", domain.RecruitmentTerms},
	} {
		t.Run(tc.method, func(t *testing.T) {
			f := SnapField{Ref: "f0", Label: tc.question, HelpText: tc.terms, Type: SnapTypeSelect, Options: []string{"No", "Yes"}, Required: true}
			snap := makeSnap(f)
			snap.EmployerKey = "Other"
			p := basicProfile()
			a := domain.ConfirmedApplicationAnswer{ID: "rule", Revision: 1, Status: "active", Scope: domain.AnswerReuseScope{Level: "equivalent"}, Original: domain.ConfirmedAnswerOriginal{Question: f.Label, Answer: "Yes", Employer: "Acme", Field: &domain.ApplicationAnswerField{Version: 1, Type: "radio", Options: []string{"Yes", "No"}, HelpText: tc.terms}}, Meaning: domain.AnswerMeaning{Kind: tc.kind, PolicyVersion: 1, Methods: []string{tc.method}, Decision: "allow", Statement: "Question: " + f.Label + "\nConfirmed answer: Yes"}}
			p.ConfirmedAnswers = []domain.ConfirmedApplicationAnswer{a}
			model := &stubLLM{}
			si := &StepInterpreter{LLM: model}
			r := interpretOne(t, si, snap, p)
			require.Equal(t, "Yes", r.Value)
			require.NotNil(t, r.permission)
			data, err := marshalGroundedProfile(p)
			require.NoError(t, err)
			require.NotContains(t, string(data), tc.question)
			se := StepExecutor{permissionLoader: func() *domain.ResumeProfile { return p }, permissions: []permissionCheck{{snap, f, *r.permission, r.Value}}}
			require.NoError(t, se.checkPermissions())
			changed := f
			changed.HelpText += " We may use this for marketing."
			r = interpretOne(t, si, makeSnap(changed), p)
			require.True(t, r.Pending)
			require.Empty(t, r.Value)
			if tc.terms != "" {
				changed.HelpText = ""
				require.True(t, interpretOne(t, si, makeSnap(changed), p).Pending)
			}
			p.ConfirmedAnswers = nil
			require.ErrorIs(t, se.checkPermissions(), errAdaptiveQuestionReview)
			require.Zero(t, model.calls)
		})
	}
}

func TestStandingPermissionDoesNotDisplaceUnrelatedLegacyRule(t *testing.T) {
	p := confirmedFixtureProfile()
	p.ConfirmedAnswers[0].Meaning.Methods = []string{"identity_document"}
	p.ConfirmedAnswers = append(p.ConfirmedAnswers, domain.ConfirmedApplicationAnswer{
		ID: "new", Status: "active", Meaning: domain.AnswerMeaning{Kind: "verification_consent", PolicyVersion: 1, Methods: []string{"background_check"}, Decision: "allow"},
	})
	f := SnapField{Ref: "id", Label: "Do you consent to a government-issued ID check?", Type: SnapTypeRadio, Options: []string{"Yes", "No"}, Required: true}
	snap := makeSnap(f)
	snap.EmployerKey = "Other"
	_, handled := standingPermission(p, snap, f)
	require.False(t, handled)
	require.True(t, hasConfirmedDeclaration(p, snap, f))
}
