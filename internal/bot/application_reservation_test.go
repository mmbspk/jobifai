package bot

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/config"
	"github.com/user/jobifai/internal/domain"
)

func TestReviewAndAIApplyShareApplicationReservations(t *testing.T) {
	for _, tc := range []struct {
		name, heldID, message string
		limit                 int
	}{
		{"duplicate", "12345678", "already being processed", 2},
		{"daily limit", "87654321", "Daily limit", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			database := pageHookDB(t)
			manager := pageHookManager(t, database)
			settings := domain.GeneralSettings{HumanBehavior: domain.HumanBehaviorConfig{DailyApplicationLimit: tc.limit}}
			require.NoError(t, config.NewStore(database).Set(domain.SystemUserID, config.KeyGeneralSettings, settings))
			owner := New(Config{DB: database, UserID: pageTestUser, Settings: settings, applications: &manager.applications})
			release, err := owner.reserveApplication(domain.PlatformSeek, "https://au.seek.com/job/"+tc.heldID, "")
			require.NoError(t, err)
			defer release()
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			start := make(chan struct{})
			results := make(chan error, 2)
			go func() {
				<-start
				results <- manager.SubmitSync(ctx, pageTestUser, SubmitRequest{Platform: "seek", Link: "https://au.seek.com/job/12345678", JobID: "12345678"})
			}()
			go func() {
				<-start
				_, applyErr := manager.ApplyFromURL(ctx, pageTestUser, "https://au.seek.com/job/12345678", "", false)
				results <- applyErr
			}()
			close(start)
			for range 2 {
				select {
				case err := <-results:
					require.ErrorContains(t, err, tc.message)
				case <-ctx.Done():
					t.Fatal("submission admission did not finish")
				}
			}
			var blocked int
			require.NoError(t, database.QueryRow("SELECT count(*) FROM apply_attempts WHERE user_id=? AND reason_code='application_busy'", pageTestUser).Scan(&blocked))
			require.Equal(t, 2, blocked)
			require.Len(t, manager.applications.active[pageTestUser], 1, "rejected submissions must not release another owner's reservation")
		})
	}
}

func TestSeekTopMatchesSharesApplicationReservations(t *testing.T) {
	for _, tc := range []struct {
		name, heldID string
		limit        int
	}{
		{"duplicate", "12345678", 2},
		{"daily limit", "87654321", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			database := pageHookDB(t)
			var reservations applicationReservations
			settings := domain.GeneralSettings{HumanBehavior: domain.HumanBehaviorConfig{DailyApplicationLimit: tc.limit}}
			b := New(Config{DB: database, UserID: pageTestUser, Settings: settings, applications: &reservations})
			release, err := b.reserveApplication(domain.PlatformSeek, "https://au.seek.com/job/"+tc.heldID, "")
			require.NoError(t, err)
			defer release()
			_, err = database.Exec("INSERT INTO jobs_pending_review(job_id,user_id,company,role,platform,link,suitability_score,easy_apply,created_at) VALUES('12345678',?,'Acme Inc.','Coordinator','seek','https://au.seek.com/job/12345678',8,0,datetime('now'))", pageTestUser)
			require.NoError(t, err)
			var applyPages atomic.Int32
			br := workerFixtureBrowser(t, func(raw string) string {
				if strings.Contains(raw, "/apply") {
					applyPages.Add(1)
				}
				return strings.Replace(seekWorkerHTML(raw), "<body>", "<body><header data-automation='signed-in-nav'>Account</header>", 1)
			})
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			require.Zero(t, b.processTopMatchesQuickApply(ctx, br, 1))
			require.Zero(t, applyPages.Load(), "recheck must not enter the application while another workflow owns the slot")
			var attempts int
			require.NoError(t, database.QueryRow("SELECT attempt_count FROM jobs_pending_review WHERE job_id='12345678' AND user_id=?", pageTestUser).Scan(&attempts))
			require.Zero(t, attempts, "reservation conflicts must leave the listing retryable")
			require.Len(t, reservations.active[pageTestUser], 1)
		})
	}
}

func TestParallelApplicationReservations(t *testing.T) {
	var reservations applicationReservations
	cfg := Config{UserID: "candidate", applications: &reservations}
	cfg.Settings.HumanBehavior.DailyApplicationLimit = 2
	search, apply := New(cfg), New(cfg)
	releaseSearch, err := search.reserveApplication(domain.PlatformLinkedIn, "https://www.linkedin.com/jobs/view/12345678/", "")
	require.NoError(t, err)
	_, err = apply.reserveApplication(domain.PlatformLinkedIn, "https://au.linkedin.com/jobs/view/engineer-at-co-12345678?trk=x", "")
	require.ErrorContains(t, err, "already being processed")
	releaseApply, err := apply.reserveApplication(domain.PlatformSeek, "https://www.seek.com.au/job/12345678", "")
	require.NoError(t, err)
	_, err = search.reserveApplication(domain.PlatformSeek, "https://au.seek.com/job/12345678?ref=search", "")
	require.ErrorContains(t, err, "already being processed")
	_, err = search.reserveApplication(domain.PlatformSeek, "https://au.seek.com/job/87654321", "")
	require.ErrorContains(t, err, "Daily limit")
	releaseSearch()
	releaseApply()
	require.Empty(t, reservations.active)
}

func TestApplicationProfilesSeparateFromAutomation(t *testing.T) {
	for _, base := range []string{"", "/tmp/configured-profile/"} {
		require.NotEqual(t, applicationProfile("u", "linkedin", base), applicationProfile("u", "seek", base))
		require.NotEqual(t, applicationProfile("u", "seek", base), applicationProfile("v", "seek", base))
	}
}
