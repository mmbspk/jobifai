package domain

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

var ErrInvalidAnswerField = errors.New("invalid application answer field")

// A bounded, immutable description of the original control. Live DOM IDs,
// candidate values and markup never belong in confirmation metadata.
type ApplicationAnswerField struct {
	Version      int      `json:"version"`
	Type         string   `json:"type"`
	Options      []string `json:"options,omitempty"`
	OptionValues []string `json:"option_values,omitempty"`
	Required     bool     `json:"required,omitempty"`
	Truncated    bool     `json:"truncated,omitempty"`
	MaxChars     int      `json:"max_chars,omitempty"`
	MinValue     string   `json:"min_value,omitempty"`
	MaxValue     string   `json:"max_value,omitempty"`
	StepValue    string   `json:"step_value,omitempty"`
	Pattern      string   `json:"pattern,omitempty"`
	InputType    string   `json:"input_type,omitempty"`
	Group        string   `json:"group,omitempty"`
	HelpText     string   `json:"help_text,omitempty"`
	// NativeTitle records verified page chrome. Absent on legacy answers.
	NativeTitle bool `json:"native_title,omitempty"`
	// DateFormat is the exact date representation captured for the control
	// (such as "DD/MM/YYYY", or a split box's own width "DD"), or "unknown".
	DateFormat string `json:"date_format,omitempty"`
}

// MaxAnswerFieldOptions bounds a saved question's choices. It matches the
// bound used to show a long dropdown's full choices to interpretation.
const MaxAnswerFieldOptions = 512

func (f *ApplicationAnswerField) Validate() error {
	if f == nil {
		return nil
	}
	if f.Version != 1 || len(f.Options) > MaxAnswerFieldOptions || len(f.OptionValues) > MaxAnswerFieldOptions || f.MaxChars < 0 || f.MaxChars > 100000 {
		return fmt.Errorf("%w: unsupported or oversized original control", ErrInvalidAnswerField)
	}
	if len(f.DateFormat) > 32 {
		return fmt.Errorf("%w: unsupported date format", ErrInvalidAnswerField)
	}
	for _, value := range append(append([]string{}, f.Options...), f.OptionValues...) {
		if len(value) > 2000 {
			return fmt.Errorf("%w: original choice is too long", ErrInvalidAnswerField)
		}
	}
	return nil
}

// Canonicalize checks membership, never guesses the meaning of a synonym.
// Meaning is interpreted against a new control separately, with verification.
func (f *ApplicationAnswerField) Canonicalize(answer string) (string, error) {
	answer = strings.TrimSpace(answer)
	if f == nil {
		return answer, nil
	}
	bad := func(message string) (string, error) { return "", fmt.Errorf("%w: %s", ErrInvalidAnswerField, message) }
	if err := f.Validate(); err != nil {
		return "", err
	}
	if f.Truncated {
		return bad("the original choices are incomplete; refresh the form before confirming")
	}
	if f.MaxChars > 0 && utf8.RuneCountInString(answer) > f.MaxChars {
		return bad(fmt.Sprintf("answer must be at most %d characters", f.MaxChars))
	}
	option := func(value string) (string, bool) {
		found := ""
		count := 0
		for _, label := range f.Options {
			if strings.EqualFold(strings.TrimSpace(label), strings.TrimSpace(value)) {
				found = label
				count++
			}
		}
		return found, count == 1
	}
	switch f.Type {
	case "select", "radio":
		value, ok := option(answer)
		if !ok {
			return bad("choose one of the original form options")
		}
		answer = value
	case "checkbox":
		var choices []string
		if label, ok := option(answer); ok {
			choices = []string{label}
		} else {
			reader := csv.NewReader(strings.NewReader(answer))
			reader.TrimLeadingSpace = true
			var err error
			choices, err = reader.Read()
			if err != nil {
				return bad("choose the original checkbox options")
			}
			if _, err = reader.Read(); err != io.EOF {
				return bad("choose the original checkbox options")
			}
		}
		if len(choices) == 0 {
			return bad("choose at least one original option")
		}
		seen := map[string]bool{}
		for i, v := range choices {
			label, ok := option(v)
			if !ok || seen[label] {
				return bad("choose original options without duplicates")
			}
			seen[label] = true
			choices[i] = label
		}
		if len(choices) > 1 {
			for _, label := range choices {
				switch strings.ToLower(strings.TrimSpace(label)) {
				case "none", "none of these", "none of the above", "no", "n/a", "not applicable":
					return bad("the no-selection option cannot be combined with other choices")
				}
			}
		}
		choices = choices[:0]
		for _, label := range f.Options {
			if seen[label] {
				choices = append(choices, label)
			}
		}
		encoded, err := SelectionValue(choices)
		if err != nil {
			return bad("invalid selection")
		}
		if len(choices) > 1 {
			for _, label := range f.Options {
				if strings.EqualFold(label, encoded) {
					return bad("ambiguous selection")
				}
			}
		}
		answer = encoded
	case "number":
		n, err := strconv.ParseFloat(answer, 64)
		if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
			return bad("enter a valid number")
		}
		base := 0.0
		if min, err := strconv.ParseFloat(f.MinValue, 64); err == nil {
			if n < min {
				return bad("answer is below the form minimum")
			}
			base = min
		}
		if max, err := strconv.ParseFloat(f.MaxValue, 64); err == nil && n > max {
			return bad("answer is above the form maximum")
		}
		// Without a declared minimum, HTML can use a private initial value as
		// its step base. The live form validates that case at execution time.
		if f.MinValue != "" && f.StepValue != "" && f.StepValue != "any" {
			if step, err := strconv.ParseFloat(f.StepValue, 64); err == nil && step > 0 {
				units := (n - base) / step
				if math.Abs(units-math.Round(units)) > 1e-7 {
					return bad("answer does not match the form's numeric step")
				}
			}
		}
	case "text", "textarea", "date":
	default:
		return bad("this original control cannot be confirmed automatically")
	}
	if f.InputType == "date" || f.Type == "date" {
		date, err := time.Parse("2006-01-02", answer)
		if err != nil {
			return bad("enter a valid YYYY-MM-DD date")
		}
		if min, err := time.Parse("2006-01-02", f.MinValue); err == nil && date.Before(min) {
			return bad("date is before the form minimum")
		}
		if max, err := time.Parse("2006-01-02", f.MaxValue); err == nil && date.After(max) {
			return bad("date is after the form maximum")
		}
	}
	// HTML pattern constraints apply to textual inputs, not select/radio,
	// number/date controls or textareas.
	if f.Pattern != "" && f.Type == "text" && f.InputType != "date" && f.InputType != "number" {
		pattern, err := regexp.Compile("^(?:" + f.Pattern + ")$")
		if err != nil {
			return bad("the form's pattern requires a fresh browser validation")
		}
		if !pattern.MatchString(answer) {
			return bad("answer does not match the form's required format")
		}
	}
	return answer, nil
}

// SelectionValue is the compatibility boundary for older clients and stored
// answers. A single label stays literal, multiple labels use one CSV record.
func SelectionValue(labels []string) (string, error) {
	if len(labels) == 0 {
		return "", ErrInvalidAnswerField
	}
	if len(labels) == 1 {
		return labels[0], nil
	}
	var out strings.Builder
	w := csv.NewWriter(&out)
	if err := w.Write(labels); err != nil {
		return "", err
	}
	w.Flush()
	return strings.TrimSuffix(out.String(), "\n"), w.Error()
}

// SelectionLabels preserves literal commas and validates against the original
// choices. Never turn a single option containing commas into multiple grants.
func (f *ApplicationAnswerField) SelectionLabels(value string) ([]string, error) {
	if f == nil || f.Type != "checkbox" {
		return nil, ErrInvalidAnswerField
	}
	canonical, err := f.Canonicalize(value)
	if err != nil {
		return nil, err
	}
	for _, o := range f.Options {
		if o == canonical {
			return []string{o}, nil
		}
	}
	return csv.NewReader(strings.NewReader(canonical)).Read()
}
