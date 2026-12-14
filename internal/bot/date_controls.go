package bot

import (
	"regexp"
	"strings"
	"unicode"

	"github.com/user/jobifai/internal/answerkit"
	"github.com/user/jobifai/internal/knowledge"
)

// dateFormatUnknown marks a date control whose exact representation could not
// be established. Such a control is never filled from facts.
const dateFormatUnknown = answerkit.UnknownDateFormat

// Up to three letter runs joined by "/", "." or "-", such as "dd/mm/yyyy",
// "MM-DD-YYYY", "jj/mm/aaaa" or "mm/yyyy".
var dateFormatText = regexp.MustCompile(`\b[A-Za-z]{1,4}(?:[/.\-][A-Za-z]{1,4}){1,2}\b`)

// captureDateFormat reads the representation a control takes from its own
// type and stated format. Visible format text is used only when it names day,
// month and year explicitly, so day/month order is never guessed from a
// locale or an example. A calendar-like text input without such a format, a
// format that cannot be read, conflicting formats, and native month, week,
// time or date-time inputs are all unknown.
func captureDateFormat(f formField) string {
	inputType := f.InputType
	if f.NativeType != "" {
		inputType = f.NativeType
	}
	switch inputType {
	case "date":
		return answerkit.ISODateFormat
	case "month", "week", "time", "datetime-local":
		return dateFormatUnknown
	}
	if f.Type != "text" || f.Typeahead || inputType == "textarea" || inputType == "contenteditable" {
		return ""
	}
	// A split day, month or year box can only state its own width.
	if datePartLabel(f.Question) != "" {
		switch token := strings.ToUpper(strings.TrimSpace(f.Placeholder)); token {
		case "DD", "MM", "YYYY":
			return token
		}
		return ""
	}
	formats := map[string]bool{}
	unknown := false
	for _, text := range []string{f.Placeholder, f.Question, f.HelpText} {
		for _, match := range dateFormatText.FindAllString(text, -1) {
			runs := strings.FieldsFunc(match, func(r rune) bool { return r == '/' || r == '.' || r == '-' })
			long := 0
			repeated := true
			for _, run := range runs {
				lower := strings.ToLower(run)
				if strings.Count(lower, lower[:1]) != len(lower) {
					repeated = false
				}
				if len(run) >= 2 {
					long++
				}
			}
			if !repeated {
				continue
			}
			format := strings.ToUpper(match)
			if len(runs) == 3 && answerkit.ValidDateFormat(format) {
				formats[format] = true
			} else if long >= 2 {
				unknown = true
			}
		}
	}
	switch {
	case unknown || len(formats) > 1:
		return dateFormatUnknown
	case len(formats) == 1:
		for format := range formats {
			return format
		}
	case f.DatePicker:
		return dateFormatUnknown
	}
	return ""
}

// datePartOf names the part a split date box asks for, from its own caption.
func datePartOf(f SnapField) string {
	return answerkit.DatePart(f.Label)
}

func datePartLabel(caption string) string {
	return answerkit.DatePart(caption)
}

// datePartBox describes one box of a split date. A list box is read from its
// complete choices: a long day or year list that compact capture truncated is
// expanded within the bounded interpretation budget, or refused.
func datePartBox(f SnapField) (answerkit.DatePartBox, bool) {
	part := datePartOf(f)
	if part == "" {
		return answerkit.DatePartBox{}, false
	}
	if f.Type == SnapTypeSelect && f.Truncated {
		expanded, ok := expandInterpretationOptions(f)
		if !ok {
			return answerkit.DatePartBox{}, false
		}
		f = expanded
	}
	switch f.Type {
	case SnapTypeSelect, SnapTypeText, SnapTypeNumber:
	default:
		return answerkit.DatePartBox{}, false
	}
	return answerkit.DatePartBox{Part: part, ControlType: string(f.Type), Options: f.Options, Stated: f.DateFormat, MaxChars: f.MaxChars, Pattern: f.Pattern, Min: f.MinValue, Max: f.MaxValue, Step: f.StepValue}, true
}

// datePartFormat is the exact representation one part of a split date takes.
func datePartFormat(f SnapField, part string) (string, bool) {
	box, ok := datePartBox(f)
	if !ok || box.Part != part {
		return "", false
	}
	return box.Format()
}

func datePartOptionFormat(options []string, part string) (string, bool) {
	return answerkit.DatePartBox{Part: part, ControlType: string(SnapTypeSelect), Options: options}.Format()
}

// dateSiblings returns the day, month and year boxes of the split date that
// f belongs to: exactly one of each under the same non-empty caption.
func dateSiblings(snap StepSnapshot, f SnapField) ([]SnapField, bool) {
	if strings.TrimSpace(f.Group) == "" {
		return nil, false
	}
	byPart := map[string][]SnapField{}
	for _, field := range snap.Fields {
		if field.Group != f.Group {
			continue
		}
		if part := datePartOf(field); part != "" {
			byPart[part] = append(byPart[part], field)
		}
	}
	out := []SnapField{}
	for _, part := range []string{"day", "month", "year"} {
		if len(byPart[part]) != 1 {
			return nil, false
		}
		out = append(out, byPart[part][0])
	}
	return out, true
}

// splitDateAgrees checks that every box of a split date can show the same
// date, so one part is never filled from facts unless all of them can be.
func splitDateAgrees(snap StepSnapshot, f SnapField, iso string) bool {
	siblings, ok := dateSiblings(snap, f)
	if !ok {
		return false
	}
	shape, ok := questionShape(f)
	if !ok {
		return false
	}
	for _, s := range siblings {
		box, ok := datePartBox(s)
		sibling, shaped := questionShape(s)
		if !ok || !shaped || s.Filled || s.ValidationErr != "" || s.Disabled || !accessibleIdentityAgrees(s) || sibling.Text != shape.Text || sibling.Help != shape.Help {
			return false
		}
		if _, ok := box.Shows(iso); !ok {
			return false
		}
	}
	return true
}

// splitDateFactGroup returns the caption of the split date a fact answer
// fills one box of, or "" when the resolution is not such an answer.
func splitDateFactGroup(f SnapField, r FieldResolution) string {
	if r.Source != SourceFact || r.Action != ActionFill || r.Pending || datePartOf(f) == "" {
		return ""
	}
	return strings.TrimSpace(f.Group)
}

// requireWholeSplitDates keeps fact answers for split dates all-or-none: a
// box is filled from facts only when its day, month and year siblings are all
// filled from facts with the same date and meaning in this plan. Otherwise the
// fact answers are withdrawn and the boxes wait for review, so a date is never
// assembled from different sources or left with a part missing.
func requireWholeSplitDates(snap StepSnapshot, result *StepInterpretation) {
	byRef := make(map[string]FieldResolution, len(result.Fields))
	for _, r := range result.Fields {
		byRef[r.Ref] = r
	}
	for i, r := range result.Fields {
		f, ok := snap.FieldByRef(r.Ref)
		if !ok || splitDateFactGroup(f, r) == "" {
			continue
		}
		whole := r.factDate != ""
		siblings, ok := dateSiblings(snap, f)
		whole = whole && ok
		for _, s := range siblings {
			other, found := byRef[s.Ref]
			if !found || splitDateFactGroup(s, other) == "" || other.factDate != r.factDate || other.factMeaning != r.factMeaning {
				whole = false
			}
		}
		if !whole {
			result.Fields[i] = FieldResolution{Ref: r.Ref, Source: SourceReview, Action: ActionSkip, Pending: f.Required, Reason: PendingIncompleteDate}
		}
	}
}

// dateControlSpec turns a captured date control into its exact neutral
// control. It refuses controls whose representation is unknown.
func dateControlSpec(snap StepSnapshot, f SnapField, spec answerkit.ControlSpec) (answerkit.ControlSpec, bool) {
	if part := datePartOf(f); part != "" {
		format, ok := datePartFormat(f, part)
		if _, siblings := dateSiblings(snap, f); !ok || !siblings {
			return spec, false
		}
		// Keep the box's own limits: Render enforces the character limit and
		// refuses a pattern; splitDateAgrees checks numeric bounds per box.
		spec.Kind, spec.DateFormat, spec.Options = answerkit.DateControl, format, nil
		spec.Minimum, spec.Maximum = nil, nil
		return spec, true
	}
	return answerkit.DateControlFor(spec, f.DateFormat, f.MinValue, f.MaxValue, f.StepValue)
}

var accessibleRoles = map[answerkit.ControlKind][]string{
	answerkit.TextControl:         {"textbox", "searchbox"},
	answerkit.NumberControl:       {"textbox", "spinbutton"},
	answerkit.TextareaControl:     {"textbox"},
	answerkit.DateControl:         {"textbox"},
	answerkit.ChooseOne:           {"combobox", "listbox", "radio", "radiogroup"},
	answerkit.ChooseMany:          {"checkbox", "switch", "group"},
	answerkit.AutocompleteControl: {"combobox", "textbox", "searchbox"},
}

// accessibleIdentityAgrees cross-checks the control's explicit ARIA name and
// role against its captured caption and kind. A name that neither contains
// nor is contained in the caption, or a role another kind of control would
// have, means the caption may not belong to this control. Absent ARIA
// information is not a disagreement.
func accessibleIdentityAgrees(f SnapField) bool {
	if f.AccessibleName != "" && !namesAgree(f.AccessibleName, f.Label) {
		return false
	}
	if f.AccessibleRole == "" {
		return true
	}
	kind, ok := knowledge.KindFor(string(f.Type), f.InputType)
	if !ok {
		return false
	}
	if f.Type == SnapTypeSelect && (f.AccessibleRole == "radio" || f.AccessibleRole == "radiogroup") || f.Type == SnapTypeRadio && (f.AccessibleRole == "combobox" || f.AccessibleRole == "listbox") {
		return false
	}
	for _, role := range accessibleRoles[kind] {
		if role == f.AccessibleRole {
			return true
		}
	}
	return false
}

func nameTokens(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

// namesAgree reports whether one name's words appear, in order and together,
// in the other's.
func namesAgree(a, b string) bool {
	x, y := nameTokens(a), nameTokens(b)
	if len(x) == 0 || len(y) == 0 {
		return false
	}
	if len(x) > len(y) {
		x, y = y, x
	}
	for i := 0; i+len(x) <= len(y); i++ {
		if strings.Join(y[i:i+len(x)], " ") == strings.Join(x, " ") {
			return true
		}
	}
	return false
}

// plainEditorText reports whether a value can be checked in a rich-text
// editor as exactly its visible text: one line, no surrounding spaces.
func plainEditorText(value string) bool {
	return value != "" && value == strings.TrimSpace(value) && !strings.ContainsAny(value, "\r\n")
}
