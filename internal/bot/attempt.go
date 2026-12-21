package bot

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/rs/zerolog/log"
	"github.com/user/jobifai/internal/applicationinput"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/recovery"
)

// Persist intent before dispatch: losing the browser response must never turn
// a possibly submitted application into an ordinary retryable failure.
func unresolvedSubmission(db *sql.DB, userID, jobID, jobURL, currentAttempt string) error {
	if db == nil {
		return nil
	}
	// Manual URL entry uses internal IDs, and tracking/trailing-slash variants
	// must not bypass an unresolved submission for the same native listing.
	canonicalID := func(raw string) string {
		u, err := url.Parse(raw)
		if err != nil {
			return ""
		}
		host := strings.ToLower(u.Hostname())
		if trustedSeekURL(raw) {
			if id := seekJobIDFromURL(raw); id != "" {
				return "seek:" + id
			}
		}
		if host != "linkedin.com" && !strings.HasSuffix(host, ".linkedin.com") {
			return ""
		}
		if id := linkedInExpectedID(raw); id != "" {
			return "linkedin:" + id
		}
		return ""
	}
	expectedID := canonicalID(jobURL)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rows, err := db.QueryContext(ctx, `SELECT job_id,url FROM apply_attempts WHERE user_id=? AND id<>? AND outcome IN ('submission_unknown','in_progress')`, userID, currentAttempt)
	if err != nil {
		return fmt.Errorf("check previous submission: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var priorID, priorURL string
		if err := rows.Scan(&priorID, &priorURL); err != nil {
			return fmt.Errorf("read previous submission: %w", err)
		}
		if (jobID != "" && priorID == jobID) || priorURL == jobURL || (expectedID != "" && canonicalID(priorURL) == expectedID) {
			return fmt.Errorf("an earlier application is unresolved or active; reconcile it before retrying")
		}
	}
	return rows.Err()
}

func markAttemptSubmitDispatch(db *sql.DB, attemptID, userID string) error {
	if db == nil || attemptID == "" {
		return nil
	}
	r, err := db.Exec(`UPDATE apply_attempts SET stage='submit_dispatch',reason_code='submit_dispatch' WHERE id=? AND user_id=? AND outcome='in_progress' AND stage <> 'submit_dispatch'`, attemptID, userID)
	if err != nil {
		return fmt.Errorf("persist submit intent: %w", err)
	}
	n, err := r.RowsAffected()
	if err != nil || n != 1 {
		return fmt.Errorf("%w: submit already dispatched or active attempt missing", ErrNoActiveAttempt)
	}
	return nil
}

// AttemptOutcome is the terminal state of an application attempt.
type AttemptOutcome string

const (
	OutcomeInProgress         AttemptOutcome = "in_progress"
	OutcomeSubmittedConfirmed AttemptOutcome = "submitted_confirmed"
	OutcomeAlreadyApplied     AttemptOutcome = "already_applied"
	OutcomeFailed             AttemptOutcome = "failed"
	OutcomeCancelled          AttemptOutcome = "cancelled"
	OutcomeTimedOut           AttemptOutcome = "timed_out"
	OutcomeBlocked            AttemptOutcome = "blocked"
	OutcomeSkipped            AttemptOutcome = "skipped"
	OutcomeSubmissionUnknown  AttemptOutcome = "submission_unknown"
	OutcomeInterrupted        AttemptOutcome = "interrupted"
)

// AttemptContext carries diagnostic identity for one application attempt.
// Create it at each entry point and thread it through via lazyDocGen.attemptID.
type AttemptContext struct {
	AttemptID       string
	UserID          string
	Platform        string
	JobID           string
	URL             string
	Role            string
	Company         string
	EntryPoint      string // "runSubmit", "applyFromURL", "automated_linkedin", "automated_seek", "automated_queue"
	AutomationRunID string
	StartedAt       time.Time
	// Engine is the mode pinned at dispatch time. Must not change mid-flight.
	Engine      domain.ApplyEngineMode
	ExternalATS ATSKind
}

// newAttemptContext returns an AttemptContext with a fresh v4 UUID.
func newAttemptContext(userID, platform, jobID, url, role, company, entryPoint, automationRunID string) *AttemptContext {
	return &AttemptContext{
		AttemptID:       newAttemptID(),
		UserID:          userID,
		Platform:        platform,
		JobID:           jobID,
		URL:             url,
		Role:            role,
		Company:         company,
		EntryPoint:      entryPoint,
		AutomationRunID: automationRunID,
		StartedAt:       time.Now(),
	}
}

// redactURL strips query strings, fragments, and embedded credentials from a
// URL before it is written to a structured log field.
// Malformed input returns a safe placeholder rather than propagating garbage.
func redactURL(raw string) string {
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "[redacted-malformed-url]"
	}
	u.RawQuery = ""
	u.Fragment = ""
	u.User = nil
	return u.String()
}

var urlInErrRE = regexp.MustCompile(`https?://\S+`)

// sanitizeErr strips URL tokens from an error message to prevent query strings
// and credentials from reaching logs. Use for errors from rod.Navigate and similar
// calls where the target URL may be embedded in the error text.
func sanitizeErr(err error) string {
	if err == nil {
		return ""
	}
	return urlInErrRE.ReplaceAllString(err.Error(), "[url-redacted]")
}

// newAttemptID generates a v4 UUID without importing an external package.
func newAttemptID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		// crypto/rand failure is fatal on all real platforms; return a timestamp-based fallback.
		return fmt.Sprintf("fallback-%d", time.Now().UnixNano())
	}
	b[6] = (b[6] & 0x0f) | 0x40 // version 4
	b[8] = (b[8] & 0x3f) | 0x80 // variant bits
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// beginAttempt writes an in-progress marker the moment an attempt starts.
// Call this immediately after newAttemptContext, before any browser or network I/O.
// Any attempt with outcome='in_progress' and finished_at IS NULL after a restart
// was interrupted by a crash or kill signal.
func beginAttempt(db *sql.DB, ac *AttemptContext) {
	if db == nil || ac == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := db.ExecContext(ctx,
		`INSERT OR IGNORE INTO apply_attempts
		 (id,user_id,platform,job_id,url,role,company,entry_point,engine,outcome,started_at)
		 VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		ac.AttemptID, ac.UserID, ac.Platform, ac.JobID, ac.URL,
		ac.Role, ac.Company, ac.EntryPoint, string(ac.Engine), string(OutcomeInProgress),
		ac.StartedAt.UTC().Format(time.RFC3339),
	)
	if err != nil {
		log.Warn().Err(err).Str("attempt_id", ac.AttemptID).Msg("attempt: failed to write in-progress marker")
	}
}

// classifyApplyOutcome maps an error from the apply/browser/navigate path to
// the most specific AttemptOutcome: cancelled for context.Canceled, timed_out
// for context.DeadlineExceeded, and failed for everything else.
func classifyApplyOutcome(err error) AttemptOutcome {
	switch {
	case errors.Is(err, errLinkedInSubmissionUnknown), errors.Is(err, errSeekSubmitUnconfirmed), errors.Is(err, errATSAmbiguous), recovery.ErrorCode(err) == recovery.SubmissionUnknown:
		return OutcomeSubmissionUnknown
	case errors.Is(err, context.Canceled):
		return OutcomeCancelled
	case errors.Is(err, context.DeadlineExceeded):
		return OutcomeTimedOut
	case isCandidateDeferral(err), isAnswerFormatHold(err), onlyCause(err, errAnswerLimit):
		return OutcomeBlocked
	case errors.Is(err, errCandidateSkipped):
		return OutcomeSkipped
	default:
		return OutcomeFailed
	}
}

// finishAttempt updates the in-progress row with the terminal outcome.
// It also refreshes job_id, url, role, company so fields that were empty at
// beginAttempt time (e.g. applyFromURL before newJobID()) are persisted correctly.
// If the UPDATE matches zero rows (beginAttempt was skipped or failed silently),
// a fallback INSERT OR IGNORE writes the terminal outcome directly.
func finishAttempt(db *sql.DB, ac *AttemptContext, outcome AttemptOutcome, stage, reasonCode, reasonText string) {
	if db == nil || ac == nil {
		return
	}
	if outcome == OutcomeBlocked && stage == "apply" && reasonCode == "apply_error" && strings.Contains(reasonText, errAdaptiveQuestionReview.Error()) {
		reasonCode = "answer_confirmation"
	}
	if outcome == OutcomeBlocked && stage == "apply" && reasonCode == "apply_error" && strings.Contains(reasonText, errAnswerFormatHold.Error()) {
		reasonCode = "answer_format"
	}
	if outcome == OutcomeBlocked && stage == "apply" && reasonCode == "apply_error" && strings.Contains(reasonText, errAnswerLimit.Error()) {
		reasonCode = "answer_limit"
	}
	if outcome == OutcomeSkipped && strings.Contains(reasonText, errCandidateSkipped.Error()) {
		reasonCode = "candidate_skipped"
	}
	elapsedMS := time.Since(ac.StartedAt).Milliseconds()

	log.Logger.Info().
		Str("event", "attempt_result").
		Str("schema_version", "1").
		Str("user_id", ac.UserID).
		Str("automation_run_id", ac.AutomationRunID).
		Str("attempt_id", ac.AttemptID).
		Str("job_id", ac.JobID).
		Str("url", redactURL(ac.URL)).
		Str("platform", ac.Platform).
		Str("entry_point", ac.EntryPoint).
		Str("engine", string(ac.Engine)).
		Str("outcome", string(outcome)).
		Str("stage", stage).
		Str("failure_code", reasonCode).
		Int64("duration_ms", elapsedMS).
		Msg("attempt result")
	now := time.Now().UTC().Format(time.RFC3339)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	res, err := db.ExecContext(ctx,
		`UPDATE apply_attempts
		 SET job_id=?, url=?, role=?, company=?,
		     outcome=?, stage=?, reason_code=?, reason_text=?,
		     finished_at=?, elapsed_ms=?
		 WHERE id=?`,
		ac.JobID, ac.URL, ac.Role, ac.Company,
		string(outcome), stage, reasonCode, reasonText,
		now, elapsedMS, ac.AttemptID,
	)
	if err != nil {
		log.Warn().Err(err).Str("attempt_id", ac.AttemptID).Str("job_id", ac.JobID).Msg("attempt: failed to update attempt outcome")
		return
	}
	if n, _ := res.RowsAffected(); n > 0 {
		if reasonCode == "answer_confirmation" || reasonCode == "answer_format" {
			_, markErr := db.ExecContext(ctx, `UPDATE jobs_skipped SET failure_code=? WHERE user_id=? AND id=?`, reasonCode, ac.UserID, ac.JobID)
			if markErr != nil {
				log.Warn().Err(markErr).Str("attempt_id", ac.AttemptID).Msg("attempt: could not mark answer deferral")
			}
		}
		reconcileSubmittedInput(db, ac, outcome)
		return
	}
	log.Warn().Str("attempt_id", ac.AttemptID).Str("outcome", string(outcome)).
		Msg("attempt: in-progress row missing, writing direct fallback record")
	ctx2, cancel2 := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel2()
	_, err = db.ExecContext(ctx2,
		`INSERT OR IGNORE INTO apply_attempts
		 (id,user_id,platform,job_id,url,role,company,entry_point,engine,outcome,stage,reason_code,reason_text,started_at,finished_at,elapsed_ms)
		 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		ac.AttemptID, ac.UserID, ac.Platform, ac.JobID, ac.URL,
		ac.Role, ac.Company, ac.EntryPoint, string(ac.Engine),
		string(outcome), stage, reasonCode, reasonText,
		ac.StartedAt.UTC().Format(time.RFC3339), now, elapsedMS,
	)
	if err != nil {
		log.Warn().Err(err).Str("attempt_id", ac.AttemptID).Msg("attempt: fallback INSERT also failed — outcome not persisted")
	} else {
		reconcileSubmittedInput(db, ac, outcome)
	}
}

func reconcileSubmittedInput(db *sql.DB, ac *AttemptContext, outcome AttemptOutcome) {
	if outcome != OutcomeSubmittedConfirmed && outcome != OutcomeAlreadyApplied {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := (&applicationinput.Store{DB: db}).ReconcileSubmitted(ctx, ac.UserID, ac.Platform, ac.URL); err != nil {
		log.Warn().Err(err).Str("attempt_id", ac.AttemptID).Msg("attempt: could not reconcile submitted application input")
	}
}
