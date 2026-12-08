package bot

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/config"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/llm"
)

func TestWorkerBrowser_ValidationFeedbackRepairsWithinOneAttempt(t *testing.T) {
	for _, repeated := range []bool{false, true} {
		t.Run(map[bool]string{false: "corrected format", true: "repeated rejected answer"}[repeated], func(t *testing.T) {
			db := openMappingDB(t)
			settings := config.NewStore(db)
			require.NoError(t, settings.Set(domain.SystemUserID, keyApplyEngineConfig, domain.ApplyEngineConfig{Mode: domain.ApplyEngineAdaptive}))
			profile := basicProfile()
			profile.ApplicationDefaults.SalaryRange = nil
			profile.ApplicationDefaults.SalaryExpectation = "AUD 160000"
			value := "160000"
			if repeated {
				value = "AUD 160000"
			}
			proposal, _ := json.Marshal([]LLMFieldProposal{{Ref: "f0", Action: "fill", IntentType: FieldIntentLLM, Value: value, Evidence: []ProfileEvidence{{Path: "/application_defaults/salary_expectation", Quote: "AUD 160000"}}}})
			server := newGroundedCountingServer(t, func(body []byte) string {
				require.Contains(t, string(body), "Invalid input")
				require.Contains(t, string(body), "AUD 160000")
				return string(proposal)
			})
			b := New(Config{DB: db, UserID: "validation-worker", Platform: domain.PlatformLinkedIn, Profile: profile, EngineStore: settings, AdaptiveMapping: &DBMappingStore{DB: db, UserID: "validation-worker"}, AdaptiveLLM: NewLLMFormInterpreter(server.newClient(t))})
			markup := `<html><body><main data-job-id="12345678"><h1>Engineer</h1><a aria-label="Company, Acme.">Acme</a><button id="cta">Easy Apply</button></main><script>document.getElementById('cta').onclick=()=>{const modal=document.createElement('div');modal.className='jobs-easy-apply-modal';modal.setAttribute('role','dialog');modal.innerHTML='<h2>Apply to Acme</h2><progress value="1" max="2"></progress><label for="salary">Salary expectation</label><input id="salary" aria-describedby="salary-info" required><div id="salary-info"><p id="error"></p><p aria-live="polite">0/20</p></div><button id="next" data-live-test-easy-apply-next-button>Next</button>';document.body.append(modal);const input=document.getElementById('salary'),error=document.getElementById('error'),next=document.getElementById('next');input.oninput=()=>error.textContent='';window.nexts=0;next.onclick=()=>{window.nexts++;if(input.value!=='160000'){error.textContent='Invalid input';return;}localStorage.setItem('salary',input.value);modal.querySelector('progress').value=2;input.remove();next.removeAttribute('data-live-test-easy-apply-next-button');next.setAttribute('data-live-test-easy-apply-submit-button','');next.textContent='Submit application';next.onclick=()=>{localStorage.setItem('submits',String(Number(localStorage.getItem('submits')||0)+1));modal.textContent='Your application was sent to Acme';};};};</script></body></html>`
			br := workerFixtureBrowser(t, func(string) string { return markup })
			job := linkedInJob{ID: "12345678", URL: "https://www.linkedin.com/jobs/view/12345678/", Title: "Engineer", Company: "Acme"}
			lazy := &lazyDocGen{b: b, ctx: t.Context(), job: job}
			applied := b.submitEasyApply(t.Context(), br, job, lazy, 8, "fixture", nil, llm.UsageSnapshot{})
			require.Equal(t, !repeated, applied)
			require.Equal(t, int32(2), server.requests.Load())
			var attempts int
			require.NoError(t, db.QueryRow("SELECT count(*) FROM apply_attempts WHERE user_id=?", b.cfg.UserID).Scan(&attempts))
			require.Equal(t, 1, attempts)
			var outcome string
			require.NoError(t, db.QueryRow("SELECT outcome FROM apply_attempts WHERE user_id=?", b.cfg.UserID).Scan(&outcome))
			if repeated {
				require.Equal(t, "blocked", outcome)
			} else {
				require.Equal(t, "submitted_confirmed", outcome)
			}
			probe := navigateAndWait(t, br, job.URL)
			counts, err := probe.Eval(`()=>({salary:localStorage.getItem('salary'),submits:Number(localStorage.getItem('submits')||0)})`)
			require.NoError(t, err)
			if repeated {
				require.Zero(t, counts.Value.Get("submits").Int())
			} else {
				require.Equal(t, "160000", counts.Value.Get("salary").String())
				require.Equal(t, 1, counts.Value.Get("submits").Int())
			}
		})
	}
}

func TestValidationFeedbackCannotShareUnfailedConcurrentProposal(t *testing.T) {
	profile := basicProfile()
	profile.ApplicationDefaults.SalaryRange = nil
	profile.ApplicationDefaults.SalaryExpectation = "AUD 160000"
	snap := makeSnap(textField("f0", "Salary expectation"))
	coordinator := &FormLearningCoordinator{}
	entered := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	go func() {
		_, err := coordinator.Interpret(ctx, "validation-owner", profile, snap, []string{"f0"}, func(ctx context.Context, _ *domain.ResumeProfile, _ StepSnapshot, _ []string) ([]LLMFieldProposal, error) {
			close(entered)
			select {
			case <-release:
				return []LLMFieldProposal{{Ref: "f0", Action: "fill", IntentType: FieldIntentProfile, BindingKey: "application_defaults.salary_expectation"}}, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		})
		done <- err
	}()
	<-entered
	proposal, _ := json.Marshal([]LLMFieldProposal{{Ref: "f0", Action: "fill", IntentType: FieldIntentLLM, Value: "160000", Evidence: []ProfileEvidence{{Path: "/application_defaults/salary_expectation", Quote: "AUD 160000"}}}})
	server := newGroundedCountingServer(t, func([]byte) string { return string(proposal) })
	adapter := NewLLMFormInterpreter(server.newClient(t))
	adapter.learning = coordinator
	adapter.scope = "validation-owner"
	snap.Fields = append([]SnapField(nil), snap.Fields...)
	snap.Fields[0].ValidationErr = "Invalid input"
	snap.Fields[0].rejectedValue = "AUD 160000"
	corrected, err := adapter.InterpretFields(ctx, profile, snap, []string{"f0"})
	close(release)
	require.NoError(t, err)
	require.Len(t, corrected, 1)
	require.Equal(t, "160000", corrected[0].Value)
	require.NoError(t, <-done)
	require.Equal(t, int32(2), server.requests.Load())
}

func TestValidationFeedbackKeepsCounterAndCandidateValuesOutOfSnapshot(t *testing.T) {
	page := rodTestPage(t, `<form data-testid="quick-apply-form"><label for="salary">Salary expectation</label><input id="salary" value="PRIVATE ANSWER" aria-describedby="info"><div id="info"><p>Invalid input PRIVATE ANSWER</p><p aria-live="polite"><span>19/20</span></p></div></form>`)
	fields := evalScanFieldsOpts(t, page, map[string]interface{}{"includeAnsweredFields": true})
	require.Len(t, fields, 1)
	require.Equal(t, "Invalid input [value]", fields[0].ValidationErr)
	fields[0].rejectedValue = "PRIVATE ANSWER"
	snap := captureStepSnapshot(fields, nil, "linkedin", 0, "")
	raw, err := json.Marshal(snap)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "PRIVATE ANSWER")
	require.NotContains(t, string(raw), "19/20")
	before := snap.Fields[0]
	before.ValidationErr = ""
	require.Equal(t, before.FieldSignature("linkedin"), snap.Fields[0].FieldSignature("linkedin"), "validation state cannot change control identity")
	_, err = page.Eval(`()=>document.getElementById('info').insertAdjacentHTML('afterend','<div id="info"><p>Invalid input</p></div>')`)
	require.NoError(t, err)
	fields = evalScanFieldsOpts(t, page, map[string]interface{}{"includeAnsweredFields": true})
	require.Empty(t, fields[0].ValidationErr, "duplicate message IDs cannot establish owned feedback")
	require.False(t, strings.Contains(string(raw), "rejectedValue"))
}

func TestValidationFeedbackDoesNotTreatOrdinaryHelpAsRejection(t *testing.T) {
	page := rodTestPage(t, `<form data-testid="quick-apply-form"><label for="name">First name</label><input id="name" aria-describedby="help"><p id="help">Please enter your first name</p></form>`)
	fields := evalScanFields(t, page)
	require.Len(t, fields, 1)
	require.Empty(t, fields[0].ValidationErr)
	_, err := page.Eval(`()=>{document.getElementById('name').setAttribute('aria-invalid','true');document.getElementById('help').innerHTML='<span>Please enter a valid name</span>';}`)
	require.NoError(t, err)
	fields = evalScanFields(t, page)
	require.Equal(t, "Please enter a valid name", fields[0].ValidationErr)
}
