package bot

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/applicationinput"
	"github.com/user/jobifai/internal/config"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/llm"
)

type headingAnswerStore struct {
	answerRecorderStub
	rules []domain.ConfirmedApplicationAnswer
}

func (s *headingAnswerStore) LoadConfirmedAnswers(context.Context, string) ([]domain.ConfirmedApplicationAnswer, error) {
	return s.rules, nil
}

func TestPermissionReuseNativeHeading(t *testing.T) {
	for _, workflow := range []string{"AutomationBot_LinkedIn", "AIApply_SEEK"} {
		ai := workflow == "AIApply_SEEK"
		for _, mode := range []string{"missing", "allowed", "broader"} {
			t.Run(workflow+"/"+mode, func(t *testing.T) {
				q := "Do you consent to a background check?"
				r := &headingAnswerStore{}
				if mode != "missing" {
					r.rules = []domain.ConfirmedApplicationAnswer{{
						ID: "rule", Revision: 1, Status: "active", Scope: domain.AnswerReuseScope{Level: "equivalent"},
						Original: domain.ConfirmedAnswerOriginal{Question: q, Answer: "Yes", Employer: "Other",
							Field: &domain.ApplicationAnswerField{Version: 1, Type: "radio", Options: []string{"Yes", "No"}}},
						Meaning: domain.AnswerMeaning{Kind: "verification_consent", PolicyVersion: 1, Methods: []string{"background_check"}, Decision: "allow",
							Statement: "Question: " + q + "\nConfirmed answer: Yes"},
					}}
				}
				if mode == "broader" {
					q = "Do you consent to a background check and facial biometric verification?"
				}
				complete, val, coord, err := runHeadingFixture(t, ai, q, r)
				if mode == "allowed" {
					require.NoError(t, err)
					require.True(t, complete)
					require.Equal(t, "Yes", val)
					require.Empty(t, coord.calls)
				} else {
					require.False(t, complete)
					require.Empty(t, val)
					require.Len(t, coord.calls, 1)
					require.True(t, coord.calls[0].Live)
					require.Len(t, coord.calls[0].Items, 1)
					item := coord.calls[0].Items[0]
					method := domain.PermissionMethod(item.Question, item.Field)
					if mode == "missing" {
						require.Equal(t, "background_check", method)
					} else {
						require.Empty(t, method)
					}
				}
			})
		}
	}
}

func runHeadingFixture(t *testing.T, ai bool, q string, r *headingAnswerStore) (bool, string, *fakeInputCoordinator, error) {
	t.Helper()
	coord := &fakeInputCoordinator{result: applicationinput.WaitResult{Outcome: applicationinput.Deferred, RequestIDs: []string{"ask"}}}
	br := workerFixtureBrowser(t, func(raw string) string {
		h := strings.Replace(linkedInWorkerHTML(linkedInExpectedID(raw), "Acme Inc."), "Coordinator at Acme Inc.", "Coordinator", 1)
		if ai {
			h = seekWorkerHTML(raw)
			if !strings.Contains(raw, "/apply") {
				h = strings.Replace(h, "<body>", "<body><main data-job-id='82345680'>", 1)
				h = strings.Replace(h, "</body>", "<section data-automation='jobAdDetails'>"+strings.Repeat("Coordinate reliable services and maintain production applications. ", 10)+"</section></main></body>", 1)
			}
		}
		return strings.Replace(h, `How soon can you leave?</label><input id="notice" required>`, q+`</label><select id="notice" required><option value="">Select</option><option>No</option><option>Yes</option></select>`, 1)
	})
	var complete bool
	var err error
	url := "https://www.linkedin.com/jobs/view/12345678/"
	if ai {
		url = "https://au.seek.com/job/82345680"
		m := pageHookManager(t, pageHookDB(t))
		m.scorer = &capturingScorer{}
		m.userTypeChecker = func(string) (bool, bool) { return true, false }
		m.EnableDryRun()
		m.SetApplicationAnswers(r)
		m.SetApplicationInput(coord)
		m.seekBrowsers[pageTestUser] = br
		store := config.NewStore(m.db)
		require.NoError(t, store.Set(pageTestUser, "resume_profile", basicProfile()))
		res, e := m.ApplyFromURL(t.Context(), pageTestUser, url, "", false)
		err = e
		complete = res.DryRun && e == nil
	} else {
		prof := basicProfile()
		prof.ConfirmedAnswers = r.rules
		b := New(Config{DryRun: true, DB: openMappingDB(t), UserID: "fixture", Platform: domain.PlatformLinkedIn, Profile: prof, RequireReview: true, InputCoordinator: coord, ApplicationAnswers: r})
		job := linkedInJob{ID: "12345678", URL: url, Title: "Coordinator", Company: "Acme Inc."}
		lazy := &lazyDocGen{b: b, ctx: t.Context(), job: job}
		require.False(t, b.submitEasyApply(t.Context(), br, job, lazy, 8, "fixture", nil, llm.UsageSnapshot{}))
		complete = lazy.prepareScanComplete
	}
	p := navigateAndWait(t, br, url)
	val := p.MustEval("()=>localStorage.getItem('lastNotice')||''").String()
	require.Zero(t, p.MustEval("()=>Number(localStorage.getItem('submits'))").Int())
	return complete, val, coord, err
}

func TestPermissionHeadingRequiresNativeSource(t *testing.T) {
	br := workerFixtureBrowser(t, func(string) string {
		return `<html><body><form data-testid="quick-apply-form"><h1>Your details</h1><div id="controls" data-test-form-element><label for="q">Do you agree to our privacy policy?</label><small>` + domain.RecruitmentTerms + `</small><select required id="q"><option value="">Choose</option><option>Yes</option><option>No</option></select></div></form></body></html>`
	})
	page := navigateAndWait(t, br, "https://au.seek.com/job/82345680/apply")
	b := newTestBot(t)
	scan := func() SnapField {
		fields, _, err := b.scanAdaptiveStep(t.Context(), page)
		require.NoError(t, err)
		snap := captureStepSnapshot(fields, nil, "seek", 0, "Application")
		require.Len(t, snap.Fields, 1)
		return snap.Fields[0]
	}
	snap := StepSnapshot{Platform: "seek"}
	original := scan()
	require.Equal(t, "Your details", original.Group)
	require.Equal(t, domain.PrivacyMethod, permissionMethod(permissionContext(snap, original)))
	require.NoError(t, checkPermissionControl(t.Context(), page, original))
	for _, wrapper := range []string{
		`<fieldset><legend>Your details</legend></fieldset>`,
		`<div role="group" aria-labelledby="title"><span id="title">Your details</span></div>`,
		`<section><h2>Your details</h2></section>`,
	} {
		page.MustEval(`html=>{const c=document.querySelector('#controls'); c.parentNode.insertAdjacentHTML('beforeend',html); c.parentNode.lastElementChild.append(c)}`, wrapper)
		changed := scan()
		require.Equal(t, original.Group, changed.Group)
		require.Empty(t, permissionMethod(permissionContext(snap, changed)))
		require.Error(t, checkPermissionControl(t.Context(), page, original))
		page.MustEval(`()=>{const c=document.querySelector('#controls');c.parentNode.replaceWith(c)}`)
	}
}

func TestPermissionHeadingEmployerAndTerms(t *testing.T) {
	snap := StepSnapshot{Platform: "linkedin", EmployerKey: "Acme Inc."}
	f := SnapField{Group: "Apply to Acme Inc.", Label: "Do you consent to a background check?", Type: "radio", Options: []string{"Yes", "No"}}
	require.Equal(t, f, permissionContext(snap, f))
	f.BrowserField = &formField{Group: f.Group, ApplicationHeading: "linkedin"}
	require.Equal(t, "background_check", permissionMethod(permissionContext(snap, f)))
	for _, other := range []StepSnapshot{{Platform: "linkedin"}, {Platform: "linkedin", EmployerKey: "Acme"}, {Platform: "seek", EmployerKey: snap.EmployerKey}} {
		require.Equal(t, f, permissionContext(other, f))
	}
	f.HelpText = "Includes facial biometric verification"
	require.Equal(t, f, permissionContext(snap, f))
	f.HelpText = ""
	f.Label = "Are you available immediately?"
	require.Equal(t, f, permissionContext(snap, f))
}
