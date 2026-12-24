package resume

import (
	"fmt"
	"strings"

	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/facts"
)

// Guidance is a deterministic reading of the profile and posting. It adds no
// provider call: it only decides which advisory lines reach the generation
// prompt, so length, section priority and bullet depth follow the candidate
// rather than a fixed template.
type Guidance struct {
	Stage        string // early, established or senior
	Focus        string // general, regulated, trades or academic
	CareerChange bool
}

const (
	StageEarly       = "early"
	StageEstablished = "established"
	StageSenior      = "senior"

	FocusGeneral   = "general"
	FocusRegulated = "regulated"
	FocusTrades    = "trades"
	FocusAcademic  = "academic"
)

var tradesTerms = []string{"apprentice", "journeyman", "trade", "ticket", "white card", "high risk", "forklift", "welding", "electrical", "plumbing", "carpentry"}
var regulatedTerms = []string{"licen", "registered", "registration", "chartered", "cpa", "rn", "bar admission", "practising", "practicing", "board certified", "accredited"}

// GuidanceFor derives Guidance from the profile and the posting text.
func GuidanceFor(p *domain.ResumeProfile, jobDesc string) Guidance {
	g := Guidance{Stage: StageEarly, Focus: FocusGeneral}
	if p == nil {
		return g
	}
	var periods []string
	for _, r := range p.ExperienceDetails {
		if r.EmploymentPeriod != "" {
			periods = append(periods, r.EmploymentPeriod)
		}
	}
	if lo, _, _, _, ok := facts.CompletedMonths(periods, now()); ok {
		switch {
		case lo >= 120:
			g.Stage = StageSenior
		case lo >= 24:
			g.Stage = StageEstablished
		}
	}
	g.Focus = focusOf(p)
	g.CareerChange = isCareerChange(p, jobDesc)
	return g
}

func focusOf(p *domain.ResumeProfile) string {
	if len(p.Publications)+len(p.Grants)+len(p.Presentations) >= 3 {
		return FocusAcademic
	}
	var credentials []string
	for _, c := range p.Certifications {
		credentials = append(credentials, c.Name+" "+c.Issuer)
	}
	words := terms(strings.Join(credentials, " "))
	text := " " + strings.ToLower(strings.Join(credentials, " ")) + " "
	for _, t := range tradesTerms {
		if strings.Contains(text, t) {
			return FocusTrades
		}
	}
	for _, t := range regulatedTerms {
		if len(t) <= 3 {
			if words[t] || strings.Contains(text, " "+t+" ") {
				return FocusRegulated
			}
			continue
		}
		if strings.Contains(text, t) {
			return FocusRegulated
		}
	}
	return FocusGeneral
}

// isCareerChange is true when no recent role relates to the posting but the
// candidate's skills, credentials or education do.
func isCareerChange(p *domain.ResumeProfile, jobDesc string) bool {
	job := terms(jobDesc)
	if len(job) == 0 || len(p.ExperienceDetails) == 0 {
		return false
	}
	for i, r := range p.ExperienceDetails {
		if i >= scoringRecentRoles {
			break
		}
		if overlap(job, r.Position+" "+r.Industry+" "+strings.Join(r.KeyResponsibilities, " ")) > 0 {
			return false
		}
	}
	other := strings.Join(p.Skills, " ")
	for _, c := range p.Certifications {
		other += " " + c.Name
	}
	for _, e := range p.EducationDetails {
		other += " " + e.FieldOfStudy + " " + e.EducationLevel
	}
	return overlap(job, other) > 0
}

// SectionPriority orders resume sections by what the reader needs first. The
// order is deterministic, so the same candidate and posting always get the same
// emphasis; sections the profile lacks are skipped by the writer.
func (g Guidance) SectionPriority() []string {
	switch {
	case g.Focus == FocusAcademic:
		return []string{"education", "publications", "grants", "presentations", "experience", "skills", "certifications"}
	case g.Focus == FocusRegulated || g.Focus == FocusTrades:
		return []string{"summary", "certifications", "experience", "skills", "education"}
	case g.CareerChange:
		return []string{"summary", "skills", "certifications", "education", "experience"}
	case g.Stage == StageEarly:
		return []string{"summary", "education", "projects", "experience", "skills", "certifications"}
	default:
		return []string{"summary", "experience", "skills", "certifications", "education", "projects"}
	}
}

// OrderedResumeSections appends unprioritised sections in the legacy render
// order, retaining every section without changing entry order within it.
func OrderedResumeSections(priority []string) ([]string, error) {
	legacy := []string{"summary", "skills", "experience", "projects", "certifications", "publications", "presentations", "grants", "education", "languages"}
	known := make(map[string]bool, len(legacy))
	for _, section := range legacy {
		known[section] = true
	}
	seen := make(map[string]bool, len(legacy))
	order := make([]string, 0, len(legacy))
	for _, section := range priority {
		if !known[section] || seen[section] {
			return nil, fmt.Errorf("invalid or duplicate resume section %q", section)
		}
		seen[section] = true
		order = append(order, section)
	}
	for _, section := range legacy {
		if !seen[section] {
			order = append(order, section)
		}
	}
	return order, nil
}

// Text renders the advisory lines. kind is "resume" or "cover".
func (g Guidance) Text(kind string) string {
	var lines []string
	if kind == "resume" {
		switch g.Stage {
		case StageEarly:
			lines = append(lines, "- Career stage: early. Aim for one page. Lead with education, training, placements and the projects or volunteering the profile supplies. Do not inflate experience.")
		case StageEstablished:
			lines = append(lines, "- Career stage: established. Aim for one to two pages. Give recent relevant roles the most detail and older or unrelated roles one or two lines.")
		default:
			lines = append(lines, "- Career stage: senior. Keep every role, but give recent relevant roles the most detail and compress older roles to at most one bullet. Follow the market's page convention.")
		}
	}
	switch g.Focus {
	case FocusRegulated:
		lines = append(lines, "- Regulated profession: show licences, registrations and mandatory credentials prominently, exactly as supplied, including numbers and dates.")
	case FocusTrades:
		lines = append(lines, "- Trade profession: show licences, tickets and safety certifications prominently. Describe hands-on scope, equipment and site types plainly; do not pad with generic soft skills.")
	case FocusAcademic:
		lines = append(lines, "- Academic profile: keep the full research, teaching, publication, grant and presentation record; length follows the record, not a page target.")
	}
	if g.CareerChange {
		lines = append(lines, "- Career change: open with transferable skills and qualifications that relate to the posting. Keep earlier roles factual and do not rename titles.")
	}
	if kind == "resume" {
		lines = append(lines, "- Section priority (omit sections the profile does not supply; never invent content for one): "+strings.Join(g.SectionPriority(), ", ")+".")
	}
	if len(lines) == 0 && kind != "resume" {
		return ""
	}
	lines = append(lines, "- Use the vocabulary of the candidate's own field and the posting; do not borrow terms from other professions. Numbers must come from the profile; qualitative impact is acceptable.")
	return strings.Join(lines, "\n")
}
