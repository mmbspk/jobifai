package bot

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/llm"
	"github.com/user/jobifai/internal/recovery"
)

func TestReviewPreflightEvaluationFailurePreservesKnownLegacyFill(t *testing.T) {
	for _, failure := range []string{"exception", "deadline"} {
		t.Run(failure, func(t *testing.T) {
			markup := `<main data-job-id=72345678><h1>Engineer</h1><div class=job-details-jobs-unified-top-card__company-name>Acme</div><button>Easy Apply</button></main><section class=jobs-easy-apply-modal><h2>Apply to Acme</h2><label for=name>First name</label><input id=name required><div id=probe-only role=slider style="width:30px;height:30px"></div></section>`
			br := workerFixtureBrowser(t, func(string) string { return markup })
			page := navigateAndWait(t, br, "https://www.linkedin.com/jobs/view/72345678")
			_, err := page.Eval(`(failure)=>{
 const original=window.getComputedStyle;window.probeFailures=0;
 window.getComputedStyle=function(el,...args){
  if(el.id==='probe-only'){
   window.probeFailures++;
   if(failure==='exception')throw new Error('fixture preflight unavailable');
   const until=performance.now()+4000;while(performance.now()<until){}
  }
  return original.call(window,el,...args);
 };
}`, failure)
			require.NoError(t, err)
			model := &formStructureFixtureModel{reject: true}
			b := New(Config{Platform: domain.PlatformLinkedIn, Profile: basicProfile(), ApplicationAnswers: &answerRecorderStub{}, RecoveryModel: model, RecoveryStore: &recovery.MemoryStore{}})
			lazy := &lazyDocGen{b: b, ctx: t.Context(), job: linkedInJob{ID: "72345678", URL: "https://www.linkedin.com/jobs/view/72345678", Title: "Engineer", Company: "Acme"}}
			filled, has, err := b.fillFormStepOnce(t.Context(), page, lazy)
			require.NoError(t, err)
			require.True(t, filled)
			require.True(t, has)
			require.NoError(t, t.Context().Err(), "the local probe deadline must not expire the form's context")
			require.Zero(t, model.calls.Load())
			state, err := page.Eval(`()=>({name:document.getElementById('name').value,failures:window.probeFailures})`)
			require.NoError(t, err)
			require.Equal(t, "Fatima", state.Value.Get("name").String())
			require.Equal(t, 1, state.Value.Get("failures").Int())
		})
	}
}

func TestReviewPreflightAuthBudgetAndRunCancellationRemainHolds(t *testing.T) {
	for _, kind := range []string{"auth", "budget", "canceled", "run deadline"} {
		t.Run(kind, func(t *testing.T) {
			extra := ""
			if kind == "auth" {
				extra = `<input type=password aria-label=Password>`
			} else if kind == "budget" {
				extra = strings.Repeat(`<input>`, 4097)
			}
			page := rodTestPage(t, `<form data-testid=quick-apply-form><label for=name>First name</label><input id=name>`+extra+`</form>`)
			b := New(Config{RecoveryStore: &recovery.MemoryStore{}})
			ctx := t.Context()
			if kind == "canceled" {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			} else if kind == "run deadline" {
				var cancel context.CancelFunc
				ctx, cancel = context.WithDeadline(ctx, time.Now().Add(-time.Second))
				defer cancel()
			}
			_, err := b.recoverCurrentForm(ctx, page, []formField{{ID: "name", Type: "text", Question: "First name"}})
			require.Error(t, err)
			switch kind {
			case "auth":
				require.Equal(t, recovery.AuthRequired, recovery.ErrorCode(err))
			case "budget":
				require.Equal(t, recovery.BudgetExceeded, recovery.ErrorCode(err))
			case "canceled":
				require.ErrorIs(t, err, context.Canceled)
			case "run deadline":
				require.ErrorIs(t, err, context.DeadlineExceeded)
			}
		})
	}
}

func TestReviewLegacySearchPageLaunchFillsAndSubmitsOwnedModal(t *testing.T) {
	database := openMappingDB(t)
	b := New(Config{DB: database, UserID: "__default__", Platform: domain.PlatformLinkedIn, EngineMode: domain.ApplyEngineLegacy, Profile: basicProfile(), ApplicationAnswers: &answerRecorderStub{}, RecoveryStore: &recovery.MemoryStore{}})
	markup := `<main data-job-id=72345678><h1>Engineer</h1><a aria-label="Company, Acme.">Acme</a><button id=cta>Easy Apply</button></main><script>
 window.launches=0;window.submits=0;window.witnessAtFill=false;
 document.getElementById('cta').onclick=()=>{
  window.launches++;const modal=document.createElement('section');modal.setAttribute('role','dialog');
  modal.innerHTML='<h2>Apply to Acme</h2><label for=name>First name</label><input id=name required><button data-live-test-easy-apply-submit-button>Submit application</button>';
  document.body.appendChild(modal);
  document.getElementById('name').oninput=()=>{const state=window.__jobifaiLinkedInApplyOwnership;window.witnessAtFill=!!(state&&state.clicked&&state.scope===modal);};
  modal.querySelector('button').onclick=e=>{window.submits++;window.trustedSubmit=e.isTrusted;modal.setAttribute('data-job-id','72345678');modal.textContent='Your application was sent to Acme';};
 };
</script>`
	br := workerFixtureBrowser(t, func(string) string { return markup })
	page := navigateAndWait(t, br, "https://www.linkedin.com/jobs/search/?keywords=Engineer&currentJobId=72345678")
	job := linkedInJob{ID: "72345678", URL: "https://www.linkedin.com/jobs/view/72345678/", Title: "Engineer", Company: "Acme"}
	lazy := &lazyDocGen{b: b, ctx: t.Context(), job: job}
	require.True(t, b.submitEasyApplyOnPage(t.Context(), br, page, job, lazy, 8, "fixture", nil, llm.UsageSnapshot{}))
	state, err := page.Eval(`()=>({launches:window.launches,submits:window.submits,trusted:window.trustedSubmit,witness:window.witnessAtFill,url:location.href})`)
	require.NoError(t, err)
	require.Equal(t, 1, state.Value.Get("launches").Int())
	require.Equal(t, 1, state.Value.Get("submits").Int())
	require.True(t, state.Value.Get("trusted").Bool())
	require.True(t, state.Value.Get("witness").Bool(), "the unmarked generic dialog must be registered before writing the applicant answer")
	require.Contains(t, state.Value.Get("url").String(), "/jobs/search/")
	var outcome, engine string
	require.NoError(t, database.QueryRow("SELECT outcome,engine FROM apply_attempts WHERE user_id=? AND job_id=?", b.cfg.UserID, job.ID).Scan(&outcome, &engine))
	require.Equal(t, string(OutcomeSubmittedConfirmed), outcome)
	require.Equal(t, string(domain.ApplyEngineLegacy), engine)
}

func TestReviewStandaloneSearchModalRequiresExactQueryAndListingOwnership(t *testing.T) {
	for _, kind := range []string{"owned", "missing query", "wrong query", "duplicate query", "foreign dialog", "wrong employer", "off host"} {
		t.Run(kind, func(t *testing.T) {
			query, subject, company := "?currentJobId=72345678", "72345678", "Acme"
			switch kind {
			case "missing query":
				query = ""
			case "wrong query":
				query = "?currentJobId=72345679"
			case "duplicate query":
				query += "&currentJobId=72345678"
			case "foreign dialog":
				subject = "72345679"
			case "wrong employer":
				company = "Other"
			}
			markup := fmt.Sprintf(`<main data-job-id=72345678><h1>Engineer</h1><div class=job-details-jobs-unified-top-card__company-name>Acme</div><button>Easy Apply</button></main><section role=dialog data-job-id=%s><h2>Apply to %s</h2><label for=name>First name</label><input id=name></section>`, subject, company)
			br := workerFixtureBrowser(t, func(string) string { return markup })
			url := "https://www.linkedin.com/jobs/search/" + query
			if kind == "off host" {
				url = "https://foreign.example/jobs/search/" + query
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
