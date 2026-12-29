package resume

import "github.com/user/jobifai/internal/domain"

// capExperience returns up to maxRoles entries, each with at most maxBullets
// key responsibilities. Remaining fields are preserved unchanged.
func capExperience(exp []domain.ExperienceDetail, maxRoles, maxBullets int) []domain.ExperienceDetail {
	if len(exp) > maxRoles {
		exp = exp[:maxRoles]
	}
	out := make([]domain.ExperienceDetail, len(exp))
	for i, e := range exp {
		out[i] = e
		if maxBullets >= 0 && len(e.KeyResponsibilities) > maxBullets {
			bullets := make([]string, maxBullets)
			copy(bullets, e.KeyResponsibilities)
			out[i].KeyResponsibilities = bullets
		}
	}
	return out
}

// ForScoring is ForScoringJob without a job description: recent roles with
// their usual bullets, older roles as headers, plus credentials and languages.
func ForScoring(p *domain.ResumeProfile) domain.ResumeProfile {
	return ForScoringJob(p, "")
}

// ForCoverLetter returns a trimmed profile for cover letter generation.
// Keeps: contact details, summary, skills, recent 3 roles (5 bullets each).
// Drops: certifications, presentations, grants, interests, publications, education details.
func ForCoverLetter(p *domain.ResumeProfile) domain.ResumeProfile {
	if p == nil {
		return domain.ResumeProfile{}
	}
	out := domain.ResumeProfile{
		PersonalInformation: p.PersonalInformation,
		Summary:             p.Summary,
		Skills:              p.Skills,
		ExperienceDetails:   capExperience(p.ExperienceDetails, 3, 5),
		PromptInstructions:  p.PromptInstructions,
	}
	clearRecordIDs(&out)
	return out
}

// ForCoverLetterJob selects cover-letter evidence through the same job-aware
// path as scoring, so a relevant older role or a mandatory credential is kept
// and unrelated roles stay as headers. Contact details are added back because
// scoring never needs them.
func ForCoverLetterJob(p *domain.ResumeProfile, jobDesc string) domain.ResumeProfile {
	if p == nil {
		return domain.ResumeProfile{}
	}
	out := ForScoringJob(p, jobDesc)
	out.PersonalInformation = p.PersonalInformation
	// Preserve the scoring projection's bounded matching research and
	// portfolio evidence. Avoid unrelated language and no-job defaults.
	job := terms(jobDesc)
	if len(job) == 0 {
		out.Projects, out.Publications = nil, nil
	}
	languages := out.Languages
	out.Languages = nil
	for _, l := range languages {
		if overlap(job, l.Language) > 0 {
			out.Languages = append(out.Languages, l)
		}
	}
	clearRecordIDs(&out)
	return out
}

// ForTailoring excludes application-only answers and internal record IDs.
// The tailoring prompt explicitly requires publications, grants, and presentations.
func ForTailoring(p *domain.ResumeProfile) domain.ResumeProfile {
	if p == nil {
		return domain.ResumeProfile{}
	}
	out := *p
	out.Interests = nil
	out.ApplicationDefaults = domain.ApplicationDefaults{}
	out.ConfirmedAnswers = nil
	clearRecordIDs(&out)
	return out
}

// ForFormFilling returns a minimal profile for answering individual form questions.
// Keeps: personal info, application defaults, first 10 skills, exp titles+periods
// (no bullet points), languages.
// This is the most aggressive trim — each field is answered with a 1–5 word reply
// but the full profile would otherwise be re-sent 500+ times per day.
func ForFormFilling(p *domain.ResumeProfile) domain.ResumeProfile {
	if p == nil {
		return domain.ResumeProfile{}
	}
	skills := p.Skills
	if len(skills) > 10 {
		skills = skills[:10]
	}
	exp := make([]domain.ExperienceDetail, len(p.ExperienceDetails))
	for i, e := range p.ExperienceDetails {
		exp[i] = domain.ExperienceDetail{
			Position:         e.Position,
			Company:          e.Company,
			EmploymentPeriod: e.EmploymentPeriod,
			Location:         e.Location,
			Industry:         e.Industry,
		}
	}
	out := domain.ResumeProfile{
		PersonalInformation: p.PersonalInformation,
		ApplicationDefaults: p.ApplicationDefaults,
		Skills:              skills,
		ExperienceDetails:   exp,
		Languages:           p.Languages,
		EducationDetails:    p.EducationDetails,
	}
	clearRecordIDs(&out)
	return out
}

func clearRecordIDs(p *domain.ResumeProfile) {
	*p = p.WithoutRecordIDs()
}
