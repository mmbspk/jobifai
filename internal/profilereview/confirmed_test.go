package profilereview

import (
	"strings"
	"testing"

	"github.com/user/jobifai/internal/domain"
)

func confirmed(id, employer, level, kind, statement string) domain.ConfirmedApplicationAnswer {
	return domain.ConfirmedApplicationAnswer{
		ID: id, Status: "active",
		Meaning: domain.AnswerMeaning{Kind: kind, Statement: statement},
		Scope:   domain.AnswerReuseScope{Level: level, Employer: employer},
	}
}

func TestAttachConfirmedShowsOnlySafeEmployerStatementsAsContext(t *testing.T) {
	profile := &domain.ResumeProfile{ExperienceDetails: []domain.ExperienceDetail{
		{ID: "r1", Position: "Nurse", Company: "City Hospital", KeyResponsibilities: []string{"Responsible for patient care"}},
		{ID: "r2", Position: "Carer", Company: "Other Home", KeyResponsibilities: []string{"Helped with daily routines"}},
	}}
	prompts := Detect(profile, asOf)
	expired := confirmed("c5", "City Hospital", "employer", "fact", "Expired statement")
	expired.Meaning.ValidUntil = "2024-01-01"
	jobOnly := confirmed("c6", "City Hospital", "employer", "fact", "Job-specific statement")
	jobOnly.Scope.ExactJobs = []string{"job-1"}
	withdrawn := confirmed("c7", "City Hospital", "employer", "fact", "Withdrawn statement")
	withdrawn.Status = "withdrawn"

	got := AttachConfirmed(prompts, profile, []domain.ConfirmedApplicationAnswer{
		confirmed("c1", " city hospital ", "employer", "fact", "I led the ward infection control audits"),
		confirmed("c2", "City Hospital", "question", "fact", "Question-scoped statement"),
		confirmed("c3", "City Hospital", "employer", "answer_only", "Answer-only statement"),
		confirmed("c4", "City Hospital", "employer", "verification_consent", "Consent statement"),
		expired, jobOnly, withdrawn,
	}, asOf)

	for _, p := range got {
		switch {
		case p.RecordID == "r1" && p.Kind == "vague_responsibility":
			if len(p.ConfirmedStatements) != 1 || !strings.Contains(p.ConfirmedStatements[0], "infection control") {
				t.Errorf("want only the reusable employer statement, got %v", p.ConfirmedStatements)
			}
		default:
			if len(p.ConfirmedStatements) != 0 {
				t.Errorf("%s/%s must not get confirmed context: %v", p.RecordID, p.Kind, p.ConfirmedStatements)
			}
		}
	}
	if len(got) != len(prompts) {
		t.Fatalf("attaching context must not add or remove prompts")
	}
	for _, p := range prompts {
		if len(p.ConfirmedStatements) != 0 {
			t.Fatalf("input prompts must not be modified")
		}
	}
}
