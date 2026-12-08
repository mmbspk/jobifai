package handler_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/config"
	"github.com/user/jobifai/internal/documents"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/handler"
)

func rolePreferences(t *testing.T, router http.Handler, token string) domain.WorkPreferences {
	t.Helper()
	w := authGet(t, router, "/api/settings/preferences", token)
	require.Equal(t, 200, w.Code, w.Body.String())
	var p domain.WorkPreferences
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &p))
	return p
}
func roleUpload(t *testing.T, router http.Handler, token, roleID, kind, name, text, expected string) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	require.NoError(t, writer.WriteField("kind", kind))
	require.NoError(t, writer.WriteField("expected_version_id", expected))
	file, err := writer.CreateFormFile("file", name)
	require.NoError(t, err)
	_, err = file.Write([]byte(text))
	require.NoError(t, err)
	require.NoError(t, writer.Close())
	req := httptest.NewRequest("POST", "/api/settings/preferences/roles/"+roleID+"/upload", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

func TestTargetRoleMembershipBoundaries(t *testing.T) {
	for _, tc := range []struct {
		plan  string
		limit int
	}{{"trial", 2}, {"starter", 5}, {"pro", 10}} {
		t.Run(tc.plan, func(t *testing.T) {
			svc, db := newTestServices(t)
			router := handler.NewRouter(svc)
			email := tc.plan + "@roles.test"
			token := registerAndLogin(t, router, email, "password123")
			user, err := svc.Users.ByEmail(email)
			require.NoError(t, err)
			_, err = db.Exec("INSERT INTO user_quota(user_id,plan,stripe_subscription_status) VALUES(?,?,?)", user.ID, tc.plan, "active")
			require.NoError(t, err)
			p := rolePreferences(t, router, token)
			require.Equal(t, tc.limit, p.TargetRoleLimit)
			p.TargetRoles = []domain.TargetRole{}
			for i := 0; i < tc.limit; i++ {
				p.TargetRoles = append(p.TargetRoles, domain.TargetRole{ID: fmt.Sprint(i), Title: fmt.Sprintf("Role %d", i)})
			}
			require.Equal(t, 200, authPost(t, router, "/api/settings/preferences", token, p).Code)
			p = rolePreferences(t, router, token)
			p.TargetRoles = append(p.TargetRoles, domain.TargetRole{ID: "extra", Title: "Another role"})
			p.TargetRoleLimit = 999
			p.TargetRoleUnlimited = true
			p.TargetRolePlan = "pro"
			require.Equal(t, 422, authPost(t, router, "/api/settings/preferences", token, p).Code)
			_, err = db.Exec("UPDATE user_quota SET plan='trial' WHERE user_id=?", user.ID)
			require.NoError(t, err)
			p = rolePreferences(t, router, token)
			p.TargetRoles[0].Title = "Updated role"
			p.CompanyBlacklist = []string{"Example"}
			require.Equal(t, 200, authPost(t, router, "/api/settings/preferences", token, p).Code)
			require.Len(t, rolePreferences(t, router, token).TargetRoles, tc.limit)
		})
	}
}

func TestTargetRoleAdminAndTesterEntitlements(t *testing.T) {
	for _, account := range []string{"admin", "tester"} {
		for _, quota := range []string{"missing", "expired", "canceled"} {
			t.Run(account+"/"+quota, func(t *testing.T) {
				svc, db := newTestServices(t)
				router := handler.NewRouter(svc)
				email := account + "-" + quota + "@roles.test"
				token := registerAndLogin(t, router, email, "password123")
				user, err := svc.Users.ByEmail(email)
				require.NoError(t, err)
				if account == "admin" {
					setUserAdmin(t, db, email)
				} else {
					setUserTester(t, db, email)
				}
				if quota != "missing" {
					plan, status := "trial", ""
					if quota == "canceled" {
						plan, status = "pro", "canceled"
					}
					_, err = db.Exec("INSERT INTO user_quota(user_id,plan,stripe_subscription_status,trial_ends_at) VALUES(?,?,?,datetime('now','-1 day'))", user.ID, plan, status)
					require.NoError(t, err)
				}
				prefs := rolePreferences(t, router, token)
				require.True(t, prefs.TargetRoleUnlimited)
				require.Zero(t, prefs.TargetRoleLimit)
				for i := 0; i < 12; i++ {
					prefs.TargetRoles = append(prefs.TargetRoles, domain.TargetRole{ID: fmt.Sprint(i), Title: fmt.Sprintf("Role %d", i)})
				}
				// The server ignores client-supplied entitlement metadata in both directions.
				prefs.TargetRoleUnlimited = false
				require.Equal(t, 200, authPost(t, router, "/api/settings/preferences", token, prefs).Code)
				prefs = rolePreferences(t, router, token)
				require.True(t, prefs.TargetRoleUnlimited)
				require.Len(t, prefs.TargetRoles, 12)
				// Demotion takes effect with the same token; saved roles remain editable.
				_, err = db.Exec("UPDATE users SET is_admin=0,is_tester=0 WHERE id=?", user.ID)
				require.NoError(t, err)
				prefs = rolePreferences(t, router, token)
				require.False(t, prefs.TargetRoleUnlimited)
				prefs.TargetRoles[0].Title = "Updated role"
				require.Equal(t, 200, authPost(t, router, "/api/settings/preferences", token, prefs).Code)
				prefs = rolePreferences(t, router, token)
				prefs.TargetRoles = append(prefs.TargetRoles, domain.TargetRole{ID: "extra", Title: "Another role"})
				prefs.TargetRoleUnlimited = true
				require.Equal(t, 422, authPost(t, router, "/api/settings/preferences", token, prefs).Code)
			})
		}
	}
}

func TestTargetRoleUploadOwnershipAndIndependentDefaults(t *testing.T) {
	svc, db := newTestServices(t)
	wireDocumentService(t, svc)
	router := handler.NewRouter(svc)
	token := registerAndLogin(t, router, "upload@roles.test", "password123")
	user, _ := svc.Users.ByEmail("upload@roles.test")
	p := rolePreferences(t, router, token)
	p.TargetRoles = []domain.TargetRole{{ID: "pm", Title: "Product Manager"}, {ID: "ba", Title: "Business Analyst"}}
	require.Equal(t, 200, authPost(t, router, "/api/settings/preferences", token, p).Code)
	resume := roleUpload(t, router, token, "pm", "resume", "manager.pdf", "%PDF-1.7\nOriginal resume", "")
	require.Equal(t, 201, resume.Code, resume.Body.String())
	cover := roleUpload(t, router, token, "pm", "cover_letter", "cover.txt", "I bring experience helping clients and teams achieve their goals.", "")
	require.Equal(t, 201, cover.Code, cover.Body.String())
	p = rolePreferences(t, router, token)
	require.NotEmpty(t, p.TargetRoles[0].ResumeVersionID)
	require.NotEmpty(t, p.TargetRoles[0].CoverVersionID)
	require.Empty(t, p.TargetRoles[1].ResumeVersionID)
	list, err := svc.Documents.List(t.Context(), user.ID)
	require.NoError(t, err)
	require.Empty(t, list.Defaults.ResumeVersionID)
	require.Empty(t, list.Defaults.CoverLetterVersionID)
	bytes, _, _, err := svc.Documents.OriginalBytes(t.Context(), user.ID, p.TargetRoles[0].ResumeVersionID)
	require.NoError(t, err)
	require.Contains(t, string(bytes), "Original resume")
	_, err = db.Exec("INSERT INTO application_target_roles(user_id,job_id,role_id,role_title) VALUES(?,'job','pm','Product Manager')", user.ID)
	require.NoError(t, err)
	role, err := svc.Documents.ApplicationTargetRole(t.Context(), user.ID, "job")
	require.NoError(t, err)
	res := (documents.Resolver{}).Resolve(documents.ResolveInput{TargetRole: role, Policies: domain.DocumentPolicies{ResumeMode: "default", CoverMode: "general_default"}, Caps: documents.FormDocumentCapabilities{Detected: true, CoverOptional: true}})
	require.False(t, res.Hold)
	require.Equal(t, p.TargetRoles[0].ResumeVersionID, res.Resume.VersionID)
	require.Equal(t, p.TargetRoles[0].CoverVersionID, res.Cover.VersionID)
	wrong := authPut(t, router, "/api/settings/preferences/roles/ba/documents", token, map[string]any{"kind": "cover_letter", "content_version_id": role.ResumeVersionID})
	require.Equal(t, 422, wrong.Code)
	foreign := registerAndLogin(t, router, "foreign@roles.test", "password123")
	other := rolePreferences(t, router, foreign)
	other.TargetRoles = []domain.TargetRole{{ID: "pm", Title: "Product Manager"}}
	require.Equal(t, 200, authPost(t, router, "/api/settings/preferences", foreign, other).Code)
	require.Equal(t, 404, authPut(t, router, "/api/settings/preferences/roles/pm/documents", foreign, map[string]any{"kind": "resume", "content_version_id": role.ResumeVersionID}).Code)
	p.TargetRoles[0].Title = "Senior Product Manager"
	p.TargetRoles[0], p.TargetRoles[1] = p.TargetRoles[1], p.TargetRoles[0]
	require.Equal(t, 200, authPost(t, router, "/api/settings/preferences", token, p).Code)
	role, err = svc.Documents.ApplicationTargetRole(t.Context(), user.ID, "job")
	require.NoError(t, err)
	require.Equal(t, "Senior Product Manager", role.Title)
	require.Equal(t, res.Resume.VersionID, role.ResumeVersionID)
}

func TestTargetRoleStaleSaveAndUploadConflict(t *testing.T) {
	svc, _ := newTestServices(t)
	wireDocumentService(t, svc)
	router := handler.NewRouter(svc)
	token := registerAndLogin(t, router, "race@roles.test", "password123")
	p := rolePreferences(t, router, token)
	p.TargetRoles = []domain.TargetRole{{ID: "role", Title: "Project Coordinator"}}
	require.Equal(t, 200, authPost(t, router, "/api/settings/preferences", token, p).Code)
	stale := rolePreferences(t, router, token)
	require.Equal(t, 201, roleUpload(t, router, token, "role", "resume", "resume.pdf", "%PDF-first", "").Code)
	stale.CompanyBlacklist = []string{"New company"}
	require.Equal(t, 409, authPost(t, router, "/api/settings/preferences", token, stale).Code)
	before := rolePreferences(t, router, token).TargetRoles[0].ResumeVersionID
	require.Equal(t, 409, roleUpload(t, router, token, "role", "resume", "replacement.pdf", "%PDF-next", "").Code)
	require.Equal(t, before, rolePreferences(t, router, token).TargetRoles[0].ResumeVersionID)
	require.Equal(t, 422, roleUpload(t, router, token, "role", "cover_letter", "bad.txt", "Dear [Company Name], I would like to join your team.", "").Code)
	require.Equal(t, 400, roleUpload(t, router, token, "role", "resume", "not.pdf", "plain text", "").Code)
}

func TestTargetRoleConcurrentAdditionAndLegacyMigration(t *testing.T) {
	svc, db := newTestServices(t)
	router := handler.NewRouter(svc)
	token := registerAndLogin(t, router, "legacy@roles.test", "password123")
	user, _ := svc.Users.ByEmail("legacy@roles.test")
	_, err := db.Exec("INSERT INTO settings(user_id,key,value) VALUES(?,'work_preferences',?)", user.ID, `{"positions":["Coordinator","Manager","Analyst"]}`)
	require.NoError(t, err)
	p := rolePreferences(t, router, token)
	require.Len(t, p.TargetRoles, 3)
	require.Contains(t, p.TargetRoles[0].ID, "role-")
	originalID := p.TargetRoles[0].ID
	require.Equal(t, 2, p.TargetRoleLimit)
	p.TargetRoles[0].Title = "Senior Coordinator"
	require.Equal(t, 200, authPost(t, router, "/api/settings/preferences", token, p).Code)
	p = rolePreferences(t, router, token)
	require.Equal(t, originalID, p.TargetRoles[0].ID)
	p.TargetRoles = p.TargetRoles[:1]
	require.Equal(t, 200, authPost(t, router, "/api/settings/preferences", token, p).Code)
	p = rolePreferences(t, router, token)
	store := svc.Config.(*config.Store)
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			next := p
			next.TargetRoles = append(append([]domain.TargetRole{}, p.TargetRoles...), domain.TargetRole{ID: fmt.Sprint(i), Title: fmt.Sprintf("New %d", i)})
			results <- store.Set(user.ID, "work_preferences", next)
		}(i)
	}
	wg.Wait()
	close(results)
	success := 0
	for err := range results {
		if err == nil {
			success++
		} else {
			require.ErrorIs(t, err, config.ErrTargetRoleConflict)
		}
	}
	require.Equal(t, 1, success)
	require.Len(t, rolePreferences(t, router, token).TargetRoles, 2)
}

func TestTargetRoleReassignmentInvalidatesPendingDocuments(t *testing.T) {
	svc, db := newTestServices(t)
	wireDocumentService(t, svc)
	router := handler.NewRouter(svc)
	token := registerAndLogin(t, router, "review@roles.test", "password123")
	user, _ := svc.Users.ByEmail("review@roles.test")
	prefs := rolePreferences(t, router, token)
	prefs.TargetRoles = []domain.TargetRole{{ID: "pm", Title: "Product Manager"}, {ID: "ba", Title: "Business Analyst"}}
	require.Equal(t, 200, authPost(t, router, "/api/settings/preferences", token, prefs).Code)
	pack := documents.ApplicationDocumentPack{Prepared: true, Resume: domain.ApplicationDocumentRef{ContentVersionID: "old-default"}}
	_, err := db.Exec("INSERT INTO jobs_pending_review(job_id,user_id,company,role,platform,document_refs_json,resume_path) VALUES('job',?,'Company','Role','linkedin',?,'old.pdf')", user.ID, documents.WriteApplicationPackJSON(pack))
	require.NoError(t, err)
	result := authPut(t, router, "/api/bot/review/job/target-role", token, map[string]string{"target_role_id": "ba"})
	require.Equal(t, 200, result.Code, result.Body.String())
	var refs, path string
	require.NoError(t, db.QueryRow("SELECT document_refs_json,resume_path FROM jobs_pending_review WHERE user_id=? AND job_id='job'", user.ID).Scan(&refs, &path))
	require.Empty(t, path)
	require.False(t, documents.ParseApplicationPackJSON(refs).Prepared)
	role, err := svc.Documents.ApplicationTargetRole(t.Context(), user.ID, "job")
	require.NoError(t, err)
	require.Equal(t, "ba", role.ID)
	_, err = db.Exec("UPDATE jobs_pending_review SET prepare_status='running:prepare-id' WHERE user_id=? AND job_id='job'", user.ID)
	require.NoError(t, err)
	require.Equal(t, 409, authPut(t, router, "/api/bot/review/job/target-role", token, map[string]string{"target_role_id": "pm"}).Code)
	role, err = svc.Documents.ApplicationTargetRole(t.Context(), user.ID, "job")
	require.NoError(t, err)
	require.Equal(t, "ba", role.ID)
}

func TestTargetRoleLibraryDeletionClearsOnlyLiveAttachment(t *testing.T) {
	svc, _ := newTestServices(t)
	wireDocumentService(t, svc)
	router := handler.NewRouter(svc)
	token := registerAndLogin(t, router, "delete@roles.test", "password123")
	user, _ := svc.Users.ByEmail("delete@roles.test")
	prefs := rolePreferences(t, router, token)
	prefs.TargetRoles = []domain.TargetRole{{ID: "role", Title: "Coordinator"}}
	require.Equal(t, 200, authPost(t, router, "/api/settings/preferences", token, prefs).Code)
	require.Equal(t, 201, roleUpload(t, router, token, "role", "resume", "resume.pdf", "%PDF-original", "").Code)
	prefs = rolePreferences(t, router, token)
	version := prefs.TargetRoles[0].ResumeVersionID
	detail, err := svc.Documents.GetVersion(t.Context(), user.ID, version)
	require.NoError(t, err)
	require.NoError(t, svc.Documents.DeleteDocument(t.Context(), user.ID, detail.DocumentID))
	require.Empty(t, rolePreferences(t, router, token).TargetRoles[0].ResumeVersionID)
	original, _, _, err := svc.Documents.OriginalBytes(t.Context(), user.ID, version)
	require.NoError(t, err)
	require.Equal(t, "%PDF-original", string(original))
}

func TestTargetRoleEmptyPreferencesKeepLegacyDefaults(t *testing.T) {
	svc, _ := newTestServices(t)
	router := handler.NewRouter(svc)
	token := registerAndLogin(t, router, "empty@roles.test", "password123")
	user, _ := svc.Users.ByEmail("empty@roles.test")
	p := rolePreferences(t, router, token)
	require.Equal(t, 2, p.TargetRoleLimit)
	require.NotEmpty(t, p.TargetRolesRevision)
	require.Empty(t, p.SearchTargets, "unsaved preferences must retain the existing UI fallback for locations")
	var missing domain.WorkPreferences
	require.ErrorIs(t, svc.Config.Get(user.ID, "work_preferences", &missing), domain.ErrNotFound)
}
