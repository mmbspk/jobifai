package bot

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestFormProjectionLongDisplayContextDoesNotHideQuestionsOrTailChanges(t *testing.T) {
	background := strings.Repeat("Background explanation. ", 300)
	question := "Describe your relevant experience. " + strings.Repeat("Include only supported details. ", 30) + "Do not disclose confidential information."
	page := rodTestPage(t, `<form data-testid="quick-apply-form"><p id="background">`+background+`</p><label id="question" for="answer">`+question+`</label><textarea id="answer"></textarea><span id="filename">old-resume.pdf</span></form>`)
	adapter := &formStructureAdapter{page: page, known: evalScanFields(t, page)}
	snapshot, err := adapter.Capture(t.Context(), formStructureFixtureRequest())
	require.NoError(t, err)
	var found bool
	for _, node := range adapter.observation.Nodes {
		if node.Tag == "textarea" {
			found = true
			require.Equal(t, question, node.Label)
		}
	}
	require.True(t, found)
	current, err := page.Eval(jsFormStructureCurrent, snapshot.ID)
	require.NoError(t, err)
	require.True(t, current.Value.Bool())
	_, err = page.Eval(`()=>document.getElementById('filename').textContent='new-resume.pdf'`)
	require.NoError(t, err)
	current, err = page.Eval(jsFormStructureCurrent, snapshot.ID)
	require.NoError(t, err)
	require.True(t, current.Value.Bool(), "document values have their separate approved-file witness")
	_, err = page.Eval(`()=>document.getElementById('background').textContent+=' Changed tail.'`)
	require.NoError(t, err)
	current, err = page.Eval(jsFormStructureCurrent, snapshot.ID)
	require.NoError(t, err)
	require.False(t, current.Value.Bool(), "clipping display context cannot hide a later DOM change")
}

func TestFormProjectionOversizedQuestionStillFailsClosed(t *testing.T) {
	page := rodTestPage(t, `<form data-testid="quick-apply-form"><label for="answer">`+strings.Repeat("Required condition. ", 300)+`</label><textarea id="answer"></textarea></form>`)
	_, err := (&formStructureAdapter{page: page}).Capture(t.Context(), formStructureFixtureRequest())
	require.Error(t, err, "a question that cannot be captured in full remains held")
}
