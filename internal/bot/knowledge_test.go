package bot

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/answerkit"
	"github.com/user/jobifai/internal/applicationanswers"
	"github.com/user/jobifai/internal/config"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/facts"
	"github.com/user/jobifai/internal/knowledge"
	"github.com/user/jobifai/internal/questions"
)

var fixtureUsers = []string{"first", "second", "third"}

func knowledgeFixture(t *testing.T) (*sql.DB, *config.Store, AnswerKnowledge, *questions.Store) {
	t.Helper()
	db := openMappingDB(t)
	for _, user := range fixtureUsers {
		_, err := db.Exec(`INSERT INTO users(id,email,password_hash) VALUES(?,?,?)`, user, user+"@fixture.test", "fixture")
		require.NoError(t, err)
	}
	catalog := &questions.Store{DB: db}
	return db, config.NewStore(db), newAnswerKnowledge(&facts.Store{DB: db}, catalog), catalog
}

// verifyByUsers records the same verified reading for enough distinct users
// to make it usable.
func verifyByUsers(t *testing.T, catalog *questions.Store, shape questions.Shape, req answerkit.Requirement, options []questions.OptionMeaning) {
	t.Helper()
	for _, user := range fixtureUsers[:questions.MinConfirmations] {
		require.NoError(t, catalog.RecordVerified(context.Background(), user, shape, req, options, nil))
	}
}

// The general default disagrees with the vacancy's country on purpose: only
// the per-country row may answer.
func sponsorshipProfile(requiresInAustralia bool) domain.ResumeProfile {
	p := *basicProfile()
	general := !requiresInAustralia
	p.ApplicationDefaults.RequiresSponsorship = &general
	p.ApplicationDefaults.WorkRights = []domain.ApplicationWorkRight{{Country: "Australia", RequiresSponsorship: &requiresInAustralia}}
	return p
}

func countrySponsorship() answerkit.Requirement {
	return answerkit.Requirement{Concept: "sponsorship.current", Kind: "fact", Qualifiers: map[string]string{"country": "@job.country"}}
}

// Wording the deterministic resolver does not handle, so only the catalog or
// the model can interpret it.
func unfamiliarSponsorshipField() SnapField {
	return SnapField{Ref: "f0", Type: SnapTypeRadio, Label: "Would this employment need us to sponsor a work visa for you?", Options: []string{"Yes", "No"}, Required: true, JobLocation: "Sydney, New South Wales, Australia"}
}

func TestKnowledgeAnswersFromTheVacancyCountryRowWithoutModel(t *testing.T) {
	db, cfg, knowledge, catalog := knowledgeFixture(t)
	ctx := context.Background()
	field := unfamiliarSponsorshipField()
	shape, ok := questionShape(field)
	require.True(t, ok)
	verifyByUsers(t, catalog, shape, countrySponsorship(), mustYesNo(t, field.Options))
	for user, requires := range map[string]bool{"first": false, "second": true} {
		p := sponsorshipProfile(requires)
		require.NoError(t, cfg.Set(user, "resume_profile", p))
		model := &stubLLM{}
		si := &StepInterpreter{LLM: model, Knowledge: knowledge, KnowledgeUser: user}
		result, err := si.InterpretStep(ctx, makeSnap(field), &p)
		require.NoError(t, err)
		require.False(t, result.Paused)
		assert.Zero(t, model.calls, "a catalogued meaning answers without a model request")
		require.Len(t, result.Fields, 1)
		assert.Equal(t, SourceFact, result.Fields[0].Source)
		want := "No"
		if requires {
			want = "Yes"
		}
		assert.Equal(t, want, result.Fields[0].Value, "the vacancy country's row wins over the general default")
	}
	store := &DBMappingStore{DB: db, UserID: "first"}
	p := sponsorshipProfile(false)
	result, err := (&StepInterpreter{Knowledge: knowledge, KnowledgeUser: "first"}).InterpretStep(ctx, makeSnap(field), &p)
	require.NoError(t, err)
	require.NoError(t, store.Write(ctx, makeSnap(field), result.Fields))
	var count int
	require.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM form_field_mappings`).Scan(&count))
	assert.Zero(t, count, "fact answers are never copied into the mapping cache")
}

func TestConfirmedPrivateAnswersAreScopedToTheResolvingUser(t *testing.T) {
	db, _, resolver, catalog := knowledgeFixture(t)
	ctx := context.Background()
	field := SnapField{Ref: "f0", Type: SnapTypeText, Label: "What is your notice period?", Required: true}
	shape, ok := questionShape(field)
	require.True(t, ok)
	meaning := questions.Describe(shape.Text, shape.Help)
	require.NotEmpty(t, meaning.Key())
	verifyByUsers(t, catalog, shape, meaning.Requirement, nil)

	for user, answer := range map[string]string{"first": "2 weeks", "second": "8 weeks"} {
		reviewID := user + "-notice-review"
		confirmationID := user + "-notice-confirmation"
		_, err := db.Exec(`INSERT INTO application_answer_reviews(id,user_id,group_key,question,status,profile_revision)
VALUES(?,?,?,?,'required','revision')`, reviewID, user, reviewID, field.Label)
		require.NoError(t, err)

		original := domain.ConfirmedAnswerOriginal{
			Question: field.Label, Answer: answer, FieldSignature: "private-" + user,
			Field: &domain.ApplicationAnswerField{Version: 1, Type: "text"},
		}
		confirmedMeaning := domain.AnswerMeaning{Kind: "fact", Statement: answer}
		scope := domain.AnswerReuseScope{Level: "equivalent"}
		raw := func(value any) string {
			encoded, err := json.Marshal(value)
			require.NoError(t, err)
			return string(encoded)
		}
		_, err = db.Exec(`INSERT INTO confirmed_application_answers(id,user_id,review_id,revision,status,original_json,meaning_json,scope_json)
VALUES(?,?,?,1,'active',?,?,?)`, confirmationID, user, reviewID, raw(original), raw(confirmedMeaning), raw(scope))
		require.NoError(t, err)
	}

	for user, want := range map[string]string{"first": "2 weeks", "second": "8 weeks"} {
		got, ok := resolver.Resolve(ctx, user, makeSnap(field), field)
		require.True(t, ok, "the owner should reuse their own confirmed answer")
		require.Equal(t, SourceFact, got.Source)
		require.Equal(t, want, got.Value, "a user's private confirmation must not resolve to another user's answer")
	}
	_, ok = resolver.Resolve(ctx, "third", makeSnap(field), field)
	require.False(t, ok, "a user without a private confirmation must not inherit another user's answer")
}

func TestSponsorshipMeaningsWithoutACountryAreNeverUsedOrShared(t *testing.T) {
	_, cfg, knowledge, catalog := knowledgeFixture(t)
	ctx := context.Background()
	field := unfamiliarSponsorshipField()
	shape, _ := questionShape(field)
	err := catalog.RecordVerified(ctx, "first", shape, answerkit.Requirement{Concept: "sponsorship.current", Kind: "fact"}, mustYesNo(t, field.Options), nil)
	require.ErrorIs(t, err, questions.ErrNotShareable)
	p := sponsorshipProfile(true)
	require.NoError(t, cfg.Set("first", "resume_profile", p))
	_, ok := knowledge.Resolve(ctx, "first", makeSnap(field), field)
	assert.False(t, ok)
	unknownCountry := field
	unknownCountry.JobLocation = ""
	verifyByUsers(t, catalog, shape, countrySponsorship(), mustYesNo(t, field.Options))
	_, ok = knowledge.Resolve(ctx, "first", makeSnap(unknownCountry), unknownCountry)
	assert.False(t, ok, "an unknown vacancy country falls back to the model path")
}

func TestOneUsersVerificationIsNotEnoughToShare(t *testing.T) {
	_, cfg, knowledge, catalog := knowledgeFixture(t)
	ctx := context.Background()
	field := unfamiliarSponsorshipField()
	shape, _ := questionShape(field)
	for range 3 {
		require.NoError(t, catalog.RecordVerified(ctx, "first", shape, countrySponsorship(), mustYesNo(t, field.Options), nil))
	}
	p := sponsorshipProfile(false)
	require.NoError(t, cfg.Set("second", "resume_profile", p))
	_, ok := knowledge.Resolve(ctx, "second", makeSnap(field), field)
	assert.False(t, ok, "repeat confirmations from one user count once")
}

func TestKnowledgeFailsClosedForUnknownChangedOrRejectedQuestions(t *testing.T) {
	_, cfg, knowledge, catalog := knowledgeFixture(t)
	ctx := context.Background()
	field := unfamiliarSponsorshipField()
	shape, _ := questionShape(field)
	verifyByUsers(t, catalog, shape, countrySponsorship(), mustYesNo(t, field.Options))
	p := *basicProfile()
	p.ApplicationDefaults.WorkRights = []domain.ApplicationWorkRight{{Country: "Australia"}}
	require.NoError(t, cfg.Set("first", "resume_profile", p))
	_, ok := knowledge.Resolve(ctx, "first", makeSnap(field), field)
	assert.False(t, ok, "unknown sponsorship is not answered as No")
	p = sponsorshipProfile(false)
	require.NoError(t, cfg.Set("first", "resume_profile", p))
	other := field
	other.Options = []string{"Yes", "No", "Not sure"}
	_, ok = knowledge.Resolve(ctx, "first", makeSnap(other), other)
	assert.False(t, ok, "a changed option set is a different question shape")
	declaration := SnapField{Ref: "f0", Type: SnapTypeCheckbox, Label: "I certify that the information provided is true and complete", Options: []string{"I agree"}}
	_, ok = knowledge.Resolve(ctx, "first", makeSnap(declaration), declaration)
	assert.False(t, ok)
	rejected := field
	rejected.ValidationErr = "Please select an option"
	_, ok = knowledge.Resolve(ctx, "first", makeSnap(rejected), rejected)
	assert.False(t, ok, "an employer rejection needs a fresh interpretation")
}

func TestFactAnswersAreRecordedInAnswerHistory(t *testing.T) {
	_, cfg, knowledge, catalog := knowledgeFixture(t)
	ctx := context.Background()
	field := unfamiliarSponsorshipField()
	shape, _ := questionShape(field)
	verifyByUsers(t, catalog, shape, countrySponsorship(), mustYesNo(t, field.Options))
	p := sponsorshipProfile(false)
	require.NoError(t, cfg.Set("first", "resume_profile", p))
	snap := makeSnap(field)
	interp, err := (&StepInterpreter{Knowledge: knowledge, KnowledgeUser: "first"}).InterpretStep(ctx, snap, &p)
	require.NoError(t, err)
	require.Equal(t, SourceFact, interp.Fields[0].Source)
	recorder := &answerRecorderStub{}
	b := New(Config{UserID: "first", Platform: domain.PlatformLinkedIn, Profile: &p, ApplicationAnswers: recorder})
	lazy := &lazyDocGen{b: b, ctx: ctx, job: linkedInJob{ID: "1", Title: "Coordinator", Company: "Acme"}}
	ids, err := b.prepareAnswerReviews(ctx, lazy, snap, interp, &p)
	require.NoError(t, err)
	assert.NotEmpty(t, ids["f0"], "the fill is tracked so actual use is recorded")
	require.Len(t, recorder.proposals, 1)
	e := recorder.proposals[0]
	assert.Equal(t, "profile_information", e.Source)
	assert.Equal(t, "No", e.ProposedAnswer)
	assert.Contains(t, strings.Join(e.Evidence, "\n"), "Shared question meaning", "the history names the catalog entry used")
}

func TestOptionalPayQuestionsAreNotFilledFromFacts(t *testing.T) {
	_, cfg, knowledge, catalog := knowledgeFixture(t)
	ctx := context.Background()
	field := SnapField{Ref: "f0", Type: SnapTypeText, Label: "What pay are you hoping for in this position?"}
	shape, _ := questionShape(field)
	verifyByUsers(t, catalog, shape, answerkit.Requirement{Concept: "salary", Kind: "fact"}, nil)
	p := *basicProfile()
	require.NoError(t, cfg.Set("first", "resume_profile", p))
	_, ok := knowledge.Resolve(ctx, "first", makeSnap(field), field)
	assert.False(t, ok)
}

func TestSavedReviewRebuildsTheSameQuestionShapeAsTheLiveField(t *testing.T) {
	for _, field := range []SnapField{
		unfamiliarSponsorshipField(),
		{Ref: "f0", Type: SnapTypeSelect, Label: "Payroll experience", HelpText: "Pick the closest", Options: []string{"Less than 2 years", "2-4 years"}, Required: true},
		{Ref: "f0", Type: SnapTypeText, InputType: "number", Label: "Years processing payroll", HelpText: "Whole years"},
	} {
		live, ok := questionShape(field)
		require.True(t, ok)
		e := reviewEncounterIdentity(nil, makeSnap(field), field, basicProfile(), true)
		kind, ok := knowledge.KindFor(e.Field.Type, e.Field.InputType)
		require.True(t, ok)
		saved := questions.Shape{Text: e.Question, Help: e.Field.HelpText, Kind: kind, Options: e.Field.Options}
		assert.Equal(t, questions.Signature(live), questions.Signature(saved), field.Label)
	}
}

func TestDerivedDurationAnswersNumberRangeAndThresholdQuestions(t *testing.T) {
	_, cfg, knowledge, catalog := knowledgeFixture(t)
	ctx := context.Background()
	p := *basicProfile()
	p.ExperienceDetails = []domain.ExperienceDetail{{Company: "A", EmploymentPeriod: "Jan 2018 – Dec 2022", SkillsAcquired: []string{"Payroll"}}}
	require.NoError(t, cfg.Set("first", "resume_profile", p))
	payroll := answerkit.Requirement{Concept: "skill.duration", Kind: "fact", Qualifiers: map[string]string{"skill": "Payroll"}}
	text := SnapField{Ref: "f0", Type: SnapTypeText, Label: "How many years have you processed payroll?", Required: true}
	ranges := SnapField{Ref: "f0", Type: SnapTypeSelect, Label: "Payroll experience", Options: []string{"Less than 2 years", "2-4 years", "5+ years"}, Required: true}
	threshold := SnapField{Ref: "f0", Type: SnapTypeRadio, Label: "Do you have at least 3 years of payroll experience?", Options: []string{"Yes", "No"}, Required: true}
	three := 3.0
	withThreshold := payroll
	withThreshold.Threshold = &answerkit.Value{Kind: answerkit.Number, Numeric: &three, Unit: "years"}
	// Two distinct users' verified readings make each meaning usable.
	for field, req := range map[*SnapField]answerkit.Requirement{&text: payroll, &ranges: payroll, &threshold: withThreshold} {
		for _, user := range []string{"second", "third"} {
			knowledge.Learn(ctx, user, nil, *field, req)
		}
	}
	for _, field := range []SnapField{text, ranges, threshold} {
		shape, _ := questionShape(field)
		_, ok, err := catalog.Lookup(ctx, shape)
		require.NoError(t, err)
		require.True(t, ok, field.Label)
	}
	for field, want := range map[*SnapField]string{&text: "5", &ranges: "5+ years", &threshold: "Yes"} {
		model := &stubLLM{}
		result, err := (&StepInterpreter{LLM: model, Knowledge: knowledge, KnowledgeUser: "first"}).InterpretStep(ctx, makeSnap(*field), &p)
		require.NoError(t, err)
		require.False(t, result.Paused, field.Label)
		assert.Zero(t, model.calls, field.Label)
		assert.Equal(t, SourceFact, result.Fields[0].Source, field.Label)
		assert.Equal(t, want, result.Fields[0].Value, field.Label)
	}
	// Year-only dates give a range: no exact number, and no "at least 3"
	// answer when the certain minimum is below it.
	p.ExperienceDetails[0].EmploymentPeriod = "2020 – 2022"
	require.NoError(t, cfg.Set("first", "resume_profile", p))
	for _, field := range []SnapField{text, threshold} {
		_, ok := knowledge.Resolve(ctx, "first", makeSnap(field), field)
		assert.False(t, ok, field.Label)
	}
}

func TestMonthsQuestionsAreNeverAnsweredOrLearnedWithYears(t *testing.T) {
	_, cfg, knowledge, catalog := knowledgeFixture(t)
	ctx := context.Background()
	p := *basicProfile()
	p.ExperienceDetails = []domain.ExperienceDetail{{Company: "A", EmploymentPeriod: "Jan 2018 – Dec 2022", SkillsAcquired: []string{"Payroll"}}}
	require.NoError(t, cfg.Set("first", "resume_profile", p))
	field := SnapField{Ref: "f0", Type: SnapTypeText, Label: "How many months of payroll experience do you have?", Required: true}
	yearsMeaning := answerkit.Requirement{Concept: "skill.duration", Kind: "fact", Qualifiers: map[string]string{"skill": "payroll"}}
	for _, user := range []string{"second", "third"} {
		knowledge.Learn(ctx, user, nil, field, yearsMeaning)
	}
	shape, _ := questionShape(field)
	_, ok, err := catalog.Lookup(ctx, shape)
	require.NoError(t, err)
	assert.False(t, ok, "a meaning whose unit contradicts the wording is not shared")
	verifyByUsers(t, catalog, shape, yearsMeaning, nil)
	_, ok = knowledge.Resolve(ctx, "first", makeSnap(field), field)
	assert.False(t, ok, "and even if catalogued, a years value is never put in a months question")
}

func TestSampledHitsUseTheModelAndRejectedFactAnswersDisputeTheMeaning(t *testing.T) {
	db, cfg, _, catalog := knowledgeFixture(t)
	ctx := context.Background()
	field := noticeField()
	shape, _ := questionShape(field)
	notice := answerkit.Requirement{Concept: "notice", Kind: "fact"}
	verifyByUsers(t, catalog, shape, notice, nil)
	p := noticeProfile("2 weeks")
	require.NoError(t, cfg.Set("third", "resume_profile", p))

	sampling := newSampledAnswerKnowledge(&facts.Store{DB: db}, catalog, 1)
	server := learningServer(t, true, "2 weeks")
	result, err := (&StepInterpreter{LLM: NewLLMFormInterpreter(server.newClient(t)), Knowledge: sampling, KnowledgeUser: "third"}).InterpretStep(ctx, makeSnap(field), &p)
	require.NoError(t, err)
	assert.Equal(t, SourceLLM, result.Fields[0].Source, "a sampled hit goes through the checked model path")
	entries, err := catalog.List(ctx, questions.StateVerified, 10)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, 3, entries[0].Confirmations, "the sampled reading confirmed the meaning again")

	plain := newAnswerKnowledge(&facts.Store{DB: db}, catalog)
	for _, user := range []string{"first", "second"} {
		require.NoError(t, cfg.Set(user, "resume_profile", p))
		interp, err := (&StepInterpreter{Knowledge: plain, KnowledgeUser: user}).InterpretStep(ctx, makeSnap(field), &p)
		require.NoError(t, err)
		require.Equal(t, SourceFact, interp.Fields[0].Source)
		b := New(Config{UserID: user, Knowledge: plain})
		b.reportFactValidationRejections(ctx, interp, []string{"f0"}, []string{"f0"})
	}
	_, ok, err := catalog.Lookup(ctx, shape)
	require.NoError(t, err)
	assert.False(t, ok, "forms rejecting fact answers for two users dispute the meaning")
}

func TestOnlyEmployerValidationCountsAsAFormRejection(t *testing.T) {
	db, cfg, knowledge, catalog := knowledgeFixture(t)
	ctx := context.Background()
	controls := []formField{{Type: "text", Question: "How many weeks must you work out before leaving your current role?", InputType: "text", Required: true, ID: "notice"}}
	snap := captureStepSnapshot(controls, nil, "linkedin", 0, "Screening")
	shape, ok := questionShape(snap.Fields[0])
	require.True(t, ok)
	verifyByUsers(t, catalog, shape, answerkit.Requirement{Concept: "notice", Kind: "fact"}, nil)
	p := noticeProfile("2 weeks")
	rejections := func() int {
		entries, err := catalog.List(ctx, "", 10)
		require.NoError(t, err)
		require.Len(t, entries, 1)
		return entries[0].Rejections
	}
	for _, user := range []string{"first", "second"} {
		require.NoError(t, cfg.Set(user, "resume_profile", p))
		interp, err := (&StepInterpreter{Knowledge: knowledge, KnowledgeUser: user}).InterpretStep(ctx, snap, &p)
		require.NoError(t, err)
		require.Equal(t, SourceFact, interp.Fields[0].Source)
		b := New(Config{UserID: user, Knowledge: knowledge, DB: db})
		// A technical failure: the fresh scan shows the control without any
		// employer validation message (detached, stale or unselectable).
		before := rejections()
		technical := append([]formField(nil), controls...)
		b.reportFactValidationRejections(ctx, interp, attachAdaptiveValidationFeedback(technical, snap, interp, linkedInJob{}), []string{"f0"})
		assert.Equal(t, before, rejections(), "technical fill failures are not form rejections")
		// A field the executor never filled can show "required" later; that
		// says nothing about the meaning.
		required := append([]formField(nil), controls...)
		required[0].ValidationErr = "This field is required"
		b.reportFactValidationRejections(ctx, interp, attachAdaptiveValidationFeedback(required, snap, interp, linkedInJob{}), nil)
		assert.Equal(t, before, rejections(), "an unfilled field's validation is not a rejection of the answer")
		// The employer visibly rejected the answer that was filled.
		rejected := append([]formField(nil), controls...)
		rejected[0].ValidationErr = "Enter a whole number of weeks"
		b.reportFactValidationRejections(ctx, interp, attachAdaptiveValidationFeedback(rejected, snap, interp, linkedInJob{}), []string{"f0"})
	}
	assert.Equal(t, 2, rejections())
	_, ok, err := catalog.Lookup(ctx, shape)
	require.NoError(t, err)
	assert.False(t, ok, "visible rejections for two users dispute the meaning")
}

// Legacy rescans a step before filling it again; the same rules apply there.
func TestLegacyRescanReportsOnlyFilledFactAnswersTheEmployerRejected(t *testing.T) {
	db, cfg, knowledge, catalog := knowledgeFixture(t)
	ctx := context.Background()
	controls := []formField{{Type: "text", Question: "How many weeks must you work out before leaving your current role?", InputType: "text", Required: true, ID: "notice"}}
	shape, ok := questionShape(captureStepSnapshot(controls, nil, string(domain.PlatformLinkedIn), 0, "legacy-answers").Fields[0])
	require.True(t, ok)
	verifyByUsers(t, catalog, shape, answerkit.Requirement{Concept: "notice", Kind: "fact"}, nil)
	p := noticeProfile("2 weeks")
	rejections := func() int {
		entries, err := catalog.List(ctx, "", 10)
		require.NoError(t, err)
		require.Len(t, entries, 1)
		return entries[0].Rejections
	}
	rejected := append([]formField(nil), controls...)
	rejected[0].ValidationErr = "Enter a whole number of weeks"
	for _, user := range []string{"first", "second"} {
		require.NoError(t, cfg.Set(user, "resume_profile", p))
		b := New(Config{UserID: user, Platform: domain.PlatformLinkedIn, Profile: &p, Knowledge: knowledge, ApplicationAnswers: &answerRecorderStub{}, DB: db})
		lazy := &lazyDocGen{b: b, ctx: ctx, job: linkedInJob{ID: "legacy-job", Title: "Coordinator", Company: "Acme"}}
		plan := func() FieldResolution {
			t.Helper()
			require.NoError(t, b.prepareLegacyAnswers(ctx, lazy, controls))
			r, ok := lazy.answerPlan[legacyFieldKey(controls[0])]
			require.True(t, ok)
			require.Equal(t, SourceFact, r.Source)
			return r
		}
		before := rejections()

		// Never filled (a technical failure stopped it): a later message
		// says nothing about the meaning.
		plan()
		_ = b.prepareLegacyAnswers(ctx, lazy, rejected)
		assert.Equal(t, before, rejections(), "an unfilled field's validation is not a rejection of the answer")

		// Filled with a different value than planned: not the fact answer.
		plan()
		require.NoError(t, b.markLegacyAnswerFilled(ctx, lazy, controls[0], "3"))
		_ = b.prepareLegacyAnswers(ctx, lazy, rejected)
		assert.Equal(t, before, rejections(), "only the planned fact value counts")

		// Filled, but the fresh scan shows no employer message.
		r := plan()
		require.NoError(t, b.markLegacyAnswerFilled(ctx, lazy, controls[0], r.Value))
		require.NoError(t, b.prepareLegacyAnswers(ctx, lazy, controls))
		assert.Equal(t, before, rejections(), "a fresh scan without a validation message is not a rejection")

		// Filled, and the employer visibly rejected it on the fresh scan.
		require.NoError(t, b.markLegacyAnswerFilled(ctx, lazy, controls[0], lazy.answerPlan[legacyFieldKey(controls[0])].Value))
		_ = b.prepareLegacyAnswers(ctx, lazy, rejected)
		assert.Equal(t, before+1, rejections())
	}
	_, ok, err := catalog.Lookup(ctx, shape)
	require.NoError(t, err)
	assert.False(t, ok, "visible rejections for two users dispute the meaning")
}

// A required salary question that offers a decline option is still left for
// the candidate when no band holds the saved range: declining is never a
// fallback answer.
func TestRequiredSalaryWithoutAFittingBandIsNeverDeclinedForTheCandidate(t *testing.T) {
	_, cfg, knowledge, catalog := knowledgeFixture(t)
	ctx := context.Background()
	p := *basicProfile()
	low, high := 120000.0, 130000.0
	p.ApplicationDefaults.SalaryRange = &domain.ApplicationSalaryRange{Minimum: &low, Maximum: &high, Currency: "aud", PayPeriod: "year", Basis: "base"}
	require.NoError(t, cfg.Set("first", "resume_profile", p))
	req := answerkit.Requirement{Concept: "salary", Kind: "fact", Qualifiers: map[string]string{"currency": "AUD", "pay_period": "year", "basis": "base"}}
	field := SnapField{Ref: "f0", Type: SnapTypeSelect, Label: "Expected annual base salary (AUD)", Options: []string{"$60,000 - $79,999", "$80,000 - $99,999", "Prefer not to say"}, Required: true}
	for _, user := range []string{"second", "third"} {
		knowledge.Learn(ctx, user, nil, field, req)
	}
	shape, _ := questionShape(field)
	_, ok, err := catalog.Lookup(ctx, shape)
	require.NoError(t, err)
	require.True(t, ok, "the band set with a decline option is learned")

	_, ok = knowledge.Resolve(ctx, "first", makeSnap(field), field)
	assert.False(t, ok, "no band holds the expectation, and declining is not an answer")

	// The same meaning still answers when a band does hold the expectation.
	low, high = 85000, 95000
	require.NoError(t, cfg.Set("first", "resume_profile", p))
	res, ok := knowledge.Resolve(ctx, "first", makeSnap(field), field)
	require.True(t, ok)
	assert.Equal(t, "$80,000 - $99,999", res.Value)
}

func mustYesNo(t *testing.T, labels []string) []questions.OptionMeaning {
	t.Helper()
	options, ok := yesNoMeanings(labels)
	require.True(t, ok)
	return options
}

func noticeField() SnapField {
	return SnapField{Ref: "f0", Type: SnapTypeText, Label: "How many weeks must you work out before leaving your current role?", Required: true}
}

func noticeProfile(notice string) domain.ResumeProfile {
	p := *basicProfile()
	p.ApplicationDefaults.NoticePeriod = notice
	return p
}

func learningServer(t *testing.T, requirementMatches bool, value string) *countingServer {
	return newCountingServer(t, func(body []byte) string {
		if strings.Contains(string(body), "VERIFY_GROUNDED_FORM_ANSWERS_V1") {
			var verdicts []groundedVerificationVerdict
			for _, ref := range extractRefsFromPromptBody(body) {
				missing := false
				matches := requirementMatches
				verdicts = append(verdicts, groundedVerificationVerdict{Ref: ref, Supported: true, AnswersQuestion: true, MissingFact: &missing, RequirementMatches: &matches})
			}
			raw, _ := json.Marshal(verdicts)
			return string(raw)
		}
		var proposals []LLMFieldProposal
		for _, ref := range extractRefsFromPromptBody(body) {
			proposals = append(proposals, LLMFieldProposal{Ref: ref, Action: "fill", IntentType: FieldIntentLLM, Value: value, Evidence: []ProfileEvidence{{Path: "/application_defaults/notice_period", Quote: value}}, Requirement: &answerkit.Requirement{Concept: "notice", Kind: "fact", Scope: answerkit.Scope{Employer: "Acme"}}})
		}
		raw, _ := json.Marshal(proposals)
		return string(raw)
	})
}

func TestVerifiedMeaningIsSharedAfterTwoUsersThenFreeForAThird(t *testing.T) {
	_, cfg, knowledge, catalog := knowledgeFixture(t)
	ctx := context.Background()
	field := noticeField()
	shape, _ := questionShape(field)
	for _, user := range []string{"first", "second"} {
		p := noticeProfile("2 weeks")
		require.NoError(t, cfg.Set(user, "resume_profile", p))
		server := learningServer(t, true, "2 weeks")
		snap := makeSnap(field)
		snap.EmployerKey = "Acme"
		result, err := (&StepInterpreter{LLM: NewLLMFormInterpreter(server.newClient(t)), Knowledge: knowledge, KnowledgeUser: user}).InterpretStep(ctx, snap, &p)
		require.NoError(t, err)
		require.False(t, result.Paused)
		assert.Equal(t, SourceLLM, result.Fields[0].Source, "until two users agree, everyone uses the checked model path")
		assert.Equal(t, int32(2), server.requests.Load())
	}
	meaning, ok, err := catalog.Lookup(ctx, shape)
	require.NoError(t, err)
	require.True(t, ok, "two distinct verified readings make the meaning usable")
	assert.Equal(t, answerkit.Scope{}, meaning.Requirement.Scope, "the employer scope of the first applications is not shared")

	third := noticeProfile("4 weeks")
	require.NoError(t, cfg.Set("third", "resume_profile", third))
	server := learningServer(t, true, "4 weeks")
	result, err := (&StepInterpreter{LLM: NewLLMFormInterpreter(server.newClient(t)), Knowledge: knowledge, KnowledgeUser: "third"}).InterpretStep(ctx, makeSnap(field), &third)
	require.NoError(t, err)
	assert.Zero(t, server.requests.Load(), "the third user pays for no model call")
	assert.Equal(t, "4 weeks", result.Fields[0].Value, "and is answered from their own facts")
}

func TestUnconfirmedMeaningIsNotLearned(t *testing.T) {
	_, cfg, knowledge, catalog := knowledgeFixture(t)
	ctx := context.Background()
	field := noticeField()
	for _, user := range []string{"first", "second"} {
		p := noticeProfile("2 weeks")
		require.NoError(t, cfg.Set(user, "resume_profile", p))
		server := learningServer(t, false, "2 weeks")
		result, err := (&StepInterpreter{LLM: NewLLMFormInterpreter(server.newClient(t)), Knowledge: knowledge, KnowledgeUser: user}).InterpretStep(ctx, makeSnap(field), &p)
		require.NoError(t, err)
		assert.Equal(t, "2 weeks", result.Fields[0].Value, "the answer itself is unaffected")
	}
	shape, _ := questionShape(field)
	_, ok, err := catalog.Lookup(ctx, shape)
	require.NoError(t, err)
	assert.False(t, ok, "a meaning the verifier did not confirm is never shared")
}

func TestSalaryBandsAreLearnedAndChosenOnlyWhenOneBandHoldsTheExpectation(t *testing.T) {
	_, cfg, knowledge, catalog := knowledgeFixture(t)
	ctx := context.Background()
	p := *basicProfile()
	low, high := 85000.0, 95000.0
	p.ApplicationDefaults.SalaryRange = &domain.ApplicationSalaryRange{Minimum: &low, Maximum: &high, Currency: "aud", PayPeriod: "year", Basis: "base"}
	require.NoError(t, cfg.Set("first", "resume_profile", p))
	req := answerkit.Requirement{Concept: "salary", Kind: "fact", Qualifiers: map[string]string{"currency": "AUD", "pay_period": "year", "basis": "base"}}
	field := SnapField{Ref: "f0", Type: SnapTypeSelect, Label: "Expected annual base salary (AUD)", Options: []string{"Under $60,000", "$60,000 - $79,999", "$80,000 - $99,999", "$100,000+", "Prefer not to say"}, Required: true}
	bare := field
	bare.Label = "Expected annual base salary"
	for _, user := range []string{"second", "third"} {
		knowledge.Learn(ctx, user, nil, field, req)
		knowledge.Learn(ctx, user, nil, bare, req)
	}
	shape, _ := questionShape(field)
	_, ok, err := catalog.Lookup(ctx, shape)
	require.NoError(t, err)
	require.True(t, ok)
	shape, _ = questionShape(bare)
	_, ok, err = catalog.Lookup(ctx, shape)
	require.NoError(t, err)
	assert.False(t, ok, "a bare dollar sign does not say which currency, so it is not learned")

	model := &stubLLM{}
	result, err := (&StepInterpreter{LLM: model, Knowledge: knowledge, KnowledgeUser: "first"}).InterpretStep(ctx, makeSnap(field), &p)
	require.NoError(t, err)
	require.False(t, result.Paused)
	assert.Zero(t, model.calls)
	assert.Equal(t, SourceFact, result.Fields[0].Source)
	assert.Equal(t, "$80,000 - $99,999", result.Fields[0].Value, "a single choice keeps the commas in its label")

	// An expectation that spans two bands has no faithful single choice.
	high = 105000
	require.NoError(t, cfg.Set("first", "resume_profile", p))
	_, ok = knowledge.Resolve(ctx, "first", makeSnap(field), field)
	assert.False(t, ok)

	// Another currency or pay period never answers.
	high = 95000
	p.ApplicationDefaults.SalaryRange.Currency = "USD"
	require.NoError(t, cfg.Set("first", "resume_profile", p))
	_, ok = knowledge.Resolve(ctx, "first", makeSnap(field), field)
	assert.False(t, ok)
	p.ApplicationDefaults.SalaryRange.Currency, p.ApplicationDefaults.SalaryRange.PayPeriod = "AUD", "hour"
	require.NoError(t, cfg.Set("first", "resume_profile", p))
	_, ok = knowledge.Resolve(ctx, "first", makeSnap(field), field)
	assert.False(t, ok)
	// Total compensation is not base pay.
	p.ApplicationDefaults.SalaryRange.PayPeriod, p.ApplicationDefaults.SalaryRange.Basis = "year", "total"
	require.NoError(t, cfg.Set("first", "resume_profile", p))
	_, ok = knowledge.Resolve(ctx, "first", makeSnap(field), field)
	assert.False(t, ok)
	p.ApplicationDefaults.SalaryRange.Basis = "base"
	require.NoError(t, cfg.Set("first", "resume_profile", p))
	_, ok = knowledge.Resolve(ctx, "first", makeSnap(field), field)
	assert.True(t, ok)
}

func TestTypedConfirmationReplayAndClarification(t *testing.T) {
	db, cfg, k, _ := knowledgeFixture(t)
	svc := applicationanswers.NewService(db, cfg)
	p := domain.ResumeProfile{}
	require.NoError(t, cfg.Set("first", "resume_profile", &p))
	confirm := func(id, question, answer, level string) {
		e := domain.ApplicationAnswerEncounter{ID: id, JobID: id, Employer: "Acme", Platform: "linkedin", FieldSignature: "field-" + id, Question: question, Status: "required", ProfileRevision: applicationanswers.ProfileRevision(&p), Field: &domain.ApplicationAnswerField{Version: 1, Type: "text"}}
		review, err := svc.RecordEncounter(t.Context(), "first", e)
		require.NoError(t, err)
		_, err = svc.Confirm(t.Context(), "first", review, domain.ApplicationAnswerConfirmation{Revision: 1, Answer: answer, Reuse: &domain.AnswerMeaningConfirmation{Scope: level, Meaning: domain.AnswerMeaning{Kind: "fact", Statement: "Question: " + question + "\nConfirmed answer: " + answer}}})
		require.NoError(t, err)
	}
	confirm("1", "Notice period", "three months", "employer")
	f := SnapField{Ref: "new", Label: "What is your notice period in months?", JobID: "new-job", Type: SnapTypeNumber, Required: true}
	snap := makeSnap(f)
	snap.EmployerKey = "Acme"
	model := &stubLLM{}
	si := &StepInterpreter{LLM: model, Knowledge: k, KnowledgeUser: "first"}
	result := interpretOne(t, si, snap, &p)
	require.Equal(t, SourceFact, result.Source)
	require.Equal(t, "3", result.Value)
	for _, tc := range []struct {
		field SnapField
		want  string
	}{
		{SnapField{Type: SnapTypeText, Label: "Notice period"}, "3 months"},
		{SnapField{Type: SnapTypeTextarea, Label: "Notice period"}, "3 months"},
		{SnapField{Type: SnapTypeSelect, Label: "Notice period", Options: []string{"1 month", "3 months", "6 months"}}, "3 months"},
		{SnapField{Type: SnapTypeNumber, Label: "Notice period"}, ""},
		{SnapField{Type: SnapTypeSelect, Label: "Notice period", Options: []string{"1-3 months", "3-6 months"}}, ""},
	} {
		r, found := k.Resolve(t.Context(), "first", snap, tc.field)
		assert.Equal(t, tc.want != "", found, tc.field.Label)
		assert.Equal(t, tc.want, r.Value)
	}
	_, ok := k.Resolve(t.Context(), "second", snap, f)
	require.False(t, ok)
	changed := snap
	changed.EmployerKey = "Other"
	_, ok = k.Resolve(t.Context(), "first", changed, f)
	require.False(t, ok)
	for _, label := range []string{"What is your notice period in days?", "Earliest start date"} {
		other := f
		other.Label = label
		_, ok = k.Resolve(t.Context(), "first", snap, other)
		require.False(t, ok)
	}
	p.ApplicationDefaults.NoticePeriod = "six months"
	require.NoError(t, cfg.Set("first", "resume_profile", p))
	plain := makeSnap(SnapField{Ref: "local", Label: "Notice period", Type: SnapTypeText, Required: true, JobID: "new-job"})
	plain.EmployerKey = "Acme"
	require.Equal(t, PendingAmbiguous, interpretOne(t, si, plain, &p).Reason)
	p.ApplicationDefaults.NoticePeriod = ""
	require.NoError(t, cfg.Set("first", "resume_profile", p))
	confirm("2", "What is your notice period in months?", "at least six months", "employer")
	result = interpretOne(t, si, snap, &p)
	require.True(t, result.Pending)
	require.Equal(t, PendingAmbiguous, result.Reason)
	require.Equal(t, PendingAmbiguous, interpretOne(t, si, plain, &p).Reason, "a generic control cannot choose between conflicting quantities")
	require.Zero(t, model.calls)
	var count int
	require.NoError(t, db.QueryRow("SELECT count(*) FROM question_meanings").Scan(&count))
	require.Zero(t, count)
}

func TestTypedPreferenceUsesCurrentOptionsAndHonorsDisputes(t *testing.T) {
	db, cfg, k, _ := knowledgeFixture(t)
	svc := applicationanswers.NewService(db, cfg)
	p := domain.ResumeProfile{}
	require.NoError(t, cfg.Set("first", "resume_profile", p))
	question := "Are you willing to travel up to 25%?"
	id, err := svc.RecordEncounter(t.Context(), "first", domain.ApplicationAnswerEncounter{ID: "travel", JobID: "original", Employer: "Acme", Platform: "linkedin", FieldSignature: "old-control", Question: question, Status: "required", ProfileRevision: applicationanswers.ProfileRevision(&p), Field: &domain.ApplicationAnswerField{Version: 1, Type: "radio", Options: []string{"Yes", "No"}, OptionValues: []string{"private-y", "private-n"}}})
	require.NoError(t, err)
	_, err = svc.Confirm(t.Context(), "first", id, domain.ApplicationAnswerConfirmation{Revision: 1, Answer: "No", Reuse: &domain.AnswerMeaningConfirmation{Scope: "equivalent", Meaning: domain.AnswerMeaning{Kind: "fact", Statement: "No"}}})
	require.NoError(t, err)
	field := SnapField{Ref: "new", Type: SnapTypeSelect, Label: question, Options: []string{"No", "Yes"}, OptionValues: []string{"new-0", "new-1"}, Required: true}
	snap := makeSnap(field)
	result, ok := k.Resolve(t.Context(), "first", snap, field)
	require.True(t, ok)
	require.Equal(t, "No", result.Value)
	for _, label := range []string{"Are you willing to travel up to 10%?", "What is your maximum travel percentage?"} {
		changed := field
		changed.Label = label
		_, ok = k.Resolve(t.Context(), "first", snap, changed)
		require.False(t, ok)
	}
	shape, ok := questionShape(field)
	require.True(t, ok)
	_, err = db.Exec("INSERT INTO question_meanings(signature,shape_json,requirement_json,state) VALUES(?,'{}','{}','disputed')", questions.Signature(shape))
	require.NoError(t, err)
	_, ok = k.Resolve(t.Context(), "first", snap, field)
	require.False(t, ok)
}

func TestTypedCheckboxReplay(t *testing.T) {
	db, cfg, k, catalog := knowledgeFixture(t)
	ctx := t.Context()
	p := domain.ResumeProfile{}
	require.NoError(t, cfg.Set("first", "resume_profile", p))
	svc := applicationanswers.NewService(db, cfg)
	f := SnapField{Ref: "f0", Type: SnapTypeCheckbox, Label: "Which work arrangements do you prefer?", Options: []string{"Remote, full time", "Hybrid", "On-site"}, OptionValues: []string{"private-a", "private-b", "private-c"}, Required: true}
	id, err := svc.RecordEncounter(ctx, "first", domain.ApplicationAnswerEncounter{ID: "selected", JobID: "old", Employer: "Acme", Platform: "linkedin", FieldSignature: "old", Question: f.Label, Status: "required", ProfileRevision: applicationanswers.ProfileRevision(&p), Field: &domain.ApplicationAnswerField{Version: 1, Type: "checkbox", Options: f.Options, OptionValues: f.OptionValues}})
	require.NoError(t, err)
	_, err = svc.Confirm(ctx, "first", id, domain.ApplicationAnswerConfirmation{Revision: 1, Answer: `"Remote, full time",Hybrid`, Reuse: &domain.AnswerMeaningConfirmation{Scope: "equivalent", Meaning: domain.AnswerMeaning{Kind: "fact", Statement: `"Remote, full time",Hybrid`}}})
	require.NoError(t, err)
	shape, ok := questionShape(f)
	require.True(t, ok)
	for _, user := range []string{"first", "second"} {
		k.Learn(ctx, user, nil, f, questions.Describe(f.Label, "").Requirement)
	}
	m, ok, err := catalog.Lookup(ctx, shape)
	require.NoError(t, err)
	require.True(t, ok)
	require.Len(t, m.Options, 3)
	data, err := json.Marshal(m)
	require.NoError(t, err)
	require.NotContains(t, string(data), "private-")
	require.NotContains(t, string(data), "selected")
	f.Options = []string{"Hybrid", "On-site", "Remote, full time"}
	f.OptionValues = []string{"new-c", "new-b", "new-a"}
	r, ok := k.Resolve(ctx, "first", makeSnap(f), f)
	require.True(t, ok)
	require.Equal(t, `Hybrid,"Remote, full time"`, r.Value)
	_, ok = k.Resolve(ctx, "second", makeSnap(f), f)
	require.False(t, ok)
	for _, opts := range [][]string{{"Hybrid", "On-site"}, {"Hybrid", "Hybrid", "Remote, full time"}, {"Hybrid", "Remote, full time", "Not remote"}, {"Remote", "Hybrid", "Remote, full time"}} {
		f.Options = opts
		f.OptionValues = nil
		r, _ = k.Resolve(ctx, "first", makeSnap(f), f)
		require.Empty(t, r.Value)
		require.Equal(t, PendingAmbiguous, r.Reason, opts)
	}
}
