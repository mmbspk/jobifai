package handler_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/handler"
)

func TestAdminAnswerMetricsSummarizeOutcomesCostsAndCatalog(t *testing.T) {
	svc, db := newTestServices(t)
	router := handler.NewRouter(svc)
	candidate := registerAndLogin(t, router, "candidate-metrics@example.com", "password123")
	admin := registerAndLogin(t, router, "admin-metrics@example.com", "password123")
	setUserAdmin(t, db, "admin-metrics@example.com")
	var user string
	require.NoError(t, db.QueryRow("SELECT id FROM users WHERE email=?", "candidate-metrics@example.com").Scan(&user))

	for _, attempt := range []struct{ id, outcome, reason string }{{"a1", "submitted_confirmed", ""}, {"a2", "blocked", "answer_confirmation"}, {"a3", "blocked", "answer_format"}} {
		_, err := db.Exec(`INSERT INTO apply_attempts(id,user_id,platform,outcome,reason_code,started_at) VALUES(?,?,?,?,?,strftime('%Y-%m-%dT%H:%M:%SZ','now'))`, attempt.id, user, "linkedin", attempt.outcome, attempt.reason)
		require.NoError(t, err)
	}
	for i, outcome := range []string{"profile", "profile", "fact", "model", "asked", "held", "blank"} {
		reason := map[string]string{"asked": "missing_profile", "held": "invalid_option", "blank": "optional"}[outcome]
		_, err := db.Exec(`INSERT INTO answer_outcomes(user_id,attempt_id,field_key,platform,outcome,reason) VALUES(?,?,?,?,?,?)`, user, "a1", string(rune('a'+i)), "linkedin", outcome, reason)
		require.NoError(t, err)
	}
	for i, credits := range []int{4, 6} {
		_, err := db.Exec(`INSERT INTO llm_usage_events(id,user_id,task,provider,requested_model,actual_model,credits_burned,apply_attempt_id) VALUES(?,?,?,?,?,?,?,?)`, "u"+string(rune('0'+i)), user, "form_answer", "claude", "m", "m", credits, "a1")
		require.NoError(t, err)
	}
	_, err := db.Exec(`INSERT INTO llm_usage_events(id,user_id,task,provider,requested_model,actual_model,credits_burned) VALUES('other',?,'scoring','claude','m','m',50)`, user)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO question_meanings(signature,shape_json,requirement_json,state) VALUES('s1','{}','{}','verified'),('s2','{}','{}','candidate')`)
	require.NoError(t, err)

	require.Equal(t, http.StatusForbidden, authGet(t, router, "/api/admin/answer-metrics", candidate).Code)
	res := authGet(t, router, "/api/admin/answer-metrics?period=7d", admin)
	require.Equal(t, http.StatusOK, res.Code)
	var m handler.AnswerMetrics
	require.NoError(t, json.Unmarshal(res.Body.Bytes(), &m))
	require.NotNil(t, m.Training)
	assert.Equal(t, 2, m.Training.Quarantined)
	assert.Equal(t, 7, m.Fields.Total)
	assert.Equal(t, 2, m.Fields.ByOutcome["profile"])
	require.NotNil(t, m.Fields.FreeShare)
	assert.InDelta(t, 0.75, *m.Fields.FreeShare, 0.001, "three of four answered fields needed no model call")
	assert.InDelta(t, 0.25, *m.Fields.FactShare, 0.001)
	assert.Contains(t, m.Reasons, handler.AnswerReasonCount{Outcome: "asked", Reason: "missing_profile", Count: 1})
	assert.Equal(t, 3, m.Applications.Attempts)
	assert.Equal(t, 1, m.Applications.Submitted)
	assert.Equal(t, 1, m.Applications.ByReason["blocked:answer_format"])
	assert.Equal(t, 2, m.Applications.ModelCalls, "only usage attributed to these attempts counts")
	assert.Equal(t, int64(10), m.Applications.Credits)
	require.NotNil(t, m.Applications.CreditsPerSubmitted)
	assert.InDelta(t, 10, *m.Applications.CreditsPerSubmitted, 0.001)
	assert.Equal(t, map[string]int{"verified": 1, "candidate": 1}, m.Catalog.ByState)
}
