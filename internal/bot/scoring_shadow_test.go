package bot

import (
	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/resume"
	"testing"
)

// Offline paired replay. The fixture rubric awards the threshold only when
// the mandatory skill is present. These are not live provider predictions.
func TestEvidenceSkipShadow(t *testing.T) {
	for _, tc := range []struct {
		name, skill                   string
		force, easy, oldSkip, newSkip bool
	}{
		{"older qualifying role", "SQL", false, true, true, false},
		{"unrelated role", "CAD", false, true, true, true},
		{"manual override", "CAD", true, true, false, false},
		{"non-native override", "CAD", true, false, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := domain.ResumeProfile{ExperienceDetails: make([]domain.ExperienceDetail, 15)}
			p.ExperienceDetails[14].SkillsAcquired = []string{tc.skill}
			replay := func(mode string) bool {
				t.Setenv("JOBIFAI_SCORING_EVIDENCE", mode)
				evidence := resume.ForScoringJob(&p, "Required skill: SQL")
				score := 6
				for _, r := range evidence.ExperienceDetails {
					for _, s := range r.SkillsAcquired {
						if s == "SQL" {
							score = 7
						}
					}
				}
				return skipAtThreshold(score, 7, tc.force, tc.easy)
			}
			require.Equal(t, tc.oldSkip, replay("legacy"))
			require.Equal(t, tc.newSkip, replay(""))
		})
	}
}
