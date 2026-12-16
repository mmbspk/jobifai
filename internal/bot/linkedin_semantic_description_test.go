package bot

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/domain"
)

// Reduced structure observed on all three reported production listings on
// December 2: the About-the-job region has no stable ID or generated CSS class.
func semanticLinkedInDescriptionFixture(extra string) string {
	return fmt.Sprintf(`<!doctype html><html><head><title>Engineer | Acme | LinkedIn</title></head><body>
 <main><div data-testid="lazy-column">
 <div id="JobDetails_ManageJobBanner_123" style="display:none"></div>
 <div><a aria-label="Company, Acme.">Acme</a><p>Engineer</p><button aria-label="Easy Apply to this job" onclick="window.unexpectedApply=true">Easy Apply</button></div>
 <div><div><h2>About the job</h2></div><div><span data-testid="expandable-text-box"><p>%s</p></span></div></div>
 <div id="JobDetails_AboutTheCompany_123"><h2>About the company</h2><span data-testid="expandable-text-box">UNRELATED COMPANY</span></div>
 %s</div></main></body></html>`, strings.Repeat("Current employer responsibilities and requirements for this Engineer vacancy. ", 8), extra)
}

func TestLinkedInSemanticDescriptionRestoresNativeAndSharedReaders(t *testing.T) {
	database := pageHookDB(t)
	manager := pageHookManager(t, database)
	br := workerFixtureBrowser(t, func(string) string {
		return semanticLinkedInDescriptionFixture("<aside><h2>About the job</h2><span data-testid='expandable-text-box'>UNRELATED RECOMMENDATION</span></aside>")
	})
	manager.linkedInBrowsers[pageTestUser] = br
	url := "https://www.linkedin.com/jobs/view/123/"
	page := navigateAndWait(t, br, url)
	job := linkedInJob{ID: "123", URL: url, Title: "Engineer", Company: "Acme"}
	for _, declared := range []linkedInJob{job, {URL: url}} {
		r, err := readLinkedInDescription(context.Background(), page, declared)
		require.NoError(t, err)
		require.True(t, r.IdentityVerified)
		require.Equal(t, "native", r.Kind)
		require.Equal(t, "Engineer", r.Title)
		require.Equal(t, "Acme", r.Company)
		require.Equal(t, "sdui_semantic", r.DescriptionSource)
		require.Contains(t, r.Description, "Current employer responsibilities")
		require.NotContains(t, r.Description, "UNRELATED")
	}
	// These are the shared authenticated worker paths used for Jobfit and
	// document preparation. Neither may enter the application flow.
	result, err := manager.ReadJobPage(t.Context(), pageTestUser, url)
	require.NoError(t, err)
	require.True(t, result.Identity.Verified)
	require.Equal(t, "Engineer", result.Identity.Title)
	require.Contains(t, result.Description, "Current employer responsibilities")
	bot := New(Config{UserID: pageTestUser, JobPageReader: manager.pageReader, JobPageStore: manager.pageStore})
	lazy, err := managerLazyWithReadError(bot, t.Context(), SubmitRequest{JobID: "business-record", Platform: string(domain.PlatformLinkedIn), Link: url, Role: job.Title, Company: job.Company}, page)
	require.NoError(t, err)
	require.Contains(t, lazy.jobDesc, "Current employer responsibilities")
	clicked, err := page.Eval("()=>window.unexpectedApply===true")
	require.NoError(t, err)
	require.False(t, clicked.Value.Bool())
}

func TestLinkedInSemanticDescriptionRejectsAmbiguousForeignAndHiddenRegions(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(string) string
	}{
		{"duplicate description", func(s string) string {
			return strings.Replace(s, "</main>", "<div><h2>About the job</h2><span data-testid='expandable-text-box'>Competing description</span></div></main>", 1)
		}},
		{"foreign banner", func(s string) string { return strings.Replace(s, "ManageJobBanner_123", "ManageJobBanner_999", 1) }},
		{"missing banner", func(s string) string { return strings.Replace(s, "JobDetails_ManageJobBanner_123", "opaque-banner", 1) }},
		{"hidden description", func(s string) string {
			return strings.Replace(s, "<div><div><h2>About the job", "<div hidden><div><h2>About the job", 1)
		}},
		{"foreign description", func(s string) string {
			return strings.Replace(s, "<div><div><h2>About the job", "<div data-job-id='999'><div><h2>About the job", 1)
		}},
		{"foreign heading", func(s string) string {
			return strings.Replace(s, "<div><div><h2>About the job", "<section><h3><a href='https://www.linkedin.com/jobs/view/999/'>Another job</a></h3><div><h2>About the job", 1)
		}},
		{"wrong employer", func(s string) string { return strings.Replace(s, "Company, Acme.", "Company, Other.", 1) }},
		{"wrong title", func(s string) string { return strings.Replace(s, "<p>Engineer</p>", "<p>Other role... \n</p>", 1) }},
		{"two local headers", func(s string) string {
			return strings.Replace(s, `<div id="JobDetails_AboutTheCompany_123">`, `<div><a aria-label='Company, Acme.'>Acme</a><p>Engineer</p><button>Easy Apply</button></div><div id="JobDetails_AboutTheCompany_123">`, 1)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			br := workerFixtureBrowser(t, func(string) string { return tc.mutate(semanticLinkedInDescriptionFixture("")) })
			page := navigateAndWait(t, br, "https://www.linkedin.com/jobs/view/123/")
			r, err := resolveLinkedInJob(page, "123", true, linkedInJob{Title: "Engineer", Company: "Acme"})
			require.NoError(t, err)
			require.False(t, r.IdentityVerified)
			require.Empty(t, r.Action)
			clicked, err := page.Eval("()=>window.unexpectedApply===true")
			require.NoError(t, err)
			require.False(t, clicked.Value.Bool())
		})
	}
}

func TestLinkedInSemanticDescriptionTruncatedTitleWhitespace(t *testing.T) {
	for _, renderedTitle := range []string{"Senior Consultant... \n", "Senior Consultant\u2026 \t"} {
		t.Run(renderedTitle, func(t *testing.T) {
			html := strings.ReplaceAll(semanticLinkedInDescriptionFixture(""), "Engineer", renderedTitle)
			html = strings.Replace(html, "<p>"+renderedTitle+"</p>", `<p style="white-space:pre-wrap">`+renderedTitle+"</p>", 1)
			br := workerFixtureBrowser(t, func(string) string { return html })
			url := "https://www.linkedin.com/jobs/view/123/"
			page := navigateAndWait(t, br, url)
			for _, job := range []linkedInJob{
				{URL: url, Title: "Senior Consultant...", Company: "Acme"},
				{URL: url},
			} {
				r, err := readLinkedInDescription(t.Context(), page, job)
				require.NoError(t, err)
				require.True(t, r.IdentityVerified)
				require.Equal(t, "native", r.Kind)
				require.Contains(t, r.Title, "Senior Consultant")
				require.Contains(t, r.Description, "Current employer responsibilities")
			}
		})
	}
}

func TestLinkedInSemanticDescriptionUsesNativeOwnedDisclosureAndApply(t *testing.T) {
	br := workerFixtureBrowser(t, func(string) string {
		fixture := semanticLinkedInDescriptionFixture("")
		fixture = strings.Replace(fixture, "</span></div></div>", `<button data-testid="expandable-text-button" aria-hidden="true" onclick="window.disclosureTrusted=event.isTrusted;this.remove()">Show more</button></span></div></div>`, 1)
		fixture = strings.Replace(fixture, "UNRELATED COMPANY</span>", `UNRELATED COMPANY<button data-testid="expandable-text-button" aria-hidden="true" onclick="window.companyClicked=true">Show more</button></span>`, 1)
		return fixture
	})
	page := navigateAndWait(t, br, "https://www.linkedin.com/jobs/view/123/")
	job := linkedInJob{URL: "https://www.linkedin.com/jobs/view/123/", Title: "Engineer", Company: "Acme"}
	r, err := readLinkedInDescription(t.Context(), page, job)
	require.NoError(t, err)
	require.False(t, r.DescriptionIncomplete)
	require.NotContains(t, r.Description, "UNRELATED COMPANY")
	state, err := page.Eval("()=>[window.disclosureTrusted===true,window.companyClicked===true,window.unexpectedApply===true]")
	require.NoError(t, err)
	require.True(t, state.Value.Get("0").Bool())
	require.False(t, state.Value.Get("1").Bool())
	require.False(t, state.Value.Get("2").Bool())
	r, err = resolveLinkedInJob(page, "123", true, job)
	require.NoError(t, err)
	require.True(t, r.IdentityVerified)
	require.Equal(t, "clicked", r.Action)
	clicked, err := page.Eval("()=>window.unexpectedApply===true")
	require.NoError(t, err)
	require.True(t, clicked.Value.Bool(), "only the freshly verified native header control receives input")
}
