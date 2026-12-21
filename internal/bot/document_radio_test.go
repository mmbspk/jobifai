package bot

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestScanDocumentLibraryDoesNotGenerateCandidateQuestion(t *testing.T) {
	page := rodTestPage(t, `<html><body><div class="jobs-easy-apply-modal" role="dialog">
 <fieldset><legend>tailored-resume-123.pdf</legend>
 <label><input type="radio" name="docs"><p>PDF</p></label>
 <label><input type="radio" name="docs"><p>PDF</p></label></fieldset>
 <fieldset><legend>Which file format do you prefer?</legend>
 <label><input type="radio" name="format"><p>PDF</p></label>
 <label><input type="radio" name="format"><p>DOCX</p></label></fieldset>
 <fieldset><legend>required.pdf</legend><label><input type="radio" required name="required"><p>PDF</p></label></fieldset>
 </div></body></html>`)
	var names []string
	for _, f := range evalScanFields(t, page) {
		if f.Type == "radio" {
			names = append(names, f.Name)
		}
	}
	require.ElementsMatch(t, []string{"format", "required"}, names)
}
