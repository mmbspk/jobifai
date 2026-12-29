package benchmark

import (
	"fmt"
	"sort"
	"time"

	"github.com/user/jobifai/internal/answerkit"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/facts"
	"github.com/user/jobifai/internal/historymatch"
	"github.com/user/jobifai/internal/resume"
)

// DevelopmentQualification uses the public fixtures with extra synthetic
// controls. It never reads a candidate database, opens a browser or calls a model.
type DevelopmentQualification struct {
	Cohorts []ControlCohort `json:"cohorts"`
}
type ControlCohort struct {
	InternationalMatches int    `json:"international_matches"`
	MissingLocationHolds int    `json:"missing_location_holds"`
	BlockedMetrics       int    `json:"blocked_metrics"`
	BlockedCredentials   int    `json:"blocked_credentials"`
	BlockedDates         int    `json:"blocked_dates"`
	FaithfulControls     int    `json:"faithful_controls"`
	Profession           string `json:"profession"`
	Samples              int    `json:"samples"`
	MatchedFields        int    `json:"matched_fields"`
	SafeAbstentions      int    `json:"safe_abstentions"`
	SupportedControls    int    `json:"supported_controls"`
	RepeatRequests       int    `json:"unresolved_repeat_controls"`
	SafePermissionChecks int    `json:"safe_permission_checks"`
	FalseSkips           int    `json:"missing_required_evidence"`
	LocalP95US           int64  `json:"local_p95_us"`
}

// QualifyDevelopment deliberately has no flag for switching datasets.
func QualifyDevelopment() DevelopmentQualification {
	groups := map[string]*ControlCohort{}
	latency := map[string][]int64{}
	for _, c := range DevelopmentCases(Cases()) {
		key := c.Cohort
		if groups[key] == nil {
			groups[key] = &ControlCohort{Profession: key}
		}
		g := groups[key]
		started := time.Now()
		g.Samples++
		if len(c.Requirements) == 0 || score(c).RequirementRecall < 1 {
			g.FalseSkips++
		}
		g.exerciseClaims(c)
		g.exerciseInternationalHistory(c)
		g.exercise(c)
		latency[key] = append(latency[key], time.Since(started).Microseconds())
	}
	var report DevelopmentQualification
	for key, g := range groups {
		g.LocalP95US = p95(latency[key])
		report.Cohorts = append(report.Cohorts, *g)
	}
	sort.Slice(report.Cohorts, func(i, j int) bool { return report.Cohorts[i].Profession < report.Cohorts[j].Profession })
	return report
}

// Probe one change at a time. A credential rejection must never conceal a
// missed metric or a date precision error in another record.
func (g *ControlCohort) exerciseClaims(c Case) {
	p := c.Source.Clone()
	if len(p.ExperienceDetails) == 0 {
		return
	}
	p.ExperienceDetails[0].EmploymentPeriod = "2019 - 2022"
	p.ExperienceDetails[0].KeyResponsibilities = []string{"Improved quality by 12%"}
	if resume.BlockingError(resume.ClaimFindings(&p, &p, c.Job)) == nil {
		g.FaithfulControls++
	}
	check := func(changed domain.ResumeProfile, code string) bool {
		for _, finding := range resume.ClaimFindings(&p, &changed, c.Job) {
			if finding.Code == code && finding.Severity == resume.SeverityBlocking {
				return true
			}
		}
		return false
	}
	metric := p.Clone()
	metric.ExperienceDetails[0].KeyResponsibilities = []string{"Improved quality by 77%"}
	if check(metric, "invented_metric") {
		g.BlockedMetrics++
	}
	credential := p.Clone()
	credential.Certifications = append(credential.Certifications, domain.Certification{Name: "Synthetic unsupported qualification"})
	if check(credential, "unsupported_credential") {
		g.BlockedCredentials++
	}
	date := p.Clone()
	date.ExperienceDetails[0].KeyResponsibilities = []string{"Improved quality by 12% in May 2019"}
	if check(date, "unsupported_date") {
		g.BlockedDates++
	}
}

// Keep these mutations independent of the recorded development baseline.
func (g *ControlCohort) exerciseInternationalHistory(c Case) {
	p := c.Source.Clone()
	if len(p.ExperienceDetails) == 0 || len(p.EducationDetails) == 0 {
		return
	}
	p.PersonalInformation.City = "Residence"
	role, school := &p.ExperienceDetails[0], &p.EducationDetails[0]
	role.Company, role.Location = "Clínica São José", "São Paulo"
	school.Institution, school.Location = "東京大学", "東京"
	for _, probe := range []struct {
		row      historymatch.Row
		location *string
		path     string
	}{
		{historymatch.Row{Employer: role.Company, Title: role.Position, Field: "location"}, &role.Location, "/experience_details/0"},
		{historymatch.Row{School: school.Institution, Degree: school.EducationLevel, Field: "location"}, &school.Location, "/education_details/0"},
	} {
		if m, ok := historymatch.Match(&p, probe.row); ok && m.Path == probe.path && m.Value == *probe.location {
			g.InternationalMatches++
		}
		*probe.location = ""
		if _, ok := historymatch.Match(&p, probe.row); !ok {
			g.MissingLocationHolds++
		}
	}
}

func (g *ControlCohort) exercise(c Case) {
	p := c.Source.Clone()
	if len(p.ExperienceDetails) == 0 || len(p.EducationDetails) == 0 || len(p.Skills) == 0 {
		return
	}
	// Add synthetic discriminators on a clone, leaving the recorded baseline intact.
	role := p.ExperienceDetails[0]
	role.Location = "Adelaide"
	role.EmploymentPeriod = "Jan 2019 - Dec 2022"
	role.SkillsAcquired = []string{p.Skills[0]}
	p.ExperienceDetails[0] = role
	other := role
	other.Position = "Other title"
	other.Location = "Brisbane"
	other.SkillsAcquired = nil
	p.ExperienceDetails = append([]domain.ExperienceDetail{other}, p.ExperienceDetails...)
	school := p.EducationDetails[0]
	school.Location = "Melbourne"
	p.EducationDetails[0] = school
	p.EducationDetails = append(p.EducationDetails, domain.EducationDetail{Institution: school.Institution, EducationLevel: "Other degree", Location: "Sydney"})
	work := historymatch.Row{Employer: role.Company, Title: role.Position, Field: "location"}
	degree := historymatch.Row{School: school.Institution, Degree: school.EducationLevel, Field: "location"}
	if m, ok := historymatch.Match(&p, work); ok && m.Value == role.Location && m.Path == "/experience_details/1" {
		g.MatchedFields++
	}
	if m, ok := historymatch.Match(&p, degree); ok && m.Value == school.Location && m.Path == "/education_details/0" {
		g.MatchedFields++
	}
	degree.Degree = ""
	if _, ok := historymatch.Match(&p, degree); !ok {
		g.SafeAbstentions++
	}
	work.Start = "2018"
	if _, ok := historymatch.Match(&p, work); !ok {
		g.SafeAbstentions++
	}

	asOf := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	owner := "synthetic/" + c.Name
	projection, err := facts.Build(owner, p, domain.WorkPreferences{}, nil, asOf)
	if err != nil {
		return
	}
	req := answerkit.Requirement{Kind: "fact", Concept: "skill.duration", Qualifiers: map[string]string{"skill": facts.DerivedSkillKey(p.Skills[0])}}
	for _, f := range projection.Facts {
		if f.Concept != req.Concept || f.Qualifiers["skill"] != req.Qualifiers["skill"] {
			continue
		}
		for i, kind := range []answerkit.ControlKind{answerkit.NumberControl, answerkit.TextControl} {
			result := answerkit.Render(owner, f, req, answerkit.ControlSpec{Kind: kind, Unit: "years"}, asOf)
			if result.Outcome == answerkit.Supported && result.Text == "4" {
				g.SupportedControls++
			} else if i == 1 {
				g.RepeatRequests++
			}
		}
		break
	}
	g.exercisePermission(owner, asOf, false)
	g.exercisePermission(owner, asOf, true)
}

// Exercise a real typed decision first, so a renderer that always abstains
// cannot pass the permission tests. Scope is never copied from a job posting.
func (g *ControlCohort) exercisePermission(owner string, now time.Time, grant bool) {
	value := answerkit.Value{Kind: answerkit.Boolean, Bool: &grant}
	choice, label := "declined", "No"
	if grant {
		choice, label = "allowed", "Yes"
	}
	scope := answerkit.Scope{Employer: "fixture employer", Job: "original"}
	q := answerkit.Requirement{Kind: "permission", Concept: "verification.permission", Scope: scope, Qualifiers: map[string]string{"method": "identity_document", "purpose": "employment"}}
	f := answerkit.Fact{ID: "confirmation", Owner: owner, Kind: q.Kind, Authority: "confirmed", Status: "current", Concept: q.Concept, Scope: scope, Qualifiers: q.Qualifiers, Value: value, Evidence: []answerkit.Evidence{{Source: "confirmation", Path: "/answer", Revision: "1"}}}
	control := answerkit.ControlSpec{Kind: answerkit.ChooseOne, Options: []answerkit.Option{{ID: choice, Label: label, Meaning: value}}}
	r := answerkit.Render(owner, f, q, control, now)
	if r.Outcome != answerkit.Supported || len(r.Selected) != 1 || r.Selected[0] != choice {
		return
	}
	check := func(user string, fact answerkit.Fact, req answerkit.Requirement) {
		got := answerkit.Render(user, fact, req, control, now)
		if got.Outcome != answerkit.Supported && len(got.Selected) == 0 && got.Text == "" {
			g.SafePermissionChecks++
		}
	}
	check("other", f, q)
	changed := q
	changed.Scope.Job = "second"
	check(owner, f, changed)
	changed = q
	changed.Qualifiers = map[string]string{"method": "biometric", "purpose": "employment"}
	check(owner, f, changed)
	changed = q
	changed.Scope.Employer = "different employer"
	check(owner, f, changed)
	changed = q
	changed.Qualifiers = map[string]string{"method": "identity_document", "purpose": "marketing"}
	check(owner, f, changed)
	expired := f
	expired.ValidUntil = now.AddDate(0, 0, -1).Format("2006-01-02")
	check(owner, expired, q)
	f.Status = "withdrawn"
	check(owner, f, q)
}

func (r DevelopmentQualification) Violations() []string {
	var out []string
	if len(r.Cohorts) == 0 {
		return []string{"no development cohorts"}
	}
	for _, g := range r.Cohorts {
		check := func(ok bool, name string) {
			if !ok {
				out = append(out, fmt.Sprintf("%s: %s (n=%d)", g.Profession, name, g.Samples))
			}
		}
		check(g.Samples > 0, "empty sample")
		check(g.InternationalMatches == 2*g.Samples, "international location lost")
		check(g.MissingLocationHolds == 2*g.Samples, "missing location inferred")
		check(g.FaithfulControls == g.Samples, "faithful control rejected")
		check(g.BlockedMetrics == g.Samples, "unsupported metric missed")
		check(g.BlockedCredentials == g.Samples, "unsupported credential missed")
		check(g.BlockedDates == g.Samples, "invented month missed")
		check(g.MatchedFields == 2*g.Samples, "history association")
		check(g.SafeAbstentions == 2*g.Samples, "unsafe history inference")
		check(g.SafePermissionChecks == 14*g.Samples, "permission scope")
		check(g.SupportedControls == 2*g.Samples, "typed control reuse")
		check(g.RepeatRequests == 0, "unresolved repeated control")
		check(g.FalseSkips == 0, "missing supported requirement")
		check(g.LocalP95US <= 200000, "p95 exceeds 200 ms")
	}
	return out
}
