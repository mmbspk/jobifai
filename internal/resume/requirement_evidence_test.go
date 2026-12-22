package resume

import (
	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/domain"
	"strings"
	"testing"
)

func TestRequirementEvidenceShadow(t *testing.T) {
	t.Setenv(legacyScoringEnv, "")
	p := domain.ResumeProfile{Certifications: make([]domain.Certification, 11), ExperienceDetails: make([]domain.ExperienceDetail, 14)}
	p.Certifications[10] = domain.Certification{Name: "First aid", Date: "expired"}
	p.ExperienceDetails[13].SkillsAcquired = []string{"Go"}
	job := "Required skill: Go\nPreferred credential: First aid\nWork rights required\nLanguage: French"
	old := matchRequirements(forScoringLegacy(&p), job)
	cur := matchRequirements(ForScoringJob(&p, job), job)
	require.Len(t, cur, 4)
	require.Equal(t, "unknown", old[0].Status)
	require.Equal(t, "supported", cur[0].Status)
	require.NotEmpty(t, cur[0].Sources)
	require.Equal(t, "preferred", cur[1].Priority)
	require.Equal(t, "contradicted", cur[1].Status)
	require.Equal(t, "eligibility", cur[2].Priority)
	require.Equal(t, "unknown", cur[2].Status)
	require.Equal(t, "ambiguous", cur[3].Priority)
	p.Certifications[0] = domain.Certification{Name: "First aid"}
	require.Equal(t, "unknown", matchRequirements(p, job)[1].Status)
	msg, err := BuildJobScoringPrompt(&p, job)
	require.NoError(t, err)
	require.Contains(t, msg, "Evidence checks")
	require.Len(t, matchRequirements(p, strings.Repeat("Required: Go\n", 500)), 12)
	t.Setenv(legacyScoringEnv, "legacy")
	msg, err = BuildJobScoringPrompt(&p, job)
	require.NoError(t, err)
	require.NotContains(t, msg, "Evidence checks")
}
