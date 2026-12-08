package bot

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/recovery"
)

func TestLinkedInNativePaginationPendingScopeCannotBroadenCriteria(t *testing.T) {
	base := "https://www.linkedin.com/jobs/search-results/?keywords=Engineer&geoId=104123456"
	req := searchRecoveryRequest{Platform: "linkedin", ExpectedURL: base + "&f_TPR=r604800&f_SAL=f_SA_id_227001:277001", Keyword: "Engineer"}
	require.True(t, linkedInNativePaginationScopePending(req, base))
	require.True(t, linkedInNativePaginationScopePending(req, base+"&start=25&referralSearchId=tracking"))
	require.True(t, linkedInNativePaginationScopePending(req, base+"&f_TPR=r604800"))
	for _, current := range []string{
		strings.Replace(base, "Engineer", "Another", 1),
		strings.Replace(base, "104123456", "999", 1),
		base + "&f_TPR=r86400",
		base + "&f_SAL=f_SA_id_227001:999",
		base + "&f_OTHER=unknown",
		base + "&f_WT=1",
		base + "&keywords=Another",
		strings.Replace(base, "www.linkedin.com", "outside.example", 1),
		strings.Replace(base, "https://", "http://", 1),
		strings.Replace(base, "/jobs/search-results/", "/jobs/view/111/", 1),
		req.ExpectedURL,
	} {
		require.False(t, linkedInNativePaginationScopePending(req, current), current)
	}
	req.ExpectedURL += "&other_filter=declared"
	require.False(t, linkedInNativePaginationScopePending(req, base), "an unfamiliar declared filter cannot be omitted")
}

func TestLinkedInNativeNextWaitsForHydratedQueryWithoutReplay(t *testing.T) {
	for _, variant := range []string{"delayed native query", "persistent partial query", "different geography", "extra filter", "signed out", "generic next"} {
		t.Run(variant, func(t *testing.T) {
			req := searchRecoveryRequest{Platform: "linkedin", ExpectedURL: "https://www.linkedin.com/jobs/search-results/?keywords=Engineer&geoId=104123456&f_TPR=r604800&f_SAL=f_SA_id_227001:277001", Keyword: "Engineer"}
			button := `<button id="forward" data-testid="pagination-controls-next-button-visible">Next</button>`
			if variant == "generic next" {
				button = `<button id="forward">Next</button>`
			}
			script := fmt.Sprintf(`<script>const variant=%q,button=document.getElementById('forward');window.nexts=0;button.onclick=()=>{window.nexts++;const final=new URL(location.href);final.searchParams.set('start','25');const partial=new URL(final);partial.searchParams.delete('f_TPR');partial.searchParams.delete('f_SAL');partial.searchParams.delete('start');if(variant==='different geography')partial.searchParams.set('geoId','999');if(variant==='extra filter')partial.searchParams.set('other_filter','changed');if(variant==='signed out')document.getElementById('global-nav').outerHTML='<a href="/login">Sign in</a>';history.replaceState({},'',partial);button.disabled=true;if(variant!=='persistent partial query')setTimeout(()=>{history.replaceState({},'',final);const card=document.querySelector('[data-job-id]');card.setAttribute('data-job-id','222');card.setAttribute('componentkey','job-card-component-ref-222');card.querySelector('a').href='https://www.linkedin.com/jobs/view/222/';},1200);};</script>`, variant)
			html := strings.Replace(pipelineGuardKnownHTML("linkedin"), "</main>", `<nav aria-label="Pagination">`+button+`</nav></main>`+script, 1)
			br := workerFixtureBrowser(t, func(string) string { return html })
			page := navigateAndWait(t, br, req.ExpectedURL)
			model := &searchFixtureModel{mode: "next"}
			jobs, err := New(Config{RecoveryModel: model}).collectSearchResults(t.Context(), page, req, 40, "Adelaide")
			if variant == "delayed native query" {
				require.NoError(t, err)
				require.Len(t, jobs, 2)
				require.Equal(t, "222", jobs[1].ID)
				require.Zero(t, model.proposals.Load())
			} else {
				require.Error(t, err)
				require.Len(t, jobs, 1, "partial or conflicting criteria cannot expose next-page jobs")
				if variant == "persistent partial query" {
					require.Equal(t, recovery.NoProgress, recovery.ErrorCode(err))
				}
			}
			nexts, err := page.Eval(`()=>window.nexts`)
			require.NoError(t, err)
			require.Equal(t, 1, nexts.Value.Int(), "a dispatched Next must never replay")
		})
	}
}
