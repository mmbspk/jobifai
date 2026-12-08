package bot

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestFormProjectionNamedWrapperChangeInvalidatesContext(t *testing.T) {
	page := rodTestPage(t, `<form data-testid="quick-apply-form"><div id="record" aria-label="Employment history"><label id="caption">End date</label><div role="textbox" contenteditable="true" aria-labelledby="caption" style="min-height:30px"></div></div></form>`)
	adapter := &formStructureAdapter{page: page}
	snapshot, err := adapter.Capture(t.Context(), formStructureFixtureRequest())
	require.NoError(t, err)
	before, err := page.Eval(jsFormStructureCurrent, snapshot.ID)
	require.NoError(t, err)
	require.True(t, before.Value.Bool())
	_, err = page.Eval(`()=>document.getElementById('record').setAttribute('aria-label','Education history')`)
	require.NoError(t, err)
	current, err := page.Eval(jsFormStructureCurrent, snapshot.ID)
	require.NoError(t, err)
	require.False(t, current.Value.Bool(), "named record context must stay bound to the captured question")
}

func TestSearchLoadingVariantsDoNotEstablishEnd(t *testing.T) {
	for _, status := range []string{
		`<span role="status">Loading new results…</span>`,
		`<span role="status">Loading more jobs…</span>`,
		`<span role="status">Searching for matching jobs…</span>`,
		`<span role="progressbar" aria-label="Fetching new results" style="display:block;width:20px;height:20px"></span>`,
		`<span role="progressbar" style="display:block;width:20px;height:20px"></span>`,
	} {
		t.Run(status, func(t *testing.T) {
			request := searchFixtureRequest("seek")
			markup := strings.Replace(pipelineGuardKnownHTML("seek"), "</main>", status+`<nav aria-label="Pagination"><button disabled>Next</button></nav></main>`, 1)
			browser := workerFixtureBrowser(t, func(string) string { return markup })
			page := navigateAndWait(t, browser, request.ExpectedURL)
			bot := New(Config{UserID: "loading-boundary"})
			_, end, _ := bot.advanceSearchResults(t.Context(), page, request)
			require.False(t, end, "disabled Next cannot establish end while owned results are loading")
		})
	}
}
