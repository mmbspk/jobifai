package bot

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNativeCheckboxAccessibleCaptionAndOptionalTopChoice(t *testing.T) {
	for _, variant := range []string{"optional native promotion", "required native question", "checked native promotion", "generic aria label", "aria labelledby", "duplicate aria label IDs", "hidden optional heading", "foreign jobsite"} {
		t.Run(variant, func(t *testing.T) {
			html := `<html><body><div role="dialog" class="jobs-easy-apply-modal"><h2>Mark this job as a top choice (Optional)</h2><div><input id="choice" type="checkbox" aria-label="Mark job as a top choice"></div><button>Review</button></div></body></html>`
			url := "https://www.linkedin.com/jobs/view/111/"
			switch variant {
			case "required native question":
				html = strings.Replace(html, `type="checkbox"`, `type="checkbox" required`, 1)
			case "checked native promotion":
				html = strings.Replace(html, `type="checkbox"`, `type="checkbox" checked`, 1)
			case "generic aria label":
				html = strings.Replace(html, `aria-label="Mark job as a top choice"`, `aria-label="I have Australian work rights"`, 1)
			case "aria labelledby", "duplicate aria label IDs":
				html = strings.Replace(html, `aria-label="Mark job as a top choice"`, `aria-labelledby="question"`, 1)
				html = strings.Replace(html, `<input`, `<span id="question">I have Australian work rights</span><input`, 1)
				if variant == "duplicate aria label IDs" {
					html = strings.Replace(html, `</div><button>`, `<span id="question">Different declaration</span></div><button>`, 1)
				}
			case "hidden optional heading":
				html = strings.Replace(html, `<h2>`, `<h2 hidden>`, 1)
			case "foreign jobsite":
				url = "https://www.seek.com.au/job/111"
			}
			br := workerFixtureBrowser(t, func(string) string { return html })
			page := navigateAndWait(t, br, url)
			fields := evalScanFieldsOpts(t, page, map[string]interface{}{"includeAnsweredFields": true})
			if variant == "optional native promotion" {
				require.Empty(t, fields)
				snap := captureStepSnapshot(fields, nil, "linkedin", 2, "fixture")
				interp, err := (&StepInterpreter{}).InterpretStep(context.Background(), snap, basicProfile())
				require.NoError(t, err)
				require.False(t, interp.Paused)
				require.False(t, interp.LLMUsed)
			} else {
				require.Len(t, fields, 1)
				if variant == "duplicate aria label IDs" {
					require.Empty(t, fields[0].Question)
				} else {
					require.NotEmpty(t, fields[0].Question)
				}
			}
			value, err := page.Eval(jsCaptureOwnedFormStructure, fields)
			require.NoError(t, err)
			var observation formStructureObservation
			require.NoError(t, json.Unmarshal([]byte(value.Value.String()), &observation))
			found := false
			for _, node := range observation.Nodes {
				if node.Tag == "input" && node.Type == "checkbox" {
					found = true
					require.Equal(t, variant == "optional native promotion", node.Document, "recovery must use the same account-preference exclusion as scanning")
				}
			}
			require.True(t, found)
			checked, err := page.Eval(`()=>document.getElementById('choice').checked`)
			require.NoError(t, err)
			require.Equal(t, variant == "checked native promotion", checked.Value.Bool(), "scanning must not spend or alter a top-choice selection")
		})
	}
}
