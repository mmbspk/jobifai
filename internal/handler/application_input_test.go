package handler_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/applicationanswers"
	"github.com/user/jobifai/internal/applicationinput"
	"github.com/user/jobifai/internal/config"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/handler"
)

type inputHTTP struct {
	router  http.Handler
	db      *sql.DB
	answers *applicationanswers.Service
	coord   *applicationinput.Coordinator
}

func newInputHTTP(t *testing.T) *inputHTTP {
	t.Helper()
	svc, database := newTestServices(t)
	cfg := svc.Config.(*config.Store)
	answers := applicationanswers.NewService(database, cfg)
	answers.Knowledge = nil
	svc.ApplicationAnswers = answers
	coord := applicationinput.NewCoordinator(&applicationinput.Store{DB: database}, answers, cfg)
	svc.ApplicationInput = coord
	return &inputHTTP{router: handler.NewRouter(svc), db: database, answers: answers, coord: coord}
}

func (h *inputHTTP) user(t *testing.T, email string) (string, string) {
	t.Helper()
	token := registerAndLogin(t, h.router, email, "password123")
	var id string
	require.NoError(t, h.db.QueryRow(`SELECT id FROM users WHERE email=?`, email).Scan(&id))
	return id, token
}

// deferred records a required question for jobID as the bot would and
// returns the request ID.
func (h *inputHTTP) request(t *testing.T, userID, jobID string, live bool) (string, <-chan applicationinput.WaitResult) {
	t.Helper()
	field := &domain.ApplicationAnswerField{Version: 1, Type: "radio", Options: []string{"Yes", "No"}, Required: true}
	reviewID, err := h.answers.RecordEncounter(context.Background(), userID, domain.ApplicationAnswerEncounter{ID: uuid.NewString(), Question: "Do you hold a current licence?", Status: "required", FieldSignature: "sig:licence", Platform: "linkedin", Employer: "Acme", ProfileRevision: applicationanswers.ProfileRevision(&domain.ResumeProfile{}), UseStatus: "not_used", Reason: domain.ApplicationAnswerMissingFactReason, Field: field, JobID: jobID})
	require.NoError(t, err)
	_, err = h.db.Exec(`INSERT INTO jobs_skipped(id,user_id,platform,company,role,location,link,skip_reason,suitability_score,suitability_reasoning,viewed_at) VALUES(?,?,'linkedin','Acme Ltd','Coordinator','','https://www.linkedin.com/jobs/view/1','easy apply: application deferred: an answer needs confirmation',8,'',datetime('now'))`, jobID, userID)
	require.NoError(t, err)
	item := applicationinput.Item{ReviewID: reviewID, Kind: domain.ApplicationInputMissingInformation, Question: "Do you hold a current licence?", Reason: "This application needs information that is not in your profile yet.", Field: field}
	ref := applicationinput.JobRef{JobID: jobID, Title: "Coordinator", Employer: "Acme Ltd", Source: domain.ApplicationInputSourceBot, Platform: "linkedin"}
	out := make(chan applicationinput.WaitResult, 1)
	go func() {
		result, err := h.coord.Await(context.Background(), applicationinput.WaitRequest{UserID: userID, Job: ref, Items: []applicationinput.Item{item}, Live: live})
		require.NoError(t, err)
		out <- result
	}()
	if !live {
		<-out
	} else {
		require.Eventually(t, func() bool { return h.coord.LiveCount(userID) == 1 }, 5*time.Second, 5*time.Millisecond)
	}
	var id string
	require.NoError(t, h.db.QueryRow(`SELECT id FROM application_input_requests WHERE user_id=? AND review_id=?`, userID, reviewID).Scan(&id))
	return id, out
}

func (h *inputHTTP) list(t *testing.T, token string) []domain.ApplicationInputRequest {
	t.Helper()
	w := authGet(t, h.router, "/api/application-input/requests", token)
	require.Equal(t, 200, w.Code, w.Body.String())
	var body struct {
		Items []domain.ApplicationInputRequest `json:"items"`
	}
	require.NoError(t, json.NewDecoder(w.Body).Decode(&body))
	return body.Items
}

func TestApplicationInputHTTP_AnswerResumesLiveApplication(t *testing.T) {
	h := newInputHTTP(t)
	userID, token := h.user(t, "input-live@fixture.test")
	id, done := h.request(t, userID, "job-live", true)

	w := authGet(t, h.router, "/api/application-input/summary", token)
	require.Equal(t, 200, w.Code)
	var summary domain.ApplicationInputSummary
	require.NoError(t, json.NewDecoder(w.Body).Decode(&summary))
	require.Equal(t, 1, summary.Waiting)

	items := h.list(t, token)
	require.Len(t, items, 1)
	require.True(t, items[0].Live)
	require.Equal(t, 400, authPost(t, h.router, "/api/application-input/requests/"+id+"/answer", token, map[string]any{"answer": "Perhaps", "revision": items[0].Revision}).Code)
	require.Equal(t, 409, authPost(t, h.router, "/api/application-input/requests/"+id+"/answer", token, map[string]any{"answer": "Yes", "revision": items[0].Revision + 5}).Code)
	require.Equal(t, 400, authPost(t, h.router, "/api/application-input/requests/"+id+"/answer", token, map[string]any{"answer": "Yes", "revision": items[0].Revision, "unknown": true}).Code)
	require.NotNil(t, items[0].SecondsLeft)
	w = authPost(t, h.router, "/api/application-input/requests/"+id+"/answer", token, map[string]any{"answer": "Yes", "revision": items[0].Revision})
	require.Equal(t, 200, w.Code, w.Body.String())
	var answered domain.ApplicationInputRequest
	require.NoError(t, json.NewDecoder(w.Body).Decode(&answered))
	require.Equal(t, domain.ApplicationInputAnswered, answered.State)
	select {
	case result := <-done:
		require.Equal(t, applicationinput.Resume, result.Outcome)
	case <-time.After(5 * time.Second):
		t.Fatal("waiting application did not resume")
	}
}

func TestApplicationInputHTTP_OtherUserCannotSeeOrAct(t *testing.T) {
	h := newInputHTTP(t)
	ownerID, _ := h.user(t, "input-owner@fixture.test")
	_, otherToken := h.user(t, "input-other@fixture.test")
	id, _ := h.request(t, ownerID, "job-owned", false)
	require.Empty(t, h.list(t, otherToken))
	for _, action := range []string{"answer", "later", "skip", "retry"} {
		w := authPost(t, h.router, "/api/application-input/requests/"+id+"/"+action, otherToken, map[string]any{"answer": "Yes", "revision": 1})
		if action != "answer" {
			w = authPost(t, h.router, "/api/application-input/requests/"+id+"/"+action, otherToken, map[string]any{"revision": 1})
		}
		require.Equal(t, 404, w.Code, action)
	}
}

func TestApplicationInputHTTP_DeferredLaterSkipRetryAndCannotApply(t *testing.T) {
	h := newInputHTTP(t)
	userID, token := h.user(t, "input-deferred@fixture.test")
	id, _ := h.request(t, userID, "job-deferred", false)

	// Waiting for an answer is not Cannot Apply.
	w := authGet(t, h.router, "/api/jobs/cannot-apply", token)
	require.Equal(t, 200, w.Code)
	var cannot []domain.SkippedJob
	require.NoError(t, json.NewDecoder(w.Body).Decode(&cannot))
	require.Empty(t, cannot)

	items := h.list(t, token)
	require.Len(t, items, 1)
	require.Equal(t, domain.ApplicationInputDeferred, items[0].State)
	w = authPost(t, h.router, "/api/application-input/requests/"+id+"/later", token, map[string]any{"revision": items[0].Revision})
	require.Equal(t, 200, w.Code, w.Body.String())
	require.Equal(t, 409, authPost(t, h.router, "/api/application-input/requests/"+id+"/retry", token, map[string]any{"revision": items[0].Revision}).Code, "nothing saved yet")
	w = authPost(t, h.router, "/api/application-input/requests/"+id+"/answer", token, map[string]any{"answer": "No", "revision": items[0].Revision})
	require.Equal(t, 200, w.Code, w.Body.String())
	var answered domain.ApplicationInputRequest
	require.NoError(t, json.NewDecoder(w.Body).Decode(&answered))
	require.Equal(t, 409, authPost(t, h.router, "/api/application-input/requests/"+id+"/skip", token, map[string]any{"revision": answered.Revision}).Code)
	require.Equal(t, 409, authPost(t, h.router, "/api/application-input/requests/"+id+"/retry", token, map[string]any{"revision": answered.Revision - 1}).Code)
	w = authPost(t, h.router, "/api/application-input/requests/"+id+"/retry", token, map[string]any{"revision": answered.Revision})
	require.Equal(t, 202, w.Code, w.Body.String())
	var queued int
	require.NoError(t, h.db.QueryRow(`SELECT COUNT(*) FROM jobs_approved_queue WHERE user_id=? AND job_id='job-deferred' AND needs_evaluation=1`, userID).Scan(&queued))
	require.Equal(t, 1, queued)
	require.Empty(t, h.list(t, token))

	// Skip lists the job with skipped jobs, not Cannot Apply.
	skipID, _ := h.request(t, userID, "job-skip", false)
	items = h.list(t, token)
	require.Len(t, items, 1)
	require.Equal(t, 200, authPost(t, h.router, "/api/application-input/requests/"+skipID+"/skip", token, map[string]any{"revision": items[0].Revision}).Code)
	w = authGet(t, h.router, "/api/jobs/skipped", token)
	var skipped []domain.SkippedJob
	require.NoError(t, json.NewDecoder(w.Body).Decode(&skipped))
	require.Len(t, skipped, 1)
	require.Equal(t, "job-skip", skipped[0].ID)
	w = authGet(t, h.router, "/api/jobs/cannot-apply", token)
	require.NoError(t, json.NewDecoder(w.Body).Decode(&cannot))
	require.Empty(t, cannot)
}

func TestApplicationInputHTTP_SettingsBounds(t *testing.T) {
	h := newInputHTTP(t)
	_, token := h.user(t, "input-settings@fixture.test")
	w := authGet(t, h.router, "/api/settings/application-input", token)
	require.Equal(t, 200, w.Code)
	var settings domain.ApplicationInputSettings
	require.NoError(t, json.NewDecoder(w.Body).Decode(&settings))
	require.Equal(t, domain.DefaultApplicationInputSettings(), settings)
	for _, bad := range []map[string]int{{"response_minutes": 1, "max_waiting": 3}, {"response_minutes": 6, "max_waiting": 3}, {"response_minutes": 3, "max_waiting": 0}, {"response_minutes": 3, "max_waiting": 6}} {
		require.Equal(t, 400, authPut(t, h.router, "/api/settings/application-input", token, bad).Code)
	}
	w = authPut(t, h.router, "/api/settings/application-input", token, map[string]int{"response_minutes": 2, "max_waiting": 5})
	require.Equal(t, 200, w.Code, w.Body.String())
	w = authGet(t, h.router, "/api/settings/application-input", token)
	require.NoError(t, json.NewDecoder(w.Body).Decode(&settings))
	require.Equal(t, domain.ApplicationInputSettings{ResponseMinutes: 2, MaxWaiting: 5}, settings)
}

func TestApplicationInputHTTP_Unavailable(t *testing.T) {
	svc, _ := newTestServices(t)
	router := handler.NewRouter(svc)
	token := registerAndLogin(t, router, "input-none@fixture.test", "password123")
	require.Equal(t, 503, authGet(t, router, "/api/application-input/summary", token).Code)
}
