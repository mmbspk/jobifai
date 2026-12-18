package questions

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/user/jobifai/internal/answerkit"
)

// SemanticVersion changes when the interpretation of an existing requirement
// changes. Catalog signature/version and live field identity remain independent.
const SemanticVersion = 1

type Category string

const (
	Fact        Category = "fact"
	Preference  Category = "preference"
	Eligibility Category = "eligibility"
	Permission  Category = "permission"
	Agreement   Category = "agreement"
	Declaration Category = "declaration"
	Disclosure  Category = "disclosure"
	Narrative   Category = "narrative"
	Unknown     Category = "unknown"
)

type Semantic struct {
	Version     int                   `json:"version"`
	Category    Category              `json:"category"`
	Requirement answerkit.Requirement `json:"requirement"`
}

// Key intentionally excludes application scope. Scope must still pass Render.
// Unrecognized or sensitive questions never acquire reuse authority by category.
func (s Semantic) Key() string {
	r := s.Requirement
	if s.Version != SemanticVersion || (s.Category != Fact && s.Category != Preference) || r.Kind != "fact" || !answerkit.HasRequiredQualifiers(r) {
		return ""
	}
	r.Scope = answerkit.Scope{}
	return "v" + strconv.Itoa(s.Version) + ":" + string(s.Category) + ":" + r.Key()
}

var noticeUnit = regexp.MustCompile(`^(?:notice period \((days|weeks|months|years)\)|what is your notice period in (days|weeks|months|years)|how many (days|weeks|months|years) notice must you give)$`)
var travelWillingness = regexp.MustCompile(`^are you willing to travel up to (100|[1-9]?[0-9])%$`)

// Describe reads unqualified wording only. The current control, its options,
// IDs and required flag are deliberately absent. Classification is not consent.
func Describe(question, help string) Semantic {
	s := Semantic{Version: SemanticVersion, Category: Unknown}
	q := normalize(question)
	context := q + " " + normalize(help)
	switch {
	case strings.Contains(context, "privacy policy"), strings.Contains(context, "terms of service"), strings.Contains(context, "terms and conditions"):
		s.Category = Agreement
	case strings.HasPrefix(q, "i certify"), strings.HasPrefix(q, "i attest"), strings.HasPrefix(q, "i declare"):
		s.Category = Declaration
	case strings.Contains(context, "disability"), strings.Contains(context, "veteran status"), strings.Contains(context, "ethnicity"):
		s.Category = Disclosure
	case strings.Contains(context, "authorized to work"), strings.Contains(context, "eligible to work"), strings.Contains(context, "visa sponsorship"):
		s.Category = Eligibility
	case strings.Contains(context, "agree to a background check"), strings.Contains(context, "agree to a reference check"), strings.Contains(context, "consent"), strings.Contains(context, "authorize"), strings.Contains(context, "authorise"), strings.Contains(context, "permission"):
		s.Category = Permission
	case strings.HasPrefix(q, "why do you want "), strings.HasPrefix(q, "describe your "):
		s.Category = Narrative
	case strings.TrimSpace(help) == "":
		r := answerkit.Requirement{Kind: "fact"}
		s.Category = Fact
		switch q {
		case "notice period", "what is your notice period", "what is your current notice period":
			r.Concept = "notice"
		case "earliest start date", "what is your earliest start date", "when can you start":
			r.Concept = "start_date"
		case "are you willing to relocate":
			s.Category = Preference
			r.Concept = "relocation.willing"
		case "which work arrangements do you prefer", "preferred work arrangements":
			s.Category = Preference
			r.Concept = "work_arrangement"
		case "how many hours per week do you prefer to work":
			s.Category = Preference
			r.Concept = "working_hours"
			r.Unit = "hours/week"
		case "city of residence", "what city do you live in":
			r.Concept = "contact.city"
		default:
			if m := noticeUnit.FindStringSubmatch(q); m != nil {
				r.Concept = "notice"
				r.Unit = strings.Join(m[1:], "")
			} else if m := travelWillingness.FindStringSubmatch(q); m != nil {
				s.Category = Preference
				r.Concept = "travel"
				r.Qualifiers = map[string]string{"willing_up_to": m[1] + "%"}
			} else {
				s.Category = Unknown
				return s
			}
		}
		s.Requirement = r
	}
	return s
}

var smallNumbers = map[string]string{
	"one": "1", "two": "2", "three": "3", "four": "4", "five": "5", "six": "6",
	"seven": "7", "eight": "8", "nine": "9", "ten": "10", "eleven": "11", "twelve": "12",
}

// Duration accepts explicit quantities only. The catalog's experience-specific
// interpretation of "none" as zero does not apply to notice periods.
func Duration(text, unit string) (answerkit.Value, bool) {
	words := strings.Fields(strings.ToLower(text))
	if len(words) == 0 || words[0] == "none" || words[0] == "no" || strings.ContainsAny(text, "?*:\n") {
		return answerkit.Value{}, false
	}
	for i, word := range words {
		if n, ok := smallNumbers[word]; ok {
			words[i] = n
		}
	}
	// Day and week units are valid for notice, but deliberately stay out of
	// the shared years-of-experience option parser.
	exactUnit := unit
	switch words[len(words)-1] {
	case "week", "weeks", "day", "days":
		exactUnit = strings.TrimSuffix(words[len(words)-1], "s") + "s"
		words = words[:len(words)-1]
		atLeast := len(words) == 3 && words[0] == "at" && words[1] == "least"
		if len(words) != 1 && !atLeast {
			return answerkit.Value{}, false
		}
	}
	v, ok := durationMeaning(strings.Join(words, " "), exactUnit)
	return v, ok && (unit == "" || v.Unit == unit) && v.Validate() == nil
}
