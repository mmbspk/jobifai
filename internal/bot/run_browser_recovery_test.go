package bot

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/go-rod/rod"
	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/config"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/jobpage"
)

type reconnectScorer struct{}

func (reconnectScorer) EvaluateJob(context.Context, *domain.ResumeProfile, string) (domain.JobScore, error) {
	return domain.JobScore{Score: 10}, nil
}

// This fixture deliberately closes a live browser, so router cleanup must
// tolerate only the expected dead transport after cancelling its listener.
func reconnectFixtureBrowser(t *testing.T, dispatch func(string) string) *rod.Browser {
	t.Helper()
	br := launchDedicatedTestBrowser(t)
	router := br.HijackRequests()
	router.MustAdd("*", func(request *rod.Hijack) {
		request.Response.SetHeader("Content-Type", "text/html; charset=utf-8")
		request.Response.SetBody(dispatch(request.Request.URL().String()))
	})
	go router.Run()
	t.Cleanup(func() {
		if err := router.Stop(); !browserTransportLost(err) {
			require.NoError(t, err)
		}
	})
	return br
}

func reconnectSeekFixture(raw string) string {
	if strings.Contains(raw, "/jobs") {
		return `<html><body><header data-automation="signed-in-nav">Signed in</header><main><span data-automation="jobCounter">2 jobs</span><article data-job-id="82345901"><a data-automation="jobTitle" href="/job/82345901">Engineer 82345901</a><a data-automation="jobCompany">Acme Inc.</a><span data-automation="jobLocation">Adelaide</span></article><article data-job-id="82345902"><a data-automation="jobTitle" href="/job/82345902">Engineer 82345902</a><a data-automation="jobCompany">Acme Inc.</a><span data-automation="jobLocation">Adelaide</span></article></main></body></html>`
	}
	id := seekJobIDFromURL(raw)
	if strings.Contains(raw, "/apply") {
		return `<html><body><header data-automation="signed-in-nav">Signed in</header><form data-testid="quick-apply-form"><h1>Your details</h1><label for="first">First name</label><input id="first"><button type="button" id="next" data-testid="continue-button">Continue</button></form><script>const next=document.getElementById('next');next.onclick=()=>{document.getElementById('first').remove();document.querySelector('label').remove();next.textContent='Submit application';next.removeAttribute('data-testid');next.setAttribute('data-testid','review-submit-application');next.onclick=()=>{localStorage.setItem('applied-` + id + `','true');localStorage.setItem('submits-` + id + `',String(Number(localStorage.getItem('submits-` + id + `')||0)+1));document.querySelector('form').innerHTML='<h1 data-automation="application-success-title">Application submitted</h1>';};};</script></body></html>`
	}
	return fmt.Sprintf(`<html><head><script type="application/ld+json">{"@type":"JobPosting","identifier":"%s","title":"Engineer %s","hiringOrganization":{"name":"Acme Inc."}}</script></head><body><header data-automation="signed-in-nav">Signed in</header><main data-job-id="%s"><h1 data-automation="job-detail-title">Engineer %s</h1><a data-automation="advertiser-name">Acme Inc.</a><a id="apply" data-automation="job-detail-apply" href="/job/%s/apply">Quick Apply</a><section data-automation="jobAdDetails">%s</section></main><script>if(localStorage.getItem('applied-%s'))document.getElementById('apply').textContent='Applied';</script></body></html>`, id, id, id, id, id, strings.Repeat("Build reliable software and maintain production systems. ", 8), id)
}

func reconnectLinkedInFixture(raw string) string {
	if strings.Contains(raw, "/jobs/search") {
		var cards strings.Builder
		for _, id := range []string{"82345901", "82345902"} {
			fmt.Fprintf(&cards, `<article class="job-card-container" data-job-id="%s"><a class="job-card-container__link" href="/jobs/view/%s/"><span class="job-card-list__title">Coordinator</span></a><span class="job-card-container__company-name">Acme Inc.</span><span>Easy Apply</span></article>`, id, id)
		}
		return `<html><body><header id="global-nav">Signed in</header><main>` + cards.String() + `</main></body></html>`
	}
	html := linkedInWorkerHTML(linkedInExpectedID(raw), "Acme Inc.")
	html = strings.Replace(html, "<h1>Coordinator at Acme Inc.</h1>", "<h1>Coordinator</h1>", 1)
	html = strings.Replace(html, `<label for="notice">How soon can you leave?</label><input id="notice" required>`, "", 1)
	html = strings.Replace(html, `localStorage.setItem('lastNotice',document.getElementById('notice').value);`, "", 1)
	return strings.Replace(html, "</main>", `<section class="jobs-description-content__text">`+strings.Repeat("Build reliable software and maintain production systems. ", 8)+`</section></main>`, 1)
}

func TestRunBrowserRecoveryContinuesKeywordAfterConfirmedSubmission(t *testing.T) {
	for _, mode := range []domain.ApplyEngineMode{domain.ApplyEngineLegacy, domain.ApplyEngineAdaptive} {
		for _, platform := range []domain.Platform{domain.PlatformLinkedIn, domain.PlatformSeek} {
			t.Run(string(mode)+"/"+string(platform), func(t *testing.T) {
				// Each engine/board pair owns its database and dedicated browsers.
				t.Parallel()
				database := openMappingDB(t)
				settings := config.NewStore(database)
				require.NoError(t, settings.Set(domain.SystemUserID, keyApplyEngineConfig, domain.ApplyEngineConfig{Mode: mode}))
				dispatch := reconnectSeekFixture
				if platform == domain.PlatformLinkedIn {
					dispatch = reconnectLinkedInFixture
				}
				br := reconnectFixtureBrowser(t, dispatch)
				var replacement *rod.Browser
				req := searchFixtureRequest(string(platform))
				page := navigateAndWait(t, br, req.ExpectedURL)
				reader := jobpage.NewReader(jobpage.NewSQLStore(database), func(context.Context) (jobpage.Config, error) {
					return jobpage.Config{Recovery: jobpage.ModeOff, Reuse: jobpage.ModeOff, Limits: jobpage.DefaultLimits()}, nil
				}, nil)
				completed := 0
				b := New(Config{DB: database, UserID: "reconnect-worker", AutomationRunID: "single-reconnect-run", Platform: platform, EngineStore: settings, EngineMode: mode, Profile: basicProfile(), Scorer: reconnectScorer{}, JobPageReader: reader, OnApplied: func() {
					completed++
					if completed == 1 {
						require.NoError(t, br.Close())
					}
				}})
				b.cfg.Settings.MaxJobsPerKeyword = 2
				b.cfg.Settings.HumanBehavior = domain.HumanBehaviorConfig{PauseBetweenJobsMin: 1, PauseBetweenJobsMax: 1, InteractionPauseMin: 0.01, InteractionPauseMax: 0.02}
				defer b.installRunBrowser(&br, &page)()
				b.runBrowser.reopen = func(context.Context) (*rod.Browser, *rod.Page, error) {
					replacement = reconnectFixtureBrowser(t, dispatch)
					return replacement, navigateAndWait(t, replacement, req.ExpectedURL), nil
				}
				var applied int
				if platform == domain.PlatformLinkedIn {
					applied = b.processKeyword(t.Context(), br, page, "Engineer", 2, domain.SearchTarget{Location: "Adelaide"})
				} else {
					applied = b.processSeekKeyword(t.Context(), br, page, "Engineer", 2, "Adelaide", domain.SearchTarget{Location: "Adelaide"})
				}
				require.Equal(t, 2, applied)
				require.Equal(t, 2, completed)
				require.True(t, b.runBrowser.used)
				require.Same(t, replacement, br, "the owning run must adopt the new browser, not retain the dead connection")
				var confirmed int
				require.NoError(t, database.QueryRow("SELECT count(*) FROM apply_attempts WHERE user_id=? AND outcome='submitted_confirmed' AND engine=?", b.cfg.UserID, mode).Scan(&confirmed))
				require.Equal(t, 2, confirmed)
				var skipped int
				require.NoError(t, database.QueryRow("SELECT count(*) FROM jobs_skipped WHERE user_id=?", b.cfg.UserID).Scan(&skipped))
				require.Zero(t, skipped, "a dead transport cannot blacklist the unread next listing")
			})
		}
	}
}

func TestRunBrowserRecoveryCannotCrossPendingSubmitIntent(t *testing.T) {
	database := openMappingDB(t)
	br, page := rod.New(), &rod.Page{}
	b := New(Config{DB: database, UserID: "reconnect-worker", AutomationRunID: "guarded-run"})
	defer b.installRunBrowser(&br, &page)()
	_, err := database.Exec("INSERT INTO apply_attempts(id,user_id,platform,stage,outcome) VALUES('intent','reconnect-worker','seek','submit_dispatch','in_progress')")
	require.NoError(t, err)
	b.runBrowser.reopen = func(context.Context) (*rod.Browser, *rod.Page, error) {
		t.Fatal("uncertain Submit must not reopen or replay the application")
		return nil, nil, nil
	}
	_, _, err = b.recoverRunBrowser(t.Context())
	require.ErrorIs(t, err, errLinkedInSubmissionUnknown)
}

func TestRunBrowserRecoveryRetriesCurrentSearch(t *testing.T) {
	for _, platform := range []domain.Platform{domain.PlatformLinkedIn, domain.PlatformSeek} {
		t.Run(string(platform), func(t *testing.T) {
			dispatch := reconnectSeekFixture
			if platform == domain.PlatformLinkedIn {
				dispatch = reconnectLinkedInFixture
			}
			br := reconnectFixtureBrowser(t, dispatch)
			req := searchFixtureRequest(string(platform))
			page := navigateAndWait(t, br, req.ExpectedURL)
			b := New(Config{Platform: platform})
			b.cfg.Settings.MaxJobsPerKeyword = 2
			defer b.installRunBrowser(&br, &page)()
			calls := 0
			b.runBrowser.reopen = func(context.Context) (*rod.Browser, *rod.Page, error) {
				calls++
				replacement := reconnectFixtureBrowser(t, dispatch)
				return replacement, navigateAndWait(t, replacement, req.ExpectedURL), nil
			}
			require.NoError(t, br.Close())
			require.Eventually(t, func() bool {
				_, err := br.Timeout(time.Second).Version()
				return browserTransportLost(err)
			}, 5*time.Second, 10*time.Millisecond, "the search starts after the transport has disconnected")
			var applied int
			if platform == domain.PlatformLinkedIn {
				applied = b.processKeyword(t.Context(), br, page, "Engineer", 0, domain.SearchTarget{Location: "Adelaide"})
			} else {
				applied = b.processSeekKeyword(t.Context(), br, page, "Engineer", 0, "Adelaide", domain.SearchTarget{Location: "Adelaide"})
			}
			require.Equal(t, 1, calls)
			require.Zero(t, applied)
			require.NotEqual(t, domain.BotStateError, b.State())
			require.Equal(t, 2, b.cfg.Settings.MaxJobsPerKeyword)
		})
	}
}

func TestBrowserTransportLostRequiresTransportEvidence(t *testing.T) {
	for _, err := range []error{io.EOF, io.ErrClosedPipe, net.ErrClosed, fmt.Errorf("wrapped: %w", net.ErrClosed), errors.New("write tcp: use of closed network connection"), errors.New("websocket: close 1006"), errors.New("broken pipe")} {
		require.True(t, browserTransportLost(err), "%v", err)
	}
	for _, err := range []error{nil, context.Canceled, context.DeadlineExceeded, errors.New("Inspected target navigated or closed"), errors.New("identity_unverified"), errors.New("not authenticated")} {
		require.False(t, browserTransportLost(err), "%v", err)
	}
}

func TestRunBrowserRecoveryAllowanceAndCancellation(t *testing.T) {
	br, page := rod.New(), &rod.Page{}
	b := New(Config{})
	b.cfg.Settings.Browser.RemoteDebugPort = 1 // Do not close the fake externally owned browser.
	cleanup := b.installRunBrowser(&br, &page)
	defer cleanup()
	replacement, replacementPage := rod.New(), &rod.Page{}
	calls := 0
	b.runBrowser.reopen = func(context.Context) (*rod.Browser, *rod.Page, error) {
		calls++
		return replacement, replacementPage, nil
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	_, _, err := b.recoverRunBrowser(cancelled)
	require.ErrorIs(t, err, context.Canceled)
	require.Zero(t, calls)
	require.False(t, b.runBrowser.used)
	_, _, err = b.recoverRunBrowser(t.Context())
	require.NoError(t, err)
	require.Same(t, replacement, br)
	require.Same(t, replacementPage, page)
	_, _, err = b.recoverRunBrowser(t.Context())
	require.Error(t, err)
	require.Equal(t, 1, calls)
	cleanup()
	fallback, fallbackPage := rod.New(), &rod.Page{}
	actual, actualPage := b.currentRunBrowser(fallback, fallbackPage)
	require.Same(t, fallback, actual)
	require.Same(t, fallbackPage, actualPage)
}

func TestRunBrowserRecoveryCannotCrossUncertainSubmitOrFailedProbe(t *testing.T) {
	for _, probeFailed := range []bool{false, true} {
		t.Run(fmt.Sprint(probeFailed), func(t *testing.T) {
			database := openMappingDB(t)
			br, page := rod.New(), &rod.Page{}
			b := New(Config{DB: database, UserID: "guarded-user"})
			defer b.installRunBrowser(&br, &page)()
			if probeFailed {
				require.NoError(t, database.Close())
			} else {
				_, err := database.Exec("INSERT INTO apply_attempts(id,user_id,platform,stage,outcome) VALUES('unknown','guarded-user','seek','confirmation','submission_unknown')")
				require.NoError(t, err)
			}
			b.runBrowser.reopen = func(context.Context) (*rod.Browser, *rod.Page, error) {
				t.Fatal("cannot reconnect when Submit safety is unverified")
				return nil, nil, nil
			}
			_, _, err := b.recoverRunBrowser(t.Context())
			require.ErrorIs(t, err, errLinkedInSubmissionUnknown)
		})
	}
}
