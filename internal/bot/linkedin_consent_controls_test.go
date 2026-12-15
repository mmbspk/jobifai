package bot

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/domain"
)

// LinkedIn's native agreement controls may have empty checkbox labels, a
// sibling option caption, and validation beside (not on) the fieldset. Their
// distinct questions must be surfaced as permissions before navigation.
func TestLinkedInNativeAgreementCheckboxes_PauseWithObservedValidation(t *testing.T) {
	html := `<html><body><dialog open><div data-sdui-screen="EasyApply"><h2>Additional Questions</h2>
	<div class="section"><p>I understand and acknowledge the <a href="https://example.test/privacy">Candidate Privacy Policy.</a> *</p>
	<fieldset aria-describedby="error-one"><div><div><input id="one" type="checkbox"><label for="one"></label></div><p>I consent</p></div></fieldset><p>This field is required</p></div>
	<div class="section"><p>Please review the <a href="https://example.test/terms">Terms and Conditions</a> *</p>
	<fieldset aria-describedby="error-two"><div><div><input id="two" type="checkbox"><label for="two"></label></div><p>I consent</p></div></fieldset><p>This field is required</p></div>
	<button type="button" id="review">Review</button></div></dialog></body></html>`
	page := rodTestPage(t, html)
	read, err := page.Eval(jsScanFields, map[string]any{"includeAnsweredFields": true, "includeAnsweredRadios": true})
	require.NoError(t, err)
	var fields []formField
	require.NoError(t, json.Unmarshal([]byte(read.Value.String()), &fields))
	require.Len(t, fields, 2)
	assert.Contains(t, fields[0].Question, "Candidate Privacy Policy")
	assert.Contains(t, fields[1].Question, "Terms and Conditions")
	for _, field := range fields {
		assert.Equal(t, "checkbox", field.Type)
		assert.True(t, field.Required)
		assert.Equal(t, "This field is required", field.ValidationErr)
		require.Len(t, field.Options, 1)
		assert.Equal(t, "I consent", field.Options[0].Label)
	}
	snap := captureStepSnapshot(fields, nil, "linkedin", 6, "Additional Questions")
	assert.NotEqual(t, snap.Fields[0].FieldSignature("linkedin"), snap.Fields[1].FieldSignature("linkedin"))
	interp, err := (&StepInterpreter{LLM: &stubLLM{}}).InterpretStep(context.Background(), snap, basicProfile())
	require.NoError(t, err)
	require.True(t, interp.Paused)
	require.Len(t, interp.Fields, 2)
	for _, resolution := range interp.Fields {
		assert.Equal(t, PendingNeedsPermission, resolution.Reason)
		assert.True(t, resolution.Pending)
	}
	state, err := page.Eval(`()=>JSON.stringify([document.getElementById('one').checked,document.getElementById('two').checked])`)
	require.NoError(t, err)
	assert.Equal(t, "[false,false]", state.Value.String())

	// The exact confirmed decision binds each current checkbox. Generate uses
	// a new internal job ID on retry, so the same listing's verified alias must
	// find the saved decision without extending it to other listings.
	snap.EmployerKey = "linkedin:listing:current"
	profile := basicProfile()
	for i := range snap.Fields {
		field := &snap.Fields[i]
		field.JobID = "current"
		profile.ConfirmedAnswers = append(profile.ConfirmedAnswers, domain.ConfirmedApplicationAnswer{
			ID: "decision-" + field.Ref, Status: "active",
			Original: domain.ConfirmedAnswerOriginal{Question: field.Label, Answer: "I consent", JobID: "current", Employer: snap.EmployerKey, Platform: "linkedin",
				Field: &domain.ApplicationAnswerField{Version: 1, Type: "checkbox", Options: field.Options, Required: true, Group: field.Group, HelpText: field.HelpText}},
			Scope: domain.AnswerReuseScope{Level: "employer", Employer: snap.EmployerKey, Platform: "linkedin"},
		})
	}
	confirmed, err := (&StepInterpreter{}).InterpretStep(context.Background(), snap, profile)
	require.NoError(t, err)
	assert.False(t, confirmed.Paused)
	require.Len(t, confirmed.Fields, 2)
	for _, resolution := range confirmed.Fields {
		assert.Equal(t, ActionFill, resolution.Action)
		assert.Equal(t, "I consent", resolution.Value)
	}
	for i := range profile.ConfirmedAnswers {
		profile.ConfirmedAnswers[i].Original.JobID = "prior-attempt"
		profile.ConfirmedAnswers[i].Original.Employer = "linkedin:listing:prior-attempt"
		profile.ConfirmedAnswers[i].Scope.Employer = "linkedin:listing:prior-attempt"
	}
	snap.listingAliases = []listingAlias{{EmployerKey: "linkedin:listing:prior-attempt", JobID: "prior-attempt"}}
	reused, err := (&StepInterpreter{}).InterpretStep(context.Background(), snap, profile)
	require.NoError(t, err)
	assert.False(t, reused.Paused)
	snap.listingAliases = nil
	stale, err := (&StepInterpreter{}).InterpretStep(context.Background(), snap, profile)
	require.NoError(t, err)
	assert.True(t, stale.Paused)
}

func TestLinkedInNativeAgreementCheckboxes_BindsExplicitChoice(t *testing.T) {
	html := `<html><body><dialog open><div data-sdui-screen="EasyApply"><div><p>Please review the Example Terms and Conditions *</p>
	<fieldset><div><div><input id="consent" type="checkbox"><label for="consent"></label></div><p>I consent</p></div></fieldset></div></div></dialog>
	<script>document.getElementById('consent').addEventListener('click', event => { window.trustedConsentClick = event.isTrusted; if (!event.isTrusted) event.preventDefault(); });</script></body></html>`
	page := rodTestPage(t, html)
	read, err := page.Eval(jsScanFields, map[string]any{"includeAnsweredFields": true})
	require.NoError(t, err)
	var fields []formField
	require.NoError(t, json.Unmarshal([]byte(read.Value.String()), &fields))
	require.Len(t, fields, 1)
	snap := captureStepSnapshot(fields, nil, "linkedin", 0, "Questions")
	require.True(t, strings.Contains(snap.Fields[0].Label, "Terms and Conditions"))
	assert.True(t, snap.Fields[0].Required, "the question's visible star is requiredness evidence before validation")
	assert.Empty(t, snap.Fields[0].ValidationErr)
	result := fillAdaptiveControl(context.Background(), page, snap.Fields[0], "I consent")
	require.NoError(t, result.Err)
	assert.True(t, result.Filled)
	checked, err := page.Eval(`()=>document.getElementById('consent').checked`)
	require.NoError(t, err)
	assert.True(t, checked.Value.Bool())
	trusted, err := page.Eval(`()=>window.trustedConsentClick`)
	require.NoError(t, err)
	assert.True(t, trusted.Value.Bool())
}

func TestLinkedInNativeAgreementCheckboxes_ConfirmedStepReachesReview(t *testing.T) {
	html := `<html><body><dialog open><div data-sdui-screen="EasyApply" id="apply"><h2>Additional Questions</h2><progress aria-valuenow="87" max="100"></progress>
	<div><p>I acknowledge the Candidate Privacy Policy. *</p><fieldset><div><div><input id="one" type="checkbox"><label for="one"></label></div><p>I consent</p></div></fieldset><p>This field is required</p></div>
	<div><p>I accept the Example Terms and Conditions *</p><fieldset><div><div><input id="two" type="checkbox"><label for="two"></label></div><p>I consent</p></div></fieldset><p>This field is required</p></div>
	<button id="review" type="button">Review</button></div></dialog><script>
	window.agreementClicks=[];window.reviewClicks=[];window.submits=0;
	for(const id of ['one','two'])document.getElementById(id).addEventListener('click',e=>{window.agreementClicks.push(e.isTrusted);if(!e.isTrusted)e.preventDefault();});
	document.getElementById('review').onclick=e=>{window.reviewClicks.push(e.isTrusted);if(!e.isTrusted||!document.getElementById('one').checked||!document.getElementById('two').checked)return;
	 document.getElementById('apply').innerHTML='<h2>Review</h2><button id="submit">Submit application</button>';
	 document.getElementById('submit').onclick=()=>window.submits++;
	};</script></body></html>`
	page := rodTestPage(t, html)
	read, err := page.Eval(jsScanFields, map[string]any{"includeAnsweredFields": true})
	require.NoError(t, err)
	var fields []formField
	require.NoError(t, json.Unmarshal([]byte(read.Value.String()), &fields))
	snap := captureStepSnapshot(fields, nil, "linkedin", 6, "Additional Questions")
	snap.EmployerKey = "linkedin:listing:current"
	profile := basicProfile()
	for i := range snap.Fields {
		field := &snap.Fields[i]
		field.JobID = "current"
		profile.ConfirmedAnswers = append(profile.ConfirmedAnswers, domain.ConfirmedApplicationAnswer{
			ID: "decision-" + field.Ref, Status: "active",
			Original: domain.ConfirmedAnswerOriginal{Question: field.Label, Answer: "I consent", JobID: "prior-attempt", Employer: "linkedin:listing:prior-attempt", Platform: "linkedin",
				Field: &domain.ApplicationAnswerField{Version: 1, Type: "checkbox", Options: field.Options, Required: true, Group: field.Group, HelpText: field.HelpText}},
			Scope: domain.AnswerReuseScope{Level: "employer", Employer: "linkedin:listing:prior-attempt", Platform: "linkedin"},
		})
	}
	snap.listingAliases = []listingAlias{{EmployerKey: "linkedin:listing:prior-attempt", JobID: "prior-attempt"}}
	interp, err := (&StepInterpreter{}).InterpretStep(context.Background(), snap, profile)
	require.NoError(t, err)
	require.False(t, interp.Paused)
	filler := &linkedInRodFiller{page: page, bot: newTestBot(t)}
	result, err := NewStepExecutor(DefaultStepExecBounds(), nil).ExecuteStep(context.Background(), snap, interp, filler)
	require.NoError(t, err)
	assert.Equal(t, StepOutcomeAdvanced, result.Outcome)
	state, err := page.Eval(`()=>JSON.stringify({agreements:window.agreementClicks,review:window.reviewClicks,submits:window.submits})`)
	require.NoError(t, err)
	assert.Equal(t, `{"agreements":[true,true],"review":[true],"submits":0}`, state.Value.String())
}
