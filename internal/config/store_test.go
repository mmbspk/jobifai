package config_test

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	appdb "github.com/user/jobifai/internal/db"

	"github.com/user/jobifai/internal/config"
	"github.com/user/jobifai/internal/domain"
)

func newTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := appdb.Open(filepath.Join(t.TempDir(), "test.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestStore_GetMissing(t *testing.T) {
	s := config.NewStore(newTestDB(t))
	var dst domain.GeneralSettings
	err := s.Get("user-1", "general_settings", &dst)
	assert.True(t, errors.Is(err, config.ErrNotFound))
}

func TestStore_SetGet_RoundTrip(t *testing.T) {
	s := config.NewStore(newTestDB(t))

	gs := domain.GeneralSettings{
		JobSuitabilityScore: 7,
		HalalJobFilter:      true,
	}
	require.NoError(t, s.Set("user-1", "general_settings", gs))

	var got domain.GeneralSettings
	require.NoError(t, s.Get("user-1", "general_settings", &got))
	assert.Equal(t, 7, got.JobSuitabilityScore)
	assert.True(t, got.HalalJobFilter)
}

func TestStore_Overwrite(t *testing.T) {
	s := config.NewStore(newTestDB(t))

	require.NoError(t, s.Set("user-1", "k", map[string]int{"v": 1}))
	require.NoError(t, s.Set("user-1", "k", map[string]int{"v": 99}))

	var got map[string]int
	require.NoError(t, s.Get("user-1", "k", &got))
	assert.Equal(t, 99, got["v"])
}

func TestStore_UserIsolation(t *testing.T) {
	s := config.NewStore(newTestDB(t))

	require.NoError(t, s.Set("user-a", "key", "value-a"))
	require.NoError(t, s.Set("user-b", "key", "value-b"))

	var a, b string
	require.NoError(t, s.Get("user-a", "key", &a))
	require.NoError(t, s.Get("user-b", "key", &b))
	assert.Equal(t, "value-a", a)
	assert.Equal(t, "value-b", b)
}

func TestStore_TargetRoles_OmittedLegacyVersusExplicitEmpty(t *testing.T) {
	s := config.NewStore(newTestDB(t))
	require.NoError(t, s.Set("user-roles", "work_preferences", domain.WorkPreferences{Positions: []string{"Coordinator"}}))

	// A legacy client sends positions and no role revision. It must remain usable.
	require.NoError(t, s.Set("user-roles", "work_preferences", domain.WorkPreferences{
		Positions: []string{"Coordinator"}, CompanyBlacklist: []string{"Legacy company"},
	}))
	var current domain.WorkPreferences
	require.NoError(t, s.Get("user-roles", "work_preferences", &current))
	require.Len(t, current.TargetRoles, 1)
	require.Equal(t, []string{"Legacy company"}, current.CompanyBlacklist)

	// An explicit empty role collection is an intentional deletion and needs the
	// current revision, even though len(target_roles) is zero.
	request := domain.WorkPreferences{TargetRoles: []domain.TargetRole{}, TargetRolesRevision: "stale"}
	require.ErrorIs(t, s.Set("user-roles", "work_preferences", request), config.ErrTargetRoleConflict)
	require.NoError(t, s.Get("user-roles", "work_preferences", &current))
	require.Len(t, current.TargetRoles, 1)
	request.TargetRolesRevision = current.TargetRolesRevision
	require.NoError(t, s.Set("user-roles", "work_preferences", request))
	var cleared domain.WorkPreferences
	require.NoError(t, s.Get("user-roles", "work_preferences", &cleared))
	require.Empty(t, cleared.TargetRoles)
}

func TestStore_GetContextCancellationAndMissingTransaction(t *testing.T) {
	db := newTestDB(t)
	s := config.NewStore(db)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var prefs domain.WorkPreferences
	require.ErrorIs(t, s.GetContext(ctx, "user", "work_preferences", &prefs), context.Canceled)

	tx, err := db.BeginTx(t.Context(), nil)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	err = s.GetTx(t.Context(), tx, "user", "work_preferences", &prefs)
	require.ErrorIs(t, err, config.ErrNotFound)
	require.ErrorIs(t, err, domain.ErrNotFound)
}
