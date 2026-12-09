package bot

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/recovery"
)

func TestFormProjectionValueEchoPreservesCoverageAndDetectsNewControl(t *testing.T) {
	br := workerFixtureBrowser(t, func(string) string {
		return "<html><body><main><h1>Choose documents</h1><form><div data-testid='resumeFileInput'><input type='file' accept='.pdf' style='display:none'></div><label id='country-label'>Country</label><div role='combobox' aria-labelledby='country-label'><input id='proxy' type='text'><span id='display'></span></div><button>Continue</button></form></main></body></html>"
	})
	page := navigateAndWait(t, br, "https://au.seek.com/job/12345678/apply")
	adapter := &formStructureAdapter{page: page}
	request := recovery.Request{Scope: recovery.Scope{Stage: recovery.Form, Platform: "seek", Origin: "https://au.seek.com"}}
	_, err := adapter.Capture(t.Context(), request)
	require.NoError(t, err)
	before, err := page.Eval("()=>window.__jobifaiFormRecovery.intact()")
	require.NoError(t, err)
	require.True(t, before.Value.Bool())
	after, err := page.Eval("()=>{document.getElementById('proxy').value='Australia';document.getElementById('display').textContent='Australia';return window.__jobifaiFormRecovery.intact();}")
	require.NoError(t, err)
	require.True(t, after.Value.Bool(), "same-widget value display must preserve unchanged control and label coverage")
	_, err = adapter.Capture(t.Context(), request)
	require.NoError(t, err)
	for _, node := range adapter.observation.Nodes {
		require.NotContains(t, node.Text, "Australia", "displayed applicant values stay outside the projection")
	}
	changed, err := page.Eval("()=>{const input=document.createElement('input');input.type='text';input.id='new-question';document.querySelector('[role=combobox]').append(input);return window.__jobifaiFormRecovery.intact();}")
	require.NoError(t, err)
	require.False(t, changed.Value.Bool(), "new editable controls inside the widget still invalidate coverage")
}
