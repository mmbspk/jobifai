package db_test

import (
	"path/filepath"
	"testing"

	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/require"
	appdb "github.com/user/jobifai/internal/db"
)

func TestLLMAttemptAttributionMigrationsBackfillAndRollBack(t *testing.T) {
	database, err := appdb.Open(filepath.Join(t.TempDir(), "llm-attempt-migration.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = database.Close() })

	_, err = database.Exec(`
		INSERT INTO users(id,email,password_hash) VALUES('migration-user','migration@fixture.test','fixture')`)
	require.NoError(t, err)
	for _, event := range []appdb.LLMUsageEventInput{
		{
			UserID: "migration-user", Task: "job_scoring", Provider: "claude",
			RequestedModel: "model", ActualModel: "model", Success: true,
			LogicalOp: true, IdempotencyKey: "legacy-operation",
			RawCostUSDMicro: 100, LoadedCostUSDMicro: 150, CreditsBurned: 1,
		},
		{
			UserID: "migration-user", Task: "job_scoring", Provider: "claude",
			RequestedModel: "model", ActualModel: "model", Success: false,
			LogicalOp: true, IdempotencyKey: "failed-operation:failed",
		},
	} {
		_, err = appdb.InsertLLMUsageEvent(database, event)
		require.NoError(t, err)
	}

	require.NoError(t, goose.DownTo(database, "migrations", 84))
	for _, column := range []string{"operation_id", "attempt_id", "logical_op"} {
		var columnCount int
		require.NoError(t, database.QueryRow(`
			SELECT COUNT(*) FROM pragma_table_info('llm_usage_events') WHERE name=?`, column,
		).Scan(&columnCount))
		require.Zero(t, columnCount, "rollback drops %s", column)
	}

	require.NoError(t, goose.UpTo(database, "migrations", 86))
	var logicalOp, success int
	var rawCost int64
	var operationID string
	require.NoError(t, database.QueryRow(`
		SELECT logical_op, success, raw_cost_usd_micro, operation_id FROM llm_usage_events
		WHERE idempotency_key='legacy-operation'`,
	).Scan(&logicalOp, &success, &rawCost, &operationID))
	require.Equal(t, 1, logicalOp)
	require.Equal(t, 1, success)
	require.EqualValues(t, 100, rawCost)
	require.Equal(t, "legacy-operation", operationID)
	require.NoError(t, database.QueryRow(`
		SELECT logical_op, operation_id FROM llm_usage_events
		WHERE idempotency_key='failed-operation:failed'`,
	).Scan(&logicalOp, &operationID))
	require.Zero(t, logicalOp)
	require.Equal(t, "failed-operation", operationID)
}
