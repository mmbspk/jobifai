package bot

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/recovery"
)

func TestReviewLocalTimeoutDoesNotStopAnActiveSearch(t *testing.T) {
	b := New(Config{})
	for _, err := range []error{context.DeadlineExceeded, context.Canceled, fmt.Errorf("local wait: %w", context.DeadlineExceeded)} {
		require.False(t, searchGlobalHold(t.Context(), err))
		require.NoError(t, b.logSearchBoundary(t.Context(), "seek", 1, err), "already verified jobs remain usable after a local wait expires")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.True(t, searchGlobalHold(ctx, context.Canceled))
	require.Error(t, b.logSearchBoundary(ctx, "linkedin", 1, context.Canceled))
	for _, code := range []recovery.Code{recovery.AuthRequired, recovery.InvalidScope, recovery.PersistenceFailed, recovery.BudgetExceeded, recovery.SubmissionUnknown} {
		require.True(t, searchGlobalHold(t.Context(), recovery.Fail(code, context.DeadlineExceeded)))
	}
}

func TestReviewUnsupportedNativeCaptionsAreScopedButDriftStillStops(t *testing.T) {
	for _, reason := range []string{"native_criteria_not_observed", "native_criteria_opener_missing", "native_location_initial_opener_missing", "native_filter_option_missing"} {
		require.False(t, searchGlobalHold(t.Context(), searchScopeMismatch(reason, "", nil)))
	}
	for _, reason := range []string{"declared_location_mismatch", "native_criteria_scope_changed", "ambiguous_native_criteria", "native_filter_url_unverified"} {
		require.True(t, searchGlobalHold(t.Context(), searchScopeMismatch(reason, "", nil)))
	}
}

func TestReviewKnownLegacyFormPreservesPrefillsWithoutStructuralRecovery(t *testing.T) {
	markup := `<main data-job-id=72345678><h1>Engineer</h1><div class=job-details-jobs-unified-top-card__company-name>Acme</div><button>Easy Apply</button></main><section class=jobs-easy-apply-modal><h2>Apply to Acme</h2><label for=name>First name</label><input id=name><label for=email>Email address</label><div role=textbox aria-label="Email address"><input id=email type=email value=site@example.test></div><fieldset><legend>Current answer</legend><label role=radio><input name=answer type=radio value=yes checked required>Yes</label><label role=radio><input name=answer type=radio value=no required>No</label></fieldset>` + strings.Repeat(`<p>Decorative status text</p>`, 300) + `</section><script>window.prefillWrites=0;document.getElementById('email').addEventListener('input',()=>window.prefillWrites++);document.querySelectorAll('[name=answer]').forEach(el=>el.addEventListener('change',()=>window.prefillWrites++));</script>`
	br := workerFixtureBrowser(t, func(string) string { return markup })
	page := navigateAndWait(t, br, "https://www.linkedin.com/jobs/view/72345678")
	model := &formStructureFixtureModel{reject: true}
	profile := basicProfile()
	b := New(Config{Platform: domain.PlatformLinkedIn, Profile: profile, ApplicationAnswers: &answerRecorderStub{}, RecoveryModel: model, RecoveryStore: &recovery.MemoryStore{}})
	job := linkedInJob{ID: "72345678", URL: "https://www.linkedin.com/jobs/view/72345678", Title: "Engineer", Company: "Acme"}
	lazy := &lazyDocGen{b: b, ctx: t.Context(), job: job}
	filled, has, err := b.fillFormStepOnce(t.Context(), page, lazy)
	require.NoError(t, err)
	require.True(t, filled)
	require.True(t, has)
	require.Zero(t, model.calls.Load())
	state, err := page.Eval(`()=>({name:document.getElementById('name').value,email:document.getElementById('email').value,answer:document.querySelector('[name=answer]:checked').value,writes:window.prefillWrites})`)
	require.NoError(t, err)
	require.Equal(t, "Fatima", state.Value.Get("name").String())
	require.Equal(t, "site@example.test", state.Value.Get("email").String())
	require.Equal(t, "yes", state.Value.Get("answer").String())
	require.Zero(t, state.Value.Get("writes").Int())
}

func TestReviewOptionalRecoveryFailureKeepsKnownPathButRequiredAndAuthHold(t *testing.T) {
	for _, kind := range []string{"optional", "optional provider", "optional deadline", "required", "required caption", "auth"} {
		t.Run(kind, func(t *testing.T) {
			required := ""
			if kind == "required" {
				required = ` aria-required=true`
			}
			unknown := `<label id=caption>Summary</label><div role=textbox contenteditable=true aria-labelledby=caption style="min-height:30px"` + required + `></div>`
			if kind == "required caption" {
				unknown = strings.Replace(unknown, "Summary</label>", "Summary*</label>", 1)
			}
			if kind == "auth" {
				unknown = `<input type=password aria-label=Password>`
			}
			markup := `<main data-job-id=72345678><h1>Engineer</h1><div class=job-details-jobs-unified-top-card__company-name>Acme</div><button>Easy Apply</button></main><section class=jobs-easy-apply-modal><h2>Apply to Acme</h2><label for=name>First name</label><input id=name>` + unknown + `</section>`
			br := workerFixtureBrowser(t, func(string) string { return markup })
			page := navigateAndWait(t, br, "https://www.linkedin.com/jobs/view/72345678")
			model := &formStructureFixtureModel{reject: true}
			if kind == "optional provider" {
				model.failure = recovery.Fail(recovery.ProviderFailed, nil)
			}
			if kind == "optional deadline" {
				model.failure = context.DeadlineExceeded
			}
			b := New(Config{UserID: "review-fixture", Platform: domain.PlatformLinkedIn, Profile: basicProfile(), ApplicationAnswers: &answerRecorderStub{}, RecoveryModel: model, RecoveryStore: &recovery.MemoryStore{}})
			lazy := &lazyDocGen{b: b, job: linkedInJob{ID: "72345678", URL: "https://www.linkedin.com/jobs/view/72345678", Title: "Engineer", Company: "Acme"}}
			_, _, err := b.fillFormStepOnce(t.Context(), page, lazy)
			value, probeErr := page.Eval(`()=>document.getElementById('name').value`)
			require.NoError(t, probeErr)
			if strings.HasPrefix(kind, "optional") {
				require.NoError(t, err)
				require.Equal(t, "Fatima", value.Value.String())
				require.Positive(t, model.calls.Load())
			} else {
				require.Error(t, err)
				require.Empty(t, value.Value.String())
			}
		})
	}
}

func TestReviewStandaloneDialogRequiresIndependentListingOwnership(t *testing.T) {
	for _, kind := range []string{"owned", "no subject", "foreign subject", "wrong employer", "off host"} {
		t.Run(kind, func(t *testing.T) {
			subject := ` data-job-id=72345678`
			heading := "Apply to Acme"
			if kind == "no subject" {
				subject = ""
			}
			if kind == "foreign subject" {
				subject = ` data-job-id=72345679`
			}
			if kind == "wrong employer" {
				heading = "Apply to Other Employer"
			}
			markup := `<main data-job-id=72345678><h1>Engineer</h1><div class=job-details-jobs-unified-top-card__company-name>Acme</div><button>Easy Apply</button></main><section role=dialog` + subject + `><h2>` + heading + `</h2><label for=name>First name</label><input id=name></section>`
			br := workerFixtureBrowser(t, func(string) string { return markup })
			url := "https://www.linkedin.com/jobs/view/72345678"
			if kind == "off host" {
				url = "https://foreign.example/jobs/view/72345678"
			}
			page := navigateAndWait(t, br, url)
			fields := evalScanFields(t, page)
			if kind == "owned" {
				require.Len(t, fields, 1)
			} else {
				require.Empty(t, fields)
			}
		})
	}
}

func TestReviewLaunchUsesVerifiedCurrentHeadingRatherThanStoredAbbreviation(t *testing.T) {
	markup := `<main data-job-id=72345678><h1>Engineer at Acme</h1><div class=job-details-jobs-unified-top-card__company-name>Acme</div><button id=cta>Easy Apply</button></main><script>document.getElementById('cta').onclick=()=>document.body.insertAdjacentHTML('beforeend','<section role=dialog><h2>Apply to Acme</h2><label for=name>First name</label><input id=name></section>');</script>`
	br := workerFixtureBrowser(t, func(string) string { return markup })
	page := navigateAndWait(t, br, "https://www.linkedin.com/jobs/view/72345678")
	job := linkedInJob{ID: "72345678", URL: "https://www.linkedin.com/jobs/view/72345678", Title: "Engineer", Company: "Acme"}
	r, err := resolveLinkedInJob(page, job.ID, true, job)
	require.NoError(t, err)
	require.True(t, r.IdentityVerified)
	require.Len(t, evalScanFields(t, page), 1, "a verified current native title can bind its newly launched generic dialog")
}

func TestReviewSubmitDoesNotRepeatHeavyRecoveryGuardAfterIntent(t *testing.T) {
	markup := `<main data-job-id=72345678><h1>Engineer</h1><div class=job-details-jobs-unified-top-card__company-name>Acme</div><button>Easy Apply</button></main><section class=jobs-easy-apply-modal><h2>Apply to Acme</h2><button onclick="window.submits=(window.submits||0)+1">Submit application</button></section>`
	br := workerFixtureBrowser(t, func(string) string { return markup })
	page := navigateAndWait(t, br, "https://www.linkedin.com/jobs/view/72345678")
	job := linkedInJob{ID: "72345678", URL: "https://www.linkedin.com/jobs/view/72345678", Title: "Engineer", Company: "Acme"}
	b := New(Config{Platform: domain.PlatformLinkedIn, Profile: basicProfile()})
	lazy := &lazyDocGen{b: b, job: job}
	persisted := false
	heavyCalls := 0
	ctx := withFormRecovery(t.Context(), job, func(context.Context) error {
		require.False(t, persisted, "a full capture must not run inside the durable submit window")
		heavyCalls++
		return nil
	})
	filler := &linkedInRodFiller{page: page, bot: b, lazy: lazy, beforeClick: checkRecoveryBrowserGuard}
	err := filler.ClickSubmitWithIntent(ctx, func() error { persisted = true; return nil })
	require.NoError(t, err)
	require.True(t, persisted)
	require.Equal(t, 2, heavyCalls)
	value, err := page.Eval(`()=>window.submits`)
	require.NoError(t, err)
	require.Equal(t, 1, value.Value.Int())
}

func TestReviewUnresolvedWidgetCannotReuseItsNativeProxyAsAnApplicantAnswer(t *testing.T) {
	for _, required := range []bool{false, true} {
		t.Run(fmt.Sprint(required), func(t *testing.T) {
			constraint := ""
			if required {
				constraint = " required"
			}
			markup := `<main data-job-id=72345678><h1>Engineer</h1><div class=job-details-jobs-unified-top-card__company-name>Acme</div><button>Easy Apply</button></main><section class=jobs-easy-apply-modal><h2>Apply to Acme</h2><label for=name>First name</label><input id=name><div role=textbox aria-label="Referee email"><label for=ref>Email address</label><input id=ref type=email` + constraint + `></div></section>`
			br := workerFixtureBrowser(t, func(string) string { return markup })
			page := navigateAndWait(t, br, "https://www.linkedin.com/jobs/view/72345678")
			b := New(Config{UserID: "proxy-guard", Platform: domain.PlatformLinkedIn, Profile: basicProfile(), ApplicationAnswers: &answerRecorderStub{}, RecoveryModel: &formStructureFixtureModel{reject: true}, RecoveryStore: &recovery.MemoryStore{}})
			lazy := &lazyDocGen{b: b, job: linkedInJob{ID: "72345678", URL: "https://www.linkedin.com/jobs/view/72345678", Title: "Engineer", Company: "Acme"}}
			_, _, err := b.fillFormStepOnce(t.Context(), page, lazy)
			state, probeErr := page.Eval(`()=>({name:document.getElementById('name').value,email:document.getElementById('ref').value})`)
			require.NoError(t, probeErr)
			require.Empty(t, state.Value.Get("email").String(), "a rejected referee widget cannot inherit the applicant's personal email")
			if required {
				require.Error(t, err)
				require.Empty(t, state.Value.Get("name").String())
			} else {
				require.NoError(t, err)
				require.Equal(t, "Fatima", state.Value.Get("name").String())
			}
		})
	}
}
