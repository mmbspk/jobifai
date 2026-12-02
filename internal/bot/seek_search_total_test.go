package bot

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/recovery"
)

func TestSeekNativeSearchExactTotalEstablishesSinglePageEnd(t *testing.T) {
	for _, tc := range []struct {
		name, counter string
		end           bool
	}{
		{"exact total", "1 job", true},
		{"incomplete total", "2 jobs", false},
		{"approximate total", "1+ jobs", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			html := strings.Replace(pipelineGuardKnownHTML("seek"), "</main>", "<span data-automation=jobCounter>"+tc.counter+"</span></main>", 1)
			br := workerFixtureBrowser(t, func(string) string { return html })
			req := searchFixtureRequest("seek")
			page := navigateAndWait(t, br, req.ExpectedURL)
			advanced, end, err := New(Config{}).advanceSearchResults(t.Context(), page, req)
			require.False(t, advanced)
			require.Equal(t, tc.end, end)
			if tc.end {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
			}
		})
	}
}

func TestSeekNativeSearchNumberedLinksDoNotCompeteWithNext(t *testing.T) {
	req := searchFixtureRequest("seek")
	first := strings.Replace(pipelineGuardKnownHTML("seek"), "</main>", `<nav aria-label="Pagination"><a href="?keywords=Engineer&amp;where=Adelaide&amp;page=2">2</a><a href="?keywords=Engineer&amp;where=Adelaide&amp;page=3">3</a><a href="?keywords=Engineer&amp;where=Adelaide&amp;page=2" onclick="localStorage.setItem('nativeNext',String(event.isTrusted))">Next</a></nav></main>`, 1)
	last := strings.ReplaceAll(pipelineGuardKnownHTML("seek"), "111", "222")
	br := workerFixtureBrowser(t, func(target string) string {
		if strings.Contains(target, "page=2") {
			return last
		}
		return first
	})
	page := navigateAndWait(t, br, req.ExpectedURL)
	advanced, end, err := New(Config{}).advanceSearchResults(t.Context(), page, req)
	require.NoError(t, err)
	require.True(t, advanced)
	require.False(t, end)
	state, err := page.Eval(`()=>localStorage.getItem('nativeNext')`)
	require.NoError(t, err)
	require.Equal(t, "true", state.Value.String())
}

func TestSeekNativeSearchConflictingNextDestinationsRemainHeld(t *testing.T) {
	req := searchFixtureRequest("seek")
	html := strings.Replace(pipelineGuardKnownHTML("seek"), "</main>", `<nav><a href="?keywords=Engineer&amp;where=Adelaide&amp;page=2" onclick="window.unexpected=true;event.preventDefault()">Next</a><a href="?keywords=Engineer&amp;where=Adelaide&amp;pageNumber=2" onclick="window.unexpected=true;event.preventDefault()">Next</a></nav></main>`, 1)
	br := workerFixtureBrowser(t, func(string) string { return html })
	page := navigateAndWait(t, br, req.ExpectedURL)
	advanced, end, err := New(Config{}).advanceSearchResults(t.Context(), page, req)
	require.Equal(t, recovery.InvalidPlan, recovery.ErrorCode(err))
	require.False(t, advanced)
	require.False(t, end)
	state, err := page.Eval(`()=>!!window.unexpected`)
	require.NoError(t, err)
	require.False(t, state.Value.Bool())
}
