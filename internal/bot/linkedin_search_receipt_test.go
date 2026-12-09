package bot

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/go-rod/rod"
	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/recovery"
)

func linkedInReceiptBot() (*Bot, domain.SearchTarget) {
	b := New(Config{UserID: "receipt-user", AutomationRunID: "receipt-run", Preferences: domain.WorkPreferences{
		JobTypes:        domain.JobTypeConfig{FullTime: true, Contract: true},
		ExperienceLevel: domain.ExperienceLevelConfig{Senior: true},
		Date:            domain.DateFilterConfig{Week: true},
	}})
	return b, domain.SearchTarget{Location: "Adelaide, South Australia, Australia", Onsite: true, Hybrid: true, Remote: true}
}

func linkedInReceiptFixture() string {
	html := linkedInNativeRichCriteriaFixture("native-receipt")
	seed := `const initial=new URL(location.href);if(initial.searchParams.has('geoId')){window.savedLocation='Adelaide, South Australia, Australia';window.nativeSelections={'f_E':(initial.searchParams.get('f_NATIVE_LEVEL')||'').replace('level:','').split(',')};}`
	return strings.Replace(html, "</script>", seed+"</script>", 1)
}

func TestLinkedInSearchReceiptPreservesFiltersAcrossFiveKeywordsWithinOneBudget(t *testing.T) {
	b, target := linkedInReceiptBot()
	br := workerFixtureBrowser(t, func(string) string { return linkedInReceiptFixture() })
	page := navigateAndWait(t, br, linkedInDroppedCriteriaURL)
	ctx := recovery.WithBudget(t.Context(), 0, 80)
	req := b.linkedInSearchRequest(page, "Engineer", target)
	resolved, err := b.restoreLinkedInSearchCriteria(ctx, page, req)
	require.NoError(t, err)
	require.NotNil(t, b.linkedInSearchReceipt)
	u, err := url.Parse(resolved.ExpectedURL)
	require.NoError(t, err)
	require.NotEmpty(t, u.Query().Get("f_NATIVE_LEVEL"))
	for _, keyword := range []string{"Backend Engineer", "Platform Engineer", "DevOps Engineer", "Cloud Engineer"} {
		next := b.linkedInSearchRequest(page, keyword, target)
		require.NotNil(t, next.criteriaReuse)
		require.NoError(t, page.Navigate(next.ExpectedURL))
		require.NoError(t, page.WaitLoad())
		warm, err := b.restoreLinkedInSearchCriteria(ctx, page, next)
		require.NoError(t, err)
		require.True(t, warm.criteriaReuse.verified)
		require.NoError(t, searchQueryMatches(warm, currentPageURL(page)))
		state, err := page.Eval(`()=>JSON.stringify({changes:window.changes,opens:window.opens})`)
		require.NoError(t, err)
		var observed struct{ Changes, Opens []string }
		require.NoError(t, json.Unmarshal([]byte(state.Value.String()), &observed))
		require.Empty(t, observed.Changes, "reuse rereads current selections without replaying toggles")
		require.Equal(t, []string{"Location", "Experience level", "Employment type"}, observed.Opens)
		_, err = b.restoreLinkedInSearchCriteria(ctx, page, warm)
		require.NoError(t, err, "the verified collection request does not reopen filters on every read")
	}
}

func TestLinkedInSearchReceiptCannotCrossTargetOrPreferenceScope(t *testing.T) {
	b, target := linkedInReceiptBot()
	page := &rod.Page{TargetID: "first-target"}
	original := b.linkedInSearchRequest(page, "Engineer", target)
	resolved := original
	resolved.ExpectedURL = strings.Replace(original.ExpectedURL, "/search/", "/search-results/", 1)
	b.rememberLinkedInSearchReceipt(page, original, resolved, map[string]linkedInNativeFilterBinding{"f_E": {Key: "f_NATIVE_LEVEL", Value: "level:4"}})
	require.NotNil(t, b.linkedInSearchRequest(page, "Another role", target).criteriaReuse)
	require.Nil(t, b.linkedInSearchRequest(&rod.Page{TargetID: "replacement-browser-target"}, "Another role", target).criteriaReuse)
	changed := target
	changed.Location = "Sydney"
	require.Nil(t, b.linkedInSearchRequest(page, "Another role", changed).criteriaReuse)
	changed = target
	changed.Remote = false
	require.Nil(t, b.linkedInSearchRequest(page, "Another role", changed).criteriaReuse)
	b.cfg.Preferences.Date.Hours24 = true
	require.Nil(t, b.linkedInSearchRequest(page, "Another role", target).criteriaReuse)
}

func TestLinkedInSearchReceiptRechecksFactsAndSharedActionAllowance(t *testing.T) {
	for _, mode := range []string{"changed location", "changed selected category", "exhausted allowance"} {
		t.Run(mode, func(t *testing.T) {
			b, target := linkedInReceiptBot()
			br := workerFixtureBrowser(t, func(string) string { return linkedInReceiptFixture() })
			page := navigateAndWait(t, br, linkedInDroppedCriteriaURL)
			_, err := b.restoreLinkedInSearchCriteria(t.Context(), page, b.linkedInSearchRequest(page, "Engineer", target))
			require.NoError(t, err)
			next := b.linkedInSearchRequest(page, "Another role", target)
			require.NoError(t, page.Navigate(next.ExpectedURL))
			require.NoError(t, page.WaitLoad())
			ctx := t.Context()
			switch mode {
			case "changed location":
				_, err = page.Eval(`()=>window.savedLocation='Sydney, New South Wales, Australia'`)
			case "changed selected category":
				_, err = page.Eval(`()=>window.nativeSelections.f_E=['5']`)
			case "exhausted allowance":
				ctx = recovery.WithBudget(ctx, 0, 0)
			}
			require.NoError(t, err)
			_, err = b.restoreLinkedInSearchCriteria(ctx, page, next)
			require.Error(t, err)
			require.Nil(t, b.linkedInSearchReceipt)
			state, readErr := page.Eval(`()=>window.changes.length`)
			require.NoError(t, readErr)
			require.Zero(t, state.Value.Int())
			if mode == "exhausted allowance" {
				require.Equal(t, recovery.BudgetExceeded, recovery.ErrorCode(err))
			}
		})
	}
}

func TestLinkedInSearchReceiptVerifiedRequestCannotSurviveDocumentReplacement(t *testing.T) {
	b, target := linkedInReceiptBot()
	br := workerFixtureBrowser(t, func(string) string { return linkedInReceiptFixture() })
	page := navigateAndWait(t, br, linkedInDroppedCriteriaURL)
	_, err := b.restoreLinkedInSearchCriteria(t.Context(), page, b.linkedInSearchRequest(page, "Engineer", target))
	require.NoError(t, err)
	next := b.linkedInSearchRequest(page, "Another role", target)
	require.NoError(t, page.Navigate(next.ExpectedURL))
	require.NoError(t, page.WaitLoad())
	warm, err := b.restoreLinkedInSearchCriteria(t.Context(), page, next)
	require.NoError(t, err)
	require.NoError(t, page.Navigate(next.ExpectedURL))
	require.NoError(t, page.WaitLoad())
	_, err = b.restoreLinkedInSearchCriteria(t.Context(), page, warm)
	require.Equal(t, recovery.Stale, recovery.ErrorCode(err))
	require.Nil(t, b.linkedInSearchReceipt)
}
