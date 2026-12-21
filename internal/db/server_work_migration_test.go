package db_test

import (
	"path/filepath"
	"testing"

	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/require"
	appdb "github.com/user/jobifai/internal/db"
)

func TestServerWorkMigrationRollbackPreservesResourceEvents(t *testing.T) {
	database, err := appdb.Open(filepath.Join(t.TempDir(), "server-work-migration.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = database.Close() })

	_, err = database.Exec(`
		INSERT INTO users(id,email,password_hash) VALUES('candidate','candidate@fixture.test','fixture');
		INSERT INTO resource_usage_events
			(id,user_id,resource_type,raw_cost_usd_micro,loaded_cost_usd_micro,credits_burned)
		VALUES ('priced-event','candidate','browser_automation',100,150,1),
		       ('unpriced-event','candidate','document_render',0,0,0);`)
	require.NoError(t, err)

	require.NoError(t, goose.DownTo(database, "migrations", 83))
	for _, column := range []string{"pricing_status", "work_category"} {
		var count int
		require.NoError(t, database.QueryRow(`
			SELECT COUNT(*) FROM pragma_table_info('resource_usage_events') WHERE name=?`, column).Scan(&count))
		require.Zero(t, count, "rollback drops %s", column)
	}

	require.NoError(t, goose.UpTo(database, "migrations", 84))
	var pricedStatus, unpricedStatus string
	require.NoError(t, database.QueryRow(`SELECT pricing_status FROM resource_usage_events WHERE id='priced-event'`).Scan(&pricedStatus))
	require.NoError(t, database.QueryRow(`SELECT pricing_status FROM resource_usage_events WHERE id='unpriced-event'`).Scan(&unpricedStatus))
	require.Equal(t, "priced", pricedStatus)
	require.Equal(t, "unpriced", unpricedStatus)
	var raw, loaded, credits int64
	require.NoError(t, database.QueryRow(`SELECT raw_cost_usd_micro,loaded_cost_usd_micro,credits_burned FROM resource_usage_events WHERE id='priced-event'`).Scan(&raw, &loaded, &credits))
	require.EqualValues(t, 100, raw)
	require.EqualValues(t, 150, loaded)
	require.EqualValues(t, 1, credits)
}
