package domain

import (
	"slices"
	"strings"
	"time"
)

const PermissionVersion = 1
const PrivacyMethod = "recruitment_privacy"

// Only an entire recognized text qualifies. Never infer terms from a link,
// heading, substring, model summary or a personal attestation of review.
const RecruitmentTerms = "We use your application data only to assess this application. Only our recruiting team can access it. We delete it after recruitment ends."

// Each version is reviewed as a whole. Do not stitch clauses together or
// reuse an earlier decision when the employer changes the text.
const RecruitmentTermsAlternative = "Your application data is used solely to evaluate this application. Access is restricted to our recruitment team. We delete your data when recruitment ends."

func reviewedTerms(text string) bool {
	switch text {
	case RecruitmentTerms, RecruitmentTermsAlternative:
		return true
	}
	return false
}

// PermissionMethod accepts positive, single-purpose questions with literal
// choices. Other wording (including negation) requires an explicit answer.
func PermissionMethod(question string, f *ApplicationAnswerField) string {
	if f == nil || f.Version != 1 || f.Truncated || f.Group != "" || (f.Type != "radio" && f.Type != "select") {
		return ""
	}
	if len(f.Options) != 2 || !slices.Contains(f.Options, "Yes") || !slices.Contains(f.Options, "No") {
		return ""
	}
	question = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(question)), "?")
	if reviewedTerms(f.HelpText) {
		switch question {
		case "do you agree to our privacy policy", "do you accept our privacy policy", "do you agree to the recruitment privacy policy", "do you accept the recruitment privacy policy", "do you consent to our recruitment privacy policy":
			return PrivacyMethod
		}
	}
	if f.HelpText != "" {
		return ""
	}
	for _, prefix := range []string{"do you consent to ", "do you agree to ", "do you authorize ", "do you authorise "} {
		if method, ok := strings.CutPrefix(question, prefix); ok {
			switch method {
			case "a reference check", "reference checks", "an employment reference check", "employment reference checks":
				return "reference_check"
			case "a background check", "background checks", "background screening", "an employment background check", "a pre-employment background check", "pre-employment background screening":
				return "background_check"
			case "biometric verification", "facial verification":
				return "facial_biometrics"
			case "a government-issued id check", "government-issued id verification":
				return "identity_document"
			}
		}
	}
	return ""
}

type PermissionTarget struct {
	Method, Employer, Country, JobID, Platform, Signature, PrivacyTerms string
}
type PermissionDecision struct {
	Version                      int
	Decision, Reason, EvidenceID string
	Revision                     int64
}

func ValidPermission(m AnswerMeaning, level string, o ConfirmedAnswerOriginal) bool {
	method := PermissionMethod(o.Question, o.Field)
	kind := "verification_consent"
	if method == PrivacyMethod {
		kind = "privacy_consent"
	}
	if m.Worldwide && (level != "equivalent" || (method != "reference_check" && method != "background_check" && method != PrivacyMethod)) {
		return false
	}
	if m.PolicyVersion != PermissionVersion || method == "" || m.Kind != kind || len(m.Methods) != 1 || m.Methods[0] != method || m.Conditions != "" || m.Statement != "Question: "+o.Question+"\nConfirmed answer: "+o.Answer {
		return false
	}
	if o.Employer == "" || (level != "equivalent" && level != "employer" && level != "question") || (level == "question" && (o.JobID == "" || o.FieldSignature == "" || o.Platform == "")) {
		return false
	}
	if m.ValidUntil != "" {
		if _, err := time.Parse(time.DateOnly, m.ValidUntil); err != nil {
			return false
		}
	}
	return o.Answer == "Yes" && m.Decision == "allow" || o.Answer == "No" && m.Decision == "decline"
}

// ResolvePermission compares only server-loaded records. More specific
// instructions override broad ones. Equal-priority disagreement requires review.
func ResolvePermission(t PermissionTarget, records []ConfirmedApplicationAnswer, now time.Time) PermissionDecision {
	ask := PermissionDecision{Version: PermissionVersion, Decision: "ask", Reason: "no applicable instruction"}
	if t.Method == "" || t.Employer == "" || now.IsZero() {
		return ask
	}
	best, rank := ask, 0
	for _, a := range records {
		m, s, o := a.Meaning, a.Scope, a.Original
		if a.Status != "active" || a.ID == "" || !slices.Contains(m.Methods, t.Method) || len(s.ExactJobs) > 0 {
			continue
		}
		if s.Country != "" && t.Country != "" && !strings.EqualFold(s.Country, t.Country) {
			continue
		}
		if m.ValidUntil != "" && m.ValidUntil < now.UTC().Format(time.DateOnly) {
			continue
		}
		priority := 0
		switch s.Level {
		case "question":
			if s.JobID != t.JobID || s.Platform != t.Platform || s.Employer != t.Employer || o.FieldSignature != t.Signature {
				continue
			}
			priority = 5
		case "employer":
			if s.Employer != t.Employer {
				continue
			}
			priority = 3
		case "equivalent":
			priority = 1
		default:
			continue
		}
		if s.Country != "" {
			priority++
		}
		if priority < rank {
			continue
		}
		if m.Decision == "decline" && len(m.Methods) > 1 {
			continue
		}
		next := PermissionDecision{Version: PermissionVersion, Decision: m.Decision, Reason: s.Level + " instruction", EvidenceID: a.ID, Revision: a.Revision}
		expectedCountry := o.Country
		if m.Worldwide {
			expectedCountry = ""
		}
		changedTerms := t.Method == PrivacyMethod && (o.Field == nil || !reviewedTerms(t.PrivacyTerms) || o.Field.HelpText != t.PrivacyTerms)
		if changedTerms || (s.Country != "" && t.Country == "") || !ValidPermission(m, s.Level, o) || s.Country != expectedCountry || s.Level != "equivalent" && s.Employer != o.Employer || s.Level == "equivalent" && s.Employer != "" || s.Level != "question" && (s.JobID != "" || s.Platform != "") || s.Level == "question" && (o.JobID != s.JobID || o.Platform != s.Platform) {
			next.Decision = "ask"
			next.Reason = "restricted or unrecognized instruction"
		}
		if priority == rank && best.Decision != next.Decision {
			next = ask
			next.Reason = "conflicting instructions"
		}
		best, rank = next, priority
	}
	return best
}
