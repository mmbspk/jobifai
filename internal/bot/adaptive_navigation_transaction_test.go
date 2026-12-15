package bot

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The question step is resolved, filled, navigated and observed as one bounded
// transaction. A synthetic click would leave this fixture on the same step.
func TestAdaptiveLinkedInQuestionStep_TrustedReviewTransition(t *testing.T) {
	html := `<html><body><div role="dialog" class="jobs-easy-apply-modal" id="apply">
		<h2>Questions</h2><progress aria-valuenow="87" max="100"></progress>
		<label for="name">First name</label><input id="name" required>
		<label for="extra-one">Additional details</label><input id="extra-one">
		<label for="extra-two">Additional details</label><input id="extra-two">
		<button type="button" id="review">Review</button>
		</div><script>
		window.navigationClicks = [];
		window.submitClicks = 0;
		document.getElementById('review').onclick = event => {
			window.navigationClicks.push(event.isTrusted);
			if (!event.isTrusted || !document.getElementById('name').value) return;
			document.getElementById('apply').innerHTML = '<h2>Review</h2><button type="button" id="submit">Submit application</button>';
			document.getElementById('submit').onclick = () => window.submitClicks++;
		};
		</script></body></html>`
	page := rodTestPage(t, html)
	read, err := page.Eval(jsScanFields, map[string]any{"includeAnsweredFields": true, "includeAnsweredRadios": true})
	require.NoError(t, err)
	var fields []formField
	require.NoError(t, json.Unmarshal([]byte(read.Value.String()), &fields))
	snap := captureStepSnapshot(fields, nil, "linkedin", 6, "Questions")
	llm := &stubLLM{}
	interp, err := (&StepInterpreter{LLM: llm}).InterpretStep(context.Background(), snap, basicProfile())
	require.NoError(t, err)
	assert.False(t, interp.Paused)
	assert.Zero(t, llm.calls)
	bot := newTestBot(t)
	filler := &linkedInRodFiller{page: page, bot: bot}
	result, err := NewStepExecutor(DefaultStepExecBounds(), nil).ExecuteStep(context.Background(), snap, interp, filler)
	require.NoError(t, err)
	assert.Equal(t, StepOutcomeAdvanced, result.Outcome)
	state, err := page.Eval(`()=>({clicks:window.navigationClicks,submits:window.submitClicks})`)
	require.NoError(t, err)
	assert.Equal(t, `[true]`, state.Value.Get("clicks").String())
	assert.Zero(t, state.Value.Get("submits").Int(), "navigation must not click Submit")
}
