package retention_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/domain"
)

func TestTargetRoleDefaultsProtectArtifacts(t *testing.T) {
	svc, cfg, root, _ := openRetentionTestDB(t)
	ctx := context.Background()
	user := "role-artifacts"
	key := filepath.ToSlash(filepath.Join("artifacts", user, "role.pdf"))
	path := filepath.Join(root, "blobs", key)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0755))
	require.NoError(t, os.WriteFile(path, []byte("%PDF-role"), 0644))
	version := seedArtifactVersion(t, svc, user, key)
	require.NoError(t, cfg.Set(user, "work_preferences", domain.WorkPreferences{Positions: []string{"Coordinator"}}))
	var prefs domain.WorkPreferences
	require.NoError(t, cfg.Get(user, "work_preferences", &prefs))
	expected := ""
	require.NoError(t, cfg.SetRoleAttachment(ctx, user, prefs.TargetRoles[0].ID, "resume", version, &expected))
	metrics, err := svc.RunEviction(ctx, user, 50)
	require.NoError(t, err)
	require.Zero(t, metrics.ArtifactBlobsEvicted)
	_, err = os.Stat(path)
	require.NoError(t, err)
	require.NoError(t, cfg.SetRoleAttachment(ctx, user, prefs.TargetRoles[0].ID, "resume", "", &version))
	metrics, err = svc.RunEviction(ctx, user, 50)
	require.NoError(t, err)
	require.Equal(t, 1, metrics.ArtifactBlobsEvicted)
}
