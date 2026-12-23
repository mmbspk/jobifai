package facts

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/user/jobifai/internal/answerkit"
	"github.com/user/jobifai/internal/domain"
)

// DerivedSkillKey normalizes a skill name for the skill qualifier. Different
// names for one tool (for example an abbreviation) are not merged here.
func DerivedSkillKey(name string) string {
	return strings.ToLower(strings.Join(strings.Fields(name), " "))
}

type durationSource struct {
	periods  []string
	evidence []answerkit.Evidence
	deps     []string
}

// addDerivedDurations adds completed-year durations from dated roles. A skill
// listed under a role counts for that role's whole period (the agreed rule);
// overlapping roles count once. Imprecise dates give a certain range, and an
// exact number only when the completed years are certain. Undated or
// unreadable roles leave the maximum unknown. Projects without dates and the
// general skills list contribute nothing.
func addDerivedDurations(p *Projection, byPath map[string]int, profile domain.ResumeProfile, asOf time.Time) {
	evidenceFor := func(path string) ([]answerkit.Evidence, string, bool) {
		i, ok := byPath["profile"+path]
		if !ok {
			return nil, "", false
		}
		return p.Facts[i].Evidence, p.Facts[i].ID, true
	}
	career := &durationSource{}
	skills := map[string]*durationSource{}
	for i, role := range profile.ExperienceDetails {
		periodPath := fmt.Sprintf("/experience_details/%d/employment_period", i)
		periodEvidence, periodID, dated := evidenceFor(periodPath)
		add := func(src *durationSource) {
			src.periods = append(src.periods, role.EmploymentPeriod)
			if dated {
				src.evidence = append(src.evidence, periodEvidence...)
				src.deps = append(src.deps, periodID)
			}
		}
		add(career)
		for j, skill := range role.SkillsAcquired {
			key := DerivedSkillKey(skill)
			if key == "" {
				continue
			}
			src := skills[key]
			if src == nil {
				src = &durationSource{}
				skills[key] = src
			}
			add(src)
			if ev, id, ok := evidenceFor(fmt.Sprintf("/experience_details/%d/skills_acquired/%d", i, j)); ok {
				src.evidence = append(src.evidence, ev...)
				src.deps = append(src.deps, id)
			}
		}
	}
	if len(profile.ExperienceDetails) > 0 {
		appendDuration(p, "experience.duration", nil, "/derived/experience_duration", career, asOf)
	}
	keys := make([]string, 0, len(skills))
	for k := range skills {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, key := range keys {
		appendDuration(p, "skill.duration", map[string]string{"skill": key}, "/derived/skill_duration/"+escape(key), skills[key], asOf)
	}
}

func appendDuration(p *Projection, concept string, qualifiers map[string]string, path string, src *durationSource, asOf time.Time) {
	sort.Strings(src.periods)
	minYears, maxYears, maxKnown, ongoing, ok := CompletedYears(src.periods, asOf)
	if !ok || len(src.evidence) == 0 || !maxKnown && minYears == 0 {
		return
	}
	value := answerkit.Value{Kind: answerkit.Range, Unit: "years"}
	low := float64(minYears)
	if maxKnown && minYears == maxYears {
		value = answerkit.Value{Kind: answerkit.Number, Numeric: &low, Unit: "years"}
	} else {
		bounds := answerkit.Interval{Minimum: &low}
		if maxKnown {
			high := float64(maxYears)
			bounds.Maximum = &high
		}
		value.Bounds = &bounds
	}
	f := answerkit.Fact{
		ID:           factID("derived", path),
		Owner:        p.Owner,
		Concept:      concept,
		Qualifiers:   qualifiers,
		Value:        value,
		Authority:    "derived",
		Kind:         "fact",
		Status:       "current",
		Evidence:     append([]answerkit.Evidence(nil), src.evidence...),
		Dependencies: append([]string(nil), src.deps...),
	}
	sort.Slice(f.Evidence, func(i, j int) bool {
		a, b := f.Evidence[i], f.Evidence[j]
		if a.RecordID != b.RecordID {
			return a.RecordID < b.RecordID
		}
		if a.RecordPath != b.RecordPath {
			return a.RecordPath < b.RecordPath
		}
		if a.Source != b.Source {
			return a.Source < b.Source
		}
		return a.Path < b.Path
	})
	sort.Strings(f.Dependencies)
	f.Dependencies = slices.Compact(f.Dependencies)
	if ongoing {
		// A role at Present grows over time: this value holds for today only.
		f.ValidUntil = asOf.UTC().Format("2006-01-02")
	}
	p.Facts = append(p.Facts, f)
	for _, dep := range src.deps {
		p.Links = append(p.Links, Link{From: f.ID, To: dep, Relation: "derived_from"})
	}
}
