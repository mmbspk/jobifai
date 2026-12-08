package jobpage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func genericListingFixture(id, title, company, text string) string {
	return fmt.Sprintf(`<div class="unfamiliar-outer-layout" data-job-id="%s" data-private="PRIVATE_ROOT_ATTRIBUTE"><header><h1>%s</h1><a aria-label="Company, %s.">%s</a><button onclick="window.applied=true">Apply</button></header><div data-layout-copy="unfamiliar-current-copy"><h2>Responsibilities</h2><p>%s</p><script>PRIVATE_SCRIPT_VALUE</script></div><div><header><h2>Related jobs</h2></header><div data-job-id="999"><h3>Another job</h3><p>%s</p></div></div></div><aside>PRIVATE_RECOMMENDATION_TEXT</aside><form><input value="PRIVATE_PROFILE_VALUE"></form><footer>PRIVATE_FOOTER_TEXT</footer>`, id, title, company, company, text, strings.Repeat("FOREIGN_RELATED_ROLE ", 12))
}

func TestBrowserGenericOwnedScopeLearnsAndReplaysFreshCurrentListing(t *testing.T) {
	browser := readerFixtureBrowser(t)
	for _, platform := range []string{"linkedin", "seek"} {
		t.Run(platform, func(t *testing.T) {
			store, _ := recipeStoreFixture(t)
			model := &orchestrationModel{}
			reader := NewReader(store, enabledReaderConfig, func(context.Context, Limits) (Model, error) { return model, nil })
			fixture := func(id, title, company, text string) (*BrowserPage, Target) {
				url := "https://www.linkedin.com/jobs/view/" + id + "/"
				if platform == "seek" {
					url = "https://www.seek.com.au/job/" + id
				}
				target, _, err := NormalizeTarget(Target{URL: url, Title: title, Company: company, UserID: "reader-user"})
				require.NoError(t, err)
				page, _ := readerFixture(t, browser, target, genericListingFixture(id, title, company, text))
				return page, target
			}
			coldPage, coldTarget := fixture("123", "Engineer", "Acme", fixtureText())
			snapshot, err := coldPage.Capture(t.Context(), coldTarget, DefaultLimits())
			require.NoError(t, err)
			require.NotEmpty(t, snapshot.Candidates)
			scopeNode, ok := snapshot.Node("n0")
			require.True(t, ok)
			require.Equal(t, "div", scopeNode.Tag)
			require.Equal(t, ContextScope, scopeNode.Context)
			raw, err := json.Marshal(snapshot)
			require.NoError(t, err)
			for _, private := range []string{"PRIVATE_ROOT_ATTRIBUTE", "PRIVATE_SCRIPT_VALUE", "PRIVATE_RECOMMENDATION_TEXT", "PRIVATE_PROFILE_VALUE", "PRIVATE_FOOTER_TEXT", "FOREIGN_RELATED_ROLE", "onclick"} {
				require.NotContains(t, string(raw), private)
			}
			cold, err := reader.Read(t.Context(), coldPage, coldTarget)
			require.NoError(t, err)
			require.Equal(t, SourceModel, cold.Source)
			require.NotEmpty(t, cold.RecipeID)
			require.Equal(t, 1, model.proposes)
			require.Equal(t, 1, model.verifies)
			require.Contains(t, cold.Description, "Build secure services")
			require.NotContains(t, cold.Description, "FOREIGN")
			currentText := strings.Repeat("Operate the new employer's platform and respond to current production incidents. ", 6)
			warmPage, warmTarget := fixture("456", "Platform Engineer", "Beta Labs", currentText)
			warm, err := reader.Read(t.Context(), warmPage, warmTarget)
			require.NoError(t, err)
			require.Equal(t, SourceRecipe, warm.Source)
			require.Equal(t, cold.RecipeID, warm.RecipeID)
			require.Equal(t, 1, model.proposes)
			require.Equal(t, 1, model.verifies)
			require.Contains(t, warm.Description, "new employer")
			require.NotContains(t, warm.Description, "Build secure services")
			require.Equal(t, "456", warm.Identity.JobID)
			require.Equal(t, "Beta Labs", warm.Identity.Company)
		})
	}
}

func TestBrowserGenericScopeUsesObservedCompanyCaptionWithoutKnownMarkers(t *testing.T) {
	browser := readerFixtureBrowser(t)
	html := strings.Replace(genericListingFixture("123", "Engineer", "Acme", fixtureText()), `<a aria-label="Company, Acme.">Acme</a>`, `<span class="unknown-header-caption">Employer: Acme</span>`, 1)
	page, _ := readerFixture(t, browser, fixtureTarget(), html)
	snapshot, err := page.Capture(t.Context(), fixtureTarget(), DefaultLimits())
	require.NoError(t, err)
	require.Equal(t, "Acme", snapshot.Identity.Company)
	require.Contains(t, snapshot.Identity.Evidence, "subject_attribute")
	result, err := page.Read(t.Context(), fixtureTarget(), snapshot, fixturePlan(snapshot), DefaultLimits())
	require.NoError(t, err)
	require.Contains(t, result.Description, "Build secure services")
}

func TestBrowserGenericScopeNeedsObservedSubjectAndVisibleCompany(t *testing.T) {
	browser := readerFixtureBrowser(t)
	target := fixtureTarget()
	cases := []struct{ name, html string }{{"foreign subject", genericListingFixture("456", "Engineer", "Acme", fixtureText())}, {"missing subject", strings.Replace(genericListingFixture("123", "Engineer", "Acme", fixtureText()), `data-job-id="123"`, "", 1)}, {"missing company", strings.Replace(genericListingFixture("123", "Engineer", "Acme", fixtureText()), `<a aria-label="Company, Acme.">Acme</a>`, "", 1)}, {"foreign company", genericListingFixture("123", "Engineer", "Foreign Employer", fixtureText())}, {"missing title", strings.Replace(genericListingFixture("123", "Engineer", "Acme", fixtureText()), "<h1>Engineer</h1>", "", 1)}, {"unowned body", `<h1 data-job-id="123">Engineer</h1><a aria-label="Company, Acme.">Acme</a><div><p>` + fixtureText() + `</p></div>`}, {"related region cannot lend subject", `<div><header><h2>Related jobs</h2></header>` + genericListingFixture("123", "Engineer", "Acme", fixtureText()) + `</div>`}, {"related ARIA heading cannot lend subject", `<div><div role="heading">Related jobs</div>` + genericListingFixture("123", "Engineer", "Acme", fixtureText()) + `</div>`}, {"unrelated form inside candidate", strings.Replace(genericListingFixture("123", "Engineer", "Acme", fixtureText()), "</header>", `</header><form><input value="PRIVATE_UNRELATED_INPUT"></form>`, 1)}, {"contenteditable private values", strings.Replace(genericListingFixture("123", "Engineer", "Acme", fixtureText()), "</header>", `</header><div contenteditable>PRIVATE_EDITOR_VALUE</div>`, 1)}, {"textbox private values", strings.Replace(genericListingFixture("123", "Engineer", "Acme", fixtureText()), "</header>", `</header><div role="textbox">PRIVATE_EDITOR_VALUE</div>`, 1)}}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			page, _ := readerFixture(t, browser, target, test.html)
			snapshot, err := page.Capture(t.Context(), target, DefaultLimits())
			require.Equal(t, FailureIdentity, ErrorCode(err))
			require.Empty(t, snapshot.Nodes)
		})
	}
}

func TestBrowserGenericScopeMetadataCorroboratesOnlyActualVisibleHeader(t *testing.T) {
	browser := readerFixtureBrowser(t)
	target, _, err := NormalizeTarget(Target{URL: "https://www.seek.com.au/job/123"})
	require.NoError(t, err)
	metadata := `<script type="application/ld+json">{"@type":"JobPosting","identifier":{"value":"123"},"title":"Engineer","hiringOrganization":{"name":"Acme"},"private":"PRIVATE_METADATA_VALUE"}</script>`
	html := metadata + `<div class="unfamiliar-container"><header><h1>Engineer</h1><small>Acme</small></header><div><h2>Responsibilities</h2><p>` + fixtureText() + `</p></div></div>`
	page, _ := readerFixture(t, browser, target, html)
	snapshot, err := page.Capture(t.Context(), target, DefaultLimits())
	require.NoError(t, err)
	require.Equal(t, "Acme", snapshot.Identity.Company)
	require.Contains(t, snapshot.Identity.Evidence, "job_posting_identifier")
	raw, err := json.Marshal(snapshot)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "PRIVATE_METADATA_VALUE")
	for _, test := range []struct{ name, html string }{{"missing visible company", strings.Replace(html, "<small>Acme</small>", "", 1)}, {"hidden company", strings.Replace(html, "<small>Acme</small>", "<small hidden>Acme</small>", 1)}, {"foreign metadata ID", strings.Replace(html, `"value":"123"`, `"value":"456"`, 1)}, {"foreign visible company", strings.Replace(html, "<small>Acme</small>", "<small>Other</small>", 1)}} {
		t.Run(test.name, func(t *testing.T) {
			page, _ := readerFixture(t, browser, target, test.html)
			_, err := page.Capture(t.Context(), target, DefaultLimits())
			require.Equal(t, FailureIdentity, ErrorCode(err))
		})
	}
}

func TestBrowserGenericScopesRetainAmbiguityAuthAndForeignReferenceHolds(t *testing.T) {
	browser := readerFixtureBrowser(t)
	t.Run("competing owned subjects", func(t *testing.T) {
		html := genericListingFixture("123", "Engineer", "Acme", fixtureText()) + genericListingFixture("123", "Engineer", "Acme", fixtureText())
		page, _ := readerFixture(t, browser, fixtureTarget(), html)
		_, err := page.Capture(t.Context(), fixtureTarget(), DefaultLimits())
		require.Equal(t, FailureAmbiguous, ErrorCode(err))
	})
	t.Run("authentication before scope discovery", func(t *testing.T) {
		html := genericListingFixture("123", "Engineer", "Acme", fixtureText()) + `<form action="/login"><input type="password" value="PRIVATE_PASSWORD"></form>`
		page, _ := readerFixture(t, browser, fixtureTarget(), html)
		snapshot, err := page.Capture(t.Context(), fixtureTarget(), DefaultLimits())
		require.Equal(t, FailureAuth, ErrorCode(err))
		require.Empty(t, snapshot.Nodes)
	})
	for _, foreign := range []string{"https://www.seek.co.nz/job/123", "https://www.linkedin.com/jobs/view/123/", "https://www.seek.com.au/job/456", "https://foreign.example/job/123", "https://www.seek.com.au:9443/job/123", "http://www.seek.com.au/job/123", "https://user:private@www.seek.com.au/job/123"} {
		t.Run(foreign, func(t *testing.T) {
			target, _, err := NormalizeTarget(Target{URL: "https://www.seek.com.au/job/123", Title: "Engineer", Company: "Acme"})
			require.NoError(t, err)
			html := strings.Replace(genericListingFixture("123", "Engineer", "Acme", fixtureText()), "<h1>Engineer</h1>", fmt.Sprintf("<h1><a href='%s'>Engineer</a></h1>", foreign), 1)
			page, _ := readerFixture(t, browser, target, html)
			_, err = page.Capture(t.Context(), target, DefaultLimits())
			require.Equal(t, FailureIdentity, ErrorCode(err))
		})
	}
}

func TestBrowserGenericCaptureDoesNotBlanketBypassBaselineIdentityFailure(t *testing.T) {
	browser := readerFixtureBrowser(t)
	_, page := readerFixture(t, browser, fixtureTarget(), genericListingFixture("123", "Engineer", "Acme", fixtureText()))
	for _, hardFailure := range []bool{false, true} {
		t.Run(fmt.Sprint(hardFailure), func(t *testing.T) {
			cause := errors.New("native identity conflict")
			baseline := Baseline{Verify: func(context.Context, Target) (Identity, error) {
				if hardFailure {
					return Identity{}, &ReadError{Code: FailureIdentity, Cause: cause}
				}
				return Identity{Verified: false}, nil
			}}
			reader := NewBrowserPage(page, baseline)
			_, err := reader.Capture(t.Context(), fixtureTarget(), DefaultLimits())
			require.Equal(t, FailureIdentity, ErrorCode(err))
			if hardFailure {
				require.ErrorIs(t, err, cause)
			}
		})
	}
}

func TestBrowserGenericScopeRequiresNativeListingRoute(t *testing.T) {
	browser := readerFixtureBrowser(t)
	for _, url := range []string{"https://www.linkedin.com/jobs/view/123/apply", "https://www.seek.com.au/job/123/apply"} {
		t.Run(url, func(t *testing.T) {
			target := Target{URL: url, Title: "Engineer", Company: "Acme"}
			page, _ := readerFixture(t, browser, target, genericListingFixture("123", "Engineer", "Acme", fixtureText()))
			snapshot, err := page.Capture(t.Context(), target, DefaultLimits())
			require.Equal(t, FailureIdentity, ErrorCode(err))
			require.Empty(t, snapshot.Nodes)
		})
	}
}
