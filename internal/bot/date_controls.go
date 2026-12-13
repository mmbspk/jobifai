package bot

import (
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"

	"github.com/user/jobifai/internal/answerkit"
	"github.com/user/jobifai/internal/knowledge"
)

// dateFormatUnknown marks a date control whose exact representation could not
// be established. Such a control is never filled from facts.
const dateFormatUnknown = "unknown"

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
	return datePartLabel(f.Label)
}

func datePartLabel(caption string) string {
	label := strings.Trim(strings.ToLower(normalizeLabel(caption)), " *:")
	label = strings.TrimSpace(strings.TrimSuffix(label, "(optional)"))
	switch label {
	case "day", "dd":
		return "day"
	case "month", "mm":
		return "month"
	case "year", "yyyy":
		return "year"
	}
	return ""
}

var monthNames = func() map[string]time.Month {
	names := map[string]time.Month{}
	for m := time.January; m <= time.December; m++ {
		names[strings.ToLower(m.String())] = m
	}
	return names
}()

// datePartFormat is the exact representation one part of a split date takes.
// Lists must offer exactly the expected values (all twelve months, or every
// day); typed boxes need a stated width unless they are numeric or a year.
func datePartFormat(f SnapField, part string) (string, bool) {
	switch f.Type {
	case SnapTypeSelect:
		if f.Truncated || len(f.Options) == 0 {
			return "", false
		}
		return datePartOptionFormat(f.Options, part)
	case SnapTypeText, SnapTypeNumber:
		want := map[string]string{"day": "DD", "month": "MM", "year": "YYYY"}[part]
		switch {
		case f.DateFormat == want:
			return want, true
		case f.DateFormat != "":
			return "", false
		case part == "year":
			return "YYYY", true
		case f.Type == SnapTypeNumber:
			return map[string]string{"day": "D", "month": "M"}[part], true
		}
	}
	return "", false
}

func datePartOptionFormat(options []string, part string) (string, bool) {
	numbers := map[int]bool{}
	names, short := map[time.Month]bool{}, map[time.Month]bool{}
	padded, words := 0, 0
	for _, option := range options {
		label := strings.ToLower(strings.TrimSpace(option))
		if n, err := strconv.Atoi(label); err == nil && n > 0 && !strings.HasPrefix(label, "+") {
			if numbers[n] {
				return "", false
			}
			numbers[n] = true
			if len(label) == 2 && label[0] == '0' {
				padded++
			}
			continue
		}
		words++
		for name, m := range monthNames {
			if label == name {
				names[m] = true
			}
			if label == name[:3] {
				short[m] = true
			}
		}
	}
	count := len(options)
	upTo := func(last int) bool {
		if words > 0 || len(numbers) != count || count != last {
			return false
		}
		for n := 1; n <= last; n++ {
			if !numbers[n] {
				return false
			}
		}
		return true
	}
	// Only one-digit values show whether a list pads: all nine or none.
	width := func(plain, two string) (string, bool) {
		switch padded {
		case 0:
			return plain, true
		case 9:
			return two, true
		}
		return "", false
	}
	switch part {
	case "day":
		if upTo(31) {
			return width("D", "DD")
		}
	case "month":
		switch {
		case count == 12 && words == 12 && len(names) == 12:
			return "MMMM", true
		case count == 12 && words == 12 && len(short) == 12:
			return "MMM", true
		case upTo(12):
			return width("M", "MM")
		}
	case "year":
		if words > 0 || padded > 0 || len(numbers) != count {
			return "", false
		}
		for n := range numbers {
			if n < 1000 || n > 9999 {
				return "", false
			}
		}
		return "YYYY", true
	}
	return "", false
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
		part := datePartOf(s)
		format, ok := datePartFormat(s, part)
		sibling, shaped := questionShape(s)
		if !ok || !shaped || s.Filled || s.ValidationErr != "" || s.Disabled || !accessibleIdentityAgrees(s) || sibling.Text != shape.Text || sibling.Help != shape.Help {
			return false
		}
		text, ok := answerkit.FormatDate(iso, format)
		if !ok || s.Type == SnapTypeSelect && !containsOptionIgnoreCase(s.Options, text) || !datePartFits(s, text) {
			return false
		}
	}
	return true
}

// datePartFits checks one box's rendered part against the box's own limits:
// its character limit in UTF-16 units, any pattern (which needs adapter
// validation, as in Render), and for number boxes their min, max and step.
// A limit that cannot be read fails closed.
func datePartFits(f SnapField, text string) bool {
	if f.MaxChars < 0 || f.MaxChars > 0 && len(utf16.Encode([]rune(text))) > f.MaxChars || strings.TrimSpace(f.Pattern) != "" {
		return false
	}
	if f.Type != SnapTypeNumber {
		return true
	}
	value, err := strconv.ParseFloat(text, 64)
	if err != nil {
		return false
	}
	bound := func(raw string) (*float64, bool) {
		if strings.TrimSpace(raw) == "" {
			return nil, true
		}
		v, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, false
		}
		return &v, true
	}
	minimum, okMin := bound(f.MinValue)
	maximum, okMax := bound(f.MaxValue)
	if !okMin || !okMax || minimum != nil && value < *minimum || maximum != nil && value > *maximum {
		return false
	}
	if step := strings.TrimSpace(f.StepValue); step != "" && !strings.EqualFold(step, "any") {
		size, ok := bound(step)
		if !ok || size == nil || *size <= 0 {
			return false
		}
		base := 0.0
		if minimum != nil {
			base = *minimum
		}
		units := (value - base) / *size
		if math.Abs(units-math.Round(units)) > 1e-9 {
			return false
		}
	}
	return true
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
	switch f.DateFormat {
	case "":
		return spec, true
	case dateFormatUnknown, "DD", "MM", "YYYY":
		return spec, false
	}
	spec.Kind = answerkit.DateControl
	spec.DateFormat = f.DateFormat
	spec.Minimum, spec.Maximum = nil, nil
	spec.EarliestDate, spec.LatestDate = strings.TrimSpace(f.MinValue), strings.TrimSpace(f.MaxValue)
	if strings.EqualFold(strings.TrimSpace(f.StepValue), "any") {
		spec.Step = nil
	} else if f.StepValue != "" && spec.Step == nil {
		return spec, false
	}
	return spec, true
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
