package resume

import (
	"regexp"
	"strings"

	"github.com/user/jobifai/internal/domain"
)

// References to someone else's work cannot authorize first-person claims.
var passiveLeadership = regexp.MustCompile(`(?i)\b(?:led|managed|owned|headed|directed|founded|supervised|overseen|spearheaded)\s+by\b`)

func claimsLeadership(text string) bool {
	return reLeader.MatchString(passiveLeadership.ReplaceAllString(text, ""))
}

func hasLeadershipEvidence(p *domain.ResumeProfile) bool {
	if claimsLeadership(p.Summary) {
		return true
	}
	for _, r := range p.ExperienceDetails {
		if claimsLeadership(r.Position + "\n" + strings.Join(r.KeyResponsibilities, "\n")) {
			return true
		}
	}
	for _, pr := range p.Projects {
		if claimsLeadership(pr.Description) {
			return true
		}
	}
	return false
}

var leadershipClaim = regexp.MustCompile(`(?i)(?:^|[.!?;\n]\s*|\bi (?:have |personally )?)(?:led|managed|owned|headed|directed|founded|supervised|oversaw|spearheaded)\b`)

// Credential checks are shared by summaries and letters.

func narrativeFindings(source *domain.ResumeProfile, text, location string) []Finding {
	var out []Finding
	if leadershipClaim.MatchString(text) && !hasLeadershipEvidence(source) {
		out = append(out, Finding{SeverityBlocking, "ownership_inflation", location, "leadership or ownership is not supported by the profile"})
	}
	if unsupportedCredential(source, text) {
		out = append(out, Finding{SeverityBlocking, "unsupported_credential", location, "credential claim lacks unambiguous supporting evidence"})
	}
	return out
}
