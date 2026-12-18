package facts

import (
	"sort"
	"strconv"
	"strings"

	"github.com/user/jobifai/internal/answerkit"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/questions"
)

// typedConfirmation supplements the original statement. A correction to its
// meaning takes precedence over any older literal. Never parse arbitrary prose.
func typedConfirmation(a domain.ConfirmedApplicationAnswer, source answerkit.Fact) (answerkit.Fact, bool) {
	o := a.Original
	no := answerkit.Fact{}
	if a.Meaning.Kind != "fact" || len(a.Scope.ExactJobs) != 0 || o.Field == nil || o.Field.Group != "" || o.FieldSignature == "" || a.Meaning.Decision != "" || len(a.Meaning.Methods) != 0 {
		return no, false
	}
	if a.Scope.Level == "question" && (o.JobID == "" || o.JobID != a.Scope.JobID || o.Platform == "" || o.Platform != a.Scope.Platform || o.Employer == "" || o.Employer != a.Scope.Employer) {
		return no, false
	}
	if (a.Scope.Level == "employer" && o.Employer != a.Scope.Employer) || a.Scope.Country != o.Country {
		return no, false
	}
	literal, err := o.Field.Canonicalize(o.Answer)
	if err != nil || literal != o.Answer || literal == "" || questions.IsDeclineLabel(literal) {
		return no, false
	}
	switch strings.ToLower(strings.TrimSpace(literal)) {
	case "unknown", "not sure", "n/a", "not applicable", "prefer not to say", "none":
		return no, false
	}
	if a.Meaning.Statement != literal && a.Meaning.Statement != "Question: "+o.Question+"\nConfirmed answer: "+literal {
		return no, false
	}
	semantic := questions.Describe(o.Question, o.Field.HelpText)
	if semantic.Key() == "" {
		return no, false
	}
	req := semantic.Requirement
	var v answerkit.Value
	switch req.Concept {
	case "notice":
		var ok bool
		v, ok = questions.Duration(literal, req.Unit)
		if !ok {
			return no, false
		}
		// An explicit unit in the answer can narrow a generic duration.
		semantic.Requirement.Unit = v.Unit
	case "working_hours":
		n, err := strconv.ParseFloat(literal, 64)
		if err != nil || n < 0 || n > 168 {
			return no, false
		}
		v = answerkit.Value{Kind: answerkit.Number, Numeric: &n, Unit: req.Unit}
	case "start_date":
		v = answerkit.Value{Kind: answerkit.Date, String: literal}
	case "relocation.willing", "travel":
		value := strings.ToLower(literal)
		if value != "yes" && value != "no" {
			return no, false
		}
		yes := value == "yes"
		v = answerkit.Value{Kind: answerkit.Boolean, Bool: &yes}
	case "work_arrangement":
		if o.Field.Type != "checkbox" {
			return no, false
		}
		options, ok := questions.ManyOptions(questions.Shape{Text: o.Question, Kind: answerkit.ChooseMany, Options: o.Field.Options}, req)
		if !ok {
			return no, false
		}
		names := map[string]string{}
		for i, option := range options {
			names[o.Field.Options[i]] = option.Meaning.String
			source.OptionDomain = append(source.OptionDomain, option.Meaning.String)
		}
		sort.Strings(source.OptionDomain)
		selected, err := o.Field.SelectionLabels(literal)
		if err != nil {
			return no, false
		}
		for i, label := range selected {
			selected[i] = names[label]
		}
		sort.Strings(selected)
		v = answerkit.Value{Kind: answerkit.Set, Items: selected}
	case "contact.city":
		if o.Field.Type != "text" || strings.ContainsAny(literal, "\r\n") {
			return no, false
		}
		v = answerkit.Value{Kind: answerkit.Text, String: literal}
	default:
		return no, false
	}
	if v.Validate() != nil {
		return no, false
	}
	derived := source
	derived.ID = factID("typed-confirmation", source.Evidence[0].Path)
	derived.SemanticKey = semantic.Key()
	derived.Dependencies = []string{source.ID}
	derived.Concept = req.Concept
	derived.Value = v
	derived.Qualifiers = req.Qualifiers
	if a.Scope.Country != "" {
		if derived.Qualifiers == nil {
			derived.Qualifiers = map[string]string{}
		}
		derived.Qualifiers["country"] = a.Scope.Country
	}
	return derived, true
}
