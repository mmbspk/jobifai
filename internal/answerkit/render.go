package answerkit

import (
	"encoding/json"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
)

// Render is a deterministic representation check, not an attestation. The
// caller supplies the current owner and time; owned evidence must be reread
// before effects. Unknown/malformed meanings never become a candidate answer.
func Render(owner string, fact Fact, req Requirement, control ControlSpec, now time.Time) Result {
	fail := func(out Outcome, reason string) Result { return Result{Outcome: out, Reason: reason} }
	if control.Validation != "" {
		return fail(CaptureRequired, "the current form rejected this field")
	}
	if owner == "" || fact.Owner != owner || fact.ID == "" {
		return fail(MissingFact, "owned fact unavailable")
	}
	if req.Kind == "narrative" || req.Kind == "document" || control.Kind == UploadControl {
		return fail(CompositionRequired, "use the composition or document policy")
	}
	if !KnownConcept(req.Concept, req.Kind) || !HasRequiredQualifiers(req) {
		return fail(CaptureRequired, "question concept needs a reviewed interpretation with its required qualifiers")
	}
	for key, value := range req.Qualifiers {
		if key == "" || value == "" {
			return fail(CaptureRequired, "question qualifiers are incomplete")
		}
	}
	if fact.Status == "conflict" {
		return fail(Conflict, "clarify conflicting sources")
	}
	if fact.Status != "current" || !currentAt(fact, now) || len(fact.Evidence) == 0 || fact.Value.Validate() != nil || fact.Value.Kind == Unknown {
		return fail(MissingFact, "current supported fact unavailable")
	}
	for _, e := range fact.Evidence {
		if e.Path == "" || e.Revision == "" || (e.Source != "profile" && e.Source != "preferences" && e.Source != "confirmation") {
			return fail(MissingFact, "source evidence unavailable")
		}
	}
	if fact.Authority != "supplied" && fact.Authority != "confirmed" && fact.Authority != "derived" {
		return fail(MissingFact, "source authority unavailable")
	}
	if req.Kind == "permission" && (fact.Kind != "permission" || fact.Authority != "confirmed") {
		return fail(NeedsPermission, "explicit scoped permission required")
	}
	if req.Kind != "fact" && req.Kind != "permission" || fact.Kind != req.Kind || req.Concept == "" || fact.Concept != req.Concept || !sameQualifiers(fact.Qualifiers, req.Qualifiers) || !scopeAllows(fact.Scope, req.Scope) {
		return fail(MissingFact, "fact does not cover this requirement")
	}
	value := fact.Value
	if req.Threshold != nil {
		var ok bool
		value, ok = threshold(value, *req.Threshold)
		if !ok {
			return fail(Incompatible, "supplied interval cannot determine the threshold")
		}
	}
	unit := EffectiveUnit(req, control)
	result := Result{Outcome: Supported, FactIDs: []string{fact.ID}}
	switch control.Kind {
	case ChooseOne, ChooseMany:
		if len(control.Options) == 0 {
			return fail(CaptureRequired, "current options unavailable")
		}
		seen := map[string]bool{}
		labels := map[string]bool{}
		answers := 0
		for _, opt := range control.Options {
			label := strings.ToLower(strings.Join(strings.Fields(opt.Label), " "))
			if label == "" || labels[label] {
				return fail(CaptureRequired, "ambiguous option label")
			}
			labels[label] = true
			if opt.ID == "" || opt.Label == "" || seen[opt.ID] || opt.Meaning.Validate() != nil || (opt.Meaning.Kind == Unknown) != opt.Decline {
				return fail(CaptureRequired, "current option meanings incomplete or ambiguous")
			}
			seen[opt.ID] = true
			if !opt.Decline {
				answers++
			}
		}
		if answers == 0 {
			return fail(CaptureRequired, "current options offer no answer")
		}
		if control.Kind == ChooseMany {
			if value.Kind == Boolean && len(control.Options) == 1 && req.Kind == "fact" {
				option := control.Options[0]
				if !*value.Bool || !represents(option.Meaning, value) {
					return fail(Incompatible, "a negative answer cannot check an affirmative box")
				}
				result.Selected = []string{option.ID}
				return result
			}
			if value.Kind != Set {
				return fail(Incompatible, "choose-many requires an explicit set")
			}
			seenItems := map[string]bool{}
			for _, opt := range control.Options {
				if opt.Decline {
					continue
				}
				if opt.Meaning.Kind != Text || seenItems[opt.Meaning.String] || len(fact.OptionDomain) > 0 && !slices.Contains(fact.OptionDomain, opt.Meaning.String) {
					return fail(Incompatible, "new or ambiguous choices require review")
				}
				seenItems[opt.Meaning.String] = true
			}
			for _, item := range value.Items {
				matches := []string{}
				for _, opt := range control.Options {
					if opt.Meaning.Kind == Text && opt.Meaning.String == item {
						matches = append(matches, opt.ID)
					}
				}
				if len(matches) != 1 {
					return fail(Incompatible, "set item has no unique current option")
				}
				result.Selected = append(result.Selected, matches[0])
			}
			return result
		}
		for _, opt := range control.Options {
			if !opt.Decline && represents(opt.Meaning, value) {
				result.Selected = append(result.Selected, opt.ID)
			}
		}
		if len(result.Selected) != 1 {
			return fail(Incompatible, "no unique faithful option")
		}
		return result
	case NumberControl:
		if value.Kind != Number || value.Unit != unit {
			return fail(Incompatible, "number or unit mismatch")
		}
		if !numericFits(*value.Numeric, control) {
			return fail(Incompatible, "number outside current constraints")
		}
		result.Text = strconv.FormatFloat(*value.Numeric, 'f', -1, 64)
	case DateControl:
		if value.Kind != Date {
			return fail(Incompatible, "exact date required")
		}
		if !dateWithin(value.String, control.EarliestDate, control.LatestDate) {
			return fail(Incompatible, "date outside current constraints")
		}
		if control.Step != nil && *control.Step != 1 {
			return fail(Incompatible, "date step needs adapter validation")
		}
		format := control.DateFormat
		if format == "" {
			format = ISODateFormat
		}
		text, ok := FormatDate(value.String, format)
		if !ok {
			return fail(CaptureRequired, "date representation unknown")
		}
		result.Text = text
	case TextControl, TextareaControl, AutocompleteControl:
		if req.Concept == "notice" && value.Kind == Number && unit == "" && value.Unit != "" {
			suffix := value.Unit
			if *value.Numeric == 1 {
				suffix = strings.TrimSuffix(suffix, "s")
			}
			result.Text = strconv.FormatFloat(*value.Numeric, 'f', -1, 64) + " " + suffix
		} else if value.Kind == Text || value.Kind == Date {
			result.Text = value.String
		} else if value.Kind == Number && value.Unit == unit {
			result.Text = strconv.FormatFloat(*value.Numeric, 'f', -1, 64)
		} else {
			return fail(Incompatible, "typed value needs a checked textual representation")
		}
	default:
		return fail(CaptureRequired, "unsupported control behaviour")
	}
	// HTML maxlength counts UTF-16 units, not Unicode code points. Never
	// truncate facts or approved wording to make a rejected representation fit.
	if control.MaxChars < 0 || control.MaxChars > 0 && len(utf16.Encode([]rune(result.Text))) > control.MaxChars {
		return fail(Incompatible, "answer exceeds current character limit")
	}
	if control.Pattern != "" {
		return fail(Incompatible, "HTML pattern needs adapter validation")
	}
	return result
}

// AppliesTo includes evidence even if this particular control cannot render
// it. An incompatible control must never resolve a conflict by elimination.
func AppliesTo(owner string, f Fact, r Requirement, now time.Time) bool {
	return owner != "" && f.Owner == owner && f.Status == "current" && currentAt(f, now) && f.Kind == r.Kind && f.Concept == r.Concept && sameQualifiers(f.Qualifiers, r.Qualifiers) && scopeAllows(f.Scope, r.Scope)
}

func currentAt(f Fact, now time.Time) bool {
	if now.IsZero() {
		return false
	}
	day := now.UTC().Format("2006-01-02")
	for _, date := range []string{f.ValidFrom, f.ValidUntil} {
		if date != "" {
			if _, err := time.Parse("2006-01-02", date); err != nil {
				return false
			}
		}
	}
	return (f.ValidFrom == "" || day >= f.ValidFrom) && (f.ValidUntil == "" || day <= f.ValidUntil)
}

func scopeAllows(f, r Scope) bool {
	return (f.Question == "" || f.Question == r.Question) && (f.Employer == "" || f.Employer == r.Employer) && (f.Job == "" || f.Job == r.Job) && (f.Platform == "" || f.Platform == r.Platform) && f.Conditions == r.Conditions
}

// Qualifier keys match exactly and values case-insensitively after trimming,
// so "Payroll" and "payroll" are the same skill. No other aliasing happens.
func sameQualifiers(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if got, ok := b[k]; !ok || !strings.EqualFold(strings.TrimSpace(got), strings.TrimSpace(v)) {
			return false
		}
	}
	return true
}

func represents(option, fact Value) bool {
	if option.Unit != fact.Unit {
		return false
	}
	if option.Kind == Range && (fact.Kind == Number || fact.Kind == Range) {
		if fact.Kind == Number {
			return intervalContains(*option.Bounds, Interval{Minimum: fact.Numeric, Maximum: fact.Numeric})
		}
		return intervalContains(*option.Bounds, *fact.Bounds)
	}
	a, _ := json.Marshal(option)
	b, _ := json.Marshal(fact)
	return string(a) == string(b)
}

func intervalContains(outer, inner Interval) bool {
	if outer.Minimum != nil {
		if inner.Minimum == nil || *inner.Minimum < *outer.Minimum || *inner.Minimum == *outer.Minimum && outer.MinExclusive && !inner.MinExclusive {
			return false
		}
	}
	if outer.Maximum != nil {
		if inner.Maximum == nil || *inner.Maximum > *outer.Maximum || *inner.Maximum == *outer.Maximum && outer.MaxExclusive && !inner.MaxExclusive {
			return false
		}
	}
	return true
}

func threshold(v, min Value) (Value, bool) {
	if min.Validate() != nil || min.Kind != Number || v.Unit != min.Unit {
		return Value{}, false
	}
	var yes bool
	switch v.Kind {
	case Number:
		yes = *v.Numeric >= *min.Numeric
	case Range:
		if v.Bounds.Minimum != nil && *v.Bounds.Minimum >= *min.Numeric {
			yes = true
		} else if v.Bounds.Maximum != nil && (*v.Bounds.Maximum < *min.Numeric || *v.Bounds.Maximum == *min.Numeric && v.Bounds.MaxExclusive) {
			yes = false
		} else {
			return Value{}, false
		}
	default:
		return Value{}, false
	}
	return Value{Kind: Boolean, Bool: &yes}, true
}

func numericFits(v float64, c ControlSpec) bool {
	if c.Minimum != nil && (!finite(*c.Minimum) || v < *c.Minimum) || c.Maximum != nil && (!finite(*c.Maximum) || v > *c.Maximum) {
		return false
	}
	if c.Step != nil {
		if !finite(*c.Step) || *c.Step <= 0 {
			return false
		}
		base := 0.0
		if c.Minimum != nil {
			base = *c.Minimum
		}
		x := (v - base) / *c.Step
		if !finite(x) || math.Abs(x-math.Round(x)) > 1e-9 {
			return false
		}
	}
	return true
}
