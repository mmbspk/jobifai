package benchmark

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Release budgets enforced in CI. Latency is generous: it guards against an
// order-of-magnitude regression, not machine noise.
var releaseBudgets = Budgets{
	MinFactPreservation:  1,
	MinUnsupportedRecall: 1,
	MaxFalseBlockRate:    0,
	MinRequirementRecall: 1,
	MaxP95LocalMicros:    200_000,
	MaxProviderCalls:     0,
}

func TestReleaseBudgetsHoldOnDevAndHoldout(t *testing.T) {
	for _, split := range []string{"dev", "holdout"} {
		rep := Run(Cases(), split)
		require.NotEmpty(t, rep.Cases, split)
		assert.Empty(t, rep.Check(releaseBudgets), split)
		for _, c := range rep.Cohorts {
			assert.Positive(t, c.Samples)
		}
	}
}

func TestCohortCoverageAndLeakageFreeSplit(t *testing.T) {
	cohorts, traits, markets := map[string]bool{}, map[string]bool{}, map[string]bool{}
	famSplit := map[string]bool{}
	for _, c := range Cases() {
		cohorts[c.Cohort], markets[c.Market] = true, c.Market != ""
		for _, tr := range c.Traits {
			traits[tr] = true
		}
		if prev, ok := famSplit[c.Family]; ok {
			assert.Equal(t, prev, IsHoldout(c.Family))
		}
		famSplit[c.Family] = IsHoldout(c.Family)
	}
	for _, want := range []string{"healthcare", "finance", "trades", "education", "administration", "research", "creative", "technical"} {
		assert.True(t, cohorts[want], want)
	}
	assert.True(t, traits["career_break"] && traits["sparse"] && traits["senior"])
	assert.GreaterOrEqual(t, len(markets), 5)

	dev, hold := Run(Cases(), "dev"), Run(Cases(), "holdout")
	assert.NotEmpty(t, hold.Cases, "an independent holdout must exist")
	devCohorts := map[string]bool{}
	for _, c := range dev.Cohorts {
		devCohorts[c.Cohort] = true
	}
	for _, c := range hold.Cohorts {
		assert.False(t, devCohorts[c.Cohort], "cohort %s appears in both splits", c.Cohort)
	}
}

func TestFailingFixtureViolatesBudgetsAndNamesTheCohort(t *testing.T) {
	cases := Cases()
	// Remove the only mention of the older-role term from one standard case so
	// the scoring evidence cannot contain it: a genuine false skip.
	for i := range cases {
		if cases[i].Name == "finance/standard" {
			cases[i].Requirements = []string{"requirement absent from the profile"}
		}
	}
	rep := Run(cases, "all")
	violations := rep.Check(releaseBudgets)
	require.NotEmpty(t, violations)
	assert.Contains(t, violations[0], "finance")

	tight := releaseBudgets
	tight.MaxP95LocalMicros = 0
	assert.NotEmpty(t, Run(Cases(), "all").Check(tight), "latency budget is enforced")
}

func TestRegressionsReportWorstFirst(t *testing.T) {
	base := Run(Cases(), "all")
	cases := Cases()
	for i := range cases {
		if cases[i].Cohort == "trades" {
			cases[i].Requirements = []string{"absent"}
		}
	}
	regs := Run(cases, "all").Regressions(base)
	require.NotEmpty(t, regs)
	assert.Equal(t, "trades", regs[0].Cohort)
	assert.Equal(t, "requirement_recall", regs[0].Metric)
	assert.Empty(t, base.Regressions(base))
}

func TestHarnessIsOfflineAndHonestAboutUnmeasuredEvidence(t *testing.T) {
	rep := Run(Cases(), "all")
	assert.Zero(t, rep.ProviderCalls)
	assert.Equal(t, "unverified", rep.EvidenceTiers["vendor_sandbox"])
	assert.Contains(t, rep.NotMeasured, "permission_safety")
}

func TestTamperedClaimsAreBlockedAndFaithfulProfileIsNot(t *testing.T) {
	c := Cases()[0]
	r := score(c)
	assert.True(t, r.UnsupportedDetected)
	assert.False(t, r.FalseBlock)
}
