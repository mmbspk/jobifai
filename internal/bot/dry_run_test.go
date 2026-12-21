package bot

import (
	"github.com/go-rod/rod"
	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/applicationinput"
	"github.com/user/jobifai/internal/config"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/llm"
	"github.com/user/jobifai/internal/recovery"
	"strings"
	"testing"
)

func TestDryRunAIApplySeek(t *testing.T) {
	m := seekURLApplyFixture(t, false)
	m.EnableDryRun()
	yes := true
	store := config.NewStore(m.db)
	const url = "https://au.seek.com/job/82345680"
	require.NoError(t, store.Set(pageTestUser, "general_settings", domain.GeneralSettings{RequireAIApplyReview: &yes, JobSuitabilityScore: 10}))
	result, err := m.ApplyFromURL(t.Context(), pageTestUser, url, "", true)
	require.NoError(t, err)
	require.True(t, result.ScoreWarning, "forced application must still respect the threshold")
	require.NoError(t, store.Set(pageTestUser, "general_settings", domain.GeneralSettings{RequireAIApplyReview: &yes, JobSuitabilityScore: 1}))
	result, err = m.ApplyFromURL(t.Context(), pageTestUser, url, "", false)
	require.NoError(t, err)
	require.True(t, result.DryRun)
	require.False(t, result.PendingReview)
	probe := navigateAndWait(t, m.seekBrowsers[pageTestUser], url)
	require.Zero(t, probe.MustEval("()=>Number(localStorage.getItem('submits'))").Int())
	var n int
	require.NoError(t, m.db.QueryRow("SELECT count(*) FROM jobs_applied").Scan(&n))
	require.Zero(t, n)
}
func TestDryRunAutomationLinkedIn(t *testing.T) {
	b := New(Config{DryRun: true, DB: openMappingDB(t), UserID: "fixture", Platform: domain.PlatformLinkedIn, Profile: basicProfile(), RequireReview: true})
	br := workerFixtureBrowser(t, func(raw string) string {
		html := strings.Replace(linkedInWorkerHTML(linkedInExpectedID(raw), "Acme Inc."), "Coordinator at Acme Inc.", "Coordinator", 1)
		html = strings.Replace(html, "How soon can you leave?", "Notice period", 1)
		return strings.Replace(html, `<input id="notice" required>`, `<input id="notice">`, 1)
	})
	job := linkedInJob{ID: "12345678", URL: "https://www.linkedin.com/jobs/view/12345678/", Title: "Coordinator", Company: "Acme Inc."}
	lazy := &lazyDocGen{b: b, ctx: t.Context(), job: job}
	require.False(t, b.submitEasyApply(t.Context(), br, job, lazy, 8, "fixture", nil, llm.UsageSnapshot{}))
	require.True(t, lazy.prepareScanComplete)
	probe := navigateAndWait(t, br, job.URL)
	require.Zero(t, probe.MustEval("()=>Number(localStorage.getItem('submits'))").Int())
	require.True(t, probe.MustEval("()=>localStorage.getItem('lastName')!==null").Bool())
}
func TestDryRunFailClosed(t *testing.T) {
	m := &Manager{}
	require.False(t, m.DryRun())
	m.EnableDryRun()
	require.ErrorIs(t, m.SubmitSync(t.Context(), "candidate", SubmitRequest{}), errDryRun)
	b := New(Config{DryRun: true, EnableExternalATS: true})
	require.False(t, b.cfg.EnableExternalATS)
	require.Zero(t, b.processApprovedQueue(t.Context(), nil, 10))
	require.Zero(t, b.processTopMatchesQuickApply(t.Context(), nil, 10))
	require.ErrorIs(t, b.runApplyAttempt(t.Context(), nil, nil, nil), errDryRun)
	require.ErrorIs(t, b.easyApply(t.Context(), nil, &lazyDocGen{}), errDryRun)
	require.ErrorIs(t, b.seekApply(t.Context(), nil, nil), errDryRun)
	require.ErrorIs(t, b.finishDryRun(t.Context(), nil, &lazyDocGen{}, nil), errDryRun)
}
func TestDryRunRejectsAmbiguousSeekActions(t *testing.T) {
	p := launchTestBrowser(t).MustPage("")
	p.MustEval("html=>document.body.innerHTML=html", `<button type="button" data-testid="continue-button">Continue and submit</button>
 <button type="submit" data-testid="continue-button">Next</button>
 <button type="button" data-testid="continue-button" aria-label="Submit application">Continue</button>
 <button type="button" data-testid="review-submit-application">Review</button>`)
	p.MustEval("()=>document.addEventListener('click',()=>window.clicked=true)")
	for _, btn := range p.MustElements("button") {
		require.Error(t, drySeekAdvance(btn))
	}
	require.False(t, p.MustEval("()=>!!window.clicked").Bool())
}
func TestDryRunLiveInputPreservesPreparationAndRepeatSafeguards(t *testing.T) {
	for _, tt := range []struct{ dry, repeat, live bool }{{false, false, false}, {true, false, true}, {true, true, false}} {
		coord := &fakeInputCoordinator{result: applicationinput.WaitResult{Outcome: applicationinput.Deferred}}
		b, lazy, snap, interp := inputFixture(t, coord)
		b.cfg.DryRun = tt.dry
		lazy.reviewPrepareOnly = true
		lazy.dryRunScan = tt.dry
		lazy.inputAnswered = map[string]bool{"review": tt.repeat}
		_, err := b.prepareAnswerReviews(t.Context(), lazy, snap, interp, basicProfile())
		require.NoError(t, err)
		paused := pausedStepError("", 0, interp)
		resumed, err := b.awaitCandidateInput(t.Context(), &rod.Page{}, lazy, paused, nil)
		require.False(t, resumed)
		require.ErrorIs(t, err, paused)
		require.Len(t, coord.calls, 1)
		require.Equal(t, tt.live, coord.calls[0].Live)
	}
}

func TestDryRunGlobalHoldStopsWorker(t *testing.T) {
	b := New(Config{DryRun: true})
	err := recovery.Fail(recovery.BudgetExceeded, nil)
	require.ErrorIs(t, b.finishDryRun(t.Context(), nil, nil, err), err)
	require.Equal(t, domain.BotStateError, b.State())
}

func TestDryRunStoppingUntilWorkerReleasesSlot(t *testing.T) {
	m := &Manager{bots: map[string]*botEntry{"candidate": {bot: New(Config{DryRun: true}), runID: "run", runRefs: 1}}}
	m.Stop("candidate")
	require.True(t, m.Status("candidate").Stopping)
	m.releaseRun("candidate", "run", false)
	require.False(t, m.Status("candidate").Stopping)
}
