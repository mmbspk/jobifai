package bot

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/recovery"
)

func TestLinkedInNativeSearchExactTotalRequiresOwnedCompleteSettledInventory(t *testing.T) {
	for _, tc := range []struct {
		name, header, extra string
		end                 bool
	}{
		{"exact single page", "1 result", "", true},
		{"plural total", "1 results", "", true},
		{"incomplete page", "2 results", "", false},
		{"approximate total", "1+ results", "", false},
		{"no inventory", "0 results", "", false},
		{"loading", "1 result", `<p role="status">Loading results</p>`, false},
		{"incomplete extra row", "1 result", `<article data-job-id="222"><p>Another employer</p></article>`, false},
		{"competing total", "1 result", `<div componentkey="searchResultsHeaderComponent"><p>2 results</p></div>`, false},
		{"hidden competing total", "1 result", `<div hidden componentkey="searchResultsHeaderComponent"><p>2 results</p></div>`, true},
		{"detail total excluded", "1 result", `<section aria-label="Job details"><div componentkey="searchResultsHeaderComponent"><p>2 results</p></div></section>`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			header := `<header><div componentkey="searchResultsHeaderComponent"><p>` + tc.header + `</p><p>Adelaide, SA</p></div></header>`
			html := strings.Replace(pipelineGuardKnownHTML("linkedin"), "<main>", "<main>"+header, 1)
			html = strings.Replace(html, "</main>", tc.extra+"</main>", 1)
			br := workerFixtureBrowser(t, func(string) string { return html })
			req := searchFixtureRequest("linkedin")
			page := navigateAndWait(t, br, req.ExpectedURL)
			// Native single-page completion needs neither a model request nor an action.
			ctx := recovery.WithBudget(t.Context(), 0, 0)
			advanced, end, err := New(Config{}).advanceSearchResults(ctx, page, req)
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

func TestLinkedInNativeSearchTotalDoesNotHideForwardControlOrAdoptUnownedHeader(t *testing.T) {
	for _, extra := range []string{
		`<header><p>1 result</p></header>`,
		`<aside><div componentkey="searchResultsHeaderComponent"><p>1 result</p></div></aside>`,
		`<div componentkey="searchResultsHeaderComponent"><p>1 result</p></div><button aria-label="View next page">Next</button>`,
	} {
		br := workerFixtureBrowser(t, func(string) string {
			return strings.Replace(pipelineGuardKnownHTML("linkedin"), "</main>", extra+"</main>", 1)
		})
		req := searchFixtureRequest("linkedin")
		page := navigateAndWait(t, br, req.ExpectedURL)
		advanced, end, err := New(Config{}).advanceSearchResults(recovery.WithBudget(t.Context(), 0, 0), page, req)
		require.Error(t, err)
		require.False(t, advanced)
		require.False(t, end)
	}
}

func TestLinkedInNativeSearchTotalWitnessIsFreshAtExecution(t *testing.T) {
	html := strings.Replace(pipelineGuardKnownHTML("linkedin"), "<main>", `<main><header><div componentkey="searchResultsHeaderComponent"><p>1 result</p></div></header>`, 1)
	br := workerFixtureBrowser(t, func(string) string { return html })
	req := searchFixtureRequest("linkedin")
	req.Action = "advance"
	page := navigateAndWait(t, br, req.ExpectedURL)
	origin, err := searchOrigin(req.Platform, req.ExpectedURL)
	require.NoError(t, err)
	scope := recovery.Scope{Stage: recovery.Search, Platform: req.Platform, Origin: origin, UserID: "total-witness"}
	adapter := &searchRecoveryAdapter{bot: New(Config{}), page: page, request: req, scope: scope}
	snapshot, err := adapter.CaptureNativeNext(t.Context(), recovery.Request{Scope: scope})
	require.NoError(t, err)
	data, err := searchData(snapshot)
	require.NoError(t, err)
	var endRef string
	for _, node := range data.Nodes {
		if node.End {
			endRef = node.Ref
		}
	}
	require.NotEmpty(t, endRef)
	raw, err := json.Marshal(searchRecoveryPlan{Mode: "end", EndRef: endRef})
	require.NoError(t, err)
	plan := recovery.Plan{SnapshotID: snapshot.ID, Data: raw}
	require.NoError(t, adapter.Validate(t.Context(), snapshot, plan))
	_, err = page.Eval(`()=>{document.querySelector('[componentkey="searchResultsHeaderComponent"] p').textContent='2 results'}`)
	require.NoError(t, err)
	_, err = adapter.Execute(t.Context(), snapshot, plan)
	require.Equal(t, recovery.Stale, recovery.ErrorCode(err))
}
