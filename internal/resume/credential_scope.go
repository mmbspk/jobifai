package resume

import (
	"regexp"
	"strings"

	"github.com/user/jobifai/internal/domain"
)

// Only explicit aliases are equivalent. Never infer an abbreviation from initials.
var credentialAliases = map[string]string{
	"registered nurse": "rn", "registered nursing license": "rn", "registered nurse licensure": "rn", "nursing registration": "rn", "registered nurse license": "rn", "registered nurse registration": "rn", "rn license": "rn", "rn registration": "rn",
	"certified public accountant": "cpa", "certified practising accountant": "cpa",
	"chartered financial analyst": "cfa", "project management professional": "pmp",
	"certified information systems security professional": "cissp",
	"master of business administration":                   "mba", "doctor of philosophy": "phd",
}

func credentialKey(name string) string {
	s := strings.ReplaceAll(normalizeName(name), "licence", "license")
	if i := strings.LastIndex(s, " ("); i > 0 && strings.HasSuffix(s, ")") {
		if alias := credentialAliases[s[:i]]; alias != "" && alias == s[i+2:len(s)-1] {
			return alias
		}
	}
	if alias := credentialAliases[s]; alias != "" {
		return alias
	}
	for _, suffix := range []string{" certificate", " certification"} {
		if alias := credentialAliases[strings.TrimSuffix(s, suffix)]; alias != "" {
			return alias
		}
	}
	for _, prefix := range []string{"certified as an ", "certified as a ", "certified as ", "certified in ", "certified "} {
		if strings.HasPrefix(s, prefix) {
			s = strings.TrimPrefix(s, prefix)
			break
		}
	}
	for _, suffix := range []string{" certificate", " certification", "-certified", " certified"} {
		s = strings.TrimSuffix(s, suffix)
	}
	for _, pair := range [][2]string{{"registered ", " registration"}, {"licensed in ", " license"}, {"licensed ", " license"}} {
		if strings.HasPrefix(s, pair[0]) {
			s = strings.TrimPrefix(s, pair[0]) + pair[1]
			break
		}
	}
	if alias := credentialAliases[s]; alias != "" {
		return alias
	}
	return s
}

// Require explicit possession or a first-person credentialed title.
// Ordinary occupations, colleagues and future plans do not establish a claim.
const credentialWords = `[\pL\d+/-]+(?: [\pL\d+/-]+){0,7}`
const qualification = `(?:` + credentialWords + ` (?:certificate|certification|licen[cs]e|registration|degree)|(?:rn|pmp|cpa|cfa|cissp|phd|mba)|(?:registered|licensed|chartered|certified|accredited) ` + credentialWords + `|[\pL\d+/-]+[- ]certified|project management professional|master of business administration|doctor of philosophy)`

var affirmativeCredential = regexp.MustCompile(`(?i)\b(?:i (?:hold|earned|obtained|possess|have earned|have|am)|i['’]m) (?:(?:an?|the|currently|current|active|valid) )*(` + qualification + `)\b`)
var possessiveCredential = regexp.MustCompile(`(?i)\bmy (?:(?:current|active|valid) )*(` + credentialWords + ` (?:certificate|certification|licen[cs]e|registration|degree)|(?:pmp|cpa|cfa|cissp|phd|mba))\b`)
var nextAssertion = regexp.MustCompile(`(?i)\b(?:and|but|while) (i |i'm |i’m |my )`)
var titleBoundary = regexp.MustCompile(` (?:with|since|through|from|by|to|at|specializing|specialising|working|who|for|in|and (?:support|work|have|hold|assist|provide|manage|deliver|teach|lead|care|can|will)) `)

func unsupportedCredential(source *domain.ResumeProfile, text string) bool {
	text = nextAssertion.ReplaceAllString(normalizeName(text), ". $1")
	matches := append(affirmativeCredential.FindAllStringSubmatch(text, -1), possessiveCredential.FindAllStringSubmatch(text, -1)...)
	for _, m := range matches {
		claim := m[1]
		if strings.HasPrefix(claim, "registered for ") || strings.HasPrefix(claim, "registered to ") {
			continue
		}
		// Do not truncate a subject introduced by "certified in".
		prefix := ""
		for _, p := range []string{"certified in ", "licensed in "} {
			if strings.HasPrefix(claim, p) {
				prefix = p
				break
			}
		}
		if loc := titleBoundary.FindStringIndex(claim[len(prefix):]); loc != nil {
			claim = claim[:len(prefix)+loc[0]]
		}
		key := credentialKey(claim)
		supported := false
		for _, c := range source.Certifications {
			if credentialKey(c.Name) != key {
				continue
			}
			if inactiveCredential.MatchString(c.Date) {
				return true
			}
			supported = true
		}
		for _, e := range source.EducationDetails {
			if (key == "mba" || key == "phd") && credentialKey(e.EducationLevel) == key {
				supported = true
			}
			if strings.HasSuffix(key, " degree") && (normalizeName(e.EducationLevel) == key || normalizeName(e.EducationLevel+" in "+e.FieldOfStudy) == key || normalizeName(e.EducationLevel) == strings.TrimSuffix(key, " degree")) {
				supported = true
			}
		}
		if key == "" || !supported {
			return true
		}
	}
	return false
}
