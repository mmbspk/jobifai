package bot

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/recovery"
)

func TestSearchScopeDiagnosticDoesNotExposeSearchValuesOrUnknownKeys(t *testing.T) {
	base := "https://www.linkedin.com/jobs/search/?keywords=Private+Role&geoId=123456&f_WT=2"
	req := searchRecoveryRequest{Platform: "linkedin", ExpectedURL: base, Keyword: "Private Role", Location: "Private City"}
	for _, tc := range []struct {
		name, current, reason, key string
	}{
		{"changed requested filter", "https://www.linkedin.com/jobs/search/?keywords=Private+Role&geoId=123456&f_WT=1", "requested_query_changed", "f_WT"},
		{"unknown query key", base + "&Private_Applicant_Name=secret-value", "unexpected_query_changed", "other_parameter"},
		{"unrelated listing", "https://www.linkedin.com/jobs/view/987654321/", "search_path_changed", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := searchQueryMatches(req, tc.current)
			require.Equal(t, recovery.InvalidScope, recovery.ErrorCode(err))
			var failure *recovery.Error
			require.True(t, errors.As(err, &failure))
			var diagnostic map[string]string
			require.NoError(t, json.Unmarshal(failure.Diagnostic, &diagnostic))
			require.Equal(t, tc.reason, diagnostic["reason"])
			require.Equal(t, tc.key, diagnostic["query_key"])
			for _, private := range []string{"Private", "secret-value", "123456", "987654321", "https://"} {
				require.NotContains(t, string(failure.Diagnostic), private)
			}
		})
	}
}

func TestSearchSnapshotFocusChangesDoNotBroadenRequestedQuery(t *testing.T) {
	for _, changedQuery := range []bool{false, true} {
		t.Run(map[bool]string{false: "focus and tracking", true: "keyword drift"}[changedQuery], func(t *testing.T) {
			req := searchFixtureRequest("linkedin")
			br := workerFixtureBrowser(t, func(string) string { return searchFixtureHTML("linkedin", "111", "Engineer", "Employer", "article") })
			page := navigateAndWait(t, br, req.ExpectedURL)
			origin, err := searchOrigin(req.Platform, req.ExpectedURL)
			require.NoError(t, err)
			scope := recovery.Scope{Stage: recovery.Search, Platform: req.Platform, Origin: origin}
			adapter := &searchRecoveryAdapter{bot: New(Config{}), page: page, request: req, scope: scope}
			snap, err := adapter.Capture(t.Context(), recovery.Request{Scope: scope})
			require.NoError(t, err)
			plan, err := (&searchFixtureModel{}).Propose(t.Context(), recovery.Request{Scope: scope}, snap)
			require.NoError(t, err)
			_, err = page.Eval(`changed=>{const u=new URL(location.href);u.searchParams.set('currentJobId','222');u.searchParams.set('referralSearchId','new-referral');if(changed)u.searchParams.set('keywords','Different');history.replaceState({},'',u);}`, changedQuery)
			require.NoError(t, err)
			err = adapter.Validate(t.Context(), snap, plan)
			require.NoError(t, err)
			evidence, err := adapter.Execute(t.Context(), snap, plan)
			if changedQuery {
				require.Error(t, err)
				require.Empty(t, evidence.Output, "no listing data can escape a changed query")
				return
			}
			require.NoError(t, err)
			require.NoError(t, adapter.Verify(t.Context(), snap, plan, evidence))
			var result searchRecoveryResult
			require.NoError(t, json.Unmarshal(evidence.Output, &result))
			require.Len(t, result.Jobs, 1)
			require.Equal(t, "111", result.Jobs[0].ID)
		})
	}
}
