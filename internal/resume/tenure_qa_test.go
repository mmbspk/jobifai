package resume

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/answerkit"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/facts"
)

func TestPromotionRolloverReachesExistingQAAndPrompts(t *testing.T) {
	old := now
	t.Cleanup(func() { now = old })
	p := domain.ResumeProfile{Skills: []string{"Undated"}, Projects: []domain.Project{{Name: "Concurrent project"}}, ExperienceDetails: []domain.ExperienceDetail{
		{Company: "North", Position: "Junior", EmploymentPeriod: "Feb 2023 - Aug 2023", SkillsAcquired: []string{"SQL"}},
		{Company: "North", Position: "Senior", EmploymentPeriod: "Aug 2023 - Present", SkillsAcquired: []string{"SQL"}},
	}}
	for i, expected := range []string{"11 months", "1 year"} {
		date := time.Date(2024, time.January+time.Month(i), 1, 0, 0, 0, 0, time.UTC)
		now = func() time.Time { return date }
		for _, build := range []func(*domain.ResumeProfile, string) (string, error){BuildJobScoringPrompt, BuildTailorPrompt, BuildCoverLetterPrompt} {
			msg, err := build(&p, "SQL analyst")
			require.NoError(t, err)
			require.Contains(t, msg, "Total career (overlapping roles counted once): "+expected)
		}
		projection, err := facts.Build("owner", p, domain.WorkPreferences{}, nil, date)
		require.NoError(t, err)
		count := 0
		for _, f := range projection.Facts {
			if f.Concept != "skill.duration" && f.Concept != "experience.duration" {
				continue
			}
			count++
			if f.Concept == "skill.duration" {
				require.Equal(t, facts.DerivedSkillKey("SQL"), f.Qualifiers["skill"])
			}
			threshold := 1.0
			req := answerkit.Requirement{Kind: "fact", Concept: f.Concept, Qualifiers: f.Qualifiers, Threshold: &answerkit.Value{Kind: answerkit.Number, Numeric: &threshold, Unit: "years"}}
			yes, no := true, false
			result := answerkit.Render("owner", f, req, answerkit.ControlSpec{Kind: answerkit.ChooseOne, Options: []answerkit.Option{
				{ID: "yes", Label: "Yes", Meaning: answerkit.Value{Kind: answerkit.Boolean, Bool: &yes}},
				{ID: "no", Label: "No", Meaning: answerkit.Value{Kind: answerkit.Boolean, Bool: &no}},
			}}, date)
			require.Equal(t, answerkit.Supported, result.Outcome)
			require.Equal(t, []string{[]string{"no", "yes"}[i]}, result.Selected)
		}
		require.Equal(t, 2, count)
	}
}
