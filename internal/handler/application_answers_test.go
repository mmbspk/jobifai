package handler_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/applicationanswers"
	"github.com/user/jobifai/internal/bot"
	"github.com/user/jobifai/internal/config"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/handler"
)

func TestApplicationAnswers_HTTPConditionalSaveAndPartialPatch(t *testing.T) {
	svc, database := newTestServices(t)
	answers := applicationanswers.NewService(database, svc.Config.(*config.Store))
	answers.ConfirmMapping = bot.ConfirmFormMappingTx
	svc.ApplicationAnswers = answers
	router := handler.NewRouter(svc)
	token := registerAndLogin(t, router, "answers-http@fixture.test", "password123")
	original := domain.ResumeProfile{Summary: "Original", ApplicationDefaults: domain.ApplicationDefaults{NoticePeriod: "Two weeks", FormAnswers: map[string]string{"mapping_legacy": "preserved"}}}
	require.Equal(t, 200, authPost(t, router, "/api/settings/resume", token, original).Code)
	response := authGet(t, router, "/api/settings/resume", token)
	require.Equal(t, 200, response.Code)
	require.NotEmpty(t, response.Header().Get("ETag"))
	var profileResponse struct {
		domain.ResumeProfile
		Revision string `json:"profile_revision"`
	}
	require.NoError(t, json.NewDecoder(response.Body).Decode(&profileResponse))
	require.NotEmpty(t, profileResponse.Revision)
	response = authGet(t, router, "/api/settings/application-answers", token)
	require.Equal(t, 200, response.Code)
	var facts domain.ApplicationAnswersView
	require.NoError(t, json.NewDecoder(response.Body).Decode(&facts))
	require.Len(t, facts.Catalog, 10)
	raw, _ := json.Marshal(map[string]any{"revision": facts.Revision, "topics": map[string]any{"notice_period": map[string]string{"notice_period": "Immediately"}}})
	request := httptest.NewRequest(http.MethodPatch, "/api/settings/application-answers", bytes.NewReader(raw))
	request.Header.Set("Authorization", "Bearer "+token)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	require.Equal(t, 200, recorder.Code, recorder.Body.String())
	request = httptest.NewRequest(http.MethodPost, "/api/settings/resume", bytes.NewReader(mustJSON(t, original)))
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("If-Match", `"`+profileResponse.Revision+`"`)
	recorder = httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	require.Equal(t, 409, recorder.Code, recorder.Body.String())
	response = authGet(t, router, "/api/settings/resume", token)
	var saved domain.ResumeProfile
	require.NoError(t, json.NewDecoder(response.Body).Decode(&saved))
	require.Equal(t, "Immediately", saved.ApplicationDefaults.NoticePeriod)
	require.Equal(t, "preserved", saved.ApplicationDefaults.FormAnswers["mapping_legacy"])
}

func mustJSON(t *testing.T, value any) []byte {
	t.Helper()
	raw, err := json.Marshal(value)
	require.NoError(t, err)
	return raw
}

func TestApplicationAnswers_HTTPConfirmedMeaningOwnerRevisionAndValidation(t *testing.T) {
	svc, database := newTestServices(t)
	answers := applicationanswers.NewService(database, svc.Config.(*config.Store))
	svc.ApplicationAnswers = answers
	router := handler.NewRouter(svc)
	token := registerAndLogin(t, router, "meaning-http@fixture.test", "password123")
	foreign := registerAndLogin(t, router, "foreign-meaning@fixture.test", "password123")
	var userID string
	require.NoError(t, database.QueryRow("SELECT id FROM users WHERE email='meaning-http@fixture.test'").Scan(&userID))
	p := domain.ResumeProfile{Summary: "Fixture"}
	require.NoError(t, svc.Config.Set(userID, "resume_profile", p))
	id, err := answers.RecordEncounter(context.Background(), userID, domain.ApplicationAnswerEncounter{ID: "meaning-http", FieldSignature: "hours", Question: "Weekly hours?", Status: "required", ProfileRevision: applicationanswers.ProfileRevision(&p)})
	require.NoError(t, err)
	response := authPost(t, router, "/api/settings/application-answers/reviews/"+id+"/confirm", token, domain.ApplicationAnswerConfirmation{Answer: "40", Revision: 1, Reuse: &domain.AnswerMeaningConfirmation{Scope: "equivalent", Meaning: domain.AnswerMeaning{Kind: "fact", Statement: "I prefer a 40-hour work week."}}})
	require.Equal(t, 200, response.Code, response.Body.String())
	facts, err := answers.LoadConfirmedAnswers(context.Background(), userID)
	require.NoError(t, err)
	require.Len(t, facts, 1)
	path := "/api/settings/application-answers/confirmed/" + facts[0].ID
	send := func(auth string, body any) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPatch, path, bytes.NewReader(mustJSON(t, body)))
		if auth != "" {
			r.Header.Set("Authorization", "Bearer "+auth)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		return w
	}
	require.Equal(t, 401, send("", map[string]any{"revision": 1, "revoke": true}).Code)
	require.Equal(t, 404, send(foreign, map[string]any{"revision": 1, "revoke": true}).Code)
	require.Equal(t, 400, send(token, map[string]any{"revision": 1, "meaning": map[string]any{"statement": "", "kind": "fact"}, "scope": "equivalent"}).Code)
	require.Equal(t, 400, send(token, map[string]any{"revision": 1, "revoke": true, "confirmed_by_user": true}).Code)
	require.Equal(t, 409, send(token, map[string]any{"revision": 99, "revoke": true}).Code)
	require.Equal(t, 200, send(token, map[string]any{"revision": 1, "revoke": true}).Code)
	require.Equal(t, 409, send(token, map[string]any{"revision": 1, "revoke": true}).Code)
}

func TestApplicationAnswers_HTTPOriginalChoicesRejectAliasesWithoutChangingFacts(t *testing.T) {
	svc, database := newTestServices(t)
	answers := applicationanswers.NewService(database, svc.Config.(*config.Store))
	answers.ConfirmMapping = bot.ConfirmFormMappingTx
	svc.ApplicationAnswers = answers
	router := handler.NewRouter(svc)
	token := registerAndLogin(t, router, "original-choice@fixture.test", "password123")
	var userID string
	require.NoError(t, database.QueryRow(`SELECT id FROM users WHERE email='original-choice@fixture.test'`).Scan(&userID))
	profile := domain.ResumeProfile{Summary: "Fixture candidate"}
	require.NoError(t, svc.Config.Set(userID, "resume_profile", profile))
	options := []string{"Yes, I consent", "No, I do not consent"}
	field := bot.SnapField{Ref: "f0", Label: "Mock hiring verification: do you consent?", Type: bot.SnapTypeSelect, Options: options, Required: true}
	store := bot.DBMappingStore{DB: database, UserID: userID}
	require.NoError(t, store.RecordProposals(context.Background(), bot.StepSnapshot{Platform: "linkedin", EmployerKey: "Fixture", Fields: []bot.SnapField{field}}, bot.StepInterpretation{Fields: []bot.FieldResolution{{Ref: "f0", Source: bot.SourceReview, Pending: true}}}))
	var mapping string
	require.NoError(t, database.QueryRow(`SELECT id FROM form_field_mappings WHERE user_id=?`, userID).Scan(&mapping))
	id, err := answers.RecordEncounter(context.Background(), userID, domain.ApplicationAnswerEncounter{ID: "control-fixture", FieldSignature: field.FieldSignature("linkedin"), Question: field.Label, Status: "required", MappingID: mapping, ProfileRevision: applicationanswers.ProfileRevision(&profile), Field: &domain.ApplicationAnswerField{Version: 1, Type: "select", Options: options, Required: true}})
	require.NoError(t, err)
	response := authGet(t, router, "/api/settings/application-answers/reviews", token)
	require.Equal(t, 200, response.Code)
	var page domain.ApplicationAnswerReviewPage
	require.NoError(t, json.NewDecoder(response.Body).Decode(&page))
	require.Equal(t, options, page.Items[0].Field.Options)
	path := "/api/settings/application-answers/reviews/" + id + "/confirm"
	response = authPost(t, router, path, token, map[string]any{"answer": "yes", "revision": 1})
	require.Equal(t, 400, response.Code)
	require.Contains(t, response.Body.String(), "original form options")
	var saved domain.ResumeProfile
	require.NoError(t, svc.Config.Get(userID, "resume_profile", &saved))
	require.Equal(t, profile, saved)
	response = authPost(t, router, path, token, map[string]any{"answer": "Yes, I consent", "revision": 1})
	require.Equal(t, 200, response.Code, response.Body.String())
	require.NoError(t, svc.Config.Get(userID, "resume_profile", &saved))
	require.Equal(t, "Yes, I consent", saved.ApplicationDefaults.FormAnswers["mapping_"+mapping])
}

func TestApplicationAnswers_HTTPInboxOwnershipReadAndOlderMapping(t *testing.T) {
	svc, database := newTestServices(t)
	answers := applicationanswers.NewService(database, svc.Config.(*config.Store))
	answers.ConfirmMapping = bot.ConfirmFormMappingTx
	svc.ApplicationAnswers = answers
	router := handler.NewRouter(svc)
	token := registerAndLogin(t, router, "review-http@fixture.test", "password123")
	other := registerAndLogin(t, router, "review-http-other@fixture.test", "password123")
	var userID string
	require.NoError(t, database.QueryRow(`SELECT id FROM users WHERE email=?`, "review-http@fixture.test").Scan(&userID))
	profile := domain.ResumeProfile{ApplicationDefaults: domain.ApplicationDefaults{NoticePeriod: "Two weeks"}}
	require.NoError(t, svc.Config.Set(userID, "resume_profile", profile))
	store := &bot.DBMappingStore{DB: database, UserID: userID}
	var mappingID string
	for n := 0; n < 105; n++ {
		snap := bot.StepSnapshot{Platform: "seek", EmployerKey: "fixture", Fields: []bot.SnapField{{Ref: "f0", Label: fmt.Sprintf("Notice question %d", n), Type: bot.SnapTypeText}}}
		require.NoError(t, store.RecordProposals(context.Background(), snap, bot.StepInterpretation{Fields: []bot.FieldResolution{{Ref: "f0", Source: bot.SourceReview, Action: bot.ActionSkip, Pending: true}}}))
		if n == 0 {
			require.NoError(t, database.QueryRow(`SELECT id FROM form_field_mappings WHERE user_id=?`, userID).Scan(&mappingID))
		}
	}
	id, err := answers.RecordEncounter(context.Background(), userID, domain.ApplicationAnswerEncounter{ID: "http-encounter", FieldSignature: "field", MappingID: mappingID, Question: "What is your notice period?", Status: "required", ProfileRevision: applicationanswers.ProfileRevision(&profile), Platform: "seek", Employer: "fixture"})
	require.NoError(t, err)
	response := authGet(t, router, "/api/settings/application-answers/reviews", token)
	require.Equal(t, 200, response.Code)
	var page domain.ApplicationAnswerReviewPage
	require.NoError(t, json.NewDecoder(response.Body).Decode(&page))
	require.Equal(t, 1, page.UnresolvedCount)
	require.Equal(t, 1, page.UnreadCount)
	response = authPost(t, router, "/api/settings/application-answers/reviews/read", token, map[string]any{})
	require.Equal(t, 204, response.Code)
	response = authGet(t, router, "/api/settings/application-answers/reviews", token)
	require.NoError(t, json.NewDecoder(response.Body).Decode(&page))
	require.Equal(t, 1, page.UnresolvedCount)
	require.Zero(t, page.UnreadCount)
	path := "/api/settings/application-answers/reviews/" + id + "/confirm"
	require.Equal(t, 404, authPost(t, router, path, other, map[string]any{"answer": "Two weeks", "revision": 1}).Code)
	response = authPost(t, router, path, token, map[string]any{"answer": "Two weeks", "revision": 1})
	require.Equal(t, 200, response.Code, response.Body.String())
	var state string
	require.NoError(t, database.QueryRow(`SELECT provenance FROM form_field_mappings WHERE id=?`, mappingID).Scan(&state))
	require.Equal(t, "confirmed_by_reviewer", state)
	require.Equal(t, 409, authPost(t, router, path, token, map[string]any{"answer": "Two weeks", "revision": 1}).Code)
	// Legacy direct-ID compatibility also works beyond its list's latest 100.
	response = authPost(t, router, "/api/settings/form-mappings/"+mappingID+"/confirm", token, map[string]any{"confirmed": true, "binding_key": "application_defaults.notice_period"})
	require.Equal(t, 200, response.Code, response.Body.String())
}

func TestApplicationAnswers_HTTPOptionalQuestionsListAndAnswerWithTopics(t *testing.T) {
	svc, database := newTestServices(t)
	answers := applicationanswers.NewService(database, svc.Config.(*config.Store))
	svc.ApplicationAnswers = answers
	router := handler.NewRouter(svc)
	token := registerAndLogin(t, router, "optional-http@fixture.test", "password123")
	other := registerAndLogin(t, router, "optional-http-other@fixture.test", "password123")
	var userID string
	require.NoError(t, database.QueryRow(`SELECT id FROM users WHERE email='optional-http@fixture.test'`).Scan(&userID))
	profile := domain.ResumeProfile{Summary: "Fixture candidate"}
	require.NoError(t, svc.Config.Set(userID, "resume_profile", profile))
	ctx := context.Background()
	var id string
	for _, encounter := range []string{"optional-1", "optional-2"} {
		var err error
		id, err = answers.RecordEncounter(ctx, userID, domain.ApplicationAnswerEncounter{ID: encounter, FieldSignature: "forklift", Question: "Do you hold a forklift licence?", Status: "required", Optional: true, Employer: "Fixture employer", Country: "Australia", Platform: "fixture", ProfileRevision: applicationanswers.ProfileRevision(&profile), Reason: "Optional question left blank", Source: "review", Field: &domain.ApplicationAnswerField{Version: 1, Type: "radio", Options: []string{"Yes", "No"}}})
		require.NoError(t, err)
	}
	_, revision, err := answers.BackgroundCandidates(ctx, userID, 20, applicationanswers.MinOptionalSightings)
	require.NoError(t, err)
	require.NoError(t, answers.RecordBackgroundCheck(ctx, userID, id, revision, "unanswerable"))

	list := func(token, state string) domain.ApplicationAnswerReviewPage {
		response := authGet(t, router, "/api/settings/application-answers/reviews?state="+state, token)
		require.Equal(t, 200, response.Code, response.Body.String())
		var page domain.ApplicationAnswerReviewPage
		require.NoError(t, json.NewDecoder(response.Body).Decode(&page))
		return page
	}
	page := list(token, "optional")
	require.Len(t, page.Items, 1)
	assert.Equal(t, id, page.Items[0].ID)
	assert.Zero(t, page.UnresolvedCount, "optional questions are never unresolved")
	assert.Empty(t, list(other, "optional").Items)
	assert.Equal(t, 400, authGet(t, router, "/api/settings/application-answers/reviews?state=everything", token).Code)

	// Answering also saves a common answer: the profile changes in the same
	// confirmation, and the optional question still resolves.
	response := authPost(t, router, "/api/settings/application-answers/reviews/"+id+"/confirm", token, map[string]any{"answer": "Yes", "revision": page.Items[0].Revision, "profile_revision": page.Items[0].ProfileRevision, "topics": map[string]any{"sponsorship": map[string]any{"requires_sponsorship": false}}})
	require.Equal(t, 200, response.Code, response.Body.String())
	var saved domain.ResumeProfile
	require.NoError(t, svc.Config.Get(userID, "resume_profile", &saved))
	require.NotNil(t, saved.ApplicationDefaults.RequiresSponsorship)
	assert.False(t, *saved.ApplicationDefaults.RequiresSponsorship)
	require.Len(t, saved.ApplicationDefaults.CustomAnswers, 1)
	assert.Equal(t, "Yes", saved.ApplicationDefaults.CustomAnswers[0].Answer)
	assert.Empty(t, list(token, "optional").Items)
	history := list(token, "history")
	require.Len(t, history.Items, 1)
	assert.Equal(t, "resolved", history.Items[0].Lifecycle)
}
