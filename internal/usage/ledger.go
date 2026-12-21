package usage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/rs/zerolog/log"
	"github.com/user/jobifai/internal/db"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/pricing"
	"github.com/user/jobifai/internal/quota"
)

// QuotaRecorder applies credit burns after a successful billed call.
type QuotaRecorder interface {
	RecordLLMBurn(ctx context.Context, userID string, credits int64) error
}

// TxQuotaBurner supports quota deduction inside the billing transaction.
type TxQuotaBurner interface {
	PrepareTransactionalBurnStrict(userID string, credits int64) (quota.BurnPrepare, error)
	CommitTransactionalBurn(tx *sql.Tx, userID string, credits int64, prep quota.BurnPrepare) (int64, error)
}

// Ledger persists LLM usage events and keeps legacy aggregates in sync.
type Ledger struct {
	DB       *sql.DB
	Catalog  *pricing.Catalog
	Quota    QuotaRecorder
	Defaults func() domain.QuotaDefaults
}

// RecordInput is everything needed to bill one provider response.
type RecordInput struct {
	Call                domain.LLMCallContext
	Provider            string
	Requested           string
	Actual              string
	ActualModelVerified bool
	Tokens              pricing.TokenUsage
	LatencyMS           int64
	Success             bool
	ErrorCode           string
	LogicalOp           bool // true = successful logical Jobifai operation (one per Chat success)
	PersonalProvider    bool // true when the user's own API key is being used (not the system key)
}

// Record persists billing synchronously in one transaction.
func (l *Ledger) Record(ctx context.Context, in RecordInput) error {
	if l == nil || l.DB == nil {
		return fmt.Errorf("usage ledger not configured")
	}
	userID := in.Call.UserID
	if userID == "" {
		return fmt.Errorf("billing: missing user_id")
	}
	if in.LogicalOp && in.Call.OperationID == "" {
		return fmt.Errorf("billing: missing operation id for billable call")
	}

	localOllama := in.Provider == "ollama"
	pricingSource := "local/ollama"
	pricingVersion := "local"
	pricingStatus := "unpriced"
	var rawMicro int64
	if localOllama {
		rawMicro = 0
	} else {
		res, err := l.Catalog.Resolve(in.Actual, false)
		if err != nil {
			return err
		}
		if res.UsedFallback {
			log.Warn().
				Str("event", "llm_unpriced_model").
				Str("model", in.Actual).
				Str("task", in.Call.Task).
				Msg("billing used conservative fallback pricing for unknown model")
		}
		rawMicro = pricing.RawCostMicroUSD(res.Record, in.Tokens)
		pricingSource = res.Source
		if res.Known && !res.UsedFallback {
			pricingStatus = "priced"
		} else {
			pricingStatus = "estimated"
		}
		_, ver, refreshed := l.Catalog.Meta()
		pricingVersion = ver
		if !refreshed.IsZero() {
			pricingVersion = ver + "@" + refreshed.Format(time.RFC3339)
		}
	}
	def := domain.QuotaDefaults{}
	if l.Defaults != nil {
		def = l.Defaults()
	}
	logicalOp := in.LogicalOp
	if in.Success && logicalOp && in.Call.OperationID != "" {
		var alreadyCharged int
		err := l.DB.QueryRowContext(ctx, `
			SELECT EXISTS(
				SELECT 1 FROM llm_usage_events
				WHERE user_id=? AND operation_id=? AND success=1 AND logical_op=1
			)`, userID, in.Call.OperationID).Scan(&alreadyCharged)
		if err != nil {
			return err
		}
		logicalOp = alreadyCharged == 0
	}
	loadedMicro := int64(0)
	credits := int64(0)
	if !localOllama {
		loadedUSD := quota.USDFromMicro(rawMicro) * (1 + def.ServiceMarkup)
		if logicalOp && in.Success && def.PerCallFeeUSD > 0 {
			loadedUSD += def.PerCallFeeUSD
		}
		if loadedUSD < 0 {
			loadedUSD = 0
		}
		loadedMicro = int64(loadedUSD * 1_000_000)
		credits = quota.CreditsFromLoadedUSD(def, loadedMicro)
		if credits < 1 && in.Success && logicalOp && (rawMicro > 0 || def.PerCallFeeUSD > 0) {
			credits = 1
		}
	}
	if !in.Success {
		credits = 0
		loadedMicro = 0
	}
	if !logicalOp {
		credits = 0
	}

	idempotencyKey := ""
	if in.Call.OperationID != "" && in.Call.AttemptID != "" {
		idempotencyKey = in.Call.OperationID + ":attempt:" + in.Call.AttemptID
	} else if in.LogicalOp && in.Call.OperationID != "" {
		idempotencyKey = in.Call.OperationID
		if !in.Success {
			idempotencyKey += ":failed"
		}
	}

	event := db.LLMUsageEventInput{
		UserID:              userID,
		Task:                domain.LegacyToStableTask(in.Call.Task),
		OperationID:         in.Call.OperationID,
		AttemptID:           in.Call.AttemptID,
		Provider:            in.Provider,
		RequestedModel:      in.Requested,
		ActualModel:         in.Actual,
		ActualModelVerified: in.ActualModelVerified,
		InputTokens:         in.Tokens.InputTokens,
		OutputTokens:        in.Tokens.OutputTokens,
		CacheWrite5mTokens:  in.Tokens.CacheWrite5mTokens,
		CacheWrite1hTokens:  in.Tokens.CacheWrite1hTokens,
		CacheReadTokens:     in.Tokens.CacheReadTokens,
		RawCostUSDMicro:     rawMicro,
		LoadedCostUSDMicro:  loadedMicro,
		CreditsBurned:       credits,
		PerCallFeeUSDMicro:  int64(def.PerCallFeeUSD * 1_000_000),
		LatencyMS:           in.LatencyMS,
		Success:             in.Success,
		LogicalOp:           logicalOp,
		ErrorCode:           in.ErrorCode,
		CorrelationID:       in.Call.CorrelationID,
		IdempotencyKey:      idempotencyKey,
		JobID:               in.Call.JobID,
		ApplicationID:       in.Call.ApplicationID,
		AutomationRunID:     in.Call.AutomationRunID,
		Attempt:             in.Call.Attempt,
		PricingSource:       pricingSource,
		PricingVersion:      pricingVersion,
		PricingStatus:       pricingStatus,
		PersonalProvider:    in.PersonalProvider,
		Engine:              string(in.Call.Engine),
		ApplyAttemptID:      in.Call.ApplyAttemptID,
		Platform:            in.Call.Platform,
	}

	var burnPrep quota.BurnPrepare
	if credits > 0 && l.Quota != nil {
		tb, ok := l.Quota.(TxQuotaBurner)
		if !ok {
			return fmt.Errorf("quota service does not support transactional burn")
		}
		var prepErr error
		burnPrep, prepErr = tb.PrepareTransactionalBurnStrict(userID, credits)
		if prepErr != nil {
			return prepErr
		}
	}

	tx, err := l.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var quotaFn func(*sql.Tx, string, int64) error
	if credits > 0 && l.Quota != nil {
		tb := l.Quota.(TxQuotaBurner)
		prep := burnPrep
		quotaFn = func(tx *sql.Tx, uid string, c int64) error {
			_, err := tb.CommitTransactionalBurn(tx, uid, c, prep)
			return err
		}
	}

	_, err = db.RecordBillingTx(tx, event, credits, quotaFn)
	if errors.Is(err, db.ErrIdempotencyConflict) {
		return nil
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}
