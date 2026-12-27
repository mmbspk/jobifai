// Package profilereview finds gaps in a saved profile and proposes optional
// questions. It is deterministic: it makes no provider calls, proposes no
// values, and never changes the profile or any application permission.
package profilereview

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/facts"
)

// Detection only knows a field is optional; employer-required fields are
// decided per application form.
const Optional = "optional"

// AchievementAnswerKinds are the kinds of answer to an achievement question;
// skipping or not knowing are response statuses, not answer kinds.
var AchievementAnswerKinds = []string{
	"qualitative", "exact_number", "approximate_number", "team_attribution", "confidential",
}

type Prompt struct {
	ID             string   `json:"id"`
	Kind           string   `json:"kind"`
	Section        string   `json:"section"`
	RecordID       string   `json:"record_id"`
	Field          string   `json:"field"`
	Label          string   `json:"label"`
	Requirement    string   `json:"requirement"`
	Question       string   `json:"question"`
	Source         string   `json:"source"`
	IntendedUse    string   `json:"intended_use"`
	SourceRevision string   `json:"source_revision"`
	OriginalLine   string   `json:"original_line,omitempty"`
	OriginalValue  string   `json:"original_value,omitempty"`
	AnswerKinds    []string `json:"answer_kinds,omitempty"`
	// Statements already confirmed for the same employer; context only.
	ConfirmedStatements []string `json:"confirmed_statements,omitempty"`
}

var (
	reNumber = regexp.MustCompile(`\d`)
	vague    = regexp.MustCompile(`(?i)^(responsible for|duties include|worked on|helped with|assisted with|involved in|handled)\b`)
)

func promptID(recordID, kind, field string) string {
	sum := sha256.Sum256([]byte(recordID + "|" + kind + "|" + field))
	return "pr_" + hex.EncodeToString(sum[:8])
}

func newPrompt(section, recordID, kind, field, label, question, source, use string) Prompt {
	return Prompt{
		ID: promptID(recordID, kind, field), Kind: kind, Section: section, RecordID: recordID,
		Field: field, Label: label, Requirement: Optional, Question: question,
		Source: source, IntendedUse: use, SourceRevision: promptID(recordID, kind, field+":"+label),
	}
}

// Bind answers to identifying fields even when a repeated employer or
// school keeps the same display label. Preserve prompt IDs for withdrawal.
func bindRecord(prompts []Prompt, fields ...string) {
	identity := fmt.Sprintf("%q", fields)
	for i := range prompts {
		p := &prompts[i]
		if p.Kind != "vague_responsibility" {
			p.SourceRevision = promptID(p.RecordID, p.Kind, p.SourceRevision+identity)
		}
	}
}

// Detect returns prompts for missing locations, partial dates, incomplete
// credentials and vague responsibilities. Records without a stable ID are
// skipped, because a prompt could not be deduplicated or resolved. A missing
// role location is asked for on its own: the candidate's residence is never
// used to fill it.
func Detect(profile *domain.ResumeProfile, asOf time.Time) []Prompt {
	if profile == nil {
		return nil
	}
	var out []Prompt
	for _, role := range profile.ExperienceDetails {
		if role.ID == "" {
			continue
		}
		start := len(out)
		name := roleName(role)
		src := "Your profile: " + name
		if strings.TrimSpace(role.Location) == "" {
			out = append(out, newPrompt("experience", role.ID, "missing_location", "location", name,
				fmt.Sprintf("Where was the role %q based? Leave blank if it was remote or you prefer not to say.", name),
				src, "Shown on resumes and used to answer location questions about this employer."))
		}
		if p := partialPeriod(role.EmploymentPeriod, asOf); p != "" {
			out = append(out, newPrompt("experience", role.ID, "partial_dates", "employment_period", name,
				fmt.Sprintf("The dates for %q are %s. If you know them, enter the complete corrected start and end dates, including months.", name, p),
				src, "Used to calculate how long you held the role; unknown months are never assumed."))
			out[len(out)-1].OriginalValue = role.EmploymentPeriod
			out[len(out)-1].SourceRevision = promptID(role.ID, "partial_dates", "employment_period:"+role.EmploymentPeriod)
		}
		for i, line := range role.KeyResponsibilities {
			if !isVague(line) {
				continue
			}
			p := newPrompt("experience", role.ID, "vague_responsibility", fmt.Sprintf("key_responsibilities/%d", i), name,
				fmt.Sprintf("For %q: what was the scope, your contribution and the result of %q?", name, strings.TrimSpace(line)),
				src, "Used to write stronger, accurate resume and cover letter statements, only after you confirm them.")
			// An index alone can point at a different achievement after an edit.
			p.OriginalLine = line
			p.SourceRevision = promptID(role.ID, p.Kind, fmt.Sprintf("%q:%q:%q:%q:%q", p.Field, role.Company, role.Position, role.EmploymentPeriod, line))
			p.AnswerKinds = AchievementAnswerKinds
			out = append(out, p)
		}
		bindRecord(out[start:], role.Company, role.Position, role.EmploymentPeriod)
	}
	for _, edu := range profile.EducationDetails {
		if edu.ID == "" {
			continue
		}
		start := len(out)
		name := firstNonEmpty(edu.Institution, edu.EducationLevel, "education entry")
		src := "Your profile: " + name
		if strings.TrimSpace(edu.Institution) == "" {
			out = append(out, newPrompt("education", edu.ID, "missing_institution", "institution", name,
				"Which institution awarded this qualification?", src, "Shown on resumes and used for education questions."))
		} else if strings.TrimSpace(edu.Location) == "" {
			out = append(out, newPrompt("education", edu.ID, "missing_location", "location", name,
				fmt.Sprintf("Where is %q located? Leave blank if you prefer not to say.", name),
				src, "Shown on resumes and used to answer location questions about this institution."))
		}
		if strings.TrimSpace(edu.YearOfCompletion) == "" {
			out = append(out, newPrompt("education", edu.ID, "missing_completion", "year_of_completion", name,
				"When did you complete this, or is it still in progress?", src, "Used for education questions and timelines."))
		}
		bindRecord(out[start:], edu.Institution, edu.EducationLevel, edu.FieldOfStudy, edu.StartDate, edu.YearOfCompletion)
	}
	for _, cert := range profile.Certifications {
		if cert.ID == "" || strings.TrimSpace(cert.Name) == "" {
			continue
		}
		start := len(out)
		name := strings.TrimSpace(cert.Name)
		if strings.TrimSpace(cert.Date) == "" {
			out = append(out, newPrompt("certifications", cert.ID, "missing_credential_date", "date", name,
				fmt.Sprintf("What date is printed on %q, if any? Specify whether it is an issue or expiry date.", name),
				"Your profile: "+name, "For your review only. A missing date does not establish current validity."))
		}
		if strings.TrimSpace(cert.Issuer) == "" {
			out = append(out, newPrompt("certifications", cert.ID, "missing_issuer", "issuer", name,
				fmt.Sprintf("Who issued %q?", name), "Your profile: "+name, "Shown on resumes and used to verify credential questions."))
		}
		bindRecord(out[start:], cert.Name, cert.Issuer, cert.Date)
	}
	return out
}

// VisiblePrompts suppresses equivalent open bullets within the same role.
// Never transfer an answer to another index or hide an editable saved response.
func VisiblePrompts(prompts []Prompt, responses map[string]Response) []Prompt {
	seen := map[[2]string]bool{}
	key := func(p Prompt) [2]string {
		return [2]string{p.RecordID, strings.ToLower(strings.Join(strings.Fields(p.OriginalLine), " "))}
	}
	for _, p := range prompts {
		if r, ok := responses[p.ID]; ok && p.OriginalLine != "" && r.SourceRevision == p.SourceRevision {
			seen[key(p)] = true
		}
	}
	var out []Prompt
	for _, p := range prompts {
		if _, saved := responses[p.ID]; !saved && p.OriginalLine != "" {
			k := key(p)
			if seen[k] {
				continue
			}
			seen[k] = true
		}
		out = append(out, p)
	}
	return out
}

func roleName(r domain.ExperienceDetail) string {
	if r.Position != "" && r.Company != "" {
		return r.Position + " at " + r.Company
	}
	return firstNonEmpty(r.Position, r.Company, "role")
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// partialPeriod describes imprecise dates, or "" when the period is precise,
// empty or unreadable (unreadable text is left to the editor, not guessed).
func partialPeriod(period string, asOf time.Time) string {
	lo, hi, _, _, ok := facts.CompletedMonths([]string{period}, asOf)
	if !ok || lo == hi {
		return ""
	}
	return fmt.Sprintf("%q, which could mean %s", period, facts.FormatTenure(lo, hi, true))
}

// isVague flags responsibilities that state a duty without scope or result.
func isVague(line string) bool {
	line = strings.TrimSpace(line)
	if line == "" || reNumber.MatchString(line) {
		return false
	}
	return vague.MatchString(line) || len(strings.Fields(line)) < 5
}

// Response statuses a candidate may record for a prompt.
const (
	StatusAnswered = "answered"
	StatusSkipped  = "skipped"
	StatusUnknown  = "unknown"
)

const MaxAnswerLength = 1000

// Response is a candidate's reply to a prompt. It is stored apart from the
// profile and never changes it or any application permission.
type Response struct {
	SourceRevision string `json:"source_revision,omitempty"`
	Status         string `json:"status"`
	AnswerKind     string `json:"answer_kind,omitempty"`
	Text           string `json:"text,omitempty"`
	UpdatedAt      string `json:"updated_at"`
}

// Validate checks a response for the given prompt.
func (r Response) Validate(p Prompt) error {
	switch r.Status {
	case StatusSkipped, StatusUnknown:
		if r.Text != "" || r.AnswerKind != "" {
			return fmt.Errorf("%s responses carry no answer", r.Status)
		}
	case StatusAnswered:
		if strings.TrimSpace(r.Text) == "" {
			return fmt.Errorf("an answer is needed")
		}
		if len([]rune(r.Text)) > MaxAnswerLength {
			return fmt.Errorf("answer is longer than %d characters", MaxAnswerLength)
		}
		if p.Kind == "partial_dates" {
			lo, hi, maxKnown, _, ok := facts.CompletedMonths([]string{r.Text}, time.Now())
			if !ok || !maxKnown || lo != hi {
				return fmt.Errorf("answer must be a complete, supported date range")
			}
		}
		if len(p.AnswerKinds) > 0 {
			ok := false
			for _, k := range p.AnswerKinds {
				ok = ok || k == r.AnswerKind
			}
			if !ok {
				return fmt.Errorf("answer_kind must be one of %v", p.AnswerKinds)
			}
		} else if r.AnswerKind != "" {
			return fmt.Errorf("this prompt takes no answer_kind")
		}
	default:
		return fmt.Errorf("status must be answered, skipped or unknown")
	}
	return nil
}
