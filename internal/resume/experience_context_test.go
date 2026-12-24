package resume

import (
	"strings"
	"testing"
	"time"

	"github.com/user/jobifai/internal/domain"
)

func TestCareerDurationPromptParity(t *testing.T) {
	p := &domain.ResumeProfile{ExperienceDetails: []domain.ExperienceDetail{
		{Company: "A", Position: "Junior", EmploymentPeriod: "Jan 2020 - Dec 2020"},
		{Company: "A", Position: "Senior", EmploymentPeriod: "Jul 2020 - Jun 2021"},
		{Company: "B"},
	}, Projects: []domain.Project{{Name: "Concurrent project"}}, Skills: []string{"SQL"}}
	for _, build := range []func(*domain.ResumeProfile, string) (string, error){BuildJobScoringPrompt, BuildTailorPrompt, BuildCoverLetterPrompt} {
		msg, err := build(p, "Analyst")
		if err != nil || !strings.Contains(msg, "at least 1 year 6 months") {
			t.Fatalf("inconsistent tenure %v %s", err, msg)
		}
	}
}

func TestComputeExperienceContextUsesSharedDurations(t *testing.T) {
	old := now
	t.Cleanup(func() { now = old })
	profile := &domain.ResumeProfile{ExperienceDetails: []domain.ExperienceDetail{
		{Company: "Acme", EmploymentPeriod: "Jan 2020 - Present"},
		{Company: "Brief", EmploymentPeriod: "Jan 2019 - Mar 2019"},
		{Company: "Undated", EmploymentPeriod: "unknown"},
	}}

	now = func() time.Time { return time.Date(2025, 1, 10, 0, 0, 0, 0, time.UTC) }
	want := "- Acme: 5 years\n- Brief: 3 months\n- Total career (overlapping roles counted once): at least 5 years 3 months"
	if got := computeExperienceContext(profile); got != want {
		t.Fatalf("got %q want %q", got, want)
	}

	// Rolling the clock over a month boundary changes the present-anchored role.
	now = func() time.Time { return time.Date(2025, 2, 1, 0, 0, 0, 0, time.UTC) }
	want = "- Acme: 5 years 1 month\n- Brief: 3 months\n- Total career (overlapping roles counted once): at least 5 years 4 months"
	if got := computeExperienceContext(profile); got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}
