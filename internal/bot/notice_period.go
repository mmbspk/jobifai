package bot

import (
	"strings"

	"github.com/user/jobifai/internal/domain"
)

func noticePeriodQuestion(field SnapField) bool {
	label := strings.Trim(strings.ToLower(strings.Join(strings.Fields(field.Label), " ")), " *?:.")
	switch label {
	case "notice period", "what is your notice period", "what is your current notice period",
		"how much notice are you required to give your current employer",
		"how much notice do you need to give your current employer",
		"how much notice do you have to give your current employer":
		return !personalBindingContextIsQualified(strings.ToLower(field.Group+" "+field.HelpText)) && !isJobDependentQuestion(field.Group+" "+field.HelpText)
	}
	return false
}

// Only an explicit notice-period fact can supply a zero-notice choice. General
// availability and employment history never establish a contractual period.
func noticePeriodValue(profile *domain.ResumeProfile, field SnapField) (string, bool) {
	if profile == nil || !noticePeriodQuestion(field) {
		return "", false
	}
	value := strings.TrimSpace(profile.ApplicationDefaults.NoticePeriod)
	if value == "" {
		return "", false
	}
	if field.Type != SnapTypeSelect && field.Type != SnapTypeRadio {
		return value, true
	}
	if current, unique := currentOptionTypography(field, value); unique {
		return current, true
	}
	normalize := func(value string) string {
		return strings.Trim(strings.ToLower(strings.Join(strings.Fields(value), " ")), " .!")
	}
	zero := func(value string) bool {
		switch normalize(value) {
		case "immediate", "immediately", "immediately available", "available immediately", "no notice", "no notice period", "no notice required", "none", "0", "0 days", "0 weeks":
			return true
		}
		return false
	}
	if !zero(value) {
		return value, true
	}
	var matches []string
	for _, option := range field.Options {
		if zero(option) {
			matches = append(matches, option)
		}
	}
	if len(matches) == 1 {
		return matches[0], true
	}
	return value, true
}
