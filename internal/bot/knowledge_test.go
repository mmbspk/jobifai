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
	"github.com/user/jobifai/internal/config"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/facts"
	"github.com/user/jobifai/internal/questions"
)

func knowledgeFixture(t *testing.T) (*sql.DB, *config.Store, AnswerKnowledge, *questions.Store) {
	t.Helper()
	db := openMappingDB(t)
	for _, user := range []string{"first", "second"} {
		_, err := db.Exec(`INSERT INTO users(id,email,password_hash) VALUES(?,?,?)`, user, user+"@fixture.test", "fixture")
		require.NoError(t, err)
	}
	catalog := &questions.Store{DB: db}
	return db, config.NewStore(db), newAnswerKnowledge(&facts.Store{DB: db}, catalog), catalog
}

func sponsorshipProfile(requires bool) domain.ResumeProfile {
	p := *basicProfile()
	p.ApplicationDefaults.RequiresSponsorship = &requires
	return p
}

// Wording the deterministic resolver does not handle, so only the catalog or
// the model can interpret it.
func unfamiliarSponsorshipField() SnapField {
	return SnapField{Ref: "f0", Type: SnapTypeRadio, Label: "Would this employment need us to sponsor a work visa for you?", Options: []string{"Yes", "No"}, Required: true}
}

func TestKnowledgeAnswersCataloguedQuestionFromOwnFactsWithoutModel(t *testing.T) {
	db, cfg, knowledge, catalog := knowledgeFixture(t)
	ctx := context.Background()
	field := unfamiliarSponsorshipField()
	shape, ok := questionShape(field)
	require.True(t, ok)
	require.NoError(t, catalog.RecordVerified(ctx, "first", shape, answerkit.Requirement{Concept: "sponsorship.current", Kind: "fact"}, mustYesNo(t, field.Options), nil))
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
		assert.Equal(t, want, result.Fields[0].Value, "each user is answered from their own facts")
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

func TestKnowledgeFailsClosedForUnknownConflictingOrChangedFacts(t *testing.T) {
	_, cfg, knowledge, catalog := knowledgeFixture(t)
	ctx := context.Background()
	field := unfamiliarSponsorshipField()
	shape, _ := questionShape(field)
	require.NoError(t, catalog.RecordVerified(ctx, "first", shape, answerkit.Requirement{Concept: "sponsorship.current", Kind: "fact"}, mustYesNo(t, field.Options), nil))
	p := *basicProfile()
	p.ApplicationDefaults.RequiresSponsorship = nil
	require.NoError(t, cfg.Set("first", "resume_profile", p))
	_, ok := knowledge.Resolve(ctx, "first", makeSnap(field), field)
	assert.False(t, ok, "unknown sponsorship is not answered as No")
	other := field
	other.Options = []string{"Yes", "No", "Not sure"}
	p = sponsorshipProfile(false)
	require.NoError(t, cfg.Set("first", "resume_profile", p))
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

func learningServer(t *testing.T, requirementMatches bool) *countingServer {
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
			proposals = append(proposals, LLMFieldProposal{Ref: ref, Action: "fill", IntentType: FieldIntentLLM, Value: "2 weeks", Evidence: []ProfileEvidence{{Path: "/application_defaults/notice_period", Quote: "2 weeks"}}, Requirement: &answerkit.Requirement{Concept: "notice", Kind: "fact", Scope: answerkit.Scope{Employer: "Acme"}}})
		}
		raw, _ := json.Marshal(proposals)
		return string(raw)
	})
}

func TestVerifiedModelMeaningIsLearnedOnceThenReusedForAnotherUser(t *testing.T) {
	_, cfg, knowledge, catalog := knowledgeFixture(t)
	ctx := context.Background()
	field := noticeField()
	first := noticeProfile("2 weeks")
	require.NoError(t, cfg.Set("first", "resume_profile", first))
	server := learningServer(t, true)
	si := &StepInterpreter{LLM: NewLLMFormInterpreter(server.newClient(t)), Knowledge: knowledge, KnowledgeUser: "first"}
	snap := makeSnap(field)
	snap.EmployerKey = "Acme"
	result, err := si.InterpretStep(ctx, snap, &first)
	require.NoError(t, err)
	require.False(t, result.Paused)
	assert.Equal(t, SourceLLM, result.Fields[0].Source)
	assert.Equal(t, int32(2), server.requests.Load())
	shape, _ := questionShape(field)
	meaning, ok, err := catalog.Lookup(ctx, shape)
	require.NoError(t, err)
	require.True(t, ok, "a verified meaning enters the shared catalog")
	assert.Equal(t, answerkit.Scope{}, meaning.Requirement.Scope, "the employer scope of the first application is not shared")

	second := noticeProfile("4 weeks")
	require.NoError(t, cfg.Set("second", "resume_profile", second))
	secondServer := learningServer(t, true)
	si = &StepInterpreter{LLM: NewLLMFormInterpreter(secondServer.newClient(t)), Knowledge: knowledge, KnowledgeUser: "second"}
	result, err = si.InterpretStep(ctx, makeSnap(field), &second)
	require.NoError(t, err)
	assert.Zero(t, secondServer.requests.Load(), "the second user pays for no model call")
	assert.Equal(t, "4 weeks", result.Fields[0].Value, "and is answered from their own facts")
}

func TestUnconfirmedMeaningIsNotLearned(t *testing.T) {
	_, cfg, knowledge, catalog := knowledgeFixture(t)
	ctx := context.Background()
	field := noticeField()
	p := noticeProfile("2 weeks")
	require.NoError(t, cfg.Set("first", "resume_profile", p))
	server := learningServer(t, false)
	result, err := (&StepInterpreter{LLM: NewLLMFormInterpreter(server.newClient(t)), Knowledge: knowledge, KnowledgeUser: "first"}).InterpretStep(ctx, makeSnap(field), &p)
	require.NoError(t, err)
	assert.Equal(t, "2 weeks", result.Fields[0].Value, "the answer itself is unaffected")
	shape, _ := questionShape(field)
	_, ok, err := catalog.Lookup(ctx, shape)
	require.NoError(t, err)
	assert.False(t, ok, "a meaning the verifier did not confirm is never shared")
}
