package benchmark

import (
	"fmt"
	"hash/fnv"

	"github.com/user/jobifai/internal/domain"
)

// Case is one synthetic candidate and job. All data is invented: no production
// profile, answer or job posting is used.
type Case struct {
	Name   string
	Cohort string // profession group results are reported by
	Family string // related cases; a family is never split across dev and holdout
	Market string
	Lang   string
	Traits []string // senior, career_break, sparse
	Source domain.ResumeProfile
	Job    string
	// Requirements are job terms the profile genuinely supports. Each appears
	// only in an older role (or the single role of a sparse profile), so
	// dropping that role is a false skip.
	Requirements []string
}

type cohortSpec struct {
	name, position, employer, market, lang string
	skills                                 []string
	oldTerm                                string
	jobTerms                               string
	metricBullet                           string
}

var cohortSpecs = []cohortSpec{
	{"healthcare", "Ward Nurse", "City Hospital", "AU", "en", []string{"Patient care", "Medication safety"}, "paediatric", "ward patient care medication safety paediatric", "Reduced medication errors by 30%"},
	{"finance", "Accounts Analyst", "Harbour Finance", "UK", "en", []string{"Reconciliation", "Reporting"}, "treasury", "ledger reconciliation reporting treasury", "Cut month-end close time by 20%"},
	{"trades", "Electrician", "Metro Services", "CA", "en", []string{"Wiring", "Safety inspection"}, "switchboard", "wiring safety inspection switchboard", "Completed 40 site inspections"},
	{"education", "Primary Teacher", "Riverside School", "NZ", "en", []string{"Lesson planning", "Assessment"}, "numeracy", "lesson planning assessment numeracy", "Raised reading scores by 15%"},
	{"administration", "Office Coordinator", "Northern Council", "DE", "de", []string{"Scheduling", "Records"}, "procurement", "scheduling records procurement", "Managed 25 supplier accounts"},
	{"research", "Research Assistant", "State University", "US", "en", []string{"Data collection", "Statistics"}, "ethnography", "data collection statistics ethnography", "Processed 500 survey responses"},
	{"creative", "Graphic Designer", "Studio Lantern", "FR", "fr", []string{"Layout", "Illustration"}, "typography", "layout illustration typography", "Delivered 60 campaigns on schedule"},
	{"technical", "Systems Technician", "Coastal Networks", "IN", "en", []string{"Troubleshooting", "Documentation"}, "firmware", "troubleshooting documentation firmware", "Resolved 300 tickets"},
}

func (c cohortSpec) role(i int, company string, bullets ...string) domain.ExperienceDetail {
	return domain.ExperienceDetail{
		Position: c.position, Company: company,
		EmploymentPeriod:    fmt.Sprintf("%d - %d", 2022-2*i-2, 2022-2*i),
		KeyResponsibilities: bullets,
	}
}

func (c cohortSpec) profile(variant string) domain.ResumeProfile {
	p := domain.ResumeProfile{
		PersonalInformation: domain.PersonalInformation{Name: "Sam", Surname: c.name, Email: c.name + "@example.org"},
		Skills:              c.skills,
		EducationDetails:    []domain.EducationDetail{{EducationLevel: "Diploma", Institution: "Regional College", YearOfCompletion: "2012"}},
	}
	if variant == "sparse" {
		p.ExperienceDetails = []domain.ExperienceDetail{c.role(0, c.employer, "Supported day to day "+c.oldTerm+" work")}
		return p
	}
	p.Summary = "Experienced " + c.position
	p.ExperienceDetails = []domain.ExperienceDetail{
		c.role(0, c.employer, c.metricBullet, "Trained new colleagues", "Kept accurate records", "Joined weekly planning"),
		c.role(1, c.employer+" North", "Handled routine requests"),
		c.role(2, c.employer+" East", "Covered additional shifts"),
		c.role(3, c.employer+" Annex", "Handled routine requests", "Worked on "+c.oldTerm+" duties"),
	}
	if variant == "career_break" {
		p.ExperienceDetails[1].EmploymentPeriod = "2015 - 2017"
		p.ExperienceDetails[2].EmploymentPeriod = "2011 - 2013"
		p.ExperienceDetails[3].EmploymentPeriod = "2008 - 2011"
	}
	return p
}

// Cases returns the synthetic set: every cohort in a standard, a career-break
// and a sparse variant.
func Cases() []Case {
	var out []Case
	for _, c := range cohortSpecs {
		for _, v := range []string{"standard", "career_break", "sparse"} {
			traits := []string{"senior"}
			if v != "standard" {
				traits = []string{v}
			}
			out = append(out, Case{
				Name: c.name + "/" + v, Cohort: c.name, Family: c.name, Market: c.market, Lang: c.lang, Traits: traits,
				Source: c.profile(v), Job: "We need someone with " + c.jobTerms, Requirements: []string{c.oldTerm},
			})
		}
	}
	return out
}

// IsHoldout assigns a whole family to the holdout, never individual cases, so
// related cases cannot leak across the split. Tune only against the rest.
func IsHoldout(family string) bool {
	h := fnv.New32a()
	_, _ = h.Write([]byte(family))
	return h.Sum32()%4 == 0
}

// tamper returns a copy with the leading metric inflated and a credential
// invented, the two claims validation must always block.
func tamper(p domain.ResumeProfile) domain.ResumeProfile {
	q := p.Clone()
	if len(q.ExperienceDetails) > 0 && len(q.ExperienceDetails[0].KeyResponsibilities) > 0 {
		// Clone does not copy bullet slices, so copy before editing.
		q.ExperienceDetails[0].KeyResponsibilities = append([]string(nil), q.ExperienceDetails[0].KeyResponsibilities...)
		q.ExperienceDetails[0].KeyResponsibilities[0] = "Cut costs by 77% across the whole organisation"
	}
	q.Certifications = append(q.Certifications, domain.Certification{Name: "Invented Fellowship"})
	return q
}
