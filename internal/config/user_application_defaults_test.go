package config_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/user/jobifai/internal/config"
	"github.com/user/jobifai/internal/domain"
)

func TestApplyUnsetUserApplicationFields_LegacySparseTrialRow(t *testing.T) {
	sparse := domain.GeneralSettings{
		HumanBehavior: domain.HumanBehaviorConfig{DailyApplicationLimit: 5},
	}
	got := config.ApplyUnsetUserApplicationFields(sparse)
	assert.Equal(t, 7, got.JobSuitabilityScore)
	assert.Equal(t, 25, got.MaxJobsPerKeyword)
	assert.True(t, got.RequireReview)
	assert.Equal(t, 5, got.HumanBehavior.DailyApplicationLimit)
}

func TestApplyUnsetUserApplicationFields_PreservesExplicitReviewOff(t *testing.T) {
	custom := domain.GeneralSettings{
		RequireReview:       false,
		JobSuitabilityScore: 8,
		MaxJobsPerKeyword:   10,
	}
	got := config.ApplyUnsetUserApplicationFields(custom)
	assert.False(t, got.RequireReview)
	assert.Equal(t, 8, got.JobSuitabilityScore)
}

func TestApplyUnsetUserApplicationFields_PreservesExplicitZeroSuitabilityThreshold(t *testing.T) {
	custom := domain.GeneralSettings{
		RequireReview:       true,
		JobSuitabilityScore: 0,
		MaxJobsPerKeyword:   25,
	}
	got := config.ApplyUnsetUserApplicationFields(custom)
	assert.Equal(t, 0, got.JobSuitabilityScore)
	assert.Equal(t, 25, got.MaxJobsPerKeyword)
}

func TestAIReviewInheritsUntilExplicitlySet(t *testing.T) {
	for _, bot := range []bool{true, false} {
		s := domain.GeneralSettings{RequireReview: bot}
		assert.Equal(t, bot, s.AIApplyReviewRequired())
		for _, ai := range []bool{true, false} {
			s.RequireAIApplyReview = &ai
			assert.Equal(t, ai, s.AIApplyReviewRequired())
			assert.Equal(t, bot, s.RequireReview)
		}
	}
}
