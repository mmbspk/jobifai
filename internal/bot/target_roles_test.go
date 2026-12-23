package bot

import (
	"context"
	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/config"
	appdb "github.com/user/jobifai/internal/db"
	"github.com/user/jobifai/internal/documents"
	"github.com/user/jobifai/internal/domain"
	"path/filepath"
	"strings"
	"testing"
)

func TestTargetRoleDiscoveryKeepsFirstIdentity(t *testing.T) {
	db, err := appdb.Open(filepath.Join(t.TempDir(), "test.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	b := &Bot{cfg: Config{DB: db, UserID: "user", Preferences: domain.WorkPreferences{TargetRoles: []domain.TargetRole{{ID: "one", Title: "Project Coordinator"}, {ID: "two", Title: "Program Manager"}}}}}
	require.NoError(t, b.captureTargetRole(t.Context(), "job", "Project Coordinator"))
	require.NoError(t, b.captureTargetRole(t.Context(), "job", "Program Manager"))
	var id string
	require.NoError(t, db.QueryRow("SELECT role_id FROM application_target_roles WHERE user_id='user' AND job_id='job'").Scan(&id))
	require.Equal(t, "one", id)
	require.NoError(t, b.captureTargetRole(t.Context(), "other", "Unconfigured title"))
	var n int
	require.NoError(t, db.QueryRow("SELECT count(*) FROM application_target_roles").Scan(&n))
	require.Equal(t, 1, n)
}

func TestTargetRoleUploadPayloadOnBothPlatforms(t *testing.T) {
	for _, platform := range []domain.Platform{domain.PlatformLinkedIn, domain.PlatformSeek} {
		t.Run(string(platform), func(t *testing.T) {
			db, err := appdb.Open(filepath.Join(t.TempDir(), "test.db"))
			require.NoError(t, err)
			defer func() { _ = db.Close() }()
			blobs, err := documents.NewLocalBlobStore(t.TempDir())
			require.NoError(t, err)
			svc := &documents.Service{Store: documents.NewStore(db), Blobs: blobs}
			resume, err := svc.StoreOriginalUpload(t.Context(), "user", "role-resume.pdf", "application/pdf", strings.NewReader(string(fixturePDF("role-resume"))))
			require.NoError(t, err)
			cover, err := svc.StoreOriginalUploadForKind(t.Context(), "user", "role-cover.pdf", "application/pdf", documents.KindCoverLetter, strings.NewReader(string(fixturePDF("role-cover"))))
			require.NoError(t, err)
			cfg := config.NewStore(db)
			require.NoError(t, cfg.Set("user", "work_preferences", domain.WorkPreferences{Positions: []string{"Coordinator"}}))
			var prefs domain.WorkPreferences
			require.NoError(t, cfg.Get("user", "work_preferences", &prefs))
			expected := ""
			require.NoError(t, cfg.SetRoleAttachment(t.Context(), "user", prefs.TargetRoles[0].ID, "resume", resume, &expected))
			require.NoError(t, cfg.SetRoleAttachment(t.Context(), "user", prefs.TargetRoles[0].ID, "cover_letter", cover, &expected))
			b := &Bot{cfg: Config{DB: db, UserID: "user", Platform: platform, Documents: svc, Preferences: prefs, Settings: domain.GeneralSettings{DocumentPolicies: domain.DocumentPolicies{Version: 1, ResumeMode: "default", CoverMode: "general_default", OnboardingComplete: true}}}}
			require.NoError(t, b.captureTargetRole(t.Context(), "job", "Coordinator"))
			result := b.resolveApplicationDocs(documents.ApplicationDocumentOverrides{}, documents.FormDocumentCapabilities{Detected: true, ResumeFileSlots: 1, CoverOptional: true}, "job")
			require.False(t, result.Hold)
			uploaded := map[string]string{}
			prepared, err := svc.MaterializeApplicationDocs(t.Context(), "user", "job", "Company", "Role", "", result, b.policies(), documents.RenderContext{}, nil, documents.MaterializeDeps{
				ExportUpload: func(_, _, _, kind string, payload documents.VersionUploadPayload) (string, error) {
					uploaded[kind] = string(payload.Data)
					return filepath.Join(t.TempDir(), kind+".pdf"), nil
				},
				TailorProfile: func(context.Context, *domain.ResumeProfile, string) (*domain.ResumeProfile, error) {
					t.Fatal("role reuse called AI tailoring")
					return nil, nil
				},
				WriteCover: func(context.Context, *domain.ResumeProfile, string) (string, error) {
					t.Fatal("role reuse called AI writing")
					return "", nil
				},
			})
			require.NoError(t, err)
			require.False(t, prepared.Hold)
			require.Equal(t, resume, prepared.ResumeVersionID)
			require.Equal(t, cover, prepared.CoverVersionID)
			require.Equal(t, string(fixturePDF("role-resume")), uploaded[documents.KindResume])
			require.Equal(t, string(fixturePDF("role-cover")), uploaded[documents.KindCoverLetter])
		})
	}
}

func TestTargetRoleExplicitMissingRetainsNotFoundCause(t *testing.T) {
	b := &Bot{cfg: Config{Preferences: domain.WorkPreferences{TargetRoles: []domain.TargetRole{{ID: "current", Title: "Coordinator"}}}}}
	err := b.captureExplicitTargetRole(domain.WithTargetRole(t.Context(), "removed"), "job")
	require.ErrorIs(t, err, domain.ErrNotFound)
	require.Contains(t, err.Error(), "selected Target Role is no longer available")
}
