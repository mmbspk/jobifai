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

// Limit checks to affirmative possession and certification language. A request
// to obtain a licence, or mention of an employer's requirement, is not a claim.
var credentialClaim = regexp.MustCompile(`(?i)\b(?:i (?:hold|earned|obtained|possess|have earned|have|am licensed in)|my|i am|i'm)\s+(?:(?:an?|the|current|active|valid)\s+)*([\pL\d+/-]+(?: [\pL\d+/-]+){0,5} (?:certificate|certification|licen[cs]e|registration|degree)|(?:pmp|cpa|cfa|cissp|phd|mba)\b|certified (?:in |as (?:an? )?)?[\pL\d+/-]+(?: [\pL\d+/-]+){0,5}|[\pL\d+/-]+[- ]certified)\b`)
var credentialTitle = regexp.MustCompile(`(?i)(?:\bcertified (?:in |as (?:an? )?)?|[- ]certified\b| (?:certificate|certification|licen[cs]e|registration|degree)\b)`)

// Restrict bare nursing titles to first-person statements. "My RN
// supervisor" and plans to qualify do not assert a current registration.
var nursingTitle = regexp.MustCompile(`(?i)\b(?:(?:i am|i'm)\s+(?:(?:an?|currently|current|active|valid)\s+)*(?:rn|registered nurse)(?:[.,;!?:]|$|\s+(?:and|with|at|in|for)\b)|(?:i hold|i have)\s+(?:(?:an?|current|active|valid)\s+)*(?:rn|registered nurse)\s+(?:licen[cs]e|registration)\b)`)

func narrativeFindings(source *domain.ResumeProfile, text, location string) []Finding {
	var out []Finding
	if leadershipClaim.MatchString(text) && !hasLeadershipEvidence(source) {
		out = append(out, Finding{SeverityBlocking, "ownership_inflation", location, "leadership or ownership is not supported by the profile"})
	}
	var names []string
	for _, c := range source.Certifications {
		if !inactiveCredential.MatchString(c.Date) {
			names = append(names, c.Name)
		}
	}
	if nursingTitle.MatchString(text) {
		registered, inactive := false, false
		for _, c := range source.Certifications {
			switch normalizeName(c.Name) {
			case "rn", "registered nurse", "registered nurse registration", "rn licence", "rn license", "nursing registration":
				if inactiveCredential.MatchString(c.Date) {
					inactive = true
				} else {
					registered = true
				}
			}
		}
		if inactive && !registered {
			out = append(out, Finding{SeverityBlocking, "unsupported_credential", location, "registered nurse claim lacks supporting registration"})
		}
	}
	for _, e := range source.EducationDetails {
		names = append(names, e.EducationLevel, e.EducationLevel+" in "+e.FieldOfStudy)
	}
	for _, m := range credentialClaim.FindAllStringSubmatch(text, -1) {
		claim := normalizeName(m[1])
		key := strings.TrimSpace(credentialTitle.ReplaceAllString(claim, ""))
		if strings.HasPrefix(claim, "certified ") {
			// Stop at a clause boundary, not at the first word of the credential.
			for _, sep := range []string{" and ", " with ", " since ", " through ", " from ", " by ", " to "} {
				key, _, _ = strings.Cut(key, sep)
			}
		}
		found := false
		for _, name := range names {
			normalized := normalizeName(name)
			if normalized == claim || (key != "" && (normalized == key || strings.TrimSpace(credentialTitle.ReplaceAllString(normalized, "")) == key)) {
				found = true
				break
			}
		}
		if !found {
			out = append(out, Finding{SeverityBlocking, "unsupported_credential", location, "credential claim lacks matching education or certification evidence"})
		}
	}
	return out
}
