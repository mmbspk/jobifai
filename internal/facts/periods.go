package facts

import (
	"errors"
	"sort"
	"time"
)

// Period is an explicitly supported ISO-date interval [Start, End). A skill
// appearing in a role is not evidence it was used for the full role period.
// Callers must establish the link and precision before using this calculator.
type Period struct{ Start, End string }

// SupportedDays sums explicit intervals without counting overlap twice. No
// current-date substitution, rounding to years, or guessed month/year dates.
// Static durations never grow simply because a projection was rebuilt.
func SupportedDays(periods []Period) (int, error) {
	type span struct{ start, end time.Time }
	spans := make([]span, 0, len(periods))
	for _, p := range periods {
		s, err := time.Parse("2006-01-02", p.Start)
		if err != nil {
			return 0, err
		}
		e, err := time.Parse("2006-01-02", p.End)
		if err != nil {
			return 0, err
		}
		if !s.Before(e) {
			return 0, errors.New("supported period must have positive duration")
		}
		spans = append(spans, span{s, e})
	}
	if len(spans) == 0 {
		return 0, errors.New("no supported periods")
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i].start.Before(spans[j].start) })
	start, end := spans[0].start, spans[0].end
	days := 0
	for _, s := range spans[1:] {
		if !s.start.After(end) {
			if s.end.After(end) {
				end = s.end
			}
		} else {
			days += int(end.Sub(start).Hours() / 24)
			start, end = s.start, s.end
		}
	}
	return days + int(end.Sub(start).Hours()/24), nil
}
