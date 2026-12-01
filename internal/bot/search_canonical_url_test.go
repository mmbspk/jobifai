package bot

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/recovery"
)

const seekCanonicalRequestedURL = "https://au.seek.com/jobs?keywords=Senior+Software+Engineer&where=All+Adelaide+SA&worktype=242%2C244&workarrangement=1%2C2&daterange=7"
const seekCanonicalObservedURL = "https://www.seek.com.au/Senior-Software-Engineer-jobs/in-All-Adelaide-SA?worktype=242%2C244&workarrangement=1%2C2&daterange=7&page=2"

func TestSeekCanonicalSearchRetainsRequestedIntent(t *testing.T) {
	req := searchRecoveryRequest{Platform: "seek", ExpectedURL: seekCanonicalRequestedURL, Keyword: "Senior Software Engineer", Location: "All Adelaide SA", Filters: map[string]string{"worktype": "242,244", "daterange": "7"}}
	require.NoError(t, searchQueryMatches(req, seekCanonicalObservedURL))
	for _, current := range []string{
		strings.Replace(seekCanonicalObservedURL, "Senior-Software-Engineer-jobs", "Junior-Software-Engineer-jobs", 1),
		strings.Replace(seekCanonicalObservedURL, "All-Adelaide-SA", "All-Sydney-NSW", 1),
		strings.Replace(seekCanonicalObservedURL, "www.seek.com.au", "nz.seek.com", 1),
		strings.Replace(seekCanonicalObservedURL, "worktype=242%2C244&", "", 1),
		strings.Replace(seekCanonicalObservedURL, "daterange=7", "daterange=30", 1),
		seekCanonicalObservedURL + "&keywords=Accountant",
		seekCanonicalObservedURL + "&where=All+Sydney+NSW",
	} {
		require.Equal(t, recovery.InvalidScope, recovery.ErrorCode(searchQueryMatches(req, current)), current)
	}
	punctuation := searchRecoveryRequest{Platform: "seek", ExpectedURL: "https://au.seek.com/jobs?keywords=C%2B%2B"}
	require.NoError(t, searchQueryMatches(punctuation, "https://au.seek.com/C++-jobs"))
	require.Equal(t, recovery.InvalidScope, recovery.ErrorCode(searchQueryMatches(punctuation, "https://au.seek.com/C-jobs")))
}

func TestSeekCanonicalSearchNativeReadStillRequiresCurrentOwnership(t *testing.T) {
	for _, variant := range []string{"native canonical read", "different location", "hidden authentication"} {
		t.Run(variant, func(t *testing.T) {
			html, current := pipelineGuardKnownHTML("seek"), seekCanonicalObservedURL
			if variant == "different location" {
				current = strings.Replace(current, "All-Adelaide-SA", "All-Sydney-NSW", 1)
			}
			if variant == "hidden authentication" {
				html = strings.Replace(html, "<header ", "<header style='display:none' ", 1)
			}
			model := &searchFixtureModel{}
			b := New(Config{UserID: "seek-canonical-owned", RecoveryModel: model})
			br := workerFixtureBrowser(t, func(string) string { return html })
			page := navigateAndWait(t, br, current)
			req := searchRecoveryRequest{Platform: "seek", ExpectedURL: seekCanonicalRequestedURL, Keyword: "Senior Software Engineer", Location: "All Adelaide SA"}
			jobs, empty, err := b.readSearchBatch(t.Context(), page, req, "Adelaide")
			if variant == "native canonical read" {
				require.NoError(t, err)
				require.Len(t, jobs, 1)
				require.Equal(t, "111", jobs[0].ID)
			} else {
				require.Error(t, err)
				require.Empty(t, jobs)
				code := recovery.InvalidScope
				if variant == "hidden authentication" {
					code = recovery.AuthRequired
				}
				require.Equal(t, code, recovery.ErrorCode(err))
			}
			require.False(t, empty)
			require.Zero(t, model.proposals.Load())
			require.Zero(t, model.verifications.Load())
		})
	}
}
