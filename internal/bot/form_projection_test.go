package bot

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/recovery"
)

func denseFormDecorations() string {
	return "<svg role='presentation'>" + strings.Repeat("<path d='M0 0L1 1'/>", 1000) + "</svg>" + strings.Repeat("<div><span></span></div>", 1000)
}

func TestFormProjectionDenseKnownControlsStayCompleteWithoutModel(t *testing.T) {
	markup := `<form data-testid="quick-apply-form"><label for="first"><span>First name</span></label>` + denseFormDecorations() + strings.Repeat("<div>", 80) + `<input id="first"><label for="email">Email</label><input id="email" type="email">` + strings.Repeat("</div>", 80) + "</form>"
	page := rodTestPage(t, markup)
	known := evalScanFields(t, page)
	require.Len(t, known, 2)
	model := &formStructureFixtureModel{}
	b := New(Config{UserID: "dense-known-form", Platform: domain.PlatformLinkedIn, RecoveryModel: model, RecoveryStore: &recovery.MemoryStore{}})
	fields, err := b.recoverCurrentForm(t.Context(), page, known)
	require.NoError(t, err)
	require.Len(t, fields, 2)
	require.Zero(t, model.calls.Load())
	// Known forms no longer create a structural registry as a side effect.
	// Exercise decorative pruning independently of that production fast path.
	_, err = (&formStructureAdapter{page: page, known: known}).Capture(t.Context(), formStructureFixtureRequest())
	require.NoError(t, err)
	probe, err := page.Eval(`()=>{const r=window.__jobifaiFormRecovery;return {nodes:r.elements.length,controls:[...r.scope.querySelectorAll('input,textarea,select')].filter(el=>!r.refs.has(el)).length}}`)
	require.NoError(t, err)
	require.Less(t, probe.Value.Get("nodes").Int(), 20)
	require.Zero(t, probe.Value.Get("controls").Int(), "decorative pruning cannot omit a current owned control")
}

func TestFormProjectionDenseMixedControlsPreservesRelationshipsAndPrivacy(t *testing.T) {
	markup := `<form data-testid="quick-apply-form"><label for="first">First name</label><input id="first">` + denseFormDecorations() + `<h3 id="caption"><span>Summary</span></h3>` + strings.Repeat("<div>", 80) + `<div id="summary" role="textbox" contenteditable="true" aria-labelledby="caption" aria-describedby="help" style="min-height:30px">Private draft</div>` + strings.Repeat("</div>", 80) + `<p id="help"><span>Use relevant achievements.</span></p><input value="private-email@example.com"><span>private-email@example.com</span><input type="file"><span>Private-Candidate-Resume.pdf</span></form>`
	page := rodTestPage(t, markup)
	a := &formStructureAdapter{page: page, known: evalScanFields(t, page)}
	snapshot, err := a.Capture(t.Context(), formStructureFixtureRequest())
	require.NoError(t, err)
	require.True(t, a.hasUnknown())
	for _, private := range []string{"Private draft", "private-email@example.com", "Private-Candidate-Resume.pdf"} {
		require.NotContains(t, string(snapshot.Data), private)
	}
	model := &formStructureFixtureModel{}
	plan, err := model.Propose(t.Context(), formStructureFixtureRequest(), snapshot)
	require.NoError(t, err)
	require.NoError(t, a.Validate(t.Context(), snapshot, plan))
	var selection formStructurePlan
	require.NoError(t, json.Unmarshal(plan.Data, &selection))
	require.Len(t, selection.Fields, 2, "the unscanned prefilled input remains an observed unknown control")
	var field formStructureNode
	for _, node := range a.observation.Nodes {
		if node.Role == "textbox" {
			field = node
		}
	}
	require.Equal(t, "Summary", field.Label)
	require.Equal(t, "Use relevant achievements.", field.Help)
	require.NotEmpty(t, field.LabelRef)
	require.Len(t, field.HelpRefs, 1)
	require.Less(t, len(a.observation.Nodes), 30)
	_, err = page.Eval(`()=>{const svg=document.createElementNS('http://www.w3.org/2000/svg','svg');svg.innerHTML='<path d="M0 0L2 2"/>';document.querySelector('form').prepend(svg)}`)
	require.NoError(t, err)
	require.NoError(t, a.Validate(t.Context(), snapshot, plan), "decorative insertion does not replace the owned control or its meaning")
	_, err = page.Eval(`()=>document.getElementById('caption').textContent='Different answer meaning'`)
	require.NoError(t, err)
	require.Equal(t, recovery.Stale, recovery.ErrorCode(a.Validate(t.Context(), snapshot, plan)))
}

func TestFormProjectionReferenceMutationCannotHideNewContext(t *testing.T) {
	page := rodTestPage(t, `<form data-testid="quick-apply-form"><label id="caption">Summary</label><div role="textbox" contenteditable="true" aria-labelledby="caption" style="min-height:30px"></div><span id="new-help"><span>New constraint</span></span></form>`)
	a := &formStructureAdapter{page: page}
	snapshot, err := a.Capture(t.Context(), formStructureFixtureRequest())
	require.NoError(t, err)
	plan, err := (&formStructureFixtureModel{}).Propose(t.Context(), formStructureFixtureRequest(), snapshot)
	require.NoError(t, err)
	require.NoError(t, a.Validate(t.Context(), snapshot, plan))
	_, err = page.Eval(`()=>document.querySelector('[role=textbox]').setAttribute('aria-describedby','new-help')`)
	require.NoError(t, err)
	require.Equal(t, recovery.Stale, recovery.ErrorCode(a.Validate(t.Context(), snapshot, plan)))
}

func TestFormProjectionSemanticLimitNeverDropsUnknownControls(t *testing.T) {
	markup := `<form data-testid="quick-apply-form">` + strings.Repeat(`<input aria-label="Unfamiliar required field" required>`, 250) + "</form>"
	page := rodTestPage(t, markup)
	model := &formStructureFixtureModel{}
	a := &formStructureAdapter{page: page}
	_, err := (recovery.Engine{Model: model}).Recover(context.Background(), formStructureFixtureRequest(), a)
	require.Equal(t, recovery.BudgetExceeded, recovery.ErrorCode(err))
	failure := err.(*recovery.Error)
	var diagnostic map[string]any
	require.NoError(t, json.Unmarshal(failure.Diagnostic, &diagnostic))
	require.Equal(t, "form_capture_bound", diagnostic["kind"])
	require.Equal(t, "semantic_nodes", diagnostic["reason"])
	require.Zero(t, model.calls.Load(), "a bounded prefix cannot be presented as complete evidence")
}

func nativeCountryCatalogueFixture() string {
	var options strings.Builder
	for i := 0; i < 260; i++ {
		fmt.Fprintf(&options, `<option value="country-%d">Country %d (+%d)</option>`, i, i, i+1)
	}
	return `<form data-testid="quick-apply-form"><label for="country">Phone country code</label><select id="country" required><option value="" disabled selected>Choose</option><optgroup label="Countries">` + options.String() + `</optgroup></select><label for="email">Email address</label><select id="email"><option value="private-candidate@example.com">private-candidate@example.com</option></select><label for="phone">Mobile phone number</label><input id="phone" type="tel" required></form>`
}

func TestFormProjectionKnownCountryCatalogueCannotCrowdOutContactControls(t *testing.T) {
	page := rodTestPage(t, nativeCountryCatalogueFixture())
	known := evalScanFields(t, page)
	require.Len(t, known, 3)
	model := &formStructureFixtureModel{}
	b := New(Config{UserID: "native-country-catalogue", RecoveryModel: model})
	fields, err := b.recoverCurrentForm(t.Context(), page, known)
	require.NoError(t, err)
	require.Len(t, fields, 3)
	require.Zero(t, model.calls.Load())
	require.Len(t, fields[0].Options, 260, "the deterministic field retains the complete catalogue")
	a := &formStructureAdapter{page: page, known: known}
	snapshot, err := a.Capture(t.Context(), formStructureFixtureRequest())
	require.NoError(t, err)
	require.Less(t, len(a.observation.Nodes), 20)
	require.NotContains(t, string(snapshot.Data), "private-candidate@example.com")
	controls := 0
	for _, node := range a.observation.Nodes {
		if node.Editable && node.Known {
			controls++
		}
	}
	require.Equal(t, 3, controls, "all contact controls survive catalogue compaction")
}

func TestFormProjectionCompactNativeCatalogueStillChecksFullFreshness(t *testing.T) {
	for _, mutation := range []string{
		`document.querySelector('#country option[value="country-259"]').textContent='Changed option meaning'`,
		`const option=document.querySelector('#country option[value="country-259"]');option.replaceWith(option.cloneNode(true))`,
		`document.querySelector('#country optgroup').disabled=true`,
	} {
		page := rodTestPage(t, nativeCountryCatalogueFixture())
		a := &formStructureAdapter{page: page, known: evalScanFields(t, page)}
		snapshot, err := a.Capture(t.Context(), formStructureFixtureRequest())
		require.NoError(t, err)
		_, err = page.Eval(`()=>{document.getElementById('country').value='country-50'}`)
		require.NoError(t, err)
		fresh, err := page.Eval(jsFormStructureCurrent, snapshot.ID)
		require.NoError(t, err)
		require.True(t, fresh.Value.Bool(), "changing the selected answer does not change the option catalogue")
		_, err = page.Eval("()=>{" + mutation + "}")
		require.NoError(t, err)
		fresh, err = page.Eval(jsFormStructureCurrent, snapshot.ID)
		require.NoError(t, err)
		require.False(t, fresh.Value.Bool(), "even the final compacted option and group retain independent freshness checks")
	}
}

func TestFormProjectionChangedCatalogueBeforeCaptureCannotUseOldKnownChoices(t *testing.T) {
	page := rodTestPage(t, nativeCountryCatalogueFixture())
	known := evalScanFields(t, page)
	_, err := page.Eval(`()=>document.querySelector('#country option[value="country-259"]').textContent='Changed option meaning'`)
	require.NoError(t, err)
	a := &formStructureAdapter{page: page, known: known}
	_, err = a.Capture(t.Context(), formStructureFixtureRequest())
	require.Equal(t, recovery.BudgetExceeded, recovery.ErrorCode(err), "a stale known catalogue cannot hide unknown option evidence")
}
