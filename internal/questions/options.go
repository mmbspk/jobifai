package questions

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/user/jobifai/internal/answerkit"
)

var (
	numberToken = `(\d+(?:\.\d+)?)`
	unitToken   = `(years?|yrs?|months?|mos?)`
	optRange    = regexp.MustCompile(`^` + numberToken + `\s*(?:-|–|—|to)\s*` + numberToken + `\s*\+?\s*` + unitToken + `?$`)
	optPlus     = regexp.MustCompile(`^` + numberToken + `\s*\+\s*` + unitToken + `?$`)
	optOrMore   = regexp.MustCompile(`^(?:at least\s+)?` + numberToken + `\s*` + unitToken + `?\s*(?:or more|and above|or over|plus)?$`)
	optMoreThan = regexp.MustCompile(`^(?:more than|over|greater than)\s+` + numberToken + `\s*` + unitToken + `?$`)
	optLessThan = regexp.MustCompile(`^(?:less than|under|fewer than)\s+` + numberToken + `\s*` + unitToken + `?$`)
	optNone     = regexp.MustCompile(`^(?:none|no experience|0)$`)
)

func unitName(token, fallback string) (string, bool) {
	switch {
	case token == "":
		return fallback, fallback != ""
	case strings.HasPrefix(token, "y"):
		return "years", true
	case strings.HasPrefix(token, "m"):
		return "months", true
	}
	return "", false
}

func num(s string) *float64 {
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return nil
	}
	return &v
}

// durationMeaning reads one duration option label. Labels without a unit use
// the question's unit. "N or more" and "N+" are inclusive minimums; "more
// than N" is exclusive. Anything else is not understood.
func durationMeaning(label, unit string) (answerkit.Value, bool) {
	l := normalize(label)
	rangeValue := func(i answerkit.Interval, u string) (answerkit.Value, bool) {
		v := answerkit.Value{Kind: answerkit.Range, Unit: u, Bounds: &i}
		return v, v.Validate() == nil
	}
	if optNone.MatchString(l) {
		zero := 0.0
		return answerkit.Value{Kind: answerkit.Number, Numeric: &zero, Unit: unit}, unit != ""
	}
	if m := optRange.FindStringSubmatch(l); m != nil {
		u, ok := unitName(m[3], unit)
		if !ok {
			return answerkit.Value{}, false
		}
		return rangeValue(answerkit.Interval{Minimum: num(m[1]), Maximum: num(m[2])}, u)
	}
	if m := optPlus.FindStringSubmatch(l); m != nil {
		u, ok := unitName(m[2], unit)
		if !ok {
			return answerkit.Value{}, false
		}
		return rangeValue(answerkit.Interval{Minimum: num(m[1])}, u)
	}
	if m := optMoreThan.FindStringSubmatch(l); m != nil {
		u, ok := unitName(m[2], unit)
		if !ok {
			return answerkit.Value{}, false
		}
		return rangeValue(answerkit.Interval{Minimum: num(m[1]), MinExclusive: true}, u)
	}
	if m := optLessThan.FindStringSubmatch(l); m != nil {
		u, ok := unitName(m[2], unit)
		if !ok {
			return answerkit.Value{}, false
		}
		zero := 0.0
		return rangeValue(answerkit.Interval{Minimum: &zero, Maximum: num(m[1]), MaxExclusive: true}, u)
	}
	if m := optOrMore.FindStringSubmatch(l); m != nil {
		u, ok := unitName(m[2], unit)
		if !ok {
			return answerkit.Value{}, false
		}
		if strings.Contains(l, "or more") || strings.Contains(l, "and above") || strings.Contains(l, "or over") || strings.Contains(l, "plus") || strings.HasPrefix(l, "at least") {
			return rangeValue(answerkit.Interval{Minimum: num(m[1])}, u)
		}
		v := num(m[1])
		return answerkit.Value{Kind: answerkit.Number, Numeric: v, Unit: u}, v != nil
	}
	return answerkit.Value{}, false
}

// DeriveOptionMeanings interprets current option labels without a model call.
// Yes/No pairs become booleans for any concept. Duration concepts also accept
// numeric ranges, minimums and exact counts, and salary accepts pay bands in
// the requirement's currency and pay period. If any label is not understood,
// nothing is derived and the option set is not learned. One known decline
// label ("Prefer not to say") is kept as a non-answer that is never selected.
func DeriveOptionMeanings(req answerkit.Requirement, labels []string) ([]OptionMeaning, bool) {
	var answers []string
	var declines []OptionMeaning
	for _, label := range labels {
		if IsDeclineLabel(label) {
			declines = append(declines, OptionMeaning{Label: label, Meaning: answerkit.Value{Kind: answerkit.Unknown}, Decline: true})
		} else {
			answers = append(answers, label)
		}
	}
	if len(answers) == 0 || len(declines) > 1 {
		return nil, false
	}
	out, ok := deriveAnswerMeanings(req, answers)
	if !ok {
		return nil, false
	}
	return append(out, declines...), true
}

var declineLabels = map[string]bool{}

func init() {
	for _, l := range []string{
		"prefer not to say", "prefer not to answer", "prefer not to disclose", "rather not say",
		"decline to answer", "decline to state", "decline to say", "decline to disclose",
		"do not wish to answer", "do not wish to disclose", "don't wish to answer", "don't wish to disclose",
		"choose not to disclose", "not disclosed",
	} {
		declineLabels[l] = true
		for _, prefix := range []string{"i ", "i'd ", "i would "} {
			declineLabels[prefix+l] = true
		}
	}
}

// IsDeclineLabel reports whether an option label is a known way of declining
// to answer, such as "Prefer not to say". Other wording is not guessed.
func IsDeclineLabel(label string) bool {
	l := strings.ReplaceAll(normalize(label), "’", "'")
	return declineLabels[strings.TrimRight(l, ".")]
}

func deriveAnswerMeanings(req answerkit.Requirement, labels []string) ([]OptionMeaning, bool) {
	if out, ok := yesNo(labels); ok {
		return out, true
	}
	if req.Concept == "salary" {
		return salaryOptions(req, labels)
	}
	unit := answerkit.EffectiveUnit(req, answerkit.ControlSpec{})
	if (unit == "" && req.Concept != "notice") || req.Threshold != nil {
		return nil, false
	}
	out := make([]OptionMeaning, 0, len(labels))
	for _, label := range labels {
		meaning, ok := durationMeaning(label, unit)
		if req.Concept == "notice" {
			meaning, ok = Duration(label, unit)
		}
		if !ok {
			return nil, false
		}
		out = append(out, OptionMeaning{Label: label, Meaning: meaning})
	}
	return out, true
}

func yesNo(labels []string) ([]OptionMeaning, bool) {
	if len(labels) != 2 {
		return nil, false
	}
	var out []OptionMeaning
	seen := map[bool]bool{}
	for _, label := range labels {
		var v bool
		switch normalize(label) {
		case "yes":
			v = true
		case "no":
			v = false
		default:
			return nil, false
		}
		if seen[v] {
			return nil, false
		}
		seen[v] = true
		value := v
		out = append(out, OptionMeaning{Label: label, Meaning: answerkit.Value{Kind: answerkit.Boolean, Bool: &value}})
	}
	return out, true
}

// ManyOptions derives every option from a closed vocabulary, independently of
// which labels the candidate selected. Unknown or duplicate meanings block reuse.
func ManyOptions(shape Shape, req answerkit.Requirement) ([]OptionMeaning, bool) {
	sem := Describe(shape.Text, shape.Help)
	req.Scope = answerkit.Scope{}
	if shape.Kind != answerkit.ChooseMany || len(shape.Options) == 0 || sem.Key() == "" || sem.Requirement.Key() != req.Key() {
		return nil, false
	}
	var out []OptionMeaning
	seen := map[string]bool{}
	for _, label := range shape.Options {
		key := normalize(label)
		var value answerkit.Value
		switch req.Concept {
		case "work_arrangement":
			switch key {
			case "remote", "hybrid", "on-site", "remote, full time", "remote, part time":
			case "on site":
				key = "on-site"
			default:
				return nil, false
			}
			value = answerkit.Value{Kind: answerkit.Text, String: key}
		case "relocation.willing", "travel":
			if len(shape.Options) != 1 || key != "yes" && key != normalize(shape.Text) {
				return nil, false
			}
			yes := true
			value = answerkit.Value{Kind: answerkit.Boolean, Bool: &yes}
		default:
			return nil, false
		}
		if seen[key] {
			return nil, false
		}
		seen[key] = true
		out = append(out, OptionMeaning{Label: normalize(label), Meaning: value})
	}
	return out, true
}
