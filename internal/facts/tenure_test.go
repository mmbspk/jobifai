package facts

import (
	"testing"
	"time"
)

func TestCompletedMonthsAndFormat(t *testing.T) {
	asOf := time.Date(2025, 3, 15, 0, 0, 0, 0, time.UTC)
	cases := []struct {
		name    string
		periods []string
		want    string
	}{
		{"short role is not rounded up", []string{"Jan 2024 - Mar 2024"}, "3 months"},
		{"month precision exact", []string{"Jan 2019 - Dec 2020"}, "2 years"},
		{"year only is a range", []string{"2019 - 2020"}, "between 2 months and 2 years"},
		{"present anchored to clock", []string{"Jan 2025 - Present"}, "2 months"},
		{"overlap counted once", []string{"Jan 2020 - Dec 2020", "Jul 2020 - Jun 2021"}, "1 year 6 months"},
		{"gap not counted", []string{"Jan 2020 - Dec 2020", "Jan 2022 - Dec 2022"}, "2 years"},
		{"unreadable period leaves max unknown", []string{"Jan 2020 - Dec 2020", "sometime"}, "at least 1 year"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			lo, hi, known, _, ok := CompletedMonths(tc.periods, asOf)
			if !ok {
				t.Fatal("not ok")
			}
			if got := FormatTenure(lo, hi, known); got != tc.want {
				t.Fatalf("got %q want %q", got, tc.want)
			}
		})
	}
}
