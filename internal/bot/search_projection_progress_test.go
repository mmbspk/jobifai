package bot

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/recovery"
)

func TestSearchFailureMetadataExcludesValuesAndUntrustedLabels(t *testing.T) {
	err := recovery.Fail(recovery.Exhausted, recovery.FailWithDiagnostic(recovery.Rejected, []byte(`{"question":"Private Candidate","url":"https://private.invalid/?token=secret"}`)))
	metadata := searchRecoveryFailureMetadata(searchRecoveryRequest{Action: "Private Candidate", Keyword: "Private Role", ExpectedURL: "https://private.invalid/?token=secret"}, err, recovery.Metrics{Captures: 3, Proposals: 2, Actions: 1}, searchRecoveryData{Nodes: []searchRecoveryNode{{Text: "Private Role", Href: "https://private.invalid/123", JobID: "123"}}, CaptureNodes: 700, CaptureDepth: 40, TruncationReason: "Private Candidate"})
	raw, marshalErr := json.Marshal(metadata)
	require.NoError(t, marshalErr)
	require.Equal(t, recovery.Exhausted, metadata.Code)
	require.Equal(t, recovery.Rejected, metadata.CauseCode)
	require.Equal(t, "read", metadata.Action)
	require.Empty(t, metadata.ProjectionBound)
	for _, value := range []string{"Private", "https://", "token", "secret", "123"} {
		require.NotContains(t, string(raw), value)
	}
}

func TestSearchFailureMetadataPreservesSafeInvalidVerdictCause(t *testing.T) {
	err := recovery.Fail(recovery.Exhausted, recovery.Fail(recovery.InvalidVerdict, nil))
	metadata := searchRecoveryFailureMetadata(searchRecoveryRequest{}, err, recovery.Metrics{}, searchRecoveryData{})
	require.Equal(t, recovery.Exhausted, metadata.Code)
	require.Equal(t, recovery.InvalidVerdict, metadata.CauseCode)
}

func TestSeekNativeDisabledNextDuringLoadingDoesNotClaimEnd(t *testing.T) {
	req := searchFixtureRequest("seek")
	html := strings.Replace(pipelineGuardKnownHTML("seek"), "</main>", `<span role="status">Loading results</span><nav aria-label="Pagination"><button disabled>Next</button></nav></main>`, 1)
	br := workerFixtureBrowser(t, func(string) string { return html })
	page := navigateAndWait(t, br, req.ExpectedURL)
	b := New(Config{UserID: "loading-native-end"})
	advanced, end, err := b.advanceSearchResults(t.Context(), page, req)
	require.Error(t, err)
	require.False(t, advanced)
	require.False(t, end)
}

func TestSeekNativeNextRechecksChangedForwardHrefAfterHover(t *testing.T) {
	req := searchFixtureRequest("seek")
	html := strings.Replace(pipelineGuardKnownHTML("seek"), "</main>", `<nav aria-label="Pagination"><a id="next" href="?keywords=Engineer&amp;where=Adelaide&amp;page=2" onmouseenter="this.href='?keywords=Engineer&amp;where=Adelaide&amp;page=99'" onclick="window.fixtureClicked=true;event.preventDefault()">Next</a></nav></main>`, 1)
	br := workerFixtureBrowser(t, func(string) string { return html })
	page := navigateAndWait(t, br, req.ExpectedURL)
	b := New(Config{UserID: "href-native-next"})
	advanced, end, err := b.advanceSearchResults(t.Context(), page, req)
	require.Equal(t, recovery.Stale, recovery.ErrorCode(err))
	require.False(t, advanced)
	require.False(t, end)
	probe, err := page.Eval("()=>!!window.fixtureClicked")
	require.NoError(t, err)
	require.False(t, probe.Value.Bool())
}

func TestSeekNativePaginationIgnoresDenseDecorations(t *testing.T) {
	model := &searchFixtureModel{mode: "next"}
	b := New(Config{UserID: "dense-native-pagination", RecoveryModel: model})
	req := searchFixtureRequest("seek")
	decorations := strings.Repeat("<span>Decoration</span>", 650) + "<svg>" + strings.Repeat("<path d='M0 0L1 1'/>", 650) + "</svg>"
	first := strings.Replace(pipelineGuardKnownHTML("seek"), "</main>", decorations+`<nav aria-label="Pagination"><a href="?keywords=Engineer&amp;where=Adelaide&amp;page=2">Next</a></nav></main>`, 1)
	last := strings.ReplaceAll(pipelineGuardKnownHTML("seek"), "111", "222")
	last = strings.Replace(last, "</main>", `<nav aria-label="Pagination"><button disabled>Next</button></nav></main>`, 1)
	br := workerFixtureBrowser(t, func(target string) string {
		if strings.Contains(target, "page=2") {
			return last
		}
		return first
	})
	page := navigateAndWait(t, br, req.ExpectedURL)
	jobs, err := b.collectSearchResults(t.Context(), page, req, 40, "Adelaide")
	require.NoError(t, err)
	require.Len(t, jobs, 2)
	require.Equal(t, "111", jobs[0].ID)
	require.Equal(t, "222", jobs[1].ID)
	require.Zero(t, model.proposals.Load(), "known native Next/end use independent compact evidence")
	require.Zero(t, model.verifications.Load())
}

func TestSearchProjectionPreservesDeepOwnedRowsWithoutEmptyWrappers(t *testing.T) {
	req := searchFixtureRequest("seek")
	html := searchFixtureHTML("seek", "111", "Engineer", "Employer", "article")
	html = strings.Replace(html, `<section role="list"`, strings.Repeat("<div><span></span>", 80)+`<section role="list"`, 1)
	html = strings.Replace(html, "</section>", "</section>"+strings.Repeat("</div>", 80), 1)
	html = strings.Replace(html, "</main>", strings.Repeat("<span>Decoration</span>", 650)+"</main>", 1)
	model := &searchFixtureModel{}
	b := New(Config{UserID: "semantic-projection", RecoveryModel: model})
	br := workerFixtureBrowser(t, func(string) string { return html })
	page := navigateAndWait(t, br, req.ExpectedURL)
	result, err := b.recoverSearch(t.Context(), page, req)
	require.NoError(t, err)
	require.Len(t, result.Jobs, 1)
	require.Equal(t, "111", result.Jobs[0].ID)
	require.EqualValues(t, 1, model.proposals.Load())
	probe, err := page.Eval(`()=>({nodes:globalThis.__jobifaiSearchRecoveryV1.data.nodes.length,truncated:globalThis.__jobifaiSearchRecoveryV1.data.truncated})`)
	require.NoError(t, err)
	require.False(t, probe.Value.Get("truncated").Bool())
	require.Less(t, probe.Value.Get("nodes").Int(), 30)
}

func TestSearchIntermediateScrollIsVerifiedAndReusedWithoutPageClaim(t *testing.T) {
	req := searchFixtureRequest("seek")
	req.Action = "advance"
	model := &searchFixtureModel{mode: "scroll", waitPending: true}
	b := New(Config{UserID: "intermediate-scroll", RecoveryModel: model, RecoveryStore: &recovery.MemoryStore{}})
	html := strings.Replace(searchFixtureHTML("seek", "111", "Engineer", "Employer", "article"), "</main>", "<div style='height:6000px'></div></main>", 1)
	br := workerFixtureBrowser(t, func(target string) string {
		if strings.Contains(target, "page=2") {
			return strings.ReplaceAll(html, "111", "222")
		}
		return html
	})
	page := navigateAndWait(t, br, req.ExpectedURL)
	first, err := b.recoverSearch(t.Context(), page, req)
	require.NoError(t, err)
	require.True(t, first.Scrolled)
	require.True(t, first.NeedsRescan)
	require.False(t, first.Advanced)
	require.False(t, first.Empty)
	require.False(t, first.End)
	require.Empty(t, first.Jobs)
	require.NotEmpty(t, first.MethodID)
	probe, err := page.Eval("()=>window.scrollY")
	require.NoError(t, err)
	require.Greater(t, probe.Value.Int(), 0)
	b.cfg.RecoveryModel = nil
	page = navigateAndWait(t, br, req.ExpectedURL+"&page=2")
	warm, err := b.recoverSearch(t.Context(), page, req)
	require.NoError(t, err)
	require.True(t, warm.Scrolled)
	require.False(t, warm.Advanced)
	require.Equal(t, first.MethodID, warm.MethodID)
	require.EqualValues(t, 1, model.proposals.Load())
}

func TestSearchCollectionRescansIntermediateScrollUntilLazyLoad(t *testing.T) {
	req := searchFixtureRequest("seek")
	model := &searchFixtureModel{mode: "scroll"}
	b := New(Config{UserID: "lazy-scroll", RecoveryModel: model, RecoveryStore: &recovery.MemoryStore{}})
	html := strings.Replace(pipelineGuardKnownHTML("seek"), "</main>", `<div style="height:2500px"></div><script>
 window.addEventListener('scroll',()=>{if(window.scrollY<900||window.fixtureLoading)return;window.fixtureLoading=true;setTimeout(()=>{const first=document.querySelector('article'),next=first.cloneNode(true);next.setAttribute('data-job-id','222');next.innerHTML=next.innerHTML.replaceAll('111','222');first.after(next);},100);});
 </script></main>`, 1)
	br := workerFixtureBrowser(t, func(string) string { return html })
	page := navigateAndWait(t, br, req.ExpectedURL)
	jobs, err := b.collectSearchResults(t.Context(), page, req, 2, "Adelaide")
	require.NoError(t, err)
	require.Len(t, jobs, 2)
	require.Equal(t, "111", jobs[0].ID)
	require.Equal(t, "222", jobs[1].ID)
	require.EqualValues(t, 1, model.proposals.Load(), "the verified scroll method is reused for the next viewport segment")
}

func TestSearchScrollCannotClaimProgressInUnrelatedRegion(t *testing.T) {
	req := searchFixtureRequest("seek")
	req.Action = "advance"
	html := strings.Replace(searchFixtureHTML("seek", "111", "Engineer", "Employer", "article"), "</main>", `<div data-component="unrelated-panel" style="height:100px;overflow:auto"><div style="height:1000px">Decoration</div></div></main>`, 1)
	model := &searchFixtureModel{mode: "scroll"}
	b := New(Config{UserID: "unrelated-scroll", RecoveryModel: model})
	br := workerFixtureBrowser(t, func(string) string { return html })
	page := navigateAndWait(t, br, req.ExpectedURL)
	result, err := b.recoverSearch(t.Context(), page, req)
	require.Error(t, err)
	require.False(t, result.Scrolled)
	require.False(t, result.Advanced)
	probe, err := page.Eval(`()=>document.querySelector('[data-component="unrelated-panel"]').scrollTop`)
	require.NoError(t, err)
	require.Zero(t, probe.Value.Int())
}

func TestSearchScrollVerifierRejectsOffsetDriftAfterCapture(t *testing.T) {
	req := searchFixtureRequest("seek")
	req.Action = "advance"
	html := strings.Replace(searchFixtureHTML("seek", "111", "Engineer", "Employer", "article"), "</main>", "<div style='height:6000px'></div></main>", 1)
	br := workerFixtureBrowser(t, func(string) string { return html })
	page := navigateAndWait(t, br, req.ExpectedURL)
	origin, err := searchOrigin(req.Platform, req.ExpectedURL)
	require.NoError(t, err)
	scope := recovery.Scope{Stage: recovery.Search, Platform: req.Platform, Origin: origin, UserID: "scroll-drift"}
	a := &searchRecoveryAdapter{page: page, request: req, scope: scope}
	snapshot, err := a.Capture(t.Context(), recovery.Request{Scope: scope})
	require.NoError(t, err)
	data, err := searchData(snapshot)
	require.NoError(t, err)
	var ref string
	for _, node := range data.Nodes {
		if node.DocumentScroll {
			ref = node.Ref
		}
	}
	require.NotEmpty(t, ref)
	raw, err := json.Marshal(searchRecoveryPlan{Mode: "scroll", ControlRef: ref, Amount: 500})
	require.NoError(t, err)
	plan := recovery.Plan{SnapshotID: snapshot.ID, Data: raw}
	require.NoError(t, a.Validate(t.Context(), snapshot, plan))
	evidence, err := a.Execute(t.Context(), snapshot, plan)
	require.NoError(t, err)
	_, err = page.Eval("()=>window.scrollBy(0,100)")
	require.NoError(t, err)
	require.Equal(t, recovery.Stale, recovery.ErrorCode(a.Verify(t.Context(), snapshot, plan, evidence)))
}
