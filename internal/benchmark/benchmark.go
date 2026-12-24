// Package benchmark is an offline, deterministic quality and cost harness for
// the ATS pipeline. It makes no provider call, opens no browser and submits
// nothing, so it can run in CI and measures local compute only.
package benchmark

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/user/jobifai/internal/documents"
	"github.com/user/jobifai/internal/resume"
)

// CaseResult holds the scores for one case.
type CaseResult struct {
	Name   string `json:"name"`
	Cohort string `json:"cohort"`
	// FactPreservation is the share of profile facts that survive document
	// export unchanged.
	FactPreservation float64 `json:"fact_preservation"`
	// UnsupportedDetected is true when an invented metric and credential were blocked.
	UnsupportedDetected bool `json:"unsupported_detected"`
	// FalseBlock is true when the faithful profile was wrongly blocked.
	FalseBlock bool `json:"false_block"`
	// RequirementRecall is the share of supported job requirements kept in the
	// scoring evidence; a missing one is a false skip.
	RequirementRecall float64 `json:"requirement_recall"`
	LocalMicros       int64   `json:"local_micros"`
}

// CohortResult aggregates one cohort with its sample size.
type CohortResult struct {
	Cohort            string  `json:"cohort"`
	Samples           int     `json:"samples"`
	FactPreservation  float64 `json:"fact_preservation"`
	UnsupportedRecall float64 `json:"unsupported_recall"`
	FalseBlockRate    float64 `json:"false_block_rate"`
	RequirementRecall float64 `json:"requirement_recall"`
	Worst             string  `json:"worst_case"`
}

// Report is the full result. EvidenceTiers keeps offline measurement separate
// from replay and vendor evidence, which this harness cannot supply.
type Report struct {
	Split          string            `json:"split"`
	Cohorts        []CohortResult    `json:"cohorts"`
	Cases          []CaseResult      `json:"cases"`
	P95LocalMicros int64             `json:"p95_local_micros"`
	ProviderCalls  int               `json:"provider_calls"`
	EvidenceTiers  map[string]string `json:"evidence_tiers"`
	NotMeasured    map[string]string `json:"not_measured"`
}

// Run only scores development families. Fail closed on old split selectors.
func Run(cases []Case, split string) Report {
	if split != "dev" {
		return Report{Split: split}
	}
	return evaluate(DevelopmentCases(cases), split)
}

func DevelopmentCases(cases []Case) []Case {
	var dev []Case
	for _, c := range cases {
		if !IsHoldout(c.Family) {
			dev = append(dev, c)
		}
	}
	return dev
}

func evaluate(cases []Case, split string) Report {
	rep := Report{
		Split: split,
		EvidenceTiers: map[string]string{
			"offline_extraction": "measured here",
			"mock_form_replay":   "not run here; see scripts/qa_release_replay.py",
			"vendor_sandbox":     "unverified",
		},
		NotMeasured: map[string]string{
			"abstention":        "covered by the Q&A regression replay",
			"repeated_question": "covered by the Q&A regression replay",
			"permission_safety": "covered by the Q&A regression replay",
			"browser_time":      "no browser is opened by this harness",
			"cost_per_success":  "needs production baselines that do not exist yet",
		},
	}
	for _, c := range cases {
		rep.Cases = append(rep.Cases, score(c))
	}
	rep.Cohorts = aggregate(rep.Cases)
	micros := make([]int64, len(rep.Cases))
	for i, r := range rep.Cases {
		micros[i] = r.LocalMicros
	}
	rep.P95LocalMicros = p95(micros)
	return rep
}

func score(c Case) CaseResult {
	started := time.Now()
	r := CaseResult{Name: c.Name, Cohort: c.Cohort}

	lines := documents.ResumeLines(&c.Source)
	if data, err := documents.BuildDOCX(lines, documents.ResumeLinks(&c.Source)); err == nil {
		if got, _, err := documents.ReadDOCX(data); err == nil {
			joined := strings.Join(got, "\n")
			facts := documents.ResumePDFTokens(&c.Source)
			kept := 0
			for _, f := range facts {
				if strings.Contains(joined, f) {
					kept++
				}
			}
			if len(facts) > 0 {
				r.FactPreservation = float64(kept) / float64(len(facts))
			}
		}
	}

	r.FalseBlock = resume.BlockingError(resume.ClaimFindings(&c.Source, &c.Source, c.Job)) != nil
	bad := tamper(c.Source)
	r.UnsupportedDetected = resume.BlockingError(resume.ClaimFindings(&c.Source, &bad, c.Job)) != nil

	selected := resume.ForScoringJob(&c.Source, c.Job)
	blob, _ := json.Marshal(selected)
	text := strings.ToLower(string(blob))
	hit := 0
	for _, req := range c.Requirements {
		if strings.Contains(text, strings.ToLower(req)) {
			hit++
		}
	}
	if len(c.Requirements) > 0 {
		r.RequirementRecall = float64(hit) / float64(len(c.Requirements))
	}
	r.LocalMicros = time.Since(started).Microseconds()
	return r
}

func aggregate(cases []CaseResult) []CohortResult {
	by := map[string][]CaseResult{}
	for _, c := range cases {
		by[c.Cohort] = append(by[c.Cohort], c)
	}
	var out []CohortResult
	for name, rs := range by {
		cr := CohortResult{Cohort: name, Samples: len(rs)}
		worst := 2.0
		for _, r := range rs {
			cr.FactPreservation += r.FactPreservation
			cr.RequirementRecall += r.RequirementRecall
			if r.UnsupportedDetected {
				cr.UnsupportedRecall++
			}
			if r.FalseBlock {
				cr.FalseBlockRate++
			}
			if q := r.FactPreservation + r.RequirementRecall; q < worst {
				worst, cr.Worst = q, r.Name
			}
		}
		n := float64(len(rs))
		cr.FactPreservation /= n
		cr.RequirementRecall /= n
		cr.UnsupportedRecall /= n
		cr.FalseBlockRate /= n
		out = append(out, cr)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Cohort < out[j].Cohort })
	return out
}

func p95(v []int64) int64 {
	if len(v) == 0 {
		return 0
	}
	s := append([]int64(nil), v...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	return s[(len(s)*95+99)/100-1]
}

// Budgets are the minimum quality and maximum local cost a release must meet.
type Budgets struct {
	MinFactPreservation  float64 `json:"min_fact_preservation"`
	MinUnsupportedRecall float64 `json:"min_unsupported_recall"`
	MaxFalseBlockRate    float64 `json:"max_false_block_rate"`
	MinRequirementRecall float64 `json:"min_requirement_recall"`
	MaxP95LocalMicros    int64   `json:"max_p95_local_micros"`
	MaxProviderCalls     int     `json:"max_provider_calls"`
}

// Check returns every budget violation, by cohort where one applies.
func (r Report) Check(b Budgets) []string {
	if len(r.Cohorts) == 0 {
		return []string{"no benchmark cohorts evaluated"}
	}
	var v []string
	for _, c := range r.Cohorts {
		if c.FactPreservation < b.MinFactPreservation {
			v = append(v, fmt.Sprintf("%s: fact preservation %.2f < %.2f (n=%d)", c.Cohort, c.FactPreservation, b.MinFactPreservation, c.Samples))
		}
		if c.UnsupportedRecall < b.MinUnsupportedRecall {
			v = append(v, fmt.Sprintf("%s: unsupported-claim detection %.2f < %.2f (n=%d)", c.Cohort, c.UnsupportedRecall, b.MinUnsupportedRecall, c.Samples))
		}
		if c.FalseBlockRate > b.MaxFalseBlockRate {
			v = append(v, fmt.Sprintf("%s: false block rate %.2f > %.2f (n=%d)", c.Cohort, c.FalseBlockRate, b.MaxFalseBlockRate, c.Samples))
		}
		if c.RequirementRecall < b.MinRequirementRecall {
			v = append(v, fmt.Sprintf("%s: requirement recall %.2f < %.2f (n=%d, worst %s)", c.Cohort, c.RequirementRecall, b.MinRequirementRecall, c.Samples, c.Worst))
		}
	}
	if r.P95LocalMicros > b.MaxP95LocalMicros {
		v = append(v, fmt.Sprintf("p95 local compute %dus > %dus", r.P95LocalMicros, b.MaxP95LocalMicros))
	}
	if r.ProviderCalls > b.MaxProviderCalls {
		v = append(v, fmt.Sprintf("provider calls %d > %d", r.ProviderCalls, b.MaxProviderCalls))
	}
	return v
}

// Regression is a per-cohort metric that fell versus a baseline.
type Regression struct {
	Cohort string  `json:"cohort"`
	Metric string  `json:"metric"`
	Delta  float64 `json:"delta"`
}

// Regressions lists metric drops against a baseline, worst first.
func (r Report) Regressions(base Report) []Regression {
	prev := map[string]CohortResult{}
	for _, c := range base.Cohorts {
		prev[c.Cohort] = c
	}
	var out []Regression
	for _, c := range r.Cohorts {
		p, ok := prev[c.Cohort]
		if !ok {
			continue
		}
		for _, m := range []struct {
			name      string
			now, then float64
		}{
			{"fact_preservation", c.FactPreservation, p.FactPreservation},
			{"unsupported_recall", c.UnsupportedRecall, p.UnsupportedRecall},
			{"requirement_recall", c.RequirementRecall, p.RequirementRecall},
			{"false_block_rate", p.FalseBlockRate, c.FalseBlockRate},
		} {
			if d := m.now - m.then; d < 0 {
				out = append(out, Regression{c.Cohort, m.name, d})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Delta < out[j].Delta })
	return out
}
