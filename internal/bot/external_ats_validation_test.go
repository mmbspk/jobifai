package bot

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"

	"github.com/go-rod/rod"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/answerkit"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/questions"
)

const ghValidationURL = "https://boards.greenhouse.io/acmeinc/jobs/4567890"

const ghNoticeQuestion = "How many weeks must you work out before leaving your current role?"

// ghValidationHTML is a representative Greenhouse question block: the error
// element is linked from the control by aria-describedby and is hidden until
// the employer's validation runs. The action button runs window.validate,
// which a test may replace, and never navigates.
func ghValidationHTML(action string) string {
	return `<!DOCTYPE html><html><body><h1>Apply for Coordinator</h1>` +
		`<form id="application_form" onsubmit="return false">` +
		`<div class="field"><label for="notice">` + ghNoticeQuestion + `</label>` +
		`<input type="text" id="notice" name="notice" required aria-required="true" aria-describedby="notice-error">` +
		`<p id="notice-error" class="helper-text helper-text--error" style="display:none"></p></div>` +
		`<div class="field"><label for="first_name">First Name</label><input type="text" id="first_name" name="first_name" required></div>` +
		`<button type="button" id="action" onclick="window.validate()">` + action + `</button>` +
		`</form><script>window.validate=()=>{const input=document.getElementById('notice'),error=document.getElementById('notice-error');input.setAttribute('aria-invalid','true');error.textContent='Enter a whole number of weeks';error.style.display='block';};</script></body></html>`
}

type rejectionRecorder struct {
	mu       sync.Mutex
	rejected []string
}

func (r *rejectionRecorder) Resolve(context.Context, string, StepSnapshot, SnapField) (FieldResolution, bool) {
	return FieldResolution{}, false
}

func (r *rejectionRecorder) Learn(context.Context, string, *domain.ResumeProfile, SnapField, answerkit.Requirement) {
}

func (r *rejectionRecorder) ReportRejected(_ context.Context, _ string, signature string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.rejected = append(r.rejected, signature)
}

func (r *rejectionRecorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.rejected)
}

func ghValidationPage(t *testing.T, action string) *rod.Page {
	t.Helper()
	page := ghHijackPage(t, func(string) string { return ghValidationHTML(action) })
	require.NoError(t, page.Navigate(ghValidationURL))
	require.NoError(t, page.WaitLoad())
	return page
}

func ghValidationSnap(t *testing.T, page *rod.Page, lazy *lazyDocGen) StepSnapshot {
	t.Helper()
	raw, err := page.Eval(jsScanFields, map[string]any{"includeAnsweredFields": true})
	require.NoError(t, err)
	var fields []formField
	require.NoError(t, json.Unmarshal([]byte(raw.Value.String()), &fields))
	snap := captureStepSnapshot(fields, nil, "greenhouse", 0, "Apply for Coordinator")
	scopeApplicationSnapshot(&snap, lazy)
	snap.EmployerKey = "acmeinc"
	require.Len(t, snap.Fields, 2)
	require.Equal(t, "notice", snap.Fields[0].ControlID)
	return snap
}

func ghValidationBot(t *testing.T, k AnswerKnowledge, user string) (*Bot, *lazyDocGen) {
	t.Helper()
	b := New(Config{UserID: user, Knowledge: k})
	lazy := &lazyDocGen{b: b, ctx: t.Context(), job: linkedInJob{ID: "gh-job", Title: "Coordinator", Company: "Acme Inc"}}
	return b, lazy
}

func ghValidationFiller(page *rod.Page, b *Bot, lazy *lazyDocGen) *greenhouseRodFiller {
	return &greenhouseRodFiller{page: page, bot: b, lazy: lazy, expectedTenant: "acmeinc", expectedJobID: "4567890"}
}

// Each case fills the fact answer for real, lets the page show (or not show)
// a message, then runs the one read-only rescan.
func TestGreenhouseRescanReportsOnlyVisibleEmployerRejectionOfTheFilledFact(t *testing.T) {
	cases := []struct {
		name     string
		source   ResolutionSource
		skipFill bool
		after    string
		want     bool
	}{
		{name: "employer rejected the filled fact", after: `window.validate()`, want: true},
		{name: "aria-errormessage link", after: `const i=document.getElementById('notice');i.removeAttribute('aria-describedby');i.setAttribute('aria-errormessage','notice-error');window.validate()`, want: true},
		{name: "role alert without error class", after: `window.validate();const e=document.getElementById('notice-error');e.className='helper-text';e.setAttribute('role','alert')`, want: true},
		{name: "no message shown", after: ``},
		{name: "message without aria-invalid", after: `window.validate();document.getElementById('notice').removeAttribute('aria-invalid')`},
		{name: "required message on a filled field", after: `window.validate();document.getElementById('notice-error').textContent='This field is required.'`},
		{name: "blank message on a filled field", after: `window.validate();document.getElementById('notice-error').textContent="Can't be blank"`},
		{name: "linked plain help text", after: `window.validate();document.getElementById('notice-error').className='helper-text'`},
		{name: "error shown only by position", after: `window.validate();document.getElementById('notice').removeAttribute('aria-describedby')`},
		{name: "empty error element", after: `window.validate();document.getElementById('notice-error').textContent=''`},
		{name: "hidden error element", after: `window.validate();document.getElementById('notice-error').style.display='none'`},
		{name: "duplicate message id", after: `window.validate();document.body.insertAdjacentHTML('beforeend','<p id="notice-error" class="error">Enter a whole number</p>')`},
		{name: "message outside the form", after: `window.validate();const e=document.getElementById('notice-error');document.body.append(e)`},
		{name: "value no longer the planned answer", after: `window.validate();document.getElementById('notice').value='3'`},
		{name: "control replaced by another question", after: `window.validate();document.querySelector('label[for=notice]').textContent='Preferred start date'`},
		{name: "control detached", after: `window.validate();document.getElementById('notice').remove()`},
		{name: "duplicate control id", after: `window.validate();document.getElementById('first_name').id='notice'`},
		{name: "second application form", after: `window.validate();document.body.insertAdjacentHTML('beforeend','<form id="application-form"><input id="x"></form>')`},
		{name: "page left the application", after: `window.validate();history.pushState(null,'','/acmeinc/jobs/9999999')`},
		{name: "never filled", skipFill: true, after: `window.validate();document.getElementById('notice').value='2'`},
		{name: "answer not from a fact", source: SourceProfile, after: `window.validate()`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			recorder := &rejectionRecorder{}
			b, lazy := ghValidationBot(t, recorder, "gh-validation")
			page := ghValidationPage(t, "Next")
			snap := ghValidationSnap(t, page, lazy)
			source := tc.source
			if source == "" {
				source = SourceFact
			}
			res := FieldResolution{Ref: snap.Fields[0].Ref, Source: source, Action: ActionFill, Value: "2", factMeaning: "meaning-notice"}
			interp := StepInterpretation{Fields: []FieldResolution{res}}
			filler := ghValidationFiller(page, b, lazy)
			result := StepExecResult{Outcome: StepOutcomeError}
			if !tc.skipFill {
				fill := filler.Fill(t.Context(), snap.Fields[0], res)
				require.True(t, fill.Filled, "fixture fill: %v", fill.Err)
				result.FilledRefs = []string{res.Ref}
			}
			if tc.after != "" {
				_, err := page.Eval(`()=>{` + tc.after + `}`)
				require.NoError(t, err)
			}
			b.reportGreenhouseValidationRejections(t.Context(), nil, filler, snap, interp, result)
			if tc.want {
				assert.Equal(t, []string{"meaning-notice"}, recorder.rejected)
			} else {
				assert.Zero(t, recorder.count())
			}
			value, err := page.Eval(`()=>document.querySelectorAll('#notice').length===1?document.getElementById('notice').value:''`)
			require.NoError(t, err)
			if !tc.skipFill && tc.name != "value no longer the planned answer" && tc.name != "control detached" && tc.name != "duplicate control id" {
				assert.Equal(t, "2", value.Value.String(), "the rescan never changes the form")
			}
		})
	}
}

func TestGreenhouseRescanOnlyAfterAClickThatDidNotAdvance(t *testing.T) {
	filled := []string{"f0"}
	assert.True(t, greenhouseRejectionCanRescan(errGreenhouseStepUnchanged, StepExecResult{Outcome: StepOutcomeError, FilledRefs: filled}, false))
	assert.True(t, greenhouseRejectionCanRescan(nil, StepExecResult{Outcome: StepOutcomeSubmitted, FilledRefs: filled}, true))

	technical := map[string]struct {
		err       error
		result    StepExecResult
		submitted bool
	}{
		"fill failed":             {errGreenhouseStepUnchanged, StepExecResult{Outcome: StepOutcomeError, FilledRefs: filled, FieldsFailed: []string{"f1"}}, false},
		"nothing filled":          {errGreenhouseStepUnchanged, StepExecResult{Outcome: StepOutcomeError}, false},
		"identity changed":        {errors.New("external_ats: application identity changed before an action"), StepExecResult{Outcome: StepOutcomeError, FilledRefs: filled}, false},
		"left the application":    {errors.New("external_ats: navigation left the anchored application"), StepExecResult{Outcome: StepOutcomeError, FilledRefs: filled}, false},
		"blocked page":            {errATSAccountWall, StepExecResult{Outcome: StepOutcomeError, FilledRefs: filled}, false},
		"no next button":          {errors.New("step_exec: could not advance form"), StepExecResult{Outcome: StepOutcomeError, FilledRefs: filled}, false},
		"timeout":                 {context.DeadlineExceeded, StepExecResult{Outcome: StepOutcomeTimeout, FilledRefs: filled}, false},
		"submit click error":      {nil, StepExecResult{Outcome: StepOutcomeSubmitted, FilledRefs: filled, Err: errors.New("click failed")}, true},
		"submit with fill failed": {nil, StepExecResult{Outcome: StepOutcomeSubmitted, FilledRefs: filled, FieldsFailed: []string{"f1"}}, true},
	}
	for name, tc := range technical {
		assert.False(t, greenhouseRejectionCanRescan(tc.err, tc.result, tc.submitted), name)
	}
}

// End to end on the executor: a fact answer resolved from the shared catalog
// is filled on a Greenhouse page, the employer rejects it on Next or on
// Submit, and rejections from two users dispute the meaning. A user is
// counted once.
func TestGreenhouseRejectionsFromTwoUsersDisputeTheMeaning(t *testing.T) {
	for _, action := range []string{"Next", "Submit application"} {
		t.Run(action, func(t *testing.T) {
			db, cfg, knowledge, catalog := knowledgeFixture(t)
			ctx := t.Context()
			p := noticeProfile("2 weeks")
			var shape questions.Shape
			rejections := func() int {
				entries, err := catalog.List(ctx, "", 10)
				require.NoError(t, err)
				require.Len(t, entries, 1)
				return entries[0].Rejections
			}
			for i, user := range []string{"first", "second"} {
				require.NoError(t, cfg.Set(user, "resume_profile", p))
				b, lazy := ghValidationBot(t, knowledge, user)
				b.cfg.DB = db
				page := ghValidationPage(t, action)
				snap := ghValidationSnap(t, page, lazy)
				if i == 0 {
					var ok bool
					shape, ok = questionShape(snap.Fields[0])
					require.True(t, ok)
					verifyByUsers(t, catalog, shape, answerkit.Requirement{Concept: "notice", Kind: "fact"}, nil)
				}
				interp, err := (&StepInterpreter{Knowledge: knowledge, KnowledgeUser: user}).InterpretStep(ctx, snap, &p)
				require.NoError(t, err)
				require.False(t, interp.Paused)
				require.Equal(t, SourceFact, interp.Fields[0].Source)
				filler := ghValidationFiller(page, b, lazy)
				result, err := NewStepExecutor(DefaultStepExecBounds(), nil).ExecuteStep(ctx, snap, interp, filler)
				submitted := action != "Next"
				if submitted {
					require.NoError(t, err)
					require.Equal(t, StepOutcomeSubmitted, result.Outcome)
				} else {
					require.ErrorIs(t, err, errGreenhouseStepUnchanged)
				}
				require.True(t, greenhouseRejectionCanRescan(err, result, submitted))
				b.reportGreenhouseValidationRejections(ctx, nil, filler, snap, interp, result)
				b.reportGreenhouseValidationRejections(ctx, nil, filler, snap, interp, result)
				assert.Equal(t, i+1, rejections(), "one rejection per user")
			}
			_, ok, err := catalog.Lookup(ctx, shape)
			require.NoError(t, err)
			assert.False(t, ok, "visible rejections for two users dispute the meaning")
		})
	}
}

// A native select counts when its one selected option is the planned label.
func TestGreenhouseRescanReadsNativeSelectByItsSelectedLabel(t *testing.T) {
	markup := `<!DOCTYPE html><html><body><form id="application_form" onsubmit="return false">` +
		`<label for="notice_band">Notice period</label>` +
		`<select id="notice_band" required aria-describedby="notice_band-error"><option value="">Select...</option><option value="a">1 week</option><option value="b">2 weeks</option></select>` +
		`<p id="notice_band-error" class="error"></p><button type="button">Next</button></form></body></html>`
	for _, tc := range []struct {
		name  string
		after string
		want  bool
	}{
		{name: "planned option rejected", want: true},
		{name: "another option now selected", after: `document.getElementById('notice_band').value='a';`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recorder := &rejectionRecorder{}
			b, lazy := ghValidationBot(t, recorder, "gh-validation")
			page := ghHijackPage(t, func(string) string { return markup })
			require.NoError(t, page.Navigate(ghValidationURL))
			require.NoError(t, page.WaitLoad())
			raw, err := page.Eval(jsScanFields, map[string]any{"includeAnsweredFields": true})
			require.NoError(t, err)
			var fields []formField
			require.NoError(t, json.Unmarshal([]byte(raw.Value.String()), &fields))
			snap := captureStepSnapshot(fields, nil, "greenhouse", 0, "")
			scopeApplicationSnapshot(&snap, lazy)
			require.Len(t, snap.Fields, 1)
			require.Equal(t, SnapTypeSelect, snap.Fields[0].Type)
			res := FieldResolution{Ref: snap.Fields[0].Ref, Source: SourceFact, Action: ActionFill, Value: "2 weeks", factMeaning: "meaning-band"}
			filler := ghValidationFiller(page, b, lazy)
			require.True(t, filler.Fill(t.Context(), snap.Fields[0], res).Filled)
			_, err = page.Eval(`()=>{` + tc.after + `const s=document.getElementById('notice_band');s.setAttribute('aria-invalid','true');document.getElementById('notice_band-error').textContent='Choose a shorter notice period';}`)
			require.NoError(t, err)
			b.reportGreenhouseValidationRejections(t.Context(), nil, filler, snap, StepInterpretation{Fields: []FieldResolution{res}}, StepExecResult{Outcome: StepOutcomeError, FilledRefs: []string{res.Ref}})
			if tc.want {
				assert.Equal(t, []string{"meaning-band"}, recorder.rejected)
			} else {
				assert.Zero(t, recorder.count())
			}
		})
	}
}
