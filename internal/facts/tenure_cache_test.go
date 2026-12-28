package facts

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/domain"
)

func TestPromotionCacheExpiresOnRolloverAndSourceEdit(t *testing.T) {
	s, cfg, _ := fixture(t)
	ctx := context.Background()
	clock := time.Date(2025, 1, 31, 23, 59, 59, 0, time.UTC)
	s.Now = func() time.Time { return clock }
	p := domain.ResumeProfile{ExperienceDetails: []domain.ExperienceDetail{
		{Company: "North", Position: "Junior", EmploymentPeriod: "Feb 2024 - Aug 2024", SkillsAcquired: []string{"Payroll"}},
		{Company: "North", Position: "Senior", EmploymentPeriod: "Aug 2024 - Present", SkillsAcquired: []string{"Payroll"}},
	}, Projects: []domain.Project{{Name: "Concurrent migration", Technologies: []string{"Payroll"}}, {Name: "Concurrent audit", Technologies: []string{"Payroll"}}}}
	check := func(years float64) {
		t.Helper()
		concepts := []string{"skill.duration", "experience.duration"}
		for _, concept := range concepts {
			_, err := s.Find(ctx, "candidate", concept)
			require.ErrorIs(t, err, ErrProjectionStale)
		}
		_, err := s.Refresh(ctx, "candidate")
		require.NoError(t, err)
		for _, concept := range concepts {
			got, err := s.Find(ctx, "candidate", concept)
			require.NoError(t, err)
			require.Len(t, got, 1)
			require.NotNil(t, got[0].Value.Numeric)
			require.Equal(t, years, *got[0].Value.Numeric)
			require.Equal(t, clock.Format("2006-01-02"), got[0].ValidUntil)
		}
	}
	require.NoError(t, cfg.Set("candidate", "resume_profile", p))
	check(0)
	clock = clock.Add(time.Second)
	check(1)
	p.ExperienceDetails[0].EmploymentPeriod = "Mar 2024 - Aug 2024"
	require.NoError(t, cfg.Set("candidate", "resume_profile", p))
	check(0)
}
