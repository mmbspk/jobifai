package answerkit

import (
	"strconv"
	"strings"
	"time"
)

// ISODateFormat is the representation native date inputs take.
const ISODateFormat = "YYYY-MM-DD"

var dateTokens = []string{"YYYY", "MMMM", "MMM", "MM", "M", "DD", "D"}

const dateSeparators = "/-. "

// dateLayout splits a format such as "DD/MM/YYYY" into tokens and literal
// separators. A full date has exactly one day, month and year token; a single
// token alone ("DD", "MMMM", "YYYY") describes one part of a split control.
// Anything else, including two-digit years, is not a usable format.
func dateLayout(format string) ([]string, bool) {
	var parts []string
	seen := map[byte]bool{}
	for rest := format; rest != ""; {
		if strings.IndexByte(dateSeparators, rest[0]) >= 0 {
			if len(parts) == 0 || strings.IndexByte(dateSeparators, parts[len(parts)-1][0]) >= 0 {
				return nil, false
			}
			parts = append(parts, rest[:1])
			rest = rest[1:]
			continue
		}
		matched := ""
		for _, token := range dateTokens {
			if strings.HasPrefix(rest, token) {
				matched = token
				break
			}
		}
		if matched == "" || seen[matched[0]] {
			return nil, false
		}
		seen[matched[0]] = true
		parts = append(parts, matched)
		rest = rest[len(matched):]
	}
	if len(parts) == 0 || strings.IndexByte(dateSeparators, parts[len(parts)-1][0]) >= 0 {
		return nil, false
	}
	if len(seen) == 1 && len(parts) == 1 || len(seen) == 3 {
		return parts, true
	}
	return nil, false
}

// ValidDateFormat reports whether a format names an exact representation.
func ValidDateFormat(format string) bool {
	_, ok := dateLayout(format)
	return ok
}

// FormatDate renders an ISO calendar date in an exact format. Month names are
// English; no locale is guessed.
func FormatDate(iso, format string) (string, bool) {
	day, err := time.Parse("2006-01-02", iso)
	parts, ok := dateLayout(format)
	if err != nil || !ok {
		return "", false
	}
	var b strings.Builder
	for _, part := range parts {
		switch part {
		case "YYYY":
			if day.Year() < 1000 {
				return "", false
			}
			b.WriteString(strconv.Itoa(day.Year()))
		case "MMMM":
			b.WriteString(day.Month().String())
		case "MMM":
			b.WriteString(day.Month().String()[:3])
		case "MM":
			b.WriteString(day.Format("01"))
		case "M":
			b.WriteString(strconv.Itoa(int(day.Month())))
		case "DD":
			b.WriteString(day.Format("02"))
		case "D":
			b.WriteString(strconv.Itoa(day.Day()))
		default:
			b.WriteString(part)
		}
	}
	return b.String(), true
}

// dateWithin checks inclusive ISO bounds. A bound that is present but not an
// ISO date fails closed.
func dateWithin(iso, earliest, latest string) bool {
	for _, bound := range []string{earliest, latest} {
		if bound == "" {
			continue
		}
		if _, err := time.Parse("2006-01-02", bound); err != nil {
			return false
		}
	}
	return (earliest == "" || iso >= earliest) && (latest == "" || iso <= latest)
}
