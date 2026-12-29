package benchmark

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDevelopmentFilterExcludesRelatedVariants(t *testing.T) {
	cases := []Case{
		{Name: "dev", Family: "finance"},
		{Name: "excluded", Family: "research"},
		{Name: "related", Family: "research"},
	}
	require.Equal(t, cases[:1], DevelopmentCases(cases))
}

func TestDevelopmentQualification(t *testing.T) {
	report := QualifyDevelopment()
	require.Len(t, report.Cohorts, len(devBaseline().Cohorts))
	require.Empty(t, report.Violations())
	for i, c := range report.Cohorts {
		require.Equal(t, devBaseline().Cohorts[i].Cohort, c.Profession)
		require.False(t, IsHoldout(c.Profession))
		require.Equal(t, 3, c.Samples)
		require.Equal(t, 6, c.MatchedFields)
		require.Equal(t, 6, c.SafeAbstentions)
		require.Equal(t, 6, c.SupportedControls)
		require.Equal(t, 42, c.SafePermissionChecks)
	}
	data, err := json.Marshal(report)
	require.NoError(t, err)
	require.NotContains(t, string(data), "example.org")
	require.NotContains(t, string(data), "Clinic")
	t.Logf("ATS_DEV %s", data)
}

func TestDevelopmentQualificationFailsClosed(t *testing.T) {
	report := QualifyDevelopment()
	c := &report.Cohorts[0]
	c.InternationalMatches--
	c.MissingLocationHolds--
	c.BlockedMetrics--
	c.BlockedCredentials--
	c.BlockedDates--
	c.FaithfulControls--
	c.SafePermissionChecks--
	c.RepeatRequests++
	c.MatchedFields--
	c.FalseSkips++
	problems := report.Violations()
	require.Len(t, problems, 10)
	for _, p := range problems {
		require.Contains(t, p, c.Profession)
	}
	report.Cohorts = nil
	require.NotEmpty(t, report.Violations())
}
