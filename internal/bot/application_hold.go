package bot

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/user/jobifai/internal/jobpage"
	"github.com/user/jobifai/internal/recovery"
)

// A run-wide application hold must reach the keyword/queue boundary without
// classifying the listing as nonautomatable. A persisted Submit intent takes
// precedence over every later error, including cancellation or budget denial.
func (b *Bot) holdApplication(ctx context.Context, ac *AttemptContext, err error, preserveUnknown func()) bool {
	return b.holdApplicationResult(ctx, ac, err, true, preserveUnknown)
}

// The fresh attempt has not entered an application executor yet. A failed
// intent probe cannot establish possible Submit in this known phase.
func (b *Bot) holdBeforeApplication(ctx context.Context, ac *AttemptContext, err error) bool {
	return b.holdApplicationResult(ctx, ac, err, false, nil)
}

func (b *Bot) holdApplicationResult(ctx context.Context, ac *AttemptContext, err error, inspectIntent bool, preserveUnknown func()) bool {
	if err == nil {
		return false
	}
	code := recovery.ErrorCode(err)
	stopErr := err
	sourceReason := string(code)
	readerHold := false
	var readErr *jobpage.ReadError
	if code == "" && errors.As(err, &readErr) {
		switch readErr.Code {
		case jobpage.FailureBudget, jobpage.FailureQuota:
			code = recovery.BudgetExceeded
		case jobpage.FailureProvider:
			code = recovery.ProviderFailed
		case jobpage.FailurePersistence:
			code = recovery.PersistenceFailed
		case jobpage.FailureAuth:
			code = recovery.AuthRequired
		case jobpage.FailureIdentity, jobpage.FailureDrift:
			code = recovery.IdentityConflict
		case jobpage.FailureOrigin:
			code = recovery.InvalidScope
		}
		if code != "" {
			readerHold = true
			sourceReason = string(readErr.Code)
			stopErr = recovery.Fail(code, err)
		}
	}
	unknown := code == recovery.SubmissionUnknown || errors.Is(err, errLinkedInSubmissionUnknown) || isSeekSubmitUnconfirmedError(err) || errors.Is(err, errATSAmbiguous)
	if inspectIntent && b.cfg.DB != nil && ac != nil {
		probeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		var stage, outcome string
		probeErr := b.cfg.DB.QueryRowContext(probeCtx, "SELECT stage,outcome FROM apply_attempts WHERE id=? AND user_id=?", ac.AttemptID, ac.UserID).Scan(&stage, &outcome)
		cancel()
		if probeErr == nil {
			unknown = unknown || stage == "submit_dispatch" || outcome == string(OutcomeSubmissionUnknown)
		} else if !errors.Is(probeErr, sql.ErrNoRows) {
			// If durable intent cannot be inspected, do not erase possible
			// dispatch evidence with an ordinary retryable failure.
			unknown = true
		}
	}
	documentHold := errors.Is(err, errDocumentWorkGuard)
	if !unknown && !readerHold && !documentHold && !searchGlobalHold(ctx, err) && !isSeekSessionExpiredError(err) {
		return false
	}
	outcome, stage, reason := OutcomeBlocked, "recovery_hold", sourceReason
	if documentHold && code == "" {
		reason = errDocumentWorkGuard.Error()
	}
	if unknown {
		outcome, stage, reason = OutcomeSubmissionUnknown, "confirmation", "submit_dispatch_uncertain"
		switch {
		case errors.Is(err, errLinkedInSubmissionUnknown):
			reason = "linkedin_submit_unconfirmed"
		case isSeekSubmitUnconfirmedError(err):
			reason = "seek_submit_unconfirmed"
		}
		if preserveUnknown != nil {
			preserveUnknown()
		}
		stopErr = recovery.Fail(recovery.SubmissionUnknown, err)
	} else if code == "" && (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)) {
		outcome = classifyApplyOutcome(err)
		reason = "application_canceled"
		if errors.Is(err, context.DeadlineExceeded) {
			reason = "application_timeout"
		}
	} else if isSeekSessionExpiredError(err) {
		reason = string(recovery.AuthRequired)
		stopErr = recovery.Fail(recovery.AuthRequired, err)
	}
	finishAttempt(b.cfg.DB, ac, outcome, stage, reason, sanitizeErr(err))
	if !unknown && ctx.Err() != nil {
		// Preserve the normal cancellation outcome for an already ended run.
		b.Stop()
	} else {
		b.stopForRecovery(stopErr)
	}
	return true
}
