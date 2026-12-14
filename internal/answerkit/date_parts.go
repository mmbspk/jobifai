package answerkit

import (
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
)

// UnknownDateFormat marks a date control whose exact representation could not
// be established. Such a control is never filled from facts.
const UnknownDateFormat = "unknown"

// DatePart names the part a split date box asks for from its own caption:
// "day", "month", "year", or "" for any other caption.
func DatePart(caption string) string {
	label := strings.Trim(strings.ToLower(strings.Join(strings.Fields(caption), " ")), " *:")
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

// FullDateFormat reports whether a format names a whole date (day, month and
// year), not a single part of a split control.
func FullDateFormat(format string) bool {
	parts, ok := dateLayout(format)
	return ok && len(parts) > 1
}

// DateControlFor narrows a control to the exact representation captured for a
// whole-date control. An empty format leaves the control unchanged; an unknown
// format, a single part's width, or an unreadable step is refused.
func DateControlFor(spec ControlSpec, format, earliest, latest, step string) (ControlSpec, bool) {
	if format == "" {
		return spec, true
	}
	if !FullDateFormat(format) {
		return spec, false
	}
	spec.Kind, spec.DateFormat = DateControl, format
	spec.Minimum, spec.Maximum = nil, nil
	spec.EarliestDate, spec.LatestDate = strings.TrimSpace(earliest), strings.TrimSpace(latest)
	switch step = strings.TrimSpace(step); {
	case step == "" || strings.EqualFold(step, "any"):
		spec.Step = nil
	default:
		v, err := strconv.ParseFloat(step, 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return spec, false
		}
		spec.Step = &v
	}
	return spec, true
}

// DatePartBox is one day, month or year box of a split date, as captured.
// ControlType is "select", "text" or "number"; any other type is refused.
type DatePartBox struct {
	Part        string
	ControlType string
	// Options are the box's complete choices; an incomplete list is refused
	// before a box is built.
	Options []string
	// Stated is the width the box states for itself ("DD", "MM", "YYYY").
	Stated   string
	MaxChars int
	Pattern  string
	Min      string
	Max      string
	Step     string
}

// Format is the exact representation the box takes. Lists must offer exactly
// the expected values (all twelve months, or every day); typed boxes need a
// stated width unless they are numeric or a year.
func (b DatePartBox) Format() (string, bool) {
	switch b.ControlType {
	case "select":
		if len(b.Options) == 0 {
			return "", false
		}
		return datePartOptionFormat(b.Options, b.Part)
	case "text", "number":
		want := map[string]string{"day": "DD", "month": "MM", "year": "YYYY"}[b.Part]
		switch {
		case want == "":
			return "", false
		case b.Stated == want:
			return want, true
		case b.Stated != "":
			return "", false
		case b.Part == "year":
			return "YYYY", true
		case b.ControlType == "number":
			return map[string]string{"day": "D", "month": "M"}[b.Part], true
		}
	}
	return "", false
}

// Shows renders an ISO date's part for this box and reports whether the box
// can show it: the box's format is known, a list offers the value, and the
// text fits the box's own limits.
func (b DatePartBox) Shows(iso string) (string, bool) {
	format, ok := b.Format()
	if !ok {
		return "", false
	}
	text, ok := FormatDate(iso, format)
	if !ok || b.ControlType == "select" && !offers(b.Options, text) || !b.fits(text) {
		return "", false
	}
	return text, true
}

func offers(options []string, value string) bool {
	want := strings.ToLower(strings.TrimSpace(value))
	for _, option := range options {
		if strings.ToLower(strings.TrimSpace(option)) == want {
			return true
		}
	}
	return false
}

// fits checks one box's rendered part against the box's own limits: its
// character limit in UTF-16 units, any pattern (which needs adapter
// validation, as in Render), and for number boxes their min, max and step.
// A limit that cannot be read fails closed.
func (b DatePartBox) fits(text string) bool {
	if b.MaxChars < 0 || b.MaxChars > 0 && len(utf16.Encode([]rune(text))) > b.MaxChars || strings.TrimSpace(b.Pattern) != "" {
		return false
	}
	if b.ControlType != "number" {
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
	minimum, okMin := bound(b.Min)
	maximum, okMax := bound(b.Max)
	if !okMin || !okMax || minimum != nil && value < *minimum || maximum != nil && value > *maximum {
		return false
	}
	if step := strings.TrimSpace(b.Step); step != "" && !strings.EqualFold(step, "any") {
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

var monthNames = func() map[string]time.Month {
	names := map[string]time.Month{}
	for m := time.January; m <= time.December; m++ {
		names[strings.ToLower(m.String())] = m
	}
	return names
}()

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
