package benchmark

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// devBaseline records the development-split results measured before #268
// generation work. The holdout split is deliberately never recorded here so it
// stays available for one independent evaluation.
func devBaseline() Report {
	cohorts := []string{"administration", "education", "finance", "healthcare", "trades"}
	rep := Report{Split: "dev"}
	for _, c := range cohorts {
		rep.Cohorts = append(rep.Cohorts, CohortResult{
			Cohort: c, Samples: 3,
			FactPreservation: 1, UnsupportedRecall: 1, FalseBlockRate: 0, RequirementRecall: 1,
		})
	}
	return rep
}

func TestDevBaselineHasNoRegressions(t *testing.T) {
	base := devBaseline()
	rep := Run(Cases(), "dev")
	require.Len(t, rep.Cohorts, len(base.Cohorts))
	for i, c := range rep.Cohorts {
		assert.Equal(t, base.Cohorts[i].Cohort, c.Cohort)
		assert.Equal(t, base.Cohorts[i].Samples, c.Samples)
	}
	assert.Empty(t, rep.Regressions(base))
	assert.Zero(t, rep.ProviderCalls)
}
