package bot

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/recovery"
)

func TestLinkedInNativeCommitWaitsForExactResultsWithoutInput(t *testing.T) {
	for _, variant := range []string{"late bare destination", "empty results", "persistent bare destination", "changed keyword", "changed geography", "extra facet", "authentication lost", "identity conflict", "changed target", "expired receipt", "zero allowance"} {
		t.Run(variant, func(t *testing.T) {
			req := searchFixtureRequest("linkedin")
			req.ExpectedURL = "https://www.linkedin.com/jobs/search-results/?keywords=Engineer&geoId=104123456&f_TPR=r604800&f_SAL=f_SA_id_227001:277001"
			req.Location = ""
			pending := "https://www.linkedin.com/jobs/search-results/?keywords=Engineer&geoId=104123456"
			html := pipelineGuardKnownHTML("linkedin")
			if variant == "empty results" {
				start, end := strings.Index(html, "<article"), strings.Index(html, "</article>")+len("</article>")
				html = html[:start] + `<h2>No results found</h2>` + html[end:]
			}
			br := workerFixtureBrowser(t, func(string) string { return html })
			page := navigateAndWait(t, br, req.ExpectedURL)
			req.criteriaCommit = &linkedInSearchCriteriaCommit{targetID: string(page.TargetID), expectedURL: req.ExpectedURL, destination: pending, deadline: time.Now().Add(2 * time.Second)}
			_, err := page.Eval(`(pending,final,variant)=>{
				window.inputs=0;for(const name of ['click','input','keydown'])document.addEventListener(name,()=>window.inputs++);
				const list=document.querySelector('section'),content=list.innerHTML;list.innerHTML='<div aria-busy="true">Loading</div>';
				setTimeout(()=>{const u=new URL(pending);if(variant==='changed keyword')u.searchParams.set('keywords','Another');if(variant==='changed geography')u.searchParams.set('geoId','999');if(variant==='extra facet')u.searchParams.set('f_OTHER','x');history.replaceState({},'',u);if(variant==='authentication lost')document.querySelector('header').remove();},60);
				if(!['persistent bare destination','changed keyword','changed geography','extra facet','authentication lost'].includes(variant))setTimeout(()=>{history.replaceState({},'',final);list.innerHTML=content;if(variant==='identity conflict')list.querySelector('article').setAttribute('data-job-id','222');},300);
			}`, pending, req.ExpectedURL, variant)
			require.NoError(t, err)
			if variant == "changed target" {
				req.criteriaCommit.targetID = "other-target"
			}
			if variant == "expired receipt" {
				req.criteriaCommit.deadline = time.Now().Add(-time.Second)
			}
			ctx := t.Context()
			if variant == "zero allowance" {
				ctx = recovery.WithBudget(ctx, 0, 0)
			}
			err = New(Config{}).settleLinkedInSearchCriteriaCommit(ctx, page, req)
			if variant == "late bare destination" || variant == "empty results" {
				require.NoError(t, err)
				require.True(t, req.criteriaCommit.settled)
				require.NoError(t, searchQueryMatches(req, currentPageURL(page)))
				if variant == "late bare destination" {
					jobs, empty, readErr := New(Config{}).readSearchBatch(t.Context(), page, req, "Adelaide")
					require.NoError(t, readErr)
					require.False(t, empty)
					require.Len(t, jobs, 1)
				}
			} else {
				require.Error(t, err)
				require.False(t, req.criteriaCommit.settled)
				if variant == "persistent bare destination" || variant == "expired receipt" {
					require.ErrorIs(t, err, context.DeadlineExceeded)
				}
			}
			inputs, err := page.Eval(`()=>window.inputs`)
			require.NoError(t, err)
			require.Zero(t, inputs.Value.Int())
		})
	}
}

func TestLinkedInCollectionSettlesAfterTrustedNativeFilterDismissal(t *testing.T) {
	html := linkedInNativeRichCriteriaFixture("native-receipt-success")
	native := pipelineGuardKnownHTML("linkedin")
	main := native[strings.Index(native, "<main>") : strings.Index(native, "</main>")+len("</main>")]
	html = html[:strings.Index(html, "<main>")] + main + html[strings.Index(html, "</main>")+len("</main>"):]
	html = strings.Replace(html, `done.href=location.href;done.onclick=event=>{`, `done.href=location.href;done.onclick=event=>{window.pendingNativeDestination=done.href;`, 1)
	html = strings.Replace(html, `if(current)current.remove();opener.setAttribute('aria-expanded','false');return;`, `if(current)current.remove();opener.setAttribute('aria-expanded','false');if(sets[opener.textContent]?.[0]==='f_JT'&&window.nativeSelections?.f_JT?.length===2){window.lateNativePublication=true;const final=location.href,card=document.querySelector('[data-job-id]');card.setAttribute('aria-busy','true');setTimeout(()=>history.replaceState({},'',window.pendingNativeDestination),60);setTimeout(()=>{history.replaceState({},'',final);card.removeAttribute('aria-busy');},350);}return;`, 1)
	html = strings.Replace(html, `</main>`, `<div componentkey="searchResultsHeaderComponent"><p>1 results</p></div></main>`, 1)
	br := workerFixtureBrowser(t, func(string) string { return html })
	page := navigateAndWait(t, br, linkedInDroppedCriteriaURL)
	model := &searchFixtureModel{}
	b := New(Config{UserID: "native-settlement", RecoveryModel: model})
	jobs, err := b.collectSearchResults(t.Context(), page, linkedInCriteriaRequest(), 10, "Adelaide")
	require.NoError(t, err)
	require.Len(t, jobs, 1)
	late, err := page.Eval(`()=>!!window.lateNativePublication`)
	require.NoError(t, err)
	require.True(t, late.Value.Bool())
	changes, err := page.Eval(`()=>window.changes.length`)
	require.NoError(t, err)
	require.EqualValues(t, 4, changes.Value.Int(), "settlement cannot replay native checkbox toggles")
	require.Zero(t, model.proposals.Load())
}
