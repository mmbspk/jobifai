package usage_test

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	appdb "github.com/user/jobifai/internal/db"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/pricing"
	"github.com/user/jobifai/internal/quota"
	"github.com/user/jobifai/internal/usage"
)

type stubQuota struct {
	credits int64
}

func (s *stubQuota) RecordLLMBurn(_ context.Context, _ string, credits int64) error {
	s.credits += credits
	return nil
}

func (s *stubQuota) PrepareTransactionalBurnStrict(_ string, credits int64) (quota.BurnPrepare, error) {
	if credits <= 0 {
		return quota.BurnPrepare{SkipBurn: true}, nil
	}
	return quota.BurnPrepare{}, nil
}

func (s *stubQuota) CommitTransactionalBurn(_ *sql.Tx, _ string, credits int64, prep quota.BurnPrepare) (int64, error) {
	if prep.SkipBurn {
		return 0, nil
	}
	s.credits += credits
	return credits, nil
}

func TestLedger_RecordSuccessfulCall(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "test.db")
	sqldb, err := appdb.Open(dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqldb.Close() })

	q := &stubQuota{}
	ledger := &usage.Ledger{
		DB:      sqldb,
		Catalog: pricing.DefaultCatalog(),
		Quota:   q,
		Defaults: func() domain.QuotaDefaults {
			return domain.QuotaDefaults{CreditsPerUSD: 1000, ServiceMarkup: 0.5, PerCallFeeUSD: 0.002}
		},
	}
	err = ledger.Record(context.Background(), usage.RecordInput{
		Call: domain.LLMCallContext{
			Task:        domain.TaskJobScoring,
			UserID:      "user-1",
			JobID:       "job-1",
			OperationID: "op-1",
		},
		Provider:  "claude",
		Requested: "claude-sonnet-4-6",
		Actual:    "claude-sonnet-4-6",
		Tokens:    pricing.TokenUsage{InputTokens: 5000, OutputTokens: 500},
		Success:   true,
		LogicalOp: true,
	})
	require.NoError(t, err)
	require.Greater(t, q.credits, int64(0))

	var n int
	require.NoError(t, sqldb.QueryRow(`SELECT COUNT(*) FROM llm_usage_events WHERE user_id='user-1'`).Scan(&n))
	require.Equal(t, 1, n)
}

func TestLedger_PricingStatusDistinguishesZeroFromUnpriced(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "test.db")
	sqldb, err := appdb.Open(dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqldb.Close() })

	ledger := &usage.Ledger{DB: sqldb, Catalog: pricing.DefaultCatalog()}
	cases := []struct {
		name       string
		provider   string
		model      string
		wantStatus string
		wantSource string
	}{
		{name: "catalog price", provider: "claude", model: "claude-sonnet-4-6", wantStatus: "priced", wantSource: "anthropic-list"},
		{name: "fallback estimate", provider: "openai", model: "unlisted-model", wantStatus: "estimated", wantSource: "conservative-fallback"},
		{name: "local zero is unpriced", provider: "ollama", model: "local-model", wantStatus: "unpriced", wantSource: "local/ollama"},
	}

	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := usage.RecordInput{
				Call: domain.LLMCallContext{
					Task: domain.TaskJobScoring, UserID: "pricing-status-user",
					OperationID: fmt.Sprintf("pricing-status-%d", i),
				},
				Provider: tc.provider, Requested: tc.model, Actual: tc.model,
				Tokens:  pricing.TokenUsage{InputTokens: 10_000, OutputTokens: 100},
				Success: true, LogicalOp: true,
			}
			require.NoError(t, ledger.Record(context.Background(), in))

			var status, source string
			var raw int64
			require.NoError(t, sqldb.QueryRow(`
				SELECT pricing_status, pricing_source, raw_cost_usd_micro
				FROM llm_usage_events WHERE idempotency_key=?`, in.Call.OperationID,
			).Scan(&status, &source, &raw))
			assert.Equal(t, tc.wantStatus, status)
			assert.Equal(t, tc.wantSource, source)
			if tc.wantStatus == "unpriced" {
				assert.Zero(t, raw, "local provider raw cost is zero while pricing remains unpriced")
			} else {
				assert.Greater(t, raw, int64(0))
			}
		})
	}
}

func TestLedger_PropagatesRunAndJobIDs(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "test.db")
	sqldb, err := appdb.Open(dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqldb.Close() })

	ledger := &usage.Ledger{
		DB:      sqldb,
		Catalog: pricing.DefaultCatalog(),
		Quota:   &stubQuota{},
	}
	err = ledger.Record(context.Background(), usage.RecordInput{
		Call: domain.LLMCallContext{
			Task:            domain.TaskJobScoring,
			UserID:          "user-1",
			JobID:           "job-99",
			AutomationRunID: "run-abc",
			OperationID:     "op-99",
		},
		Provider:  "claude",
		Requested: "claude-sonnet-4-6",
		Actual:    "claude-sonnet-4-6",
		Tokens:    pricing.TokenUsage{InputTokens: 100, OutputTokens: 10},
		Success:   true,
		LogicalOp: true,
	})
	require.NoError(t, err)

	var jobID, runID string
	require.NoError(t, sqldb.QueryRow(`SELECT COALESCE(job_id,''), COALESCE(automation_run_id,'') FROM llm_usage_events LIMIT 1`).Scan(&jobID, &runID))
	require.Equal(t, "job-99", jobID)
	require.Equal(t, "run-abc", runID)
}

func TestLedger_IdempotentOperationID(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "test.db")
	sqldb, err := appdb.Open(dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqldb.Close() })

	q := &stubQuota{}
	ledger := &usage.Ledger{
		DB:      sqldb,
		Catalog: pricing.DefaultCatalog(),
		Quota:   q,
		Defaults: func() domain.QuotaDefaults {
			return domain.QuotaDefaults{CreditsPerUSD: 1000, ServiceMarkup: 0.5, PerCallFeeUSD: 0.002}
		},
	}
	in := usage.RecordInput{
		Call: domain.LLMCallContext{
			Task:        domain.TaskJobScoring,
			UserID:      "user-1",
			OperationID: "op-dedupe",
		},
		Provider:  "claude",
		Requested: "claude-sonnet-4-6",
		Actual:    "claude-sonnet-4-6",
		Tokens:    pricing.TokenUsage{InputTokens: 100, OutputTokens: 10},
		Success:   true,
		LogicalOp: true,
	}
	require.NoError(t, ledger.Record(context.Background(), in))
	creditsAfterFirst := q.credits
	require.NoError(t, ledger.Record(context.Background(), in))
	require.Equal(t, creditsAfterFirst, q.credits)

	var n int
	require.NoError(t, sqldb.QueryRow(`SELECT COUNT(*) FROM llm_usage_events WHERE user_id='user-1'`).Scan(&n))
	require.Equal(t, 1, n)
}

func TestLedger_RecordsEachAttemptButBillsOperationOnce(t *testing.T) {
	t.Parallel()
	sqldb, err := appdb.Open(filepath.Join(t.TempDir(), "test.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqldb.Close() })

	q := &stubQuota{}
	ledger := &usage.Ledger{
		DB:      sqldb,
		Catalog: pricing.DefaultCatalog(),
		Quota:   q,
		Defaults: func() domain.QuotaDefaults {
			return domain.QuotaDefaults{CreditsPerUSD: 1000, ServiceMarkup: 0.5, PerCallFeeUSD: 0.002}
		},
	}
	recordAttempt := func(attemptID string) {
		t.Helper()
		require.NoError(t, ledger.Record(context.Background(), usage.RecordInput{
			Call: domain.LLMCallContext{
				Task:        domain.TaskJobScoring,
				UserID:      "attempt-user",
				OperationID: "logical-op",
				AttemptID:   attemptID,
			},
			Provider:  "claude",
			Requested: "claude-sonnet-4-6",
			Actual:    "claude-sonnet-4-6",
			Tokens:    pricing.TokenUsage{InputTokens: 5000, OutputTokens: 500},
			Success:   true,
			LogicalOp: true,
		}))
	}

	recordAttempt("attempt-1")
	chargedAfterFirst := q.credits
	require.Positive(t, chargedAfterFirst)
	recordAttempt("attempt-2")
	recordAttempt("attempt-2")

	var events, logicalOps int
	var rawCost, loadedCost, creditsBurned int64
	require.NoError(t, sqldb.QueryRow(`
		SELECT COUNT(*), SUM(CASE WHEN logical_op=1 THEN 1 ELSE 0 END),
			SUM(raw_cost_usd_micro), SUM(loaded_cost_usd_micro), SUM(credits_burned)
		FROM llm_usage_events WHERE user_id='attempt-user'`,
	).Scan(&events, &logicalOps, &rawCost, &loadedCost, &creditsBurned))
	assert.Equal(t, 2, events, "duplicate delivery of one provider attempt is idempotent")
	assert.Equal(t, 1, logicalOps)
	assert.Greater(t, rawCost, int64(0))
	assert.Equal(t, chargedAfterFirst, q.credits, "a provider retry must not burn quota twice")
	assert.Equal(t, chargedAfterFirst, creditsBurned)

	var attemptID, operationID string
	require.NoError(t, sqldb.QueryRow(`
		SELECT operation_id, attempt_id FROM llm_usage_events
		WHERE user_id='attempt-user' AND attempt_id='attempt-2'`,
	).Scan(&operationID, &attemptID))
	assert.Equal(t, "logical-op", operationID)
	assert.Equal(t, "attempt-2", attemptID)
	assert.Greater(t, loadedCost, rawCost, "markup is retained on every provider attempt")
}

func TestLedger_ConcurrentAttemptsForOperationChargeOnce(t *testing.T) {
	t.Parallel()
	sqldb, err := appdb.Open(filepath.Join(t.TempDir(), "test.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqldb.Close() })

	q := &stubQuota{}
	ledger := &usage.Ledger{
		DB:      sqldb,
		Catalog: pricing.DefaultCatalog(),
		Quota:   q,
		Defaults: func() domain.QuotaDefaults {
			return domain.QuotaDefaults{CreditsPerUSD: 1000, ServiceMarkup: 0.5, PerCallFeeUSD: 0.002}
		},
	}
	const attempts = 3
	errs := make([]error, attempts)
	var wg sync.WaitGroup
	for i := range attempts {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			errs[idx] = ledger.Record(context.Background(), usage.RecordInput{
				Call: domain.LLMCallContext{
					Task:        domain.TaskJobScoring,
					UserID:      "concurrent-attempt-user",
					OperationID: "concurrent-logical-op",
					AttemptID:   fmt.Sprintf("attempt-%d", idx),
				},
				Provider:  "claude",
				Requested: "claude-sonnet-4-6",
				Actual:    "claude-sonnet-4-6",
				Tokens:    pricing.TokenUsage{InputTokens: 5000, OutputTokens: 500},
				Success:   true,
				LogicalOp: true,
			})
		}(i)
	}
	wg.Wait()
	for i, recordErr := range errs {
		require.NoError(t, recordErr, "attempt %d should be recorded", i)
	}

	var eventCount, logicalCount int
	var burned int64
	require.NoError(t, sqldb.QueryRow(`
		SELECT COUNT(*), SUM(CASE WHEN logical_op=1 THEN 1 ELSE 0 END), SUM(credits_burned)
		FROM llm_usage_events WHERE user_id='concurrent-attempt-user'`,
	).Scan(&eventCount, &logicalCount, &burned))
	assert.Equal(t, attempts, eventCount)
	assert.Equal(t, 1, logicalCount)
	assert.Positive(t, burned)
	assert.Equal(t, burned, q.credits)
}

// TestLedger_ConcurrentSameOperationID_NoDuplicate verifies that when multiple goroutines
// attempt to record the same OperationID concurrently, all return nil (idempotent) and
// exactly one event is stored with exactly one credit burn.
func TestLedger_ConcurrentSameOperationID_NoDuplicate(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "test.db")
	sqldb, err := appdb.Open(dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqldb.Close() })

	q := &stubQuota{}
	ledger := &usage.Ledger{
		DB:      sqldb,
		Catalog: pricing.DefaultCatalog(),
		Quota:   q,
		Defaults: func() domain.QuotaDefaults {
			return domain.QuotaDefaults{CreditsPerUSD: 1000, ServiceMarkup: 0.5, PerCallFeeUSD: 0.002}
		},
	}
	in := usage.RecordInput{
		Call: domain.LLMCallContext{
			Task:        domain.TaskJobScoring,
			UserID:      "conc-user",
			OperationID: "op-concurrent",
		},
		Provider:  "claude",
		Requested: "claude-sonnet-4-6",
		Actual:    "claude-sonnet-4-6",
		Tokens:    pricing.TokenUsage{InputTokens: 100, OutputTokens: 10},
		Success:   true,
		LogicalOp: true,
	}

	const goroutines = 3
	errs := make([]error, goroutines)
	var wg sync.WaitGroup
	for i := range goroutines {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			errs[idx] = ledger.Record(context.Background(), in)
		}(i)
	}
	wg.Wait()

	// All callers must succeed (idempotent — duplicates are silently ignored).
	for i, e := range errs {
		assert.NoError(t, e, "goroutine %d must not return an error", i)
	}

	// Exactly one event must be stored.
	var eventCount int
	require.NoError(t, sqldb.QueryRow(`SELECT COUNT(*) FROM llm_usage_events WHERE user_id='conc-user'`).Scan(&eventCount))
	assert.Equal(t, 1, eventCount, "exactly one event must be inserted for a concurrent same-key batch")

	// Credits must be burned exactly once (only the winning TX calls CommitTransactionalBurn).
	assert.Greater(t, q.credits, int64(0), "credits must be burned by the winning TX")
	// Verify the stub's credit counter matches the single stored event.
	var stored int64
	require.NoError(t, sqldb.QueryRow(`SELECT credits_burned FROM llm_usage_events WHERE user_id='conc-user'`).Scan(&stored))
	assert.Equal(t, stored, q.credits, "stubQuota credits must equal the single event's credits_burned")
}

// ── Story #135: Engine/attempt/platform metering dimensions ───────────────────

func TestLedger_EngineDimensions_Persisted(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "test.db")
	sqldb, err := appdb.Open(dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqldb.Close() })

	ledger := &usage.Ledger{
		DB:      sqldb,
		Catalog: pricing.DefaultCatalog(),
		Quota:   &stubQuota{},
	}
	err = ledger.Record(context.Background(), usage.RecordInput{
		Call: domain.LLMCallContext{
			Task:           domain.TaskJobScoring,
			UserID:         "user-eng1",
			OperationID:    "op-eng1",
			Engine:         domain.ApplyEngineShadow,
			ApplyAttemptID: "attempt-abc",
			Platform:       "linkedin",
		},
		Provider:  "claude",
		Requested: "claude-sonnet-4-6",
		Actual:    "claude-sonnet-4-6",
		Tokens:    pricing.TokenUsage{InputTokens: 50, OutputTokens: 5},
		Success:   true,
		LogicalOp: true,
	})
	require.NoError(t, err)

	var engine, attemptID, platform string
	require.NoError(t, sqldb.QueryRow(
		`SELECT engine, apply_attempt_id, platform FROM llm_usage_events WHERE user_id='user-eng1' LIMIT 1`,
	).Scan(&engine, &attemptID, &platform))
	assert.Equal(t, "shadow", engine)
	assert.Equal(t, "attempt-abc", attemptID)
	assert.Equal(t, "linkedin", platform)
}

func TestLedger_EngineDimensions_DefaultEmpty(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "test.db")
	sqldb, err := appdb.Open(dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqldb.Close() })

	ledger := &usage.Ledger{
		DB:      sqldb,
		Catalog: pricing.DefaultCatalog(),
		Quota:   &stubQuota{},
	}
	// Legacy call with no engine/attempt/platform set.
	err = ledger.Record(context.Background(), usage.RecordInput{
		Call: domain.LLMCallContext{
			Task:        domain.TaskJobScoring,
			UserID:      "user-legacy",
			OperationID: "op-legacy",
		},
		Provider:  "claude",
		Requested: "claude-sonnet-4-6",
		Actual:    "claude-sonnet-4-6",
		Tokens:    pricing.TokenUsage{InputTokens: 50, OutputTokens: 5},
		Success:   true,
		LogicalOp: true,
	})
	require.NoError(t, err)

	var engine, attemptID, platform string
	require.NoError(t, sqldb.QueryRow(
		`SELECT engine, apply_attempt_id, platform FROM llm_usage_events WHERE user_id='user-legacy' LIMIT 1`,
	).Scan(&engine, &attemptID, &platform))
	assert.Equal(t, "", engine, "legacy callers produce empty engine")
	assert.Equal(t, "", attemptID)
	assert.Equal(t, "", platform)
}
