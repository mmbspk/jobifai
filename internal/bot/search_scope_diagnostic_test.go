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
