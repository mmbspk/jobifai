package resume

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/user/jobifai/internal/domain"
)

func fixedNow(t *testing.T) {
	t.Helper()
	old := now
	t.Cleanup(func() { now = old })
	now = func() time.Time { return time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC) }
}

func role(position, period string, bullets ...string) domain.ExperienceDetail {
	return domain.ExperienceDetail{Position: position, Company: "Org", EmploymentPeriod: period, KeyResponsibilities: bullets}
}

func TestGuidanceForProfessionPersonas(t *testing.T) {
	fixedNow(t)
	cases := []struct {
		name         string
		profile      domain.ResumeProfile
		job          string
		stage, focus string
		change       bool
	}{
		{"graduate", domain.ResumeProfile{
			EducationDetails:  []domain.EducationDetail{{FieldOfStudy: "Biology"}},
			ExperienceDetails: []domain.ExperienceDetail{role("Intern", "2025-09 - 2026-03", "Assisted lab work")},
		}, "Laboratory assistant needed", StageEarly, FocusGeneral, false},
		{"experienced specialist", domain.ResumeProfile{
			ExperienceDetails: []domain.ExperienceDetail{role("Analyst", "2010-01 - Present", "Built forecasts")},
		}, "Senior analyst forecasts", StageSenior, FocusGeneral, false},
		{"career changer", domain.ResumeProfile{
			Skills:            []string{"Bookkeeping", "Negotiation"},
			ExperienceDetails: []domain.ExperienceDetail{role("Chef", "2018-01 - Present", "Ran the kitchen")},
		}, "Bookkeeping clerk for accounts", StageEstablished, FocusGeneral, true},
		{"regulated professional", domain.ResumeProfile{
			Certifications:    []domain.Certification{{Name: "Registered Nurse", Issuer: "Nursing Board"}},
			ExperienceDetails: []domain.ExperienceDetail{role("Nurse", "2015-01 - Present", "Cared for patients")},
		}, "Nurse for wards", StageSenior, FocusRegulated, false},
		{"tradesperson", domain.ResumeProfile{
			Certifications:    []domain.Certification{{Name: "Electrical licence", Issuer: "State"}, {Name: "White card"}},
			ExperienceDetails: []domain.ExperienceDetail{role("Electrician", "2019-01 - Present", "Wired sites")},
		}, "Electrician for sites", StageEstablished, FocusTrades, false},
		{"academic", domain.ResumeProfile{
			Publications:      []domain.Publication{{Title: "A"}, {Title: "B"}},
			Grants:            []domain.Grant{{Project: "G"}},
			ExperienceDetails: []domain.ExperienceDetail{role("Lecturer", "2012-01 - Present", "Taught courses")},
		}, "Lecturer in biology", StageSenior, FocusAcademic, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			g := GuidanceFor(&tc.profile, tc.job)
			assert.Equal(t, tc.stage, g.Stage)
			assert.Equal(t, tc.focus, g.Focus)
			assert.Equal(t, tc.change, g.CareerChange)
			assert.NotEmpty(t, g.Text("resume"))
			tc.profile.ApplicationDefaults.SalaryExpectation = "private-salary-marker"
			files, err := filepath.Glob("../../resume_markets/market_*.yaml")
			require.NoError(t, err)
			require.GreaterOrEqual(t, len(files), 9)
			for _, file := range files {
				market, err := LoadMarket(file)
				require.NoError(t, err)
				for _, task := range []string{domain.TaskResumeTailoring, domain.TaskCoverLetter} {
					prefix := market.TailoredPrompt
					if task == domain.TaskCoverLetter {
						prefix = market.CoverLetterPrompt
					}
					desc := prefix + "\nJob Description: " + tc.job
					input, err := json.Marshal(map[string]any{"profile": tc.profile, "job_description": desc})
					require.NoError(t, err)
					got, err := ProviderMessages(task, input)
					require.NoError(t, err)
					if task == domain.TaskCoverLetter {
						want, err := BuildCoverLetterMessages(&tc.profile, desc, "")
						require.NoError(t, err)
						require.Equal(t, want, got, file)
					} else {
						want, err := BuildTailorMessages(&tc.profile, desc)
						require.NoError(t, err)
						require.Equal(t, want, got, file)
					}
					require.Len(t, got, 2)
					require.Contains(t, got[1].Content, tc.job, file)
					require.Contains(t, got[1].Content, tc.profile.ExperienceDetails[0].Position, file)
					for _, m := range got {
						require.NotContains(t, m.Content, "private-salary-marker", file)
					}
				}
			}
		})
	}
}

func TestSectionPriorityIsDeterministicAndFollowsProfile(t *testing.T) {
	first := func(g Guidance) string { return g.SectionPriority()[1] }
	assert.Equal(t, "publications", first(Guidance{Focus: FocusAcademic, Stage: StageSenior}))
	assert.Equal(t, "certifications", first(Guidance{Focus: FocusTrades, Stage: StageEarly}))
	assert.Equal(t, "skills", first(Guidance{Focus: FocusGeneral, CareerChange: true}))
	assert.Equal(t, "education", first(Guidance{Focus: FocusGeneral, Stage: StageEarly}))
	assert.Equal(t, "experience", first(Guidance{Focus: FocusGeneral, Stage: StageSenior}))
	g := Guidance{Focus: FocusRegulated, Stage: StageSenior}
	assert.Equal(t, g.SectionPriority(), g.SectionPriority())
	assert.Contains(t, g.Text("resume"), "Section priority")
	assert.NotContains(t, g.Text("cover"), "Section priority")
}

func TestGuidanceDoesNotMisreadOrdinaryWords(t *testing.T) {
	fixedNow(t)
	p := domain.ResumeProfile{Certifications: []domain.Certification{{Name: "First aid", Issuer: "Training Centre"}}}
	assert.Equal(t, FocusGeneral, GuidanceFor(&p, "").Focus)
}

func TestCoverLetterRelevantEvidence(t *testing.T) {
	t.Setenv(legacyScoringEnv, "")
	p := domain.ResumeProfile{
		Languages:    []domain.Language{{Language: "French"}, {Language: "Swedish"}},
		Projects:     []domain.Project{{Name: "Literacy outreach", Description: "private project details"}, {Name: "Unrelated"}},
		Publications: []domain.Publication{{Title: "Literacy outcomes"}, {Title: "Botany"}},
	}
	msg, err := BuildCoverLetterPrompt(&p, "French literacy teacher")
	require.NoError(t, err)
	for _, term := range []string{"French", "Literacy outreach", "Literacy outcomes"} {
		require.Contains(t, msg, term)
	}
	for _, term := range []string{"Swedish", "Botany", "Unrelated", "private project details"} {
		require.NotContains(t, msg, term)
	}
	require.Len(t, ForCoverLetterJob(&p, "French literacy teacher").Languages, 1)
	require.Empty(t, ForCoverLetterJob(&p, "").Projects)
	t.Setenv(legacyScoringEnv, "legacy")
	require.Empty(t, ForCoverLetterJob(&p, "French literacy teacher").Projects)
}

func TestCoverLetterKeepsCredentialsAndRelevantOlderRole(t *testing.T) {
	fixedNow(t)
	p := domain.ResumeProfile{
		Certifications: []domain.Certification{{Name: "Registered Nurse", Issuer: "Nursing Board"}},
		ExperienceDetails: []domain.ExperienceDetail{
			role("Clerk", "2023-01 - Present", "Filed records"),
			role("Clerk", "2021-01 - 2022-12", "Filed records"),
			role("Clerk", "2019-01 - 2020-12", "Filed records"),
			role("Clerk", "2017-01 - 2018-12", "Filed records"),
			role("Paediatric nurse", "2010-01 - 2016-12", "Triage of paediatric patients"),
		},
	}
	out := ForCoverLetterJob(&p, "Paediatric nurse for triage")
	require.Len(t, out.Certifications, 1)
	assert.Contains(t, out.ExperienceDetails[4].KeyResponsibilities, "Triage of paediatric patients")
	assert.Empty(t, out.ExperienceDetails[3].KeyResponsibilities, "unrelated older role stays a header")
}

func TestGenerationPromptsShareGuidanceAndStayFieldNeutral(t *testing.T) {
	fixedNow(t)
	p := domain.ResumeProfile{
		Certifications:    []domain.Certification{{Name: "Electrical licence"}},
		ExperienceDetails: []domain.ExperienceDetail{role("Electrician", "2019-01 - Present", "Wired sites")},
	}
	job := "Electrician for commercial sites"
	resumeMsgs, err := BuildTailorMessages(&p, job)
	require.NoError(t, err)
	coverMsgs, err := BuildCoverLetterMessages(&p, job, "")
	require.NoError(t, err)

	assert.Contains(t, resumeMsgs[1].Content, "Trade profession")
	assert.Contains(t, coverMsgs[1].Content, "Trade profession")
	assert.NotContains(t, coverMsgs[1].Content, "Career stage", "length guidance applies to resumes only")

	// The provider-task path used by the bot and manual generation renders the same messages.
	in, _ := json.Marshal(map[string]any{"profile": p, "job_description": job})
	viaTask, err := ProviderMessages(domain.TaskResumeTailoring, in)
	require.NoError(t, err)
	assert.Equal(t, resumeMsgs[1].Content, viaTask[1].Content)

	for _, m := range append(resumeMsgs, coverMsgs...) {
		assert.NotContains(t, m.Content, "microservices")
		assert.NotContains(t, m.Content, "Shipped")
	}
}
