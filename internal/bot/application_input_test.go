package bot

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/go-rod/rod"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/applicationanswers"
	"github.com/user/jobifai/internal/applicationinput"
	"github.com/user/jobifai/internal/config"
	"github.com/user/jobifai/internal/domain"
)

type fakeInputCoordinator struct {
	calls   []applicationinput.WaitRequest
	result  applicationinput.WaitResult
	resumed [][]string
	paused  bool
}

func (f *fakeInputCoordinator) Await(_ context.Context, req applicationinput.WaitRequest) (applicationinput.WaitResult, error) {
	f.calls = append(f.calls, req)
	return f.result, nil
}
func (f *fakeInputCoordinator) Resumed(_ context.Context, _, _ string, ids []string) error {
	f.resumed = append(f.resumed, ids)
	return nil
}
func (f *fakeInputCoordinator) AwaitIntake(context.Context, string) error { return nil }
func (f *fakeInputCoordinator) IntakePaused(string) bool                  { return f.paused }

func inputFixture(t *testing.T, coord InputCoordinator) (*Bot, *lazyDocGen, StepSnapshot, StepInterpretation) {
	t.Helper()
	b := New(Config{UserID: "candidate", Platform: domain.PlatformLinkedIn, Profile: basicProfile(), ApplicationAnswers: &answerRecorderStub{}, InputCoordinator: coord})
	lazy := &lazyDocGen{b: b, ctx: t.Context(), job: linkedInJob{ID: "job-1", Title: "Coordinator", Company: "Acme Ltd", URL: "https://www.linkedin.com/jobs/view/1/"}, attemptID: "attempt-1"}
	snap := makeSnap(
		SnapField{Ref: "f0", Type: SnapTypeRadio, Label: "Do you hold a current licence?", Options: []string{"Yes", "No"}, Required: true},
		SnapField{Ref: "f1", Type: SnapTypeText, Label: "Years using spreadsheets"},
	)
	snap.EmployerKey = "acme"
	interp := StepInterpretation{Paused: true, Fields: []FieldResolution{
		{Ref: "f0", Source: SourceReview, Action: ActionSkip, Pending: true, Reason: PendingMissingProfile},
		{Ref: "f1", Source: SourceReview, Action: ActionSkip, Reason: PendingOptional, optionalGap: true},
	}}
	return b, lazy, snap, interp
}

func TestPrepareAnswerReviewsCollectsOnlyRequiredCandidateQuestions(t *testing.T) {
	b, lazy, snap, interp := inputFixture(t, &fakeInputCoordinator{})
	_, err := b.prepareAnswerReviews(t.Context(), lazy, snap, interp, basicProfile())
	require.NoError(t, err)
	require.Len(t, lazy.inputCandidates, 1, "an optional question never becomes a request")
	c := lazy.inputCandidates[0]
	assert.Equal(t, "review", c.reviewID)
	assert.Equal(t, domain.ApplicationInputMissingInformation, c.item.Kind)
	assert.Equal(t, []string{"Yes", "No"}, c.item.Field.Options)
	assert.NotContains(t, c.item.Reason, "—")
	assert.False(t, lazy.inputTechnicalHold)

	interp.Fields = append(interp.Fields, FieldResolution{Ref: "f1", Source: SourceReview, Action: ActionSkip, Pending: true, Reason: PendingInvalidOption})
	_, err = b.prepareAnswerReviews(t.Context(), lazy, snap, interp, basicProfile())
	require.NoError(t, err)
	assert.True(t, lazy.inputTechnicalHold)
}

func TestAwaitCandidateInputNeverAsksForTechnicalProblems(t *testing.T) {
	coord := &fakeInputCoordinator{}
	b, lazy, snap, interp := inputFixture(t, coord)
	technical := errors.New("adaptive: scan step 1: read current form controls")
	resumed, err := b.awaitCandidateInput(t.Context(), nil, lazy, technical, nil)
	assert.False(t, resumed)
	assert.Equal(t, technical, err)

	_, err = b.prepareAnswerReviews(t.Context(), lazy, snap, interp, basicProfile())
	require.NoError(t, err)
	// The generic deferral sentinel without a candidate pause is not a question.
	resumed, err = b.awaitCandidateInput(t.Context(), nil, lazy, errAdaptiveQuestionReview, nil)
	assert.False(t, resumed)
	assert.ErrorIs(t, err, errAdaptiveQuestionReview)
	lazy.inputTechnicalHold = true
	_, _ = b.awaitCandidateInput(t.Context(), nil, lazy, pausedStepError("", 0, interp), nil)
	assert.Empty(t, coord.calls)
}

func TestAwaitCandidateInputSkipAndDeferral(t *testing.T) {
	coord := &fakeInputCoordinator{result: applicationinput.WaitResult{Outcome: applicationinput.Skipped, RequestIDs: []string{"req-1"}}}
	b, lazy, snap, interp := inputFixture(t, coord)
	_, err := b.prepareAnswerReviews(t.Context(), lazy, snap, interp, basicProfile())
	require.NoError(t, err)
	paused := pausedStepError("", 0, interp)
	resumed, err := b.awaitCandidateInput(t.Context(), nil, lazy, paused, nil)
	assert.False(t, resumed)
	assert.ErrorIs(t, err, errCandidateSkipped)
	assert.Equal(t, OutcomeSkipped, classifyApplyOutcome(err))
	require.Len(t, coord.calls, 1)
	call := coord.calls[0]
	assert.False(t, call.Live, "without a page the application cannot be held")
	assert.Equal(t, "job-1", call.Job.JobID)
	assert.Equal(t, "Acme Ltd", call.Job.Employer)
	assert.Equal(t, domain.ApplicationInputSourceBot, call.Job.Source)
	assert.Equal(t, "req-1", lazy.inputRequestID)

	coord.result.Outcome = applicationinput.Deferred
	resumed, err = b.awaitCandidateInput(t.Context(), nil, lazy, paused, nil)
	assert.False(t, resumed)
	assert.Equal(t, paused, err)
	assert.True(t, isCandidateDeferral(err))
	assert.Equal(t, OutcomeBlocked, classifyApplyOutcome(err))
}

func TestStaleStateAfterAnswerIsARetryableDeferral(t *testing.T) {
	coord := &fakeInputCoordinator{result: applicationinput.WaitResult{Outcome: applicationinput.Resume, RequestIDs: []string{"req-1"}}}
	b, lazy, snap, interp := inputFixture(t, coord)
	_, err := b.prepareAnswerReviews(t.Context(), lazy, snap, interp, basicProfile())
	require.NoError(t, err)
	// The tab is gone: never replay blindly.
	resumed, err := b.awaitCandidateInput(t.Context(), nil, lazy, pausedStepError("", 0, interp), nil)
	assert.False(t, resumed)
	assert.True(t, isCandidateDeferral(err))
	assert.Contains(t, err.Error(), "saved for a retry")
	assert.Empty(t, coord.resumed)
	// The same question blocking again in this attempt is not held live again.
	_, err = b.prepareAnswerReviews(t.Context(), lazy, snap, interp, basicProfile())
	require.NoError(t, err)
	_, _ = b.awaitCandidateInput(t.Context(), nil, lazy, pausedStepError("", 0, interp), nil)
	assert.False(t, coord.calls[len(coord.calls)-1].Live)
}

func TestRecordDeferredInputForUnheldCandidateDeferral(t *testing.T) {
	coord := &fakeInputCoordinator{result: applicationinput.WaitResult{Outcome: applicationinput.Deferred, RequestIDs: []string{"req-9"}}}
	b, lazy, snap, interp := inputFixture(t, coord)
	_, err := b.prepareAnswerReviews(t.Context(), lazy, snap, interp, basicProfile())
	require.NoError(t, err)
	b.recordDeferredInput(t.Context(), lazy, errors.New("adaptive: unrelated failure"))
	assert.Empty(t, coord.calls, "technical failures never create requests")
	b.recordDeferredInput(t.Context(), lazy, pausedStepError("legacy ", 0, interp))
	require.Len(t, coord.calls, 1)
	assert.False(t, coord.calls[0].Live)
	assert.Equal(t, "req-9", lazy.inputRequestID)
	b.recordDeferredInput(t.Context(), lazy, pausedStepError("legacy ", 0, interp))
	assert.Len(t, coord.calls, 1, "recorded once")
}

func TestAnswersOnlyChanged(t *testing.T) {
	before := basicProfile()
	before.ApplicationDefaults.CustomAnswers = []domain.ApplicationAnswer{{Question: "Old?", Answer: "Yes"}}
	after := basicProfile()
	after.ApplicationDefaults.CustomAnswers = []domain.ApplicationAnswer{{Question: "Old?", Answer: "Yes"}, {Question: "Licence?", Answer: "No"}}
	assert.True(t, answersOnlyChanged(before, after, map[string]bool{"Licence?": true}))
	changed := basicProfile()
	changed.ApplicationDefaults.CustomAnswers = after.ApplicationDefaults.CustomAnswers
	changed.PersonalInformation.City = "Elsewhere"
	assert.False(t, answersOnlyChanged(before, changed, nil), "other profile edits make the held application stale")
	edited := basicProfile()
	edited.ApplicationDefaults.CustomAnswers = []domain.ApplicationAnswer{{Question: "Old?", Answer: "No"}}
	assert.False(t, answersOnlyChanged(before, edited, nil), "an answer already used may not change")
}

func TestIntakePauseWaitsAtJobBoundary(t *testing.T) {
	coord := &fakeInputCoordinator{paused: true}
	b := New(Config{UserID: "candidate", InputCoordinator: coord})
	b.waitForInputIntake(t.Context())
	coord.paused = false
	b.waitForInputIntake(t.Context())
}

const heldQuestionHTML = `<!DOCTYPE html><html><body>
<div role="dialog" class="jobs-easy-apply-modal" style="padding:16px">
  <div data-test-form-element="">
    <label for="licence">Do you hold a current licence?</label>
    <select id="licence" aria-required="true"><option value="">Select an option</option><option>Yes</option><option>No</option></select>
  </div>
</div>
</body></html>`

const heldLegacyHTML = `<!DOCTYPE html><html><body>
<div role="dialog" class="jobs-easy-apply-modal" style="padding:16px">
  <div data-test-form-element="">
    <label for="licence">Do you hold a current licence?</label>
    <select id="licence" aria-required="true"><option value="">Select an option</option><option>Yes</option><option>No</option></select>
  </div>
  <fieldset data-test-form-builder-radio-button-form-component="true">
    <legend><span>Are you available to work weekends?</span></legend>
    <div><input type="radio" id="w-yes" name="weekends" value="Yes" required><label for="w-yes">Yes</label></div>
    <div><input type="radio" id="w-no" name="weekends" value="No" required><label for="w-no">No</label></div>
  </fieldset>
  <div data-test-form-element="">
    <label for="years">Years in a similar role</label>
    <input type="text" id="years" required>
  </div>
</div>
</body></html>`

// heldStepCapture reads the step with the scanner of the engine under test,
// exactly as that engine captures the questions it holds.
func heldStepCapture(t *testing.T, b *Bot, lazy *lazyDocGen, page *rod.Page, legacy bool) StepSnapshot {
	t.Helper()
	if !legacy {
		fields, _, err := b.scanAdaptiveStep(t.Context(), page)
		require.NoError(t, err)
		return captureStepSnapshot(fields, nil, "linkedin", 0, "")
	}
	scan, err := b.scanLegacyStep(t.Context(), page, FillFormStepOpts{})
	require.NoError(t, err)
	var questions []formField
	for _, f := range scan.fields {
		if f.Type == "file" || (f.DocumentKind != "" && f.DocumentKind != "unknown") {
			continue
		}
		questions = append(questions, f)
	}
	lazy.inputRescan = func(ctx context.Context) ([]formField, error) {
		scan, err := b.scanLegacyStep(ctx, page, FillFormStepOpts{})
		return scan.fields, err
	}
	return captureStepSnapshot(questions, nil, "linkedin", 0, "legacy-answers")
}

// A held application resumes on the same tab after the answer is saved
// through the review path, and only while its question is unchanged. Both
// engines re-check with the scanner that captured the held question.
func TestHeldApplicationResumesOnItsOwnTab(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		name := "adaptive"
		if legacy {
			name = "legacy"
		}
		t.Run(name, func(t *testing.T) { runHeldResume(t, legacy) })
	}
}

func runHeldResume(t *testing.T, legacy bool) {
	database := openMappingDB(t)
	_, err := database.Exec("INSERT INTO users(id,email,password_hash) VALUES('candidate','candidate@fixture.test','fixture')")
	require.NoError(t, err)
	cfg := config.NewStore(database)
	require.NoError(t, cfg.Set("candidate", "resume_profile", basicProfile()))
	answers := applicationanswers.NewService(database, cfg)
	answers.Knowledge = nil
	coord := applicationinput.NewCoordinator(&applicationinput.Store{DB: database}, answers, cfg)
	loader := func() *domain.ResumeProfile {
		var p domain.ResumeProfile
		require.NoError(t, cfg.Get("candidate", "resume_profile", &p))
		return &p
	}
	html := heldQuestionHTML
	if legacy {
		html = heldLegacyHTML
	}

	for _, change := range []bool{false, true} {
		page := rodTestPage(t, html)
		b := New(Config{UserID: "candidate", Platform: domain.PlatformLinkedIn, Profile: loader(), ProfileLoader: loader, ApplicationAnswers: answers, InputCoordinator: coord})
		jobID := "job-same"
		if change {
			jobID = "job-changed"
		}
		lazy := &lazyDocGen{b: b, ctx: t.Context(), job: linkedInJob{ID: jobID, Title: "Coordinator", Company: "Acme Ltd"}, attemptID: "attempt-" + jobID}
		snap := heldStepCapture(t, b, lazy, page, legacy)
		snap.EmployerKey = "acme-" + jobID
		require.NotEmpty(t, snap.Fields)
		interp := StepInterpretation{Paused: true}
		for _, f := range snap.Fields {
			interp.Fields = append(interp.Fields, FieldResolution{Ref: f.Ref, Source: SourceReview, Action: ActionSkip, Pending: true, Reason: PendingMissingProfile})
		}
		_, err = b.prepareAnswerReviews(t.Context(), lazy, snap, interp, loader())
		require.NoError(t, err)
		require.Len(t, lazy.inputCandidates, len(snap.Fields))

		go func() {
			pending := map[string]domain.ApplicationInputRequest{}
			require.Eventually(t, func() bool {
				items, err := coord.List(context.Background(), "candidate")
				if err != nil {
					return false
				}
				for _, item := range items {
					if item.Live && len(item.Jobs) > 0 && item.Jobs[0].JobID == jobID {
						pending[item.ID] = item
					}
				}
				return len(pending) == len(snap.Fields)
			}, 10*time.Second, 10*time.Millisecond)
			if change {
				page.MustEval(`() => { const o = document.createElement('option'); o.textContent = 'Not applicable'; document.querySelector('#licence').appendChild(o) }`)
			}
			for _, req := range pending {
				answer := "Yes"
				if req.Field != nil && len(req.Field.Options) == 0 {
					answer = "3"
				}
				_, err := coord.Answer(context.Background(), "candidate", req.ID, applicationinput.AnswerRequest{Answer: answer, Revision: req.Revision})
				assert.NoError(t, err)
			}
		}()
		resumed, err := b.awaitCandidateInput(t.Context(), page, lazy, pausedStepError("", 0, interp), nil)
		if change {
			assert.False(t, resumed)
			assert.True(t, isCandidateDeferral(err))
			assert.Contains(t, err.Error(), "changed while waiting")
			continue
		}
		require.NoError(t, err)
		assert.True(t, resumed, "the same scanner sees the unchanged held questions")
		assert.Equal(t, 0, coord.LiveCount("candidate"))
	}
	items, err := coord.List(context.Background(), "candidate")
	require.NoError(t, err)
	require.NotEmpty(t, items, "the stale application keeps its answered requests for a retry")
	for _, item := range items {
		assert.Equal(t, domain.ApplicationInputAnswered, item.State)
		assert.Equal(t, "job-changed", item.Jobs[0].JobID)
	}
}

// The LinkedIn external-ATS branch of AI Apply records a deferral exactly like
// the native path, so the job can be retried once its question is answered.
func TestAIApplyHeldForInputRecordsTheRetryableDeferralRow(t *testing.T) {
	database := openMappingDB(t)
	_, err := database.Exec("INSERT INTO users(id,email,password_hash) VALUES('candidate','candidate@fixture.test','fixture')")
	require.NoError(t, err)
	m := &Manager{db: database}
	ac := newAttemptContext("candidate", "linkedin", "job-ats", "https://www.linkedin.com/jobs/view/7/", "Coordinator", "Acme Ltd", "applyFromURL", "")
	beginAttempt(database, ac)
	interp := StepInterpretation{Paused: true, Fields: []FieldResolution{{Ref: "f0", Source: SourceReview, Action: ActionSkip, Pending: true, Reason: PendingNeedsPermission}}}
	cause := pausedStepError("", 1, interp)

	lazy := &lazyDocGen{}
	assert.False(t, heldForInput(cause, lazy), "no request: an ordinary deferral")
	lazy.inputRequestID = "req-1"
	assert.True(t, heldForInput(cause, lazy))
	assert.False(t, heldForInput(errors.New("external_ats: page failed"), lazy), "technical failures are not held for input")
	assert.False(t, heldForInput(errAlreadyApplied, lazy))

	m.recordHeldForInput(t.Context(), ac, "candidate", "linkedin", "Acme Ltd", "Coordinator", "", ac.URL, "easy apply: "+cause.Error(), 8, "fit", cause)
	var reason, failureCode, outcome, reasonCode string
	require.NoError(t, database.QueryRow(`SELECT skip_reason,failure_code FROM jobs_skipped WHERE user_id='candidate' AND id='job-ats'`).Scan(&reason, &failureCode))
	assert.Contains(t, reason, "easy apply: application deferred")
	assert.Equal(t, "answer_confirmation", failureCode)
	require.NoError(t, database.QueryRow(`SELECT outcome,reason_code FROM apply_attempts WHERE id=?`, ac.AttemptID).Scan(&outcome, &reasonCode))
	assert.Equal(t, string(OutcomeBlocked), outcome)
	assert.Equal(t, "answer_confirmation", reasonCode)
}
