package bot

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/recovery"
)

func pipelineGuardKnownHTML(platform string) string {
	header := `<header id="global-nav">Signed in</header>`
	card := `<article class="job-card-container" role="article" data-job-id="111" componentkey="job-card-component-ref-111"><h2><a class="job-card-list__title" data-part="title" href="https://www.linkedin.com/jobs/view/111/">Engineer</a></h2><p class="job-card-container__company-name" data-part="employer">Current employer</p><ul class="job-card-container__metadata-wrapper"><li><span data-part="location">Adelaide</span></li></ul></article>`
	if platform == "seek" {
		header = `<header data-automation="signed-in-nav">Signed in</header>`
		card = `<article role="article" data-job-id="111"><h2><a data-automation="jobTitle" data-part="title" href="https://au.seek.com/job/111">Engineer</a></h2><p data-automation="jobCompany" data-part="employer">Current employer</p><span data-automation="jobLocation" data-part="location">Adelaide</span><time datetime="2026-11-30">Today</time></article>`
	}
	return `<!doctype html><html><body>` + header + `<main><section role="list" data-component="vacancy-list">` + card + `</section></main></body></html>`
}

func TestSearchPipelineGuards_NativeSearchRequiresVisibleAuthentication(t *testing.T) {
	for _, platform := range []string{"linkedin", "seek"} {
		for _, guest := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/guest=%v", platform, guest), func(t *testing.T) {
				req := searchFixtureRequest(platform)
				html := pipelineGuardKnownHTML(platform)
				if guest {
					start := strings.Index(html, "<header")
					end := strings.Index(html, "</header>") + len("</header>")
					html = html[:start] + html[end:]
				} else {
					html = strings.Replace(html, "<header ", `<header style="display:none" `, 1)
				}
				model := &searchFixtureModel{}
				b := New(Config{UserID: "native-auth-guard", RecoveryModel: model})
				br := workerFixtureBrowser(t, func(string) string { return html })
				page := navigateAndWait(t, br, req.ExpectedURL)
				jobs, empty, err := b.readSearchBatch(t.Context(), page, req, "Adelaide")
				require.Error(t, err)
				require.Equal(t, recovery.AuthRequired, recovery.ErrorCode(err))
				require.Empty(t, jobs)
				require.False(t, empty)
				require.Zero(t, model.proposals.Load())
			})
		}
	}
}

func TestSearchPipelineGuards_NativeInventoryIncludesIncompleteRows(t *testing.T) {
	for _, variant := range []string{"zero-size native anchor", "subject-only row"} {
		t.Run(variant, func(t *testing.T) {
			req := searchFixtureRequest("linkedin")
			html := pipelineGuardKnownHTML("linkedin")
			second := `<article role="article"><h2><a data-part="title" href="https://www.linkedin.com/jobs/view/222/"></a></h2><p data-part="employer">Second employer</p><span data-part="location">Adelaide</span></article>`
			if variant == "subject-only row" {
				second = `<article role="article" data-job-id="222"><p data-part="employer">Second employer</p><span>Adelaide</span></article>`
			}
			html = strings.Replace(html, "</section>", second+"</section>", 1)
			model := &searchFixtureModel{}
			b := New(Config{UserID: "native-incomplete-guard", RecoveryModel: model})
			br := workerFixtureBrowser(t, func(string) string { return html })
			page := navigateAndWait(t, br, req.ExpectedURL)
			native := fetchLinkedInSearchJobs(page, "Adelaide")
			require.Len(t, native, 1, "fixture must leave the unfamiliar incomplete row outside known extraction")
			require.Equal(t, "111", native[0].ID)
			jobs, empty, err := b.readSearchBatch(t.Context(), page, req, "Adelaide")
			require.Error(t, err)
			require.Empty(t, jobs)
			require.False(t, empty)
			require.Zero(t, model.verifications.Load())
		})
	}
}

func TestSearchPipelineGuards_ConflictingSameNodeMarkersCannotBypassRecovery(t *testing.T) {
	req := searchFixtureRequest("linkedin")
	html := strings.Replace(
		pipelineGuardKnownHTML("linkedin"),
		"data-job-id=\"111\" componentkey=\"job-card-component-ref-111\"",
		"data-job-id=\"111\" componentkey=\"job-card-component-ref-999\"",
		1,
	)
	model := &searchFixtureModel{}
	b := New(Config{UserID: "native-conflict-guard", RecoveryModel: model})
	br := workerFixtureBrowser(t, func(string) string { return html })
	page := navigateAndWait(t, br, req.ExpectedURL)
	native := fetchLinkedInSearchJobs(page, "Adelaide")
	require.NotEmpty(t, native, "known extraction alone would return the conflicting card")

	jobs, empty, err := b.readSearchBatch(t.Context(), page, req, "Adelaide")
	require.Error(t, err)
	require.Equal(t, recovery.IdentityConflict, recovery.ErrorCode(err))
	require.Empty(t, jobs)
	require.False(t, empty)
	require.Zero(t, model.proposals.Load())
	require.Zero(t, model.verifications.Load())
}

func TestSearchPipelineGuards_NonSurfaceMarkerConflictDoesNotPoisonInventory(t *testing.T) {
	for _, conflict := range []string{
		`<article style="display:none" data-job-id="222" componentkey="job-card-component-ref-999"><p>Hidden recycled row</p></article>`,
		`<aside><article data-job-id="222" componentkey="job-card-component-ref-999"><p>Blocked recommendation</p></article></aside>`,
	} {
		req := searchFixtureRequest("linkedin")
		html := strings.Replace(pipelineGuardKnownHTML("linkedin"), "</section>", conflict+"</section>", 1)
		model := &searchFixtureModel{}
		b := New(Config{UserID: "non-surface-conflict-guard", RecoveryModel: model})
		br := workerFixtureBrowser(t, func(string) string { return html })
		page := navigateAndWait(t, br, req.ExpectedURL)

		jobs, empty, err := b.readSearchBatch(t.Context(), page, req, "Adelaide")
		require.NoError(t, err)
		require.Len(t, jobs, 1)
		require.False(t, empty)
	}
}

func TestSearchPipelineGuards_NativeNextNeverDispatchesAfterLostOwnership(t *testing.T) {
	for _, variant := range []string{"stopped", "query drift", "authentication lost", "aside control"} {
		t.Run(variant, func(t *testing.T) {
			req := searchFixtureRequest("linkedin")
			html := pipelineGuardKnownHTML("linkedin")
			button := `<nav aria-label="Pagination"><button aria-label="View next page" onclick="window.nativeNextDispatches=(window.nativeNextDispatches||0)+1">Next</button></nav>`
			if variant == "aside control" {
				button = "<aside>" + button + "</aside>"
			}
			html = strings.Replace(html, "</main>", button+"</main>", 1)
			model := &searchFixtureModel{mode: "next"}
			b := New(Config{UserID: "native-next-guard", RecoveryModel: model})
			br := workerFixtureBrowser(t, func(string) string { return html })
			page := navigateAndWait(t, br, req.ExpectedURL)
			jobs, _, err := b.readSearchBatch(t.Context(), page, req, "Adelaide")
			require.NoError(t, err)
			require.Len(t, jobs, 1)
			switch variant {
			case "stopped":
				b.Stop()
			case "query drift":
				_, err = page.Eval(`()=>history.pushState({},'','?keywords=Engineer&location=Sydney')`)
				require.NoError(t, err)
			case "authentication lost":
				_, err = page.Eval(`()=>document.querySelector('header').style.display='none'`)
				require.NoError(t, err)
			}
			advanced, end, err := b.advanceSearchResults(t.Context(), page, req)
			require.Error(t, err)
			require.False(t, advanced)
			require.False(t, end)
			dispatched, e := page.Eval(`()=>window.nativeNextDispatches||0`)
			require.NoError(t, e)
			require.Zero(t, dispatched.Value.Int())
			if variant == "stopped" {
				require.ErrorIs(t, err, context.Canceled)
			}
			if variant != "aside control" {
				require.Zero(t, model.proposals.Load())
			}
		})
	}
}

func TestSearchPipelineGuards_LoadingRescanNeverCountsAsAdvancement(t *testing.T) {
	req := searchFixtureRequest("linkedin")
	html := strings.Replace(pipelineGuardKnownHTML("linkedin"), "<main>", `<main aria-busy="true">`, 1)
	br := workerFixtureBrowser(t, func(string) string { return html })
	page := navigateAndWait(t, br, req.ExpectedURL)
	base := &searchFixtureModel{mode: "wait"}
	model := &searchWaitSettledModel{searchFixtureModel: base, page: page}
	b := New(Config{UserID: "native-wait-guard", RecoveryModel: model})
	advanced, end, err := b.advanceSearchResults(t.Context(), page, req)
	require.Error(t, err)
	require.False(t, advanced)
	require.False(t, end)
	ids, e := page.Eval(`()=>document.querySelector('[data-job-id]').getAttribute('data-job-id')`)
	require.NoError(t, e)
	require.Equal(t, "111", ids.Value.String())
}

func TestSearchPipelineGuards_CollectionBoundCannotReportCompletedSearch(t *testing.T) {
	req := searchFixtureRequest("linkedin")
	html := pipelineGuardKnownHTML("linkedin")
	html = strings.Replace(html, "</main>", `<nav aria-label="Pagination"><button id="forward" aria-label="View next page">Next</button></nav></main>`, 1)
	html = strings.Replace(html, "</body>", `<script>document.getElementById('forward').onclick=()=>{window.nativeNextDispatches=(window.nativeNextDispatches||0)+1;const card=document.querySelector('[data-job-id]'),id=Number(card.getAttribute('data-job-id'))+1;card.setAttribute('data-job-id',String(id));card.setAttribute('componentkey','job-card-component-ref-'+id);const link=card.querySelector('a');link.href='https://www.linkedin.com/jobs/view/'+id+'/';link.textContent='Engineer '+id;history.pushState({},'','?keywords=Engineer&location=Adelaide&page='+(window.nativeNextDispatches+1));};</script></body>`, 1)
	br := workerFixtureBrowser(t, func(string) string { return html })
	page := navigateAndWait(t, br, req.ExpectedURL)
	b := New(Config{UserID: "native-bound-guard"})
	jobs, err := b.collectSearchResults(t.Context(), page, req, 100, "Adelaide")
	require.Error(t, err, "ten-page budget is an incomplete search, even though current jobs remain usable")
	require.Len(t, jobs, 10)
	dispatched, e := page.Eval(`()=>window.nativeNextDispatches||0`)
	require.NoError(t, e)
	require.LessOrEqual(t, dispatched.Value.Int(), 10)
}

func TestSearchPipelineGuards_KnownNativeSearchSurvivesAdaptiveCaptureCaps(t *testing.T) {
	for _, variant := range []string{"deep wrappers", "many static nodes"} {
		t.Run(variant, func(t *testing.T) {
			req := searchFixtureRequest("linkedin")
			html := pipelineGuardKnownHTML("linkedin")
			if variant == "deep wrappers" {
				html = strings.Replace(html, `<section role="list"`, strings.Repeat("<div>", 40)+`<section role="list"`, 1)
				html = strings.Replace(html, "</section>", "</section>"+strings.Repeat("</div>", 40), 1)
			} else {
				html = strings.Replace(html, "</main>", strings.Repeat("<span>Decorative text</span>", 520)+"</main>", 1)
			}
			br := workerFixtureBrowser(t, func(string) string { return html })
			page := navigateAndWait(t, br, req.ExpectedURL)
			b := New(Config{UserID: "native-cap-guard"})
			jobs, empty, err := b.readSearchBatch(t.Context(), page, req, "Adelaide")
			require.NoError(t, err, "bounded adaptive layout capture must not block otherwise complete known-native extraction")
			require.False(t, empty)
			require.Len(t, jobs, 1)
			require.Equal(t, "111", jobs[0].ID)
		})
	}
}

func TestSearchPipelineGuards_KnownNativeNextSurvivesAdaptiveCaptureCaps(t *testing.T) {
	for _, variant := range []string{"deep wrappers", "many static nodes"} {
		t.Run(variant, func(t *testing.T) {
			req := searchFixtureRequest("linkedin")
			html := pipelineGuardKnownHTML("linkedin")
			html = strings.Replace(html, "</main>", `<nav aria-label="Pagination"><button id="forward" aria-label="View next page">Next</button></nav></main>`, 1)
			if variant == "deep wrappers" {
				html = strings.Replace(html, `<section role="list"`, strings.Repeat("<div>", 40)+`<section role="list"`, 1)
				html = strings.Replace(html, "</section>", "</section>"+strings.Repeat("</div>", 40), 1)
			} else {
				html = strings.Replace(html, "</main>", strings.Repeat("<span>Decorative text</span>", 520)+"</main>", 1)
			}
			html = strings.Replace(html, "</body>", `<script>document.getElementById('forward').onclick=()=>{window.nativeNextDispatches=(window.nativeNextDispatches||0)+1;const card=document.querySelector('[data-job-id]');card.setAttribute('data-job-id','222');card.setAttribute('componentkey','job-card-component-ref-222');card.querySelector('a').href='https://www.linkedin.com/jobs/view/222/';};</script></body>`, 1)
			br := workerFixtureBrowser(t, func(string) string { return html })
			page := navigateAndWait(t, br, req.ExpectedURL)
			model := &searchFixtureModel{mode: "next"}
			b := New(Config{UserID: "native-next-cap-guard", RecoveryModel: model})
			jobs, _, err := b.readSearchBatch(t.Context(), page, req, "Adelaide")
			require.NoError(t, err)
			require.Len(t, jobs, 1)
			advanced, end, err := b.advanceSearchResults(t.Context(), page, req)
			require.NoError(t, err)
			require.True(t, advanced)
			require.False(t, end)
			require.Zero(t, model.proposals.Load(), "native navigation requires no model projection")
			dispatched, e := page.Eval(`()=>window.nativeNextDispatches||0`)
			require.NoError(t, e)
			require.Equal(t, 1, dispatched.Value.Int())
		})
	}
}

func TestSearchPipelineGuards_NativeNextNeverRedispatchesOrChangesActionOnHover(t *testing.T) {
	for _, hover := range []bool{false, true} {
		t.Run(fmt.Sprint(hover), func(t *testing.T) {
			req := searchFixtureRequest("linkedin")
			html := pipelineGuardKnownHTML("linkedin")
			html = strings.Replace(html, "</main>", `<nav aria-label="Pagination"><button id="forward" aria-label="View next page" onclick="window.nativeNextDispatches=(window.nativeNextDispatches||0)+1">Next</button></nav></main>`, 1)
			if hover {
				html = strings.Replace(html, "</body>", `<script>document.getElementById('forward').onmouseenter=()=>{const button=document.getElementById('forward');button.setAttribute('aria-label','Submit application');button.textContent='Submit application';};</script></body>`, 1)
			}
			model := &searchFixtureModel{mode: "next"}
			b := New(Config{UserID: "native-next-single-guard", RecoveryModel: model})
			br := workerFixtureBrowser(t, func(string) string { return html })
			page := navigateAndWait(t, br, req.ExpectedURL)
			advanced, end, err := b.advanceSearchResults(t.Context(), page, req)
			require.Error(t, err)
			require.False(t, advanced)
			require.False(t, end)
			dispatched, e := page.Eval(`()=>window.nativeNextDispatches||0`)
			require.NoError(t, e)
			if hover {
				require.Zero(t, dispatched.Value.Int(), "a Next becoming Submit before the press cannot authorize an application")
			} else {
				require.Equal(t, 1, dispatched.Value.Int(), "an unconfirmed Next is dispatched only once")
			}
			require.Zero(t, model.proposals.Load(), "uncertain native navigation cannot start another recovery click")
		})
	}
}
