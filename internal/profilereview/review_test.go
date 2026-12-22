package profilereview

import (
	"strings"
	"testing"
	"time"

	"github.com/user/jobifai/internal/domain"
)

var asOf = time.Date(2025, 3, 15, 0, 0, 0, 0, time.UTC)

func TestReviewRevisionBindsAchievementWithoutLosingPriorResponse(t *testing.T) {
	p := &domain.ResumeProfile{ExperienceDetails: []domain.ExperienceDetail{{ID: "one", Position: "Teacher", Location: "Perth", EmploymentPeriod: "Jan 2021 - Dec 2023", KeyResponsibilities: []string{"Taught classes"}}}}
	before := Detect(p, asOf)
	p.ExperienceDetails[0].KeyResponsibilities[0] = "Helped with classes"
	after := Detect(p, asOf)
	if len(before) != 1 || len(after) != 1 || before[0].ID != after[0].ID || before[0].SourceRevision == "" || before[0].SourceRevision == after[0].SourceRevision {
		t.Fatal("review answer must remain editable but require a new confirmation")
	}
}

func kinds(ps []Prompt) map[string]int {
	m := map[string]int{}
	for _, p := range ps {
		m[p.Kind]++
	}
	return m
}

func TestDetectFindsGapsWithoutProposingValues(t *testing.T) {
	profile := &domain.ResumeProfile{
		PersonalInformation: domain.PersonalInformation{City: "Melbourne"},
		ExperienceDetails: []domain.ExperienceDetail{{
			ID: "r1", Position: "Nurse", Company: "City Hospital", EmploymentPeriod: "2019 - 2021",
			KeyResponsibilities: []string{"Responsible for patient care", "Reduced ward medication errors by 30% through a new checklist process"},
		}},
		EducationDetails: []domain.EducationDetail{{ID: "e1", EducationLevel: "Bachelor"}},
		Certifications:   []domain.Certification{{ID: "c1", Name: "First Aid"}},
	}
	ps := Detect(profile, asOf)
	got := kinds(ps)
	for _, k := range []string{"missing_location", "partial_dates", "vague_responsibility", "missing_institution", "missing_completion", "missing_issuer"} {
		if got[k] == 0 {
			t.Errorf("missing prompt kind %s: %v", k, got)
		}
	}
	if got["vague_responsibility"] != 1 {
		t.Errorf("quantified responsibility must not be flagged: %v", got)
	}
	for _, p := range ps {
		if p.Requirement != Optional || p.Source == "" || p.IntendedUse == "" {
			t.Errorf("incomplete prompt %+v", p)
		}
		if strings.Contains(p.Question, "Melbourne") {
			t.Errorf("residence leaked into prompt: %q", p.Question)
		}
	}
}

func TestDetectIsStableAndSkipsCompleteOrUnidentifiedRecords(t *testing.T) {
	complete := &domain.ResumeProfile{ExperienceDetails: []domain.ExperienceDetail{{
		ID: "r1", Position: "Teacher", Company: "School", Location: "Perth", EmploymentPeriod: "Jan 2020 - Dec 2021",
		KeyResponsibilities: []string{"Led a team of 12 teachers across three year levels"},
	}, {Company: "No ID", EmploymentPeriod: "2020 - 2021"}}}
	if ps := Detect(complete, asOf); len(ps) != 0 {
		t.Fatalf("expected no prompts, got %+v", ps)
	}
	gap := &domain.ResumeProfile{ExperienceDetails: []domain.ExperienceDetail{{ID: "r1", Company: "School"}}}
	a, b := Detect(gap, asOf), Detect(gap, asOf)
	if len(a) != 1 || a[0].ID != b[0].ID {
		t.Fatalf("prompt IDs must be stable: %+v %+v", a, b)
	}
	if Detect(nil, asOf) != nil {
		t.Fatal("nil profile")
	}
}
