package knowledge

import (
	"regexp"
	"strings"

	"github.com/user/jobifai/internal/answerkit"
	"github.com/user/jobifai/internal/facts"
	"github.com/user/jobifai/internal/questions"
)

// LocalPrefix marks a meaning read locally from the question's wording rather
// than taken from the shared catalog.
const LocalPrefix = "local:"

var (
	localSkillDuration = regexp.MustCompile(`^how many years of (?:professional |work |hands-on |practical )?experience do you have (?:with|in|using|working with) ([a-z0-9][a-z0-9 .+#/&-]{0,40})$`)
	localTotalDuration = regexp.MustCompile(`^how many years of (?:total |overall )?(?:professional|work|working) experience do you have(?: in total| overall)?$`)
	localStartDate     = regexp.MustCompile(`^(?:what is your )?(?:earliest|earliest possible|available) start date$|^when can you start$|^when could you start$`)
	// A named qualifier that narrows the question to a role, field or
	// setting is not a skill.
	localNotASkill = regexp.MustCompile(`\b(role|roles|position|positions|industry|field|sector|similar|relevant|related|this|that|our|your|the|a|an|as|team|company|companies|organisation|organization|environment|setting|clients?|customers?|total|overall|general|years?)\b`)
)

// LocalMeaning reads a small, fixed set of unambiguous question wordings
// without the catalog, so a candidate's own saved information answers them
// on the first application, with an empty catalog:
//   - "How many years of experience do you have with <skill>?" (skill.duration)
//   - "How many years of work experience do you have?" (experience.duration)
//   - "Earliest start date" on a date control (start_date)
//
// A local reading is never shared, never counts as a sighting and is never
// sampled. It is still bound, checked against the wording and rendered like a
// catalogued one, so every other rule applies unchanged.
func LocalMeaning(shape questions.Shape) (questions.Meaning, bool) {
	text := strings.ToLower(strings.Join(strings.Fields(shape.Text), " "))
	text = strings.TrimRight(text, " *?:.")
	if strings.TrimSpace(shape.Help) != "" {
		return questions.Meaning{}, false
	}
	var req answerkit.Requirement
	switch {
	case localTotalDuration.MatchString(text):
		req = answerkit.Requirement{Concept: "experience.duration", Kind: "fact"}
	case localSkillDuration.MatchString(text):
		skill := strings.TrimSpace(localSkillDuration.FindStringSubmatch(text)[1])
		if skill == "" || len(strings.Fields(skill)) > 4 || localNotASkill.MatchString(skill) {
			return questions.Meaning{}, false
		}
		req = answerkit.Requirement{Concept: "skill.duration", Kind: "fact", Qualifiers: map[string]string{"skill": facts.DerivedSkillKey(skill)}}
	case localStartDate.MatchString(text) && shape.Kind == answerkit.DateControl:
		req = answerkit.Requirement{Concept: "start_date", Kind: "fact"}
	default:
		return questions.Meaning{}, false
	}
	switch shape.Kind {
	case answerkit.NumberControl, answerkit.TextControl, answerkit.DateControl:
	case answerkit.ChooseOne:
		if req.Concept == "start_date" {
			return questions.Meaning{}, false
		}
	default:
		return questions.Meaning{}, false
	}
	meaning := questions.Meaning{Signature: LocalPrefix + req.Concept, Requirement: req}
	if shape.Kind == answerkit.ChooseOne {
		options, ok := questions.DeriveOptionMeanings(req, shape.Options)
		if !ok {
			return questions.Meaning{}, false
		}
		for i := range options {
			options[i].Label = questions.Normalize(questions.Shape{Text: options[i].Label}).Text
		}
		meaning.Options = options
	}
	return meaning, true
}

// privateMeaning enables only representations that already have a checked
// renderer. A bare number with no unit cannot represent a notice period.
func privateMeaning(shape questions.Shape, s questions.Semantic) (questions.Meaning, bool) {
	req := s.Requirement
	m := questions.Meaning{Signature: LocalPrefix + s.Key(), Requirement: req, Version: s.Version}
	if shape.Kind == answerkit.ChooseMany {
		options, ok := questions.ManyOptions(shape, req)
		m.Options = options
		return m, ok
	}
	if shape.Kind == answerkit.ChooseOne && (req.Concept == "notice" || req.Concept == "relocation.willing" || req.Concept == "travel") {
		options, ok := questions.DeriveOptionMeanings(req, shape.Options)
		m.Options = options
		return m, ok
	}
	switch req.Concept {
	case "notice", "working_hours":
		return m, shape.Kind == answerkit.TextControl || shape.Kind == answerkit.TextareaControl || shape.Kind == answerkit.NumberControl && req.Unit != ""
	case "contact.city":
		return m, shape.Kind == answerkit.TextControl || shape.Kind == answerkit.TextareaControl
	case "start_date":
		return m, shape.Kind == answerkit.DateControl
	}
	return questions.Meaning{}, false
}
