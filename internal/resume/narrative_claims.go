package resume

import (
	"github.com/user/jobifai/internal/domain"
	"regexp"
	"strings"
)

var leadershipClaim = regexp.MustCompile(`(?i)(?:^|[.!?;\n]\s*|\bi (?:have |personally )?)(?:led|managed|owned|headed|directed|founded|supervised|oversaw|spearheaded)\b`)

// Limit checks to affirmative possession and certification language. A request
// to obtain a licence, or mention of an employer's requirement, is not a claim.
var credentialClaim = regexp.MustCompile(`(?i)\b(?:i (?:hold|earned|obtained|possess|have earned|have|am licensed in)|my|i am|i'm)\s+(?:(?:an?|the|current|active|valid)\s+)*([\pL\d+/-]+(?: [\pL\d+/-]+){0,5} (?:certificate|certification|licen[cs]e|registration|degree)|(?:pmp|cpa|cfa|cissp|phd|mba)\b|certified (?:in |as (?:an? )?)?[\pL\d+/-]+|[\pL\d+/-]+[- ]certified)\b`)
var credentialTitle = regexp.MustCompile(`(?i)(?:\bcertified (?:in |as (?:an? )?)?|[- ]certified\b| (?:certificate|certification|licen[cs]e|registration|degree)\b)`)

func narrativeFindings(source *domain.ResumeProfile, text, location string) []Finding {
	var out []Finding
	evidence := profileText(source)
	if leadershipClaim.MatchString(text) && !reLeader.MatchString(evidence) {
		out = append(out, Finding{SeverityBlocking, "ownership_inflation", location, "leadership or ownership is not supported by the profile"})
	}
	var names []string
	for _, c := range source.Certifications {
		if !inactiveCredential.MatchString(c.Date) {
			names = append(names, c.Name)
		}
	}
	for _, e := range source.EducationDetails {
		names = append(names, e.EducationLevel, e.EducationLevel+" in "+e.FieldOfStudy)
	}
	for _, m := range credentialClaim.FindAllStringSubmatch(text, -1) {
		claim := normalizeName(m[1])
		key := strings.TrimSpace(credentialTitle.ReplaceAllString(claim, ""))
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
