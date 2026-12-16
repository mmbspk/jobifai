package handler_test

import (
	"encoding/json"
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/handler"
)

func TestJobs_SkippedScoreFilterSortAndTotal(t *testing.T) {
	svc, db := newTestServices(t)
	router := handler.NewRouter(svc)
	token := registerAndLogin(t, router, "list-filters@example.com", "password123")
	me := authGet(t, router, "/api/me", token)
	var user map[string]any
	require.NoError(t, json.NewDecoder(me.Body).Decode(&user))
	userID := user["id"].(string)

	for _, row := range []struct {
		id, company, reason, viewed string
		score                       int
	}{
		{"older-six", "Acme", "Below suitability threshold", "2026-01-01T00:00:00Z", 6},
		{"newer-six", "Acme", "Below suitability threshold", "2026-01-03T00:00:00Z", 6},
		{"other-score", "Other", "Below suitability threshold", "2026-01-04T00:00:00Z", 8},
		{"cannot-apply", "Acme", "easy apply: form blocked", "2026-01-05T00:00:00Z", 6},
	} {
		_, err := db.Exec(`INSERT INTO jobs_skipped(id,user_id,platform,company,role,link,skip_reason,suitability_score,viewed_at)
			VALUES(?,?,'linkedin',?,'Analyst','https://example.com',?,?,?)`, row.id, userID, row.company, row.reason, row.score, row.viewed)
		require.NoError(t, err)
	}
	for _, row := range []struct {
		id, company, reason string
	}{
		{"unknown-score", "Unscored", "Manual skip"},
		{"zero-score", "Zero", "score 0 < 5"},
	} {
		_, err := db.Exec(`INSERT INTO jobs_skipped(id,user_id,platform,company,role,link,skip_reason,suitability_score,viewed_at)
			VALUES(?,?,'linkedin',?,'Analyst','https://example.com',?,0,'2026-01-06T00:00:00Z')`,
			row.id, userID, row.company, row.reason)
		require.NoError(t, err)
	}

	response := authGet(t, router, "/api/jobs/skipped?score=6&sort=latest&limit=1&with_total=true", token)
	require.Equal(t, 200, response.Code, response.Body.String())
	require.Equal(t, "2", response.Header().Get("X-Total-Count"))
	var first []domain.SkippedJob
	require.NoError(t, json.NewDecoder(response.Body).Decode(&first))
	require.Len(t, first, 1)
	require.Equal(t, "newer-six", first[0].ID)

	response = authGet(t, router, "/api/jobs/skipped?score=6&sort=latest&limit=1&offset=1&with_total=true", token)
	require.Equal(t, "2", response.Header().Get("X-Total-Count"))
	var second []domain.SkippedJob
	require.NoError(t, json.NewDecoder(response.Body).Decode(&second))
	require.Len(t, second, 1)
	require.Equal(t, "older-six", second[0].ID)

	response = authGet(t, router, "/api/jobs/skipped?score=6&sort=oldest&search=Acme&with_total=true", token)
	require.Equal(t, "2", response.Header().Get("X-Total-Count"))
	var oldest []domain.SkippedJob
	require.NoError(t, json.NewDecoder(response.Body).Decode(&oldest))
	require.Equal(t, "older-six", oldest[0].ID)

	response = authGet(t, router, "/api/jobs/skipped?score=8&with_total=true", token)
	require.Equal(t, "1", response.Header().Get("X-Total-Count"))

	response = authGet(t, router, "/api/jobs/skipped?score=unknown&with_total=true", token)
	require.Equal(t, 200, response.Code, response.Body.String())
	require.Equal(t, "1", response.Header().Get("X-Total-Count"))
	var unknown []domain.SkippedJob
	require.NoError(t, json.NewDecoder(response.Body).Decode(&unknown))
	require.Len(t, unknown, 1)
	require.Equal(t, "unknown-score", unknown[0].ID)

	response = authGet(t, router, "/api/jobs/skipped?score=0&with_total=true", token)
	require.Equal(t, 200, response.Code, response.Body.String())
	require.Equal(t, "1", response.Header().Get("X-Total-Count"))
	var zero []domain.SkippedJob
	require.NoError(t, json.NewDecoder(response.Body).Decode(&zero))
	require.Len(t, zero, 1)
	require.Equal(t, "zero-score", zero[0].ID)
}

func TestJobs_SkippedSearchTreatsLikeWildcardsLiterally(t *testing.T) {
	svc, db := newTestServices(t)
	router := handler.NewRouter(svc)
	token := registerAndLogin(t, router, "literal-search@example.com", "password123")
	me := authGet(t, router, "/api/me", token)
	var user map[string]any
	require.NoError(t, json.NewDecoder(me.Body).Decode(&user))
	userID := user["id"].(string)

	rows := []struct {
		id, company string
	}{
		{"literal-percent", "literal % marker"},
		{"percent-decoy", "literal x marker"},
		{"literal-underscore", "literal _ marker"},
		{"underscore-decoy", "literal x marker"},
		{"literal-backslash", `literal \ marker`},
		{"backslash-decoy", "literal c marker"},
	}
	for _, row := range rows {
		_, err := db.Exec(`INSERT INTO jobs_skipped(id,user_id,platform,company,role,link,skip_reason,suitability_score,viewed_at)
			VALUES(?,?,'linkedin',?,'Analyst','https://example.com','Manual skip',7,'2026-01-06T00:00:00Z')`,
			row.id, userID, row.company)
		require.NoError(t, err)
	}

	for _, tc := range []struct {
		query, wantID string
	}{
		{"%", "literal-percent"},
		{"_", "literal-underscore"},
		{`\`, "literal-backslash"},
	} {
		response := authGet(t, router,
			"/api/jobs/skipped?search="+url.QueryEscape(tc.query)+"&with_total=true", token)
		require.Equal(t, 200, response.Code, response.Body.String())
		require.Equal(t, "1", response.Header().Get("X-Total-Count"))
		var matches []domain.SkippedJob
		require.NoError(t, json.NewDecoder(response.Body).Decode(&matches))
		require.Len(t, matches, 1)
		require.Equal(t, tc.wantID, matches[0].ID)
	}
}

func TestJobs_FilteredTotalsAcrossOtherLists(t *testing.T) {
	svc, db := newTestServices(t)
	router := handler.NewRouter(svc)
	token := registerAndLogin(t, router, "other-list-filters@example.com", "password123")
	me := authGet(t, router, "/api/me", token)
	var user map[string]any
	require.NoError(t, json.NewDecoder(me.Body).Decode(&user))
	userID := user["id"].(string)

	_, err := db.Exec(`INSERT INTO jobs_applied(id,user_id,platform,company,role,link,suitability_score,applied_at)
		VALUES('applied-six',?,'seek','Acme','Analyst','https://example.com',6,'2026-01-02T00:00:00Z'),
		('applied-eight',?,'linkedin','Other','Manager','https://example.com',8,'2026-01-03T00:00:00Z')`, userID, userID)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO jobs_skipped(id,user_id,platform,company,role,link,skip_reason,suitability_score,viewed_at)
		VALUES('blocked-six',?,'seek','Acme','Analyst','https://example.com','easy apply: blocked',6,'2026-01-04T00:00:00Z')`, userID)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO jobs_pending_review(job_id,user_id,company,role,platform,link,suitability_score,easy_apply,created_at)
		VALUES('pending-eight',?,'seek','Acme','Analyst','https://example.com',8,0,'2026-01-05T00:00:00Z')`, userID)
	require.NoError(t, err)

	for _, tc := range []struct{ path, total string }{
		{"/api/jobs/applied?score=6&platform=seek&with_total=true", "1"},
		{"/api/jobs/applied?search=missing&with_total=true", "0"},
		{"/api/jobs/cannot-apply?score=6&with_total=true", "1"},
		{"/api/jobs/top-matches?score=8&with_total=true", "1"},
	} {
		response := authGet(t, router, tc.path, token)
		require.Equal(t, 200, response.Code, "%s: %s", tc.path, response.Body.String())
		require.Equal(t, tc.total, response.Header().Get("X-Total-Count"), tc.path)
	}
}
