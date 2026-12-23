//go:build ats_independent

package benchmark

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

// Only a deliberate, local qualification can score this frozen set. Retire
// the entire set after the first evaluation, including a failed evaluation.
func TestIndependentReserve(t *testing.T) {
	if os.Getenv("CI") != "" || os.Getenv("JOBIFAI_EVALUATE_RESERVE") != "v2" {
		t.Skip("manual release evaluation only")
	}
	raw, err := os.ReadFile("testdata/reserve-v2.json")
	require.NoError(t, err)
	require.Equal(t, "6da3cb97290e1bc56078520e488c862145e9b4534f1f8f0f4f06a7b43bcd0633", fmt.Sprintf("%x", sha256.Sum256(raw)))
	var cases []Case
	require.NoError(t, json.Unmarshal(raw, &cases))
	require.Len(t, cases, 24)
	public := map[string]bool{}
	for _, c := range Cases() {
		public[c.Family] = true
		public[c.Cohort] = true
	}
	names := map[string]bool{}
	for _, c := range cases {
		require.False(t, public[c.Family] || public[c.Cohort] || names[c.Name])
		names[c.Name] = true
		require.NotEmpty(t, c.Requirements)
		require.NotEmpty(t, c.Source.ExperienceDetails)
	}
	report := evaluate(cases, "reserve-v2")
	require.Len(t, report.Cohorts, 8)
	for _, c := range report.Cohorts {
		require.Equal(t, 3, c.Samples)
	}
	data, err := json.Marshal(report.Cohorts)
	require.NoError(t, err)
	t.Logf("reserve-v2 cohorts %s", data)
	require.Empty(t, report.Check(releaseBudgets))
}
