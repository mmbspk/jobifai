// Package historymatch binds an observed form row to one saved public profile
// record. A match alone is never permission to fill a control.
package historymatch

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/user/jobifai/internal/domain"
)

type Row struct {
	Employer, Title, School, Degree, Subject, Start, End, Field string
}

type Result struct{ Path, Value string }

func equal(a, b string) bool {
	return strings.EqualFold(strings.Join(strings.Fields(a), " "), strings.Join(strings.Fields(b), " "))
}

var year = regexp.MustCompile(`\b(?:19|20)[0-9]{2}\b`)

func matchesYear(observed, source string) bool {
	if observed == "" {
		return true
	}
	dates := year.FindAllString(source, 2)
	return len(dates) == 1 && observed == dates[0]
}

// Match checks every populated anchor, never just row position or employer.
// A year is a discriminator only and is never a proposed answer.
func Match(p *domain.ResumeProfile, row Row) (Result, bool) {
	if p == nil || (row.Employer == "") == (row.School == "") {
		return Result{}, false
	}
	count := 0
	var found Result
	if row.Employer != "" {
		if strings.TrimSpace(row.Title) == "" || strings.TrimSpace(row.Employer) == "" || row.Field != "location" || row.Degree != "" || row.Subject != "" {
			return Result{}, false
		}
		for i, r := range p.ExperienceDetails {
			if !equal(r.Company, row.Employer) || !equal(r.Position, row.Title) {
				continue
			}
			if row.Start != "" || row.End != "" {
				dates := year.FindAllString(r.EmploymentPeriod, 3)
				if len(dates) != 2 || !matchesYear(row.Start, dates[0]) || !matchesYear(row.End, dates[1]) {
					continue
				}
			}
			count++
			found = Result{fmt.Sprintf("/experience_details/%d", i), r.Location}
		}
	} else {
		if strings.TrimSpace(row.School) == "" || row.Title != "" {
			return Result{}, false
		}
		// Never count the target itself as an independent anchor.
		if row.Field == "degree" {
			row.Degree = ""
		}
		if row.Field == "subject" {
			row.Subject = ""
		}
		if strings.TrimSpace(row.Degree+row.Subject+row.Start+row.End) == "" {
			return Result{}, false
		}
		for i, e := range p.EducationDetails {
			if !equal(e.Institution, row.School) || row.Degree != "" && !equal(e.EducationLevel, row.Degree) || row.Subject != "" && !equal(e.FieldOfStudy, row.Subject) || !matchesYear(row.Start, e.StartDate) || !matchesYear(row.End, e.YearOfCompletion) {
				continue
			}
			count++
			found.Path = fmt.Sprintf("/education_details/%d", i)
			switch row.Field {
			case "location":
				found.Value = e.Location
			case "degree":
				found.Value = e.EducationLevel
			case "subject":
				found.Value = e.FieldOfStudy
			}
		}
	}
	found.Value = strings.TrimSpace(found.Value)
	if count != 1 || found.Value == "" {
		return Result{}, false
	}
	return found, true
}
