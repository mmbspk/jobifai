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

func TestPartialDateAnswersArePreciseAndRevisionBound(t *testing.T) {
	profile := &domain.ResumeProfile{ExperienceDetails: []domain.ExperienceDetail{{
		ID: "role", Position: "Teacher", EmploymentPeriod: "2019 - 2021",
	}}}
	before := Detect(profile, asOf)
	var partial Prompt
	for _, p := range before {
		if p.Kind == "partial_dates" {
			partial = p
			break
		}
	}
	if partial.ID == "" || partial.OriginalValue != "2019 - 2021" || partial.SourceRevision == "" {
		t.Fatalf("partial-date prompt should retain its source value: %+v", before)
	}
	if err := (Response{Status: StatusAnswered, Text: "Jan 2019 - Dec 2021"}).Validate(partial); err != nil {
		t.Fatalf("complete month-precision dates should be accepted: %v", err)
	}
	if err := (Response{Status: StatusAnswered, Text: "2019 - 2021"}).Validate(partial); err == nil {
		t.Fatal("year-only bounds must not be accepted as a precise correction")
	}

	profile.ExperienceDetails[0].EmploymentPeriod = "Jan 2019 - Dec 2021"
	for _, p := range Detect(profile, asOf) {
		if p.Kind == "partial_dates" {
			t.Fatalf("precise dates should resolve the prompt: %+v", p)
		}
	}
	profile.ExperienceDetails[0].EmploymentPeriod = "2020 - 2022"
	changed := Detect(profile, asOf)
	var changedPartial Prompt
	for _, p := range changed {
		if p.Kind == "partial_dates" {
			changedPartial = p
			break
		}
	}
	if changedPartial.ID == "" || changedPartial.SourceRevision == partial.SourceRevision || changedPartial.OriginalValue != "2020 - 2022" {
		t.Fatalf("changed dates must create a new source revision: %+v", changed)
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

func TestEquivalentReviewQuestionsStayScopedAndEditable(t *testing.T) {
	p := &domain.ResumeProfile{Certifications: []domain.Certification{{ID: "cert", Name: "CPR", Issuer: "College"}}}
	for _, id := range []string{"first", "second"} {
		p.ExperienceDetails = append(p.ExperienceDetails, domain.ExperienceDetail{ID: id, Company: "Same", Location: "Perth", KeyResponsibilities: []string{"Helped with records", "Helped  with records"}})
	}
	all := Detect(p, asOf)
	if len(all) != 5 || len(VisiblePrompts(all, nil)) != 3 || kinds(all)["missing_credential_date"] != 1 {
		t.Fatal(all)
	}
	saved := map[string]Response{all[1].ID: {SourceRevision: all[1].SourceRevision}}
	got := VisiblePrompts(all, saved)
	if len(got) != 3 || got[0].ID != all[1].ID || got[1].RecordID != "second" {
		t.Fatal(got)
	}
	saved[all[1].ID] = Response{SourceRevision: "stale"}
	if len(VisiblePrompts(all, saved)) != 4 {
		t.Fatal("a stale response hid a current question")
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
