package bot

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/config"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/jobpage"
	"github.com/user/jobifai/internal/recovery"
)

type applicationHoldFixtureModel struct {
	search searchFixtureModel
	code   recovery.Code
	forms  atomic.Int32
}

func (m *applicationHoldFixtureModel) Propose(ctx context.Context, req recovery.Request, snap recovery.Snapshot) (recovery.Plan, error) {
	if req.Scope.Stage == recovery.Search {
		return m.search.Propose(ctx, req, snap)
	}
	m.forms.Add(1)
	return recovery.Plan{}, fmt.Errorf("wrapped first form scan: %w", recovery.Fail(m.code, nil))
}

func (m *applicationHoldFixtureModel) Verify(ctx context.Context, req recovery.Request, snap recovery.Snapshot, plan recovery.Plan) error {
	return m.search.Verify(ctx, req, snap, plan)
}

func applicationHoldFixture(t *testing.T, platform domain.Platform, mode domain.ApplyEngineMode, code recovery.Code) (*Bot, *rod.Browser, context.Context, *applicationHoldFixtureModel, *uninterruptedScorer) {
	t.Helper()
	database := openMappingDB(t)
	store := config.NewStore(database)
	user, run := "hold-worker", "hold-run"
	_, err := database.Exec("INSERT INTO users(id,email,password_hash) VALUES(?,?,?)", user, "hold-worker@fixture.test", "fixture")
	require.NoError(t, err)
	require.NoError(t, store.Set(domain.SystemUserID, keyApplyEngineConfig, domain.ApplyEngineConfig{Mode: mode}))
	profile := basicProfile()
	profile.ApplicationDefaults.NoticePeriod = "3 weeks"
	require.NoError(t, store.Set(user, "resume_profile", profile))
	marker := new(int)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	t.Cleanup(cancel)
	ctx = recovery.WithBudget(context.WithValue(ctx, uninterruptedRunKey{}, marker), 60, 80)
	model := &applicationHoldFixtureModel{code: code}
	jd := &uninterruptedJDModel{t: t, runID: run, marker: marker}
	pageStore := jobpage.NewSQLStore(database)
	reader := jobpage.NewReader(pageStore, func(context.Context) (jobpage.Config, error) {
		return jobpage.Config{Recovery: jobpage.ModeOn, Reuse: jobpage.ModeOn, Limits: jobpage.DefaultLimits()}, nil
	}, func(context.Context, jobpage.Limits) (jobpage.Model, error) { return jd, nil })
	scorer := &uninterruptedScorer{t: t, runID: run, marker: marker, descriptions: map[string]string{}}
	b := New(Config{DB: database, UserID: user, AutomationRunID: run, Platform: platform, EngineStore: store, EngineMode: mode, Profile: profile, Scorer: scorer, RecoveryModel: model, RecoveryStore: &recovery.MemoryStore{}, AdaptiveMapping: &DBMappingStore{DB: database, UserID: user}, JobPageReader: reader, JobPageStore: pageStore})
	b.cfg.Settings.MaxJobsPerKeyword = 2
	b.cfg.Settings.HumanBehavior = domain.HumanBehaviorConfig{PauseBetweenJobsMin: 1, PauseBetweenJobsMax: 1, InteractionPauseMin: 0.001, InteractionPauseMax: 0.002}
	br := workerFixtureBrowser(t, func(raw string) string {
		u, _ := url.Parse(raw)
		if strings.Contains(u.Path, "/jobs/search") || platform == domain.PlatformSeek && strings.HasPrefix(u.Path, "/jobs") {
			return uninterruptedSearchHTML(platform)
		}
		id := seekJobIDFromURL(raw)
		if platform == domain.PlatformLinkedIn {
			id = linkedInExpectedID(raw)
		}
		for i := 1; i <= 5; i++ {
			if id == uninterruptedJobID(i) {
				return uninterruptedListingHTML(platform, id, i, strings.Contains(u.Path, "/apply"))
			}
		}
		return "<html><body>Unsupported fixture route</body></html>"
	})
	return b, br, ctx, model, scorer
}

func TestApplicationHold_FirstFormBudgetStopsNativeWorker(t *testing.T) {
	for _, platform := range []domain.Platform{domain.PlatformLinkedIn, domain.PlatformSeek} {
		for _, mode := range []domain.ApplyEngineMode{domain.ApplyEngineLegacy, domain.ApplyEngineAdaptive} {
			t.Run(string(platform)+"/"+string(mode), func(t *testing.T) {
				t.Parallel()
				b, br, ctx, model, scorer := applicationHoldFixture(t, platform, mode, recovery.BudgetExceeded)
				page, err := br.Page(proto.TargetCreateTarget{URL: "about:blank"})
				require.NoError(t, err)
				target := domain.SearchTarget{Location: "Adelaide"}
				var applied int
				if platform == domain.PlatformLinkedIn {
					applied = b.processKeyword(ctx, br, page, "Engineer", 2, target)
				} else {
					applied = b.processSeekKeyword(ctx, br, page, "Engineer", 2, "Adelaide", target)
				}
				require.Zero(t, applied)
				require.NoError(t, ctx.Err())
				require.Equal(t, domain.BotStateError, b.State())
				require.True(t, b.stopped(ctx))
				require.EqualValues(t, 1, model.forms.Load(), "the rejected first form is not replayed")
				require.EqualValues(t, 1, scorer.count.Load(), "a run-wide hold prevents evaluation/application of the next job")
				var attempts, skipped, sent int
				require.NoError(t, b.cfg.DB.QueryRow("SELECT count(*) FROM apply_attempts WHERE user_id=?", b.cfg.UserID).Scan(&attempts))
				require.Equal(t, 1, attempts)
				var outcome, stage, reason string
				require.NoError(t, b.cfg.DB.QueryRow("SELECT outcome,stage,reason_code FROM apply_attempts WHERE user_id=?", b.cfg.UserID).Scan(&outcome, &stage, &reason))
				require.Equal(t, "blocked", outcome)
				require.Equal(t, "recovery_hold", stage)
				require.Equal(t, string(recovery.BudgetExceeded), reason)
				require.NoError(t, b.cfg.DB.QueryRow("SELECT count(*) FROM jobs_skipped WHERE user_id=?", b.cfg.UserID).Scan(&skipped))
				require.Zero(t, skipped, "a run-budget hold must not blacklist the otherwise eligible listing")
				require.NoError(t, b.cfg.DB.QueryRow("SELECT count(*) FROM jobs_applied WHERE user_id=?", b.cfg.UserID).Scan(&sent))
				require.Zero(t, sent)
				probeURL := "https://au.seek.com/job/" + uninterruptedJobID(1)
				if platform == domain.PlatformLinkedIn {
					probeURL = "https://www.linkedin.com/jobs/view/" + uninterruptedJobID(1) + "/"
				}
				probe := navigateAndWait(t, br, probeURL)
				value, err := probe.Eval("()=>Number(localStorage.getItem('submits-82345901')||0)+Number(localStorage.getItem('submits-82345902')||0)")
				require.NoError(t, err)
				require.Zero(t, value.Value.Int(), "neither eligible job dispatches Submit after the first hold")
			})
		}
	}
}

func TestApplicationHold_ApprovedQueuePreservesBudgetHeldJobs(t *testing.T) {
	for _, platform := range []domain.Platform{domain.PlatformLinkedIn, domain.PlatformSeek} {
		t.Run(string(platform), func(t *testing.T) {
			b, br, ctx, model, _ := applicationHoldFixture(t, platform, domain.ApplyEngineAdaptive, recovery.BudgetExceeded)
			for i := 1; i <= 2; i++ {
				link := "https://au.seek.com/job/" + uninterruptedJobID(i)
				if platform == domain.PlatformLinkedIn {
					link = "https://www.linkedin.com/jobs/view/" + uninterruptedJobID(i) + "/"
				}
				_, err := b.cfg.DB.Exec("INSERT INTO jobs_approved_queue(job_id,user_id,platform,company,role,link,approved_at,needs_evaluation) VALUES(?,?,?,?,?,?,?,0)", uninterruptedJobID(i), b.cfg.UserID, platform, "Acme Works", fmt.Sprintf("Worker Engineer %d", i), link, fmt.Sprintf("2026-12-01T00:00:0%dZ", i))
				require.NoError(t, err)
			}
			require.Zero(t, b.processApprovedQueue(ctx, br, 2))
			require.EqualValues(t, 1, model.forms.Load())
			require.True(t, b.stopped(ctx))
			var queued, attempts, skipped int
			require.NoError(t, b.cfg.DB.QueryRow("SELECT count(*) FROM jobs_approved_queue WHERE user_id=?", b.cfg.UserID).Scan(&queued))
			require.Equal(t, 2, queued, "run-wide holds retain both approved jobs for a later valid run")
			require.NoError(t, b.cfg.DB.QueryRow("SELECT count(*) FROM apply_attempts WHERE user_id=?", b.cfg.UserID).Scan(&attempts))
			require.Equal(t, 1, attempts)
			require.NoError(t, b.cfg.DB.QueryRow("SELECT count(*) FROM jobs_skipped WHERE user_id=?", b.cfg.UserID).Scan(&skipped))
			require.Zero(t, skipped)
		})
	}
}

func TestApplicationHold_PersistedIntentOverridesLaterBudgetError(t *testing.T) {
	database := openMappingDB(t)
	b := New(Config{DB: database, UserID: "__default__", Platform: domain.PlatformSeek})
	job := linkedInJob{ID: "82345901", URL: "https://au.seek.com/job/82345901", Title: "Worker Engineer", Company: "Acme Works"}
	ac := newAttemptContext(b.cfg.UserID, "seek", job.ID, job.URL, job.Title, job.Company, "fixture", "hold-run")
	beginAttempt(database, ac)
	guard := &SubmitGuard{DB: database, AttemptID: ac.AttemptID, UserID: ac.UserID}
	require.NoError(t, guard.PersistIntent())
	lazy := &lazyDocGen{b: b, job: job, resume: "prepared-resume.pdf", cover: "prepared-cover.pdf", refsJSON: "{}"}
	err := fmt.Errorf("after trusted dispatch boundary: %w", recovery.Fail(recovery.BudgetExceeded, nil))
	require.True(t, b.holdApplication(t.Context(), ac, err, func() {
		b.preserveUnknownSubmissionDocuments(t.Context(), domain.PlatformSeek, job, lazy, 9, "Reviewed", nil)
	}))
	var outcome string
	require.NoError(t, database.QueryRow("SELECT outcome FROM apply_attempts WHERE id=?", ac.AttemptID).Scan(&outcome))
	require.Equal(t, "submission_unknown", outcome)
	require.ErrorIs(t, guard.PersistIntent(), ErrNoActiveAttempt, "uncertainty never authorizes another press")
	require.Error(t, unresolvedSubmission(database, b.cfg.UserID, job.ID, job.URL, "future-attempt"))
	var resume, cover string
	var unknown int
	require.NoError(t, database.QueryRow("SELECT resume_path,cover_letter_path,json_extract(document_refs_json,'$.submission_unknown') FROM jobs_pending_review WHERE job_id=? AND user_id=?", job.ID, b.cfg.UserID).Scan(&resume, &cover, &unknown))
	require.Equal(t, "prepared-resume.pdf", resume)
	require.Equal(t, "prepared-cover.pdf", cover)
	require.Equal(t, 1, unknown)
	require.True(t, b.stopped(t.Context()), "the successful-count cap cannot permit a following job after uncertain dispatch")
}

func TestApplicationHold_TypedHoldsAndLocalDeferrals(t *testing.T) {
	database := openMappingDB(t)
	for _, tc := range []struct {
		name    string
		err     error
		hold    bool
		outcome AttemptOutcome
	}{
		{"budget", recovery.Fail(recovery.BudgetExceeded, nil), true, OutcomeBlocked},
		{"provider", recovery.Fail(recovery.ProviderFailed, nil), true, OutcomeBlocked},
		{"auth", recovery.Fail(recovery.AuthRequired, nil), true, OutcomeBlocked},
		{"persistence", recovery.Fail(recovery.PersistenceFailed, nil), true, OutcomeBlocked},
		{"identity", recovery.Fail(recovery.IdentityConflict, nil), true, OutcomeBlocked},
		{"scope", recovery.Fail(recovery.InvalidScope, nil), true, OutcomeBlocked},
		{"typed uncertainty", recovery.Fail(recovery.SubmissionUnknown, nil), true, OutcomeSubmissionUnknown},
		{"native uncertainty", errSeekSubmitUnconfirmed, true, OutcomeSubmissionUnknown},
		{"missing fact", errAdaptiveQuestionReview, false, OutcomeInProgress},
		{"local structure", recovery.Fail(recovery.Unrecognized, nil), false, OutcomeInProgress},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := New(Config{DB: database, UserID: "__default__", Platform: domain.PlatformSeek})
			ac := newAttemptContext(b.cfg.UserID, "seek", "test-"+tc.name, "https://au.seek.com/job/82345901", "Worker", "Acme", "fixture", "hold-run")
			beginAttempt(database, ac)
			preserved := false
			err := fmt.Errorf("wrapped form error: %w", tc.err)
			require.Equal(t, tc.hold, b.holdApplication(t.Context(), ac, err, func() { preserved = true }))
			var outcome string
			var reason string
			require.NoError(t, database.QueryRow("SELECT outcome,reason_code FROM apply_attempts WHERE id=?", ac.AttemptID).Scan(&outcome, &reason))
			require.Equal(t, string(tc.outcome), outcome)
			require.Equal(t, tc.outcome == OutcomeSubmissionUnknown, preserved)
			require.Equal(t, tc.hold, b.stopped(t.Context()))
			if tc.hold && tc.outcome != OutcomeSubmissionUnknown {
				require.Equal(t, string(recovery.ErrorCode(tc.err)), reason)
			}
		})
	}
	require.Equal(t, OutcomeSubmissionUnknown, classifyApplyOutcome(fmt.Errorf("wrapped: %w", recovery.Fail(recovery.SubmissionUnknown, nil))))
}
