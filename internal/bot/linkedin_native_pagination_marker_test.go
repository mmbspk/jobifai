package bot

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/recovery"
)

func TestLinkedInNativePaginationMarkerAdvancesWithoutModel(t *testing.T) {
	req := searchFixtureRequest("linkedin")
	first := strings.Replace(pipelineGuardKnownHTML("linkedin"), "</main>", `<nav aria-label="Pagination"><button data-testid="pagination-controls-next-button-visible" onclick="location.href='?keywords=Engineer&location=Adelaide&start=25'"><svg aria-hidden="true"><path d="M0 0L1 1"/></svg></button></nav></main>`, 1)
	last := strings.ReplaceAll(pipelineGuardKnownHTML("linkedin"), "111", "222")
	last = strings.Replace(last, "</main>", `<nav aria-label="Pagination"><button data-testid="pagination-controls-next-button-visible" disabled><svg aria-hidden="true"></svg></button></nav></main>`, 1)
	br := workerFixtureBrowser(t, func(raw string) string {
		if strings.Contains(raw, "start=25") {
			return last
		}
		return first
	})
	page := navigateAndWait(t, br, req.ExpectedURL)
	model := &searchFixtureModel{mode: "next"}
	jobs, err := New(Config{RecoveryModel: model}).collectSearchResults(t.Context(), page, req, 40, "Adelaide")
	require.NoError(t, err)
	require.Len(t, jobs, 2)
	require.Equal(t, "111", jobs[0].ID)
	require.Equal(t, "222", jobs[1].ID)
	require.Zero(t, model.proposals.Load())
}

func TestLinkedInNativeNextIgnoresFocusedJobAndTrackingChanges(t *testing.T) {
	req := searchFixtureRequest("linkedin")
	first := strings.Replace(pipelineGuardKnownHTML("linkedin"), "</main>", `<nav aria-label="Pagination"><button data-testid="pagination-controls-next-button-visible" onmouseenter="const u=new URL(location.href);u.searchParams.set('currentJobId','111');u.searchParams.set('referralSearchId','new-referral');history.replaceState({},'',u);" onclick="localStorage.setItem('nexts',String(Number(localStorage.getItem('nexts')||0)+1));location.href='?keywords=Engineer&location=Adelaide&start=25'">Next</button></nav></main>`, 1)
	last := strings.ReplaceAll(pipelineGuardKnownHTML("linkedin"), "111", "222")
	last = strings.Replace(last, "</main>", `<button data-testid="pagination-controls-next-button-visible" disabled>Next</button></main>`, 1)
	br := workerFixtureBrowser(t, func(raw string) string {
		if strings.Contains(raw, "start=25") {
			return last
		}
		return first
	})
	page := navigateAndWait(t, br, req.ExpectedURL)
	model := &searchFixtureModel{mode: "next"}
	jobs, err := New(Config{RecoveryModel: model}).collectSearchResults(t.Context(), page, req, 40, "Adelaide")
	require.NoError(t, err)
	require.Len(t, jobs, 2)
	require.Zero(t, model.proposals.Load())
	nexts, err := page.Eval(`()=>Number(localStorage.getItem('nexts')||0)`)
	require.NoError(t, err)
	require.Equal(t, 1, nexts.Value.Int())
}

func TestLinkedInNativePaginationOwnedPseudoOverlay(t *testing.T) {
	for _, covered := range []bool{false, true} {
		t.Run(map[bool]string{false: "owned pseudo", true: "unrelated overlay"}[covered], func(t *testing.T) {
			req := searchFixtureRequest("linkedin")
			first := strings.Replace(pipelineGuardKnownHTML("linkedin"), "</main>", `<style>button{position:relative;width:120px;height:44px}button::after{content:'';position:absolute;inset:0}</style><nav aria-label="Pagination"><button id="forward" data-testid="pagination-controls-next-button-visible" onclick="localStorage.setItem('nexts',String(Number(localStorage.getItem('nexts')||0)+1));location.href='?keywords=Engineer&location=Adelaide&start=25'">Next</button></nav></main>`, 1)
			if covered {
				first = strings.Replace(first, "</body>", `<script>const b=document.getElementById('forward'),r=b.getBoundingClientRect(),overlay=document.createElement('div');overlay.style.cssText='position:fixed;z-index:9999;left:'+r.x+'px;top:'+r.y+'px;width:'+r.width+'px;height:'+r.height+'px';document.body.append(overlay);</script></body>`, 1)
			}
			last := strings.ReplaceAll(pipelineGuardKnownHTML("linkedin"), "111", "222")
			last = strings.Replace(last, "</main>", `<button data-testid="pagination-controls-next-button-visible" disabled>Next</button></main>`, 1)
			br := workerFixtureBrowser(t, func(raw string) string {
				if strings.Contains(raw, "start=25") {
					return last
				}
				return first
			})
			page := navigateAndWait(t, br, req.ExpectedURL)
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			jobs, err := New(Config{}).collectSearchResults(ctx, page, req, 40, "Adelaide")
			if covered {
				require.Error(t, err)
				require.Len(t, jobs, 1)
			} else {
				require.NoError(t, err)
				require.Len(t, jobs, 2)
			}
			value, err := page.Eval(`()=>Number(localStorage.getItem('nexts')||0)`)
			require.NoError(t, err)
			if covered {
				require.Zero(t, value.Value.Int())
			} else {
				require.Equal(t, 1, value.Value.Int())
			}
		})
	}
}

func TestLinkedInNativePaginationMarkerCannotDispatchHiddenOrChangedControls(t *testing.T) {
	for _, variant := range []string{"hidden", "outside search", "changed after hover", "submission label"} {
		t.Run(variant, func(t *testing.T) {
			button := `<button data-testid="pagination-controls-next-button-visible" onclick="window.unexpectedDispatch=true"></button>`
			switch variant {
			case "hidden":
				button = strings.Replace(button, "<button", `<button style="display:none"`, 1)
			case "outside search":
				button = "<aside>" + button + "</aside>"
			case "changed after hover":
				button = strings.Replace(button, "<button", `<button onmouseenter="this.setAttribute('data-testid','pagination-controls-prev-button-visible')"`, 1)
			case "submission label":
				button = strings.Replace(button, "<button", `<button aria-label="Submit application"`, 1)
			}
			html := strings.Replace(pipelineGuardKnownHTML("linkedin"), "</main>", button+"</main>", 1)
			br := workerFixtureBrowser(t, func(string) string { return html })
			req := searchFixtureRequest("linkedin")
			page := navigateAndWait(t, br, req.ExpectedURL)
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			advanced, end, err := New(Config{}).advanceSearchResults(ctx, page, req)
			require.Error(t, err)
			require.False(t, advanced)
			require.False(t, end)
			if variant == "changed after hover" {
				require.Equal(t, recovery.Stale, recovery.ErrorCode(err))
			}
			dispatched, err := page.Eval("()=>!!window.unexpectedDispatch")
			require.NoError(t, err)
			require.False(t, dispatched.Value.Bool())
		})
	}
}

func TestLinkedInNativePaginationRebindsOnlyBeforeDispatch(t *testing.T) {
	for _, variant := range []string{"equivalent replacement", "changed inventory", "changed query", "changed meaning", "changed href", "repeated replacement", "dispatched without progress"} {
		t.Run(variant, func(t *testing.T) {
			req := searchFixtureRequest("linkedin")
			html := strings.Replace(pipelineGuardKnownHTML("linkedin"), "</main>", `<nav aria-label="Pagination"><button id="forward" data-testid="pagination-controls-next-button-visible">Next</button></nav></main>`, 1)
			script := `window.clicks=0;window.replacements=0;const install=button=>{
button.onclick=()=>{window.clicks++;if(window.variant==='dispatched without progress')return;const card=document.querySelector('[data-job-id]');card.setAttribute('data-job-id','222');card.setAttribute('componentkey','job-card-component-ref-222');card.querySelector('a').href='https://www.linkedin.com/jobs/view/222/';button.disabled=true;history.pushState({},'','?keywords=Engineer&location=Adelaide&start=25');};
button.onmouseenter=()=>{if(window.variant==='repeated replacement'||window.replacements)return;window.replacements++;const replacement=button.cloneNode(true);button.replaceWith(replacement);install(replacement);
if(window.variant==='changed inventory'){const card=document.querySelector('[data-job-id]');card.setAttribute('data-job-id','333');card.setAttribute('componentkey','job-card-component-ref-333');card.querySelector('a').href='https://www.linkedin.com/jobs/view/333/';}
if(window.variant==='changed query')history.pushState({},'','?keywords=Engineer&location=Adelaide&start=25');
if(window.variant==='changed href')replacement.setAttribute('href','?keywords=Engineer&location=Adelaide&start=99');
if(window.variant==='changed meaning')replacement.setAttribute('aria-label','Advance results');};if(window.variant==='repeated replacement')button.scrollIntoView=()=>{window.replacements++;const replacement=button.cloneNode(true);button.replaceWith(replacement);install(replacement);};};install(document.getElementById('forward'));`
			html = strings.Replace(html, "</body>", "<script>window.variant="+strconv.Quote(variant)+";"+script+"</script></body>", 1)
			br := workerFixtureBrowser(t, func(string) string { return html })
			page := navigateAndWait(t, br, req.ExpectedURL)
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			advanced, end, err := New(Config{}).advanceSearchResults(ctx, page, req)
			if variant == "equivalent replacement" {
				require.NoError(t, err)
				require.True(t, advanced)
			} else {
				require.Error(t, err)
				require.False(t, advanced)
			}
			require.False(t, end)
			counts, e := page.Eval(`()=>({clicks:window.clicks,replacements:window.replacements})`)
			require.NoError(t, e)
			if variant == "equivalent replacement" || variant == "dispatched without progress" {
				require.Equal(t, 1, counts.Value.Get("clicks").Int(), "exactly one dispatched Next")
			} else {
				require.Zero(t, counts.Value.Get("clicks").Int())
			}
			if variant != "repeated replacement" {
				require.LessOrEqual(t, counts.Value.Get("replacements").Int(), 1)
			}
		})
	}
}
