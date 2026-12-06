package handler_test

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/handler"
)

// A single connection proves list scans no longer issue a nested per-row
// lookup; foreign labels and rows without a role must remain correctly scoped.
func TestTargetRoleListLabelsWithSingleConnection(t *testing.T) {
	svc, db := newTestServices(t)
	router := handler.NewRouter(svc)
	token := registerAndLogin(t, router, "list-roles@roles.test", "password123")
	user, err := svc.Users.ByEmail("list-roles@roles.test")
	require.NoError(t, err)

	for _, prefix := range []string{"applied", "skipped", "cannot", "top", "review"} {
		for _, suffix := range []string{"match", "global"} {
			id := prefix + "-" + suffix
			switch prefix {
			case "applied":
				_, err = db.Exec("INSERT INTO jobs_applied(id,user_id,platform,company,role,link,applied_at) VALUES(?,?,'linkedin','Company','Job role','https://example.test/job','2026-12-06T00:00:00Z')", id, user.ID)
			case "skipped", "cannot":
				reason := "blacklisted"
				if prefix == "cannot" {
					reason = "easy apply: upload rejected"
				}
				_, err = db.Exec("INSERT INTO jobs_skipped(id,user_id,platform,company,role,link,skip_reason,viewed_at) VALUES(?,?,'linkedin','Company','Job role','https://example.test/job',?,'2026-12-06T00:00:00Z')", id, user.ID, reason)
			default:
				easy := prefix == "review"
				_, err = db.Exec("INSERT INTO jobs_pending_review(job_id,user_id,platform,company,role,link,easy_apply,suitability_score,resume_path,cover_letter_path,created_at) VALUES(?,?,'linkedin','Company','Job role','https://example.test/job',?,9,'','','2026-12-06T00:00:00Z')", id, user.ID, easy)
			}
			require.NoError(t, err)
			if suffix == "match" {
				_, err = db.Exec("INSERT INTO application_target_roles(user_id,job_id,role_id,role_title) VALUES(?,?,?,?)", user.ID, id, "role-"+id, "Target "+id)
				require.NoError(t, err)
				_, err = db.Exec("INSERT INTO application_target_roles(user_id,job_id,role_id,role_title) VALUES('foreign-user',?,'foreign-role','Foreign role')", id)
				require.NoError(t, err)
			}
		}
	}
	db.SetMaxOpenConns(1)
	for _, tc := range []struct{ path, prefix string }{
		{"/api/jobs/applied", "applied"}, {"/api/jobs/skipped", "skipped"},
		{"/api/jobs/cannot-apply", "cannot"}, {"/api/jobs/top-matches", "top"},
		{"/api/bot/review/pending", "review"},
	} {
		t.Run(tc.prefix, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			req := httptest.NewRequest("GET", tc.path, nil).WithContext(ctx)
			req.Header.Set("Authorization", "Bearer "+token)
			response := httptest.NewRecorder()
			router.ServeHTTP(response, req)
			require.Equal(t, 200, response.Code, response.Body.String())
			var jobs []struct {
				ID     string `json:"id"`
				JobID  string `json:"job_id"`
				RoleID string `json:"target_role_id"`
				Title  string `json:"target_role_title"`
			}
			require.NoError(t, json.Unmarshal(response.Body.Bytes(), &jobs))
			require.Len(t, jobs, 2)
			for _, job := range jobs {
				id := job.ID
				if id == "" {
					id = job.JobID
				}
				if id == tc.prefix+"-match" {
					require.Equal(t, "role-"+id, job.RoleID)
					require.Equal(t, "Target "+id, job.Title)
				} else {
					require.Equal(t, tc.prefix+"-global", id)
					require.Empty(t, job.RoleID)
				}
			}
		})
	}
}
