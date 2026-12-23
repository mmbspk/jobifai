package profilereview

import (
	"strings"
	"time"

	"github.com/user/jobifai/internal/domain"
)

const (
	maxConfirmedContext = 3
	maxStatementRunes   = 300
)

// AttachConfirmed adds statements the candidate already confirmed for the same
// employer to achievement prompts, so they can reuse them knowingly instead of
// being asked again from scratch. Confirmations are context only: they never
// resolve a prompt, fill a field or widen what an application may disclose.
func AttachConfirmed(prompts []Prompt, profile *domain.ResumeProfile, confirmations []domain.ConfirmedApplicationAnswer, asOf time.Time) []Prompt {
	if profile == nil || len(confirmations) == 0 {
		return prompts
	}
	employers := map[string]string{}
	for _, role := range profile.ExperienceDetails {
		if role.ID != "" && strings.TrimSpace(role.Company) != "" {
			employers[role.ID] = strings.ToLower(strings.TrimSpace(role.Company))
		}
	}
	today := asOf.UTC().Format("2006-01-02")
	out := make([]Prompt, len(prompts))
	copy(out, prompts)
	for i, p := range out {
		employer, ok := employers[p.RecordID]
		if !ok || p.Kind != "vague_responsibility" {
			continue
		}
		var statements []string
		for _, c := range confirmations {
			if !reusableForEmployer(c, employer, today) {
				continue
			}
			statements = append(statements, truncateRunes(strings.TrimSpace(c.Meaning.Statement), maxStatementRunes))
			if len(statements) == maxConfirmedContext {
				break
			}
		}
		out[i].ConfirmedStatements = statements
	}
	return out
}

func reusableForEmployer(c domain.ConfirmedApplicationAnswer, employer, today string) bool {
	if c.Status != "active" || len(c.Scope.ExactJobs) > 0 || strings.TrimSpace(c.Meaning.Statement) == "" {
		return false
	}
	if c.Meaning.Kind != "fact" || c.Scope.Level != "employer" {
		return false
	}
	if c.Meaning.ValidUntil != "" && c.Meaning.ValidUntil < today {
		return false
	}
	return strings.ToLower(strings.TrimSpace(c.Scope.Employer)) == employer
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
