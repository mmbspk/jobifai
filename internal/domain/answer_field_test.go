package domain

import (
	"github.com/stretchr/testify/require"
	"testing"
)

func TestOriginalAnswerFieldChoicesAndConstraints(t *testing.T) {
	for _, tc := range []struct {
		name         string
		field        ApplicationAnswerField
		answer, want string
		invalid      bool
	}{
		{"original consent", ApplicationAnswerField{Version: 1, Type: "select", Options: []string{"Yes, I consent", "No, I do not consent"}}, "yes, i consent", "Yes, I consent", false},
		{"bare yes is not a consent option", ApplicationAnswerField{Version: 1, Type: "select", Options: []string{"Yes, I consent", "No, I do not consent"}}, "yes", "", true},
		{"radio", ApplicationAnswerField{Version: 1, Type: "radio", Options: []string{"Available now", "Next month"}}, "Next month", "Next month", false},
		{"checkbox order", ApplicationAnswerField{Version: 1, Type: "checkbox", Options: []string{"English", "French"}}, "French,English", "English,French", false},
		{"checkbox commas", ApplicationAnswerField{Version: 1, Type: "checkbox", Options: []string{"Finance, operations", "Engineering"}}, `"Finance, operations",Engineering`, `"Finance, operations",Engineering`, false},
		{"exclusive none", ApplicationAnswerField{Version: 1, Type: "checkbox", Options: []string{"English", "None of the above"}}, "English,None of the above", "", true},
		{"duplicate choice", ApplicationAnswerField{Version: 1, Type: "checkbox", Options: []string{"English"}}, "English,English", "", true},
		{"minimum", ApplicationAnswerField{Version: 1, Type: "number", MinValue: "2"}, "1", "", true},
		{"maximum", ApplicationAnswerField{Version: 1, Type: "number", MaxValue: "5"}, "6", "", true},
		{"step", ApplicationAnswerField{Version: 1, Type: "number", MinValue: "1", StepValue: "2"}, "2", "", true},
		{"finite number", ApplicationAnswerField{Version: 1, Type: "number"}, "NaN", "", true},
		{"date", ApplicationAnswerField{Version: 1, Type: "text", InputType: "date"}, "2027-02-29", "", true},
		{"length", ApplicationAnswerField{Version: 1, Type: "textarea", MaxChars: 2}, "three", "", true},
		{"pattern", ApplicationAnswerField{Version: 1, Type: "text", Pattern: "[0-9]{4}"}, "1234", "1234", false},
		{"truncated", ApplicationAnswerField{Version: 1, Type: "select", Truncated: true, Options: []string{"Yes"}}, "Yes", "", true},
		{"unknown kind", ApplicationAnswerField{Version: 1, Type: "file"}, "file", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.field.Canonicalize(tc.answer)
			if tc.invalid {
				require.ErrorIs(t, err, ErrInvalidAnswerField)
			} else {
				require.NoError(t, err)
				require.Equal(t, tc.want, got)
			}
		})
	}
}
