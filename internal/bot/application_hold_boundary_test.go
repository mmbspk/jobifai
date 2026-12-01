package bot

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/jobpage"
	"github.com/user/jobifai/internal/recovery"
)

func TestApplicationHold_PreApplicationUnavailableStoreDoesNotInventSubmit(t *testing.T) {
	for _, canceled := range []bool{false, true} {
		t.Run(fmt.Sprintf("canceled=%v", canceled), func(t *testing.T) {
			database := openMappingDB(t)
			b := New(Config{DB: database, UserID: "__default__", Platform: domain.PlatformSeek})
			ac := newAttemptContext(b.cfg.UserID, "seek", "82345901", "https://au.seek.com/job/82345901", "Worker", "Acme", "fixture", "hold-run")
			beginAttempt(database, ac)
			require.NoError(t, database.Close())
			ctx := t.Context()
			err := recovery.Fail(recovery.BudgetExceeded, nil)
			if canceled {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
				err = context.Canceled
			}
			require.True(t, b.holdBeforeApplication(ctx, ac, err))
			require.True(t, b.stopped(ctx))
			require.NotContains(t, b.automaticStopReason, string(recovery.SubmissionUnknown), "no application executor was entered, so an unavailable intent query cannot imply Submit")
			if canceled {
				require.NotEqual(t, domain.BotStateError, b.State(), "a normal cancelled request retains cancellation semantics")
			} else {
				require.Equal(t, "automation recovery hold: "+string(recovery.BudgetExceeded), b.automaticStopReason)
			}
		})
	}
}

func TestApplicationHold_ReaderHoldsAreTypedAndLocalExpiryContinues(t *testing.T) {
	database := openMappingDB(t)
	for _, tc := range []struct {
		code jobpage.FailureCode
		hold bool
	}{
		{jobpage.FailureBudget, true}, {jobpage.FailureQuota, true}, {jobpage.FailureProvider, true},
		{jobpage.FailurePersistence, true}, {jobpage.FailureAuth, true}, {jobpage.FailureIdentity, true},
		{jobpage.FailureOrigin, true}, {jobpage.FailureExpired, false}, {jobpage.FailureThin, false},
	} {
		t.Run(string(tc.code), func(t *testing.T) {
			b := New(Config{DB: database, UserID: "__default__", Platform: domain.PlatformLinkedIn})
			ac := newAttemptContext(b.cfg.UserID, "linkedin", "job-"+string(tc.code), "https://www.linkedin.com/jobs/view/82345901/", "Worker", "Acme", "fixture", "hold-run")
			beginAttempt(database, ac)
			err := fmt.Errorf("wrapped reader: %w", &jobpage.ReadError{Code: tc.code})
			require.Equal(t, tc.hold, b.holdBeforeApplication(t.Context(), ac, err))
			require.Equal(t, tc.hold, b.stopped(t.Context()))
			if tc.hold {
				var outcome, reason string
				require.NoError(t, database.QueryRow("SELECT outcome,reason_code FROM apply_attempts WHERE id=?", ac.AttemptID).Scan(&outcome, &reason))
				require.Equal(t, "blocked", outcome)
				require.Equal(t, string(tc.code), reason)
			}
		})
	}
}

func TestApplicationHold_ApprovedQueueReaderBudgetRetainsJobs(t *testing.T) {
	for _, platform := range []domain.Platform{domain.PlatformLinkedIn, domain.PlatformSeek} {
		t.Run(string(platform), func(t *testing.T) {
			b, br, ctx, model, _ := applicationHoldFixture(t, platform, domain.ApplyEngineAdaptive, recovery.BudgetExceeded)
			jd := &uninterruptedJDModel{t: t, runID: b.cfg.AutomationRunID, marker: ctx.Value(uninterruptedRunKey{}).(*int)}
			b.cfg.JobPageReader = jobpage.NewReader(jobpage.NewSQLStore(b.cfg.DB), func(context.Context) (jobpage.Config, error) {
				limits := jobpage.DefaultLimits()
				limits.MaxRequests = 1
				return jobpage.Config{Recovery: jobpage.ModeOn, Reuse: jobpage.ModeOn, Limits: limits}, nil
			}, func(context.Context, jobpage.Limits) (jobpage.Model, error) { return jd, nil })
			for i := 1; i <= 2; i++ {
				link := "https://au.seek.com/job/" + uninterruptedJobID(i)
				if platform == domain.PlatformLinkedIn {
					link = "https://www.linkedin.com/jobs/view/" + uninterruptedJobID(i) + "/"
				}
				_, err := b.cfg.DB.Exec("INSERT INTO jobs_approved_queue(job_id,user_id,platform,company,role,link,approved_at,needs_evaluation) VALUES(?,?,?,?,?,?,?,0)", uninterruptedJobID(i), b.cfg.UserID, platform, "Acme Works", fmt.Sprintf("Worker Engineer %d", i), link, fmt.Sprintf("2026-12-01T00:00:0%dZ", i))
				require.NoError(t, err)
			}
			require.Zero(t, b.processApprovedQueue(ctx, br, 2))
			require.Zero(t, model.forms.Load(), "listing budget denial occurs before application execution")
			require.True(t, b.stopped(ctx))
			var queued, attempts, skipped int
			require.NoError(t, b.cfg.DB.QueryRow("SELECT count(*) FROM jobs_approved_queue WHERE user_id=?", b.cfg.UserID).Scan(&queued))
			require.Equal(t, 2, queued)
			require.NoError(t, b.cfg.DB.QueryRow("SELECT count(*) FROM apply_attempts WHERE user_id=?", b.cfg.UserID).Scan(&attempts))
			require.Equal(t, 1, attempts)
			require.NoError(t, b.cfg.DB.QueryRow("SELECT count(*) FROM jobs_skipped WHERE user_id=?", b.cfg.UserID).Scan(&skipped))
			require.Zero(t, skipped)
			var outcome, reason string
			require.NoError(t, b.cfg.DB.QueryRow("SELECT outcome,reason_code FROM apply_attempts WHERE user_id=?", b.cfg.UserID).Scan(&outcome, &reason))
			require.Equal(t, "blocked", outcome)
			require.Equal(t, string(jobpage.FailureBudget), reason)
		})
	}
}
