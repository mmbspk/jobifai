package handler

import (
	"net/http"
	"time"

	"github.com/rs/zerolog/log"
	"github.com/user/jobifai/internal/knowledge"
)

// AnswerMetrics summarizes how application questions were answered.
type AnswerMetrics struct {
	Training     *knowledge.TrainingCounts `json:"training,omitempty"`
	Period       string                    `json:"period"`
	Fields       AnswerFieldMetrics        `json:"fields"`
	Reasons      []AnswerReasonCount       `json:"reasons"`
	Applications AnswerApplicationMetric   `json:"applications"`
	Catalog      AnswerCatalogMetrics      `json:"catalog"`
}

type AnswerFieldMetrics struct {
	Total     int            `json:"total"`
	ByOutcome map[string]int `json:"by_outcome"`
	// FreeShare is the share of answered fields that needed no model call.
	FreeShare *float64 `json:"free_share,omitempty"`
	// FactShare is the share of answered fields served from facts and the catalog.
	FactShare *float64 `json:"fact_share,omitempty"`
}

type AnswerReasonCount struct {
	Outcome string `json:"outcome"`
	Reason  string `json:"reason"`
	Count   int    `json:"count"`
}

type AnswerApplicationMetric struct {
	Attempts            int            `json:"attempts"`
	Submitted           int            `json:"submitted"`
	ByReason            map[string]int `json:"by_reason"`
	ModelCalls          int            `json:"model_calls"`
	Credits             int64          `json:"credits"`
	CallsPerAttempt     *float64       `json:"calls_per_attempt,omitempty"`
	CreditsPerAttempt   *float64       `json:"credits_per_attempt,omitempty"`
	CreditsPerSubmitted *float64       `json:"credits_per_submitted,omitempty"`
}

type AnswerCatalogMetrics struct {
	ByState   map[string]int `json:"by_state"`
	Sightings int            `json:"sightings"`
	Sampled   int            `json:"sampled"`
	Rejected  int            `json:"rejected"`
}

func ratio(n, d float64) *float64 {
	if d <= 0 {
		return nil
	}
	v := n / d
	return &v
}

// GET /api/admin/answer-metrics?period=7d|30d|today|all
//
// Counts each field once per application attempt (its final outcome). Model
// calls and credits come from the usage ledger for the same attempts.
func (h *AdminHandlers) AnswerMetrics(w http.ResponseWriter, r *http.Request) {
	period := adminPeriod(r)
	since, allTime := adminSince(period)
	bound := "1900-01-01 00:00:00"
	if !allTime {
		bound = since.UTC().Format(time.DateTime)
	}
	ctx := r.Context()
	out := AnswerMetrics{Period: period, Fields: AnswerFieldMetrics{ByOutcome: map[string]int{}}, Reasons: []AnswerReasonCount{}, Applications: AnswerApplicationMetric{ByReason: map[string]int{}}, Catalog: AnswerCatalogMetrics{ByState: map[string]int{}}}
	fail := func() {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": "Could not load answer metrics"})
	}

	rows, err := h.svc.DB.QueryContext(ctx, `SELECT outcome,reason,COUNT(*) FROM answer_outcomes WHERE datetime(updated_at)>=datetime(?) GROUP BY outcome,reason ORDER BY COUNT(*) DESC`, bound)
	if err != nil {
		fail()
		return
	}
	for rows.Next() {
		var c AnswerReasonCount
		if err := rows.Scan(&c.Outcome, &c.Reason, &c.Count); err != nil {
			_ = rows.Close()
			fail()
			return
		}
		out.Fields.Total += c.Count
		out.Fields.ByOutcome[c.Outcome] += c.Count
		if c.Reason != "" {
			out.Reasons = append(out.Reasons, c)
		}
	}
	if err := rows.Close(); err != nil {
		fail()
		return
	}
	free := out.Fields.ByOutcome["profile"] + out.Fields.ByOutcome["fact"] + out.Fields.ByOutcome["mapping"] + out.Fields.ByOutcome["document"]
	answered := free + out.Fields.ByOutcome["model"]
	out.Fields.FreeShare = ratio(float64(free), float64(answered))
	out.Fields.FactShare = ratio(float64(out.Fields.ByOutcome["fact"]), float64(answered))

	attempts := `SELECT id,outcome,reason_code FROM apply_attempts WHERE datetime(started_at)>=datetime(?)`
	rows, err = h.svc.DB.QueryContext(ctx, `SELECT outcome,reason_code,COUNT(*) FROM (`+attempts+`) GROUP BY outcome,reason_code`, bound)
	if err != nil {
		fail()
		return
	}
	for rows.Next() {
		var outcome, reason string
		var n int
		if err := rows.Scan(&outcome, &reason, &n); err != nil {
			_ = rows.Close()
			fail()
			return
		}
		out.Applications.Attempts += n
		if outcome == "submitted_confirmed" {
			out.Applications.Submitted += n
		}
		key := outcome
		if reason != "" {
			key = outcome + ":" + reason
		}
		out.Applications.ByReason[key] += n
	}
	if err := rows.Close(); err != nil {
		fail()
		return
	}
	if err := h.svc.DB.QueryRowContext(ctx, `SELECT COUNT(*),COALESCE(SUM(credits_burned),0) FROM llm_usage_events WHERE apply_attempt_id<>'' AND apply_attempt_id IN (SELECT id FROM (`+attempts+`))`, bound).Scan(&out.Applications.ModelCalls, &out.Applications.Credits); err != nil {
		fail()
		return
	}
	out.Applications.CallsPerAttempt = ratio(float64(out.Applications.ModelCalls), float64(out.Applications.Attempts))
	out.Applications.CreditsPerAttempt = ratio(float64(out.Applications.Credits), float64(out.Applications.Attempts))
	out.Applications.CreditsPerSubmitted = ratio(float64(out.Applications.Credits), float64(out.Applications.Submitted))

	rows, err = h.svc.DB.QueryContext(ctx, `SELECT state,COUNT(*) FROM question_meanings GROUP BY state`)
	if err != nil {
		fail()
		return
	}
	for rows.Next() {
		var state string
		var n int
		if err := rows.Scan(&state, &n); err != nil {
			_ = rows.Close()
			fail()
			return
		}
		out.Catalog.ByState[state] = n
	}
	if err := rows.Close(); err != nil {
		fail()
		return
	}
	if err := h.svc.DB.QueryRowContext(ctx, `SELECT COALESCE(SUM(seen_count),0) FROM question_meaning_sightings WHERE datetime(last_seen_at)>=datetime(?)`, bound).Scan(&out.Catalog.Sightings); err != nil {
		fail()
		return
	}
	if err := h.svc.DB.QueryRowContext(ctx, `SELECT COALESCE(SUM(kind='sampled'),0),COALESCE(SUM(kind='rejected'),0) FROM question_meaning_events WHERE datetime(created_at)>=datetime(?)`, bound).Scan(&out.Catalog.Sampled, &out.Catalog.Rejected); err != nil {
		fail()
		return
	}
	if counts, err := knowledge.CountTraining(ctx, h.svc.DB, bound); err == nil {
		out.Training = &counts
	} else {
		log.Warn().Err(err).Msg("answer metrics: training eligibility counts unavailable")
	}
	writeJSON(w, http.StatusOK, out)
}
