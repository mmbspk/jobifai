package handler_test

import (
	"context"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/bot"
	"github.com/user/jobifai/internal/handler"
	"testing"
	"time"
)

type dryBot struct{ stubBotCtrl }

func (dryBot) DryRun() bool { return true }
func (dryBot) ApplyFromURL(context.Context, string, string, string, bool) (bot.ApplyFromURLResult, error) {
	return bot.ApplyFromURLResult{DryRun: true, JobID: "job"}, nil
}
func TestDryRunHTTPKeepsQueueAndReportsNoSubmission(t *testing.T) {
	svc, db := newTestServices(t)
	svc.Bot = dryBot{}
	router := handler.NewRouter(svc)
	token := registerAndLogin(t, router, "dry@fixture.test", "password123")
	require.Contains(t, authGet(t, router, "/api/bot/status", token).Body.String(), `"dry_run":true`)
	require.Equal(t, 409, authPost(t, router, "/api/bot/review/job/approve", token, map[string]any{}).Code)
	const url = "https://au.seek.com/job/12345678"
	_, err := db.Exec("INSERT INTO jobs_approved_queue(job_id,user_id,platform,company,role,link,approved_at) SELECT 'job',id,'seek','Company','Role',?,datetime('now') FROM users WHERE email='dry@fixture.test'", url)
	require.NoError(t, err)
	id := uuid.NewString()
	body := map[string]any{"id": id, "url": url}
	require.Contains(t, authPost(t, router, "/api/bot/apply-url", token, body).Body.String(), `"status":"dry_run"`)
	require.Equal(t, 202, authPost(t, router, "/api/bot/apply-tasks", token, body).Code)
	require.Eventually(t, func() bool {
		var response string
		return db.QueryRow("SELECT json_extract(response_json,'$.status') FROM apply_url_tasks WHERE id=? AND state='succeeded'", id).Scan(&response) == nil && response == "dry_run"
	}, 3*time.Second, 10*time.Millisecond)
	var n int
	require.NoError(t, db.QueryRow("SELECT COUNT(*) FROM jobs_approved_queue WHERE job_id='job'").Scan(&n))
	require.Equal(t, 1, n)
}

func TestDryRunRoutesRejectLiveServer(t *testing.T) {
	svc, _ := newTestServices(t)
	svc.Bot = stubBotCtrl{}
	router := handler.NewRouter(svc)
	token := registerAndLogin(t, router, "live@fixture.test", "password123")
	for _, route := range []string{"start", "apply-tasks"} {
		require.Equal(t, 409, authPost(t, router, "/api/bot/dry-run/"+route, token, map[string]any{}).Code)
	}
}
