package resume_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/resume"
)

func makeTestProfile() *domain.ResumeProfile {
	exp := make([]domain.ExperienceDetail, 5)
	for i := range exp {
		exp[i] = domain.ExperienceDetail{
			Position:            "Analyst",
			Company:             "Corp",
			KeyResponsibilities: []string{"task a", "task b", "task c", "task d", "task e"},
		}
	}
	return &domain.ResumeProfile{
		PersonalInformation: domain.PersonalInformation{Name: "Alice", Email: "alice@example.com"},
		Summary:             "experienced professional",
		Skills:              []string{"Go", "Python"},
		ExperienceDetails:   exp,
		Interests:           []string{"reading"},
		Certifications:      []domain.Certification{{Name: "AWS"}},
	}
}

func TestForScoring_CapsExperience(t *testing.T) {
	p := makeTestProfile()
	out := resume.ForScoring(p)
	assert.Len(t, out.ExperienceDetails, 5, "all roles stay visible")
	for i, e := range out.ExperienceDetails {
		assert.LessOrEqual(t, len(e.KeyResponsibilities), 3, "caps bullets to 3")
		if i >= 3 {
			assert.Empty(t, e.KeyResponsibilities, "unrelated older roles are headers only")
		}
	}
}

func TestForScoring_RemovesContactInfo(t *testing.T) {
	p := makeTestProfile()
	out := resume.ForScoring(p)
	assert.Empty(t, out.PersonalInformation.Email, "ForScoring omits personal information")
	assert.Empty(t, out.PersonalInformation.Name)
	assert.Empty(t, out.Interests)
	assert.Len(t, out.Certifications, 1, "credentials are evidence")
}

func TestForScoring_KeepsSummaryAndSkills(t *testing.T) {
	p := makeTestProfile()
	out := resume.ForScoring(p)
	assert.Equal(t, "experienced professional", out.Summary)
	assert.Equal(t, []string{"Go", "Python"}, out.Skills)
}

func TestForTailoring_IncludesFullDetails(t *testing.T) {
	p := makeTestProfile()
	out := resume.ForTailoring(p)
	assert.Len(t, out.ExperienceDetails, len(p.ExperienceDetails), "keeps all roles")
	assert.Nil(t, out.Interests, "strips interests")
	assert.NotEmpty(t, out.Certifications, "preserves certifications")
}

func TestForCoverLetter_KeepsKeyFields(t *testing.T) {
	p := makeTestProfile()
	out := resume.ForCoverLetter(p)
	assert.Equal(t, "experienced professional", out.Summary)
	assert.LessOrEqual(t, len(out.ExperienceDetails), 3, "caps roles to 3")
	for _, e := range out.ExperienceDetails {
		assert.LessOrEqual(t, len(e.KeyResponsibilities), 5, "caps bullets to 5")
	}
}

func TestForFormFilling_KeepsContactInfo(t *testing.T) {
	p := makeTestProfile()
	p.Skills = make([]string, 15)
	for i := range p.Skills {
		p.Skills[i] = "skill"
	}
	out := resume.ForFormFilling(p)
	assert.Equal(t, "alice@example.com", out.PersonalInformation.Email)
	assert.LessOrEqual(t, len(out.Skills), 10, "caps skills to 10")
	for _, e := range out.ExperienceDetails {
		assert.Empty(t, e.KeyResponsibilities, "strips bullet points")
	}
}

func TestForScoring_NilProfile(t *testing.T) {
	out := resume.ForScoring(nil)
	assert.Empty(t, out.Skills)
}

func TestForTailoring_NilProfile(t *testing.T) {
	out := resume.ForTailoring(nil)
	assert.Empty(t, out.Skills)
}

func TestDocumentGenerationOmitsApplicationAnswersAndRecordIDs(t *testing.T) {
	p := makeTestProfile()
	p.ExperienceDetails[0].ID = "32be1278-8a91-4bc4-a1d4-0b44d1ff0b21"
	p.ApplicationDefaults = domain.ApplicationDefaults{
		FormAnswers:       map[string]string{"private_field": "PRIVATE_FORM_ANSWER"},
		SalaryExpectation: "PRIVATE_SALARY_EXPECTATION",
		WorkRights:        []domain.ApplicationWorkRight{{ID: "d3cbeb51-a3ce-4b79-82a6-e9723e671623", Details: "PRIVATE_WORK_AUTHORIZATION"}},
		CustomAnswers:     []domain.ApplicationAnswer{{Answer: "PRIVATE_RESTRICTED_STATEMENT"}},
	}

	for _, profile := range []domain.ResumeProfile{resume.ForTailoring(p), resume.ForCoverLetter(p)} {
		raw, err := json.Marshal(profile)
		assert.NoError(t, err)
		for _, secret := range []string{"PRIVATE_FORM_ANSWER", "PRIVATE_SALARY_EXPECTATION", "PRIVATE_WORK_AUTHORIZATION", "PRIVATE_RESTRICTED_STATEMENT", "32be1278-8a91-4bc4-a1d4-0b44d1ff0b21"} {
			assert.NotContains(t, string(raw), secret)
		}
	}
	assert.Equal(t, "32be1278-8a91-4bc4-a1d4-0b44d1ff0b21", p.ExperienceDetails[0].ID, "trimming must not mutate the source profile")

	tailorMessages, err := resume.BuildTailorMessages(p, "A role with scheduling responsibilities.")
	assert.NoError(t, err)
	coverMessages, err := resume.BuildCoverLetterMessages(p, "A role with scheduling responsibilities.", "")
	assert.NoError(t, err)
	prompt := ""
	for _, message := range append(tailorMessages, coverMessages...) {
		prompt += message.Content
	}
	for _, secret := range []string{"PRIVATE_FORM_ANSWER", "PRIVATE_SALARY_EXPECTATION", "PRIVATE_WORK_AUTHORIZATION", "PRIVATE_RESTRICTED_STATEMENT"} {
		assert.False(t, strings.Contains(prompt, secret), "document prompts must not disclose %s", secret)
	}
}
