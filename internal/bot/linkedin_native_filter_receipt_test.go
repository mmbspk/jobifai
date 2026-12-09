package bot

import (
	"github.com/stretchr/testify/require"
	"net/url"
	"testing"
)

func TestLinkedInNativeFilterReceiptRequiresOneOwnedFacetAndPreservedIntent(t *testing.T) {
	req := linkedInCriteriaRequest()
	req.Filters = map[string]string{"f_E": "4,5", "f_JT": "F,C"}
	before := "https://www.linkedin.com/jobs/search-results/?keywords=Engineer&geoId=104123456&f_TPR=r604800"
	group := linkedInCriteriaGroups[1]
	candidate, binding, err := linkedInNativeFilterCandidate(req, before, before+"&f_NATIVE_LEVEL=opaque-senior", group)
	require.NoError(t, err)
	require.Equal(t, linkedInNativeFilterBinding{Key: "f_NATIVE_LEVEL", Value: "opaque-senior"}, binding)
	parsed, err := url.Parse(candidate.ExpectedURL)
	require.NoError(t, err)
	require.False(t, parsed.Query().Has("f_E"))
	require.Equal(t, "opaque-senior", parsed.Query().Get("f_NATIVE_LEVEL"))
	require.Equal(t, "4,5", req.Filters["f_E"], "the original declaration must remain immutable")
	require.Equal(t, "F,C", candidate.Filters["f_JT"])
	for _, tc := range []struct{ name, current string }{
		{"keyword changed", "https://www.linkedin.com/jobs/search-results/?keywords=Another&geoId=104123456&f_TPR=r604800&f_NATIVE_LEVEL=x"},
		{"date removed", "https://www.linkedin.com/jobs/search-results/?keywords=Engineer&geoId=104123456&f_NATIVE_LEVEL=x"},
		{"location changed", "https://www.linkedin.com/jobs/search-results/?keywords=Engineer&geoId=999&f_TPR=r604800&f_NATIVE_LEVEL=x"},
		{"two facets", before + "&f_NATIVE_LEVEL=x&f_OTHER=y"},
		{"another declared filter consumed", before + "&f_JT=wrong"},
		{"unrelated navigation", before + "&redirect=https://outside.example"},
		{"foreign origin", "https://outside.example/jobs/search-results/?keywords=Engineer&geoId=104123456&f_TPR=r604800&f_NATIVE_LEVEL=x"},
		{"non-search route", "https://www.linkedin.com/jobs/view/123/?keywords=Engineer&geoId=104123456&f_TPR=r604800&f_NATIVE_LEVEL=x"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			unchanged, _, err := linkedInNativeFilterCandidate(req, before, tc.current, group)
			require.Error(t, err)
			require.Equal(t, req, unchanged)
		})
	}
}

func TestLinkedInNativeSharedFacetAppendPreservesPreviouslyConfirmedGroups(t *testing.T) {
	old := "f_SA_id_227001:277001"
	added := old + "$f_SA_id_226001:274001,272015"
	req := searchRecoveryRequest{Platform: "linkedin", ExpectedURL: "https://www.linkedin.com/jobs/search-results/?keywords=Engineer&geoId=104123456&f_TPR=r604800&f_SAL=" + old + "&f_JT=F%2CC", Keyword: "Engineer"}
	before := "https://www.linkedin.com/jobs/search-results/?keywords=Engineer&geoId=104123456&f_TPR=r604800&f_SAL=" + old
	known := map[string]linkedInNativeFilterBinding{"f_E": {Key: "f_SAL", Value: old}}
	candidate, binding, err := linkedInNativeFilterCandidate(req, before, "https://www.linkedin.com/jobs/search-results/?keywords=Engineer&geoId=104123456&f_TPR=r604800&f_SAL="+added, linkedInCriteriaGroups[2], known)
	require.NoError(t, err)
	require.Equal(t, added, binding.Value)
	parsed, err := url.Parse(candidate.ExpectedURL)
	require.NoError(t, err)
	require.Equal(t, added, parsed.Query().Get("f_SAL"))
	require.False(t, parsed.Query().Has("f_JT"))
	for _, bad := range []string{"f_SA_id_227001:999$f_SA_id_226001:274001", old + "$f_SA_id_227001:999", old + "$f_SA_id_226001:274001$f_SA_id_225001:1"} {
		_, _, err := linkedInNativeFilterCandidate(req, before, "https://www.linkedin.com/jobs/search-results/?keywords=Engineer&geoId=104123456&f_TPR=r604800&f_SAL="+bad, linkedInCriteriaGroups[2], known)
		require.Error(t, err, "another group's value, duplicate field identity or multiple new fields cannot be adopted")
	}
	require.True(t, linkedInCriteriaValuesEquivalent("f_SAL", added, "f_SA_id_226001:274001,272015$"+old))
	require.False(t, linkedInCriteriaValuesEquivalent("keywords", added, "f_SA_id_226001:274001,272015$"+old))
}
