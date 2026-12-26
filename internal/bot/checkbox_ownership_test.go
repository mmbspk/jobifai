package bot

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCheckboxOwnershipLargeNativeFieldset(t *testing.T) {
	var body strings.Builder
	body.WriteString(`<section><p>What is your country of citizenship? Select all citizenships you have at the moment.*</p><fieldset><div>`)
	for i := 1; i <= 196; i++ {
		fmt.Fprintf(&body, `<div><div><div><input type="checkbox" id="country:%[1]d"><label for="country:%[1]d"></label></div><p>Country %[1]d</p></div></div>`, i)
	}
	body.WriteString(`</div></fieldset></section><label for="privacy">Data Retention*</label><select id="privacy" required><option value="">Select</option><option>Yes</option><option>No</option></select>`)
	for _, platform := range []string{"linkedin", "seek"} {
		t.Run(platform, func(t *testing.T) {
			markup := `<form data-testid="quick-apply-form">` + body.String() + `</form>`
			if platform == "linkedin" {
				markup = `<div class="jobs-easy-apply-modal" role="dialog">` + body.String() + `</div>`
			}
			page := rodTestPage(t, "<html><body>"+markup+"</body></html>")
			b := newTestBot(t)
			legacy, err := b.scanLegacyStep(t.Context(), page, FillFormStepOpts{})
			require.NoError(t, err)
			adaptive, _, err := b.scanAdaptiveStep(t.Context(), page)
			require.NoError(t, err)
			for _, fields := range [][]formField{legacy.fields, adaptive} {
				require.Len(t, fields, 2)
				require.Equal(t, "checkbox", fields[0].Type)
				require.True(t, fields[0].Required)
				require.Contains(t, fields[0].Question, "country of citizenship")
				require.Len(t, fields[0].Options, 196)
				require.Contains(t, fields[1].Question, "Data Retention")
				snap := captureStepSnapshot(fields, nil, platform, 0, "")
				require.False(t, snap.Truncated)
				require.True(t, snap.Fields[0].Truncated)
				expanded, ok := expandInterpretationOptions(snap.Fields[0])
				require.True(t, ok)
				require.Len(t, expanded.Options, 196)
				require.Equal(t, "Country 196", expanded.Options[195])
			}
			f := captureStepSnapshot(adaptive, nil, platform, 0, "").Fields[0]
			result := fillAdaptiveControl(t.Context(), page, f, "Country 1, Country 196")
			require.NoError(t, result.Err)
			require.True(t, result.Filled)
			require.Equal(t, "country:1,country:196", page.MustEval(`()=>[...document.querySelectorAll('input:checked')].map(x=>x.id).join(',')`).String())
			page.MustEval(`()=>document.getElementById("country:195").parentNode.nextElementSibling.textContent="Changed"`)
			require.Error(t, fillAdaptiveControl(t.Context(), page, f, "Country 2").Err)
			require.False(t, page.MustEval(`()=>document.getElementById("country:2").checked`).Bool())
		})
	}
}

func TestCheckboxOwnershipBoundaries(t *testing.T) {
	page := rodTestPage(t, `<html><body><form data-testid="quick-apply-form">
 <fieldset><legend>First question</legend><label><input type="checkbox" name="choice" id="one">One</label><label><input type="checkbox" name="choice" id="two">Two</label></fieldset>
 <fieldset><legend>Second question</legend><label><input type="checkbox" name="choice" id="three">Three</label><label><input type="checkbox" name="choice" id="four">Four</label></fieldset>
 <fieldset><label><input type="checkbox" id="privacy">I agree to the privacy policy</label><label><input type="checkbox" id="contact">Contact my references</label></fieldset>
 <fieldset><legend>Interests</legend><label><input type="checkbox" id="news">News</label><label><input type="checkbox" id="follow-company-checkbox">Follow company</label></fieldset>
 </form></body></html>`)
	fields := evalScanFields(t, page)
	require.Len(t, fields, 5)
	for i, want := range []string{"First question", "Second question", "I agree to the privacy policy", "Contact my references", "Interests"} {
		require.Equal(t, want, fields[i].Question)
	}
	require.Equal(t, []string{"One", "Two"}, fields[0].optionLabels())
	require.Equal(t, []string{"Three", "Four"}, fields[1].optionLabels())
	require.Equal(t, []string{"News"}, fields[4].optionLabels())
	page.MustEval(`()=>{document.getElementById('one').checked=true;document.getElementById('two').checked=true}`)
	require.Len(t, evalScanFields(t, page), 4)
	require.Len(t, evalScanFieldsOpts(t, page, map[string]interface{}{"includeAnsweredFields": true}), 5)
}

func TestCheckboxOwnershipPreservesStepLimit(t *testing.T) {
	var body strings.Builder
	for i := 0; i <= maxSnapFields; i++ {
		fmt.Fprintf(&body, `<fieldset><legend>Question %d</legend><label><input type="checkbox" id="a%d">A</label><label><input type="checkbox" id="b%d">B</label></fieldset>`, i, i, i)
	}
	page := rodTestPage(t, `<html><body><form data-testid="quick-apply-form">`+body.String()+`</form></body></html>`)
	fields := evalScanFields(t, page)
	require.Len(t, fields, maxSnapFields+1)
	require.True(t, captureStepSnapshot(fields, nil, "seek", 0, "").Truncated)
}
