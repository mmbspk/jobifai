package facts

import (
	"errors"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

type span struct{ start, end time.Time }

// Bounds describes what a free-text period supports: the shortest interval
// that is certainly inside it and the longest it could be. Month precision
// counts whole months; year precision allows any month of that year.
type Bounds struct {
	Min, Max span
	Ongoing  bool // ends at Present; the value changes with time
}

var (
	months    = map[string]time.Month{"jan": 1, "feb": 2, "mar": 3, "apr": 4, "may": 5, "jun": 6, "jul": 7, "aug": 8, "sep": 9, "oct": 10, "nov": 11, "dec": 12}
	monthYear = regexp.MustCompile(`^([a-z]+)\.?\s+(\d{4})$`)
	slashed   = regexp.MustCompile(`^(\d{1,2})/(\d{4})$`)
	isoMonth  = regexp.MustCompile(`^(\d{4})-(\d{1,2})$`)
	yearOnly  = regexp.MustCompile(`^(\d{4})$`)
)

// monthName accepts a three-letter abbreviation, "sept", or the full English
// month name. Anything else, including other prefixes, is not a month.
func monthName(name string) (time.Month, bool) {
	if name == "sept" {
		return time.September, true
	}
	if len(name) == 3 {
		m, ok := months[name]
		return m, ok
	}
	for m := time.January; m <= time.December; m++ {
		if name == strings.ToLower(m.String()) {
			return m, true
		}
	}
	return 0, false
}

// ExactMonth canonicalizes a source token only when it identifies one month.
// Year-only and open-ended periods cannot substantiate month precision.
func ExactMonth(token string) (string, bool) {
	start, end, err := point(token)
	if err != nil || !start.Equal(end) {
		return "", false
	}
	return start.Format("2006-01"), true
}

// point returns the earliest and latest first-of-month a date token can mean.
// Year-only tokens span the whole year. Unknown formats fail.
func point(token string) (earliest, latest time.Time, err error) {
	t := strings.ToLower(strings.TrimSpace(token))
	month := func(y int, m time.Month) time.Time { return time.Date(y, m, 1, 0, 0, 0, 0, time.UTC) }
	if m := monthYear.FindStringSubmatch(t); m != nil {
		mon, ok := monthName(m[1])
		if !ok {
			return earliest, latest, errors.New("unknown month")
		}
		y, _ := strconv.Atoi(m[2])
		return month(y, mon), month(y, mon), nil
	}
	for _, re := range []*regexp.Regexp{slashed, isoMonth} {
		if m := re.FindStringSubmatch(t); m != nil {
			a, _ := strconv.Atoi(m[1])
			b, _ := strconv.Atoi(m[2])
			y, mo := b, a
			if re == isoMonth {
				y, mo = a, b
			}
			if mo < 1 || mo > 12 {
				return earliest, latest, errors.New("invalid month")
			}
			return month(y, time.Month(mo)), month(y, time.Month(mo)), nil
		}
	}
	if m := yearOnly.FindStringSubmatch(t); m != nil {
		y, _ := strconv.Atoi(m[1])
		return month(y, 1), month(y, 12), nil
	}
	return earliest, latest, errors.New("unrecognized date")
}

func ongoing(token string) bool {
	switch strings.ToLower(strings.TrimSpace(token)) {
	case "present", "current", "now", "today", "ongoing":
		return true
	}
	return false
}

// splitPeriod prefers unambiguous separators; a bare hyphen splits only when
// it is the single hyphen, so ISO months such as 2019-01 stay intact.
func splitPeriod(text string) []string {
	for _, sep := range []string{"–", "—", " - ", " to ", " until "} {
		if parts := strings.Split(text, sep); len(parts) == 2 {
			return parts
		}
	}
	if strings.Count(text, "-") == 1 {
		return strings.Split(text, "-")
	}
	return nil
}

// ParsePeriod reads one employment period. Start months count from their
// first day and end months through their last day, so month precision never
// shortens a stated month. Present ends at asOf.
func ParsePeriod(text string, asOf time.Time) (Bounds, error) {
	parts := splitPeriod(strings.TrimSpace(text))
	if len(parts) != 2 {
		return Bounds{}, errors.New("period needs a start and an end")
	}
	startEarly, startLate, err := point(parts[0])
	if err != nil {
		return Bounds{}, err
	}
	var endEarly, endLate time.Time
	b := Bounds{}
	if ongoing(parts[1]) {
		if asOf.IsZero() {
			return Bounds{}, errors.New("ongoing period needs an as-of date")
		}
		utc := asOf.UTC() // the same day ValidUntil and the projection as_of use
		day := time.Date(utc.Year(), utc.Month(), utc.Day(), 0, 0, 0, 0, time.UTC)
		endEarly, endLate, b.Ongoing = day, day, true
	} else {
		e1, e2, err := point(parts[1])
		if err != nil {
			return Bounds{}, err
		}
		endEarly, endLate = e1.AddDate(0, 1, 0), e2.AddDate(0, 1, 0)
	}
	// Shortest certain interval: latest possible start to earliest possible end.
	// Longest possible: earliest start to latest end.
	b.Min = span{startLate, endEarly}
	b.Max = span{startEarly, endLate}
	if !b.Max.start.Before(b.Max.end) {
		return Bounds{}, errors.New("period ends before it starts")
	}
	if !b.Min.start.Before(b.Min.end) {
		b.Min = span{}
	}
	return b, nil
}

// unionMonths merges spans and counts whole calendar months, so a stated
// five-year period is five years regardless of leap days.
func unionMonths(spans []span) int {
	if len(spans) == 0 {
		return 0
	}
	sorted := append([]span(nil), spans...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].start.Before(sorted[j].start) })
	months := func(s span) int {
		m := (s.end.Year()-s.start.Year())*12 + int(s.end.Month()) - int(s.start.Month())
		if s.end.Day() < s.start.Day() {
			m--
		}
		return m
	}
	current := sorted[0]
	total := 0
	for _, s := range sorted[1:] {
		if !s.start.After(current.end) {
			if s.end.After(current.end) {
				current.end = s.end
			}
			continue
		}
		total += months(current)
		current = s
	}
	return total + months(current)
}

// CompletedMonths returns the certain minimum and possible maximum completed
// months across periods, counting overlap once. Unparseable periods lower no
// bound but make the maximum unknown (maxKnown=false).
func CompletedMonths(periods []string, asOf time.Time) (minMonths, maxMonths int, maxKnown, ongoingAny bool, ok bool) {
	var mins, maxs []span
	maxKnown = true
	for _, text := range periods {
		b, err := ParsePeriod(text, asOf)
		if err != nil {
			maxKnown = false
			continue
		}
		ongoingAny = ongoingAny || b.Ongoing
		if !b.Min.start.IsZero() {
			mins = append(mins, b.Min)
		}
		maxs = append(maxs, b.Max)
	}
	if len(maxs) == 0 {
		return 0, 0, false, false, false
	}
	return unionMonths(mins), unionMonths(maxs), maxKnown, ongoingAny, true
}

// CompletedYears is CompletedMonths in whole completed years.
func CompletedYears(periods []string, asOf time.Time) (minYears int, maxYears int, maxKnown, ongoingAny bool, ok bool) {
	lo, hi, maxKnown, ongoingAny, ok := CompletedMonths(periods, asOf)
	return lo / 12, hi / 12, maxKnown, ongoingAny, ok
}

// FormatTenure renders a month range for prose without rounding up: exact
// when the bounds agree, "at least" or "between" when the dates are imprecise.
func FormatTenure(minMonths, maxMonths int, maxKnown bool) string {
	switch {
	case maxKnown && minMonths == maxMonths:
		return monthsText(minMonths)
	case maxKnown:
		return "between " + monthsText(minMonths) + " and " + monthsText(maxMonths)
	default:
		return "at least " + monthsText(minMonths)
	}
}

func monthsText(m int) string {
	plural := func(n int, unit string) string {
		if n == 1 {
			return "1 " + unit
		}
		return strconv.Itoa(n) + " " + unit + "s"
	}
	y, r := m/12, m%12
	switch {
	case y == 0:
		return plural(r, "month")
	case r == 0:
		return plural(y, "year")
	}
	return plural(y, "year") + " " + plural(r, "month")
}
