package db_test

import (
	"path/filepath"
	"testing"

	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/require"
	appdb "github.com/user/jobifai/internal/db"
)

func TestRecoveryOwnershipMigrationDiscardsOnlyUnownedCache(t *testing.T) {
	database, err := appdb.Open(filepath.Join(t.TempDir(), "upgrade.db"))
	require.NoError(t, err)
	defer func() { _ = database.Close() }()
	require.NoError(t, goose.DownTo(database, "migrations", 70))
	_, err = database.Exec(`INSERT INTO users(id,email,password_hash) VALUES('fixture-owner','fixture@example.test','fixture')`)
	require.NoError(t, err)
	_, err = database.Exec(`INSERT INTO jobs_applied(id,user_id,company,role,platform,link) VALUES('fixture-job','fixture-owner','Fixture employer','Fixture role','seek','https://au.seek.com/job/123')`)
	require.NoError(t, err)
	_, err = database.Exec(`INSERT INTO automation_recovery_methods(id,scope_key,layout_signature,version,definition_json,verification_kind,verified_at) VALUES('legacy-cache','unrecoverable-hash','layout',1,'{}','independent_structure_v1','2026-01-01T00:00:00Z')`)
	require.NoError(t, err)
	require.NoError(t, goose.UpTo(database, "migrations", 71))
	var count int
	require.NoError(t, database.QueryRow(`SELECT COUNT(*) FROM automation_recovery_methods`).Scan(&count))
	require.Zero(t, count)
	require.NoError(t, database.QueryRow(`SELECT COUNT(*) FROM jobs_applied WHERE id='fixture-job'`).Scan(&count))
	require.Equal(t, 1, count)
	_, err = database.Exec(`INSERT INTO automation_recovery_methods(id,user_id,scope_key,layout_signature,version,definition_json,verification_kind,verified_at) VALUES('owned-cache','fixture-owner','scope','layout',1,'{}','independent_structure_v1','2026-01-01T00:00:00Z')`)
	require.NoError(t, err)
	_, err = database.Exec(`DELETE FROM users WHERE id='fixture-owner'`)
	require.NoError(t, err)
	require.NoError(t, database.QueryRow(`SELECT COUNT(*) FROM automation_recovery_methods`).Scan(&count))
	require.Zero(t, count)
}
