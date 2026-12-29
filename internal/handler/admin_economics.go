package handler

import (
	"math"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
)

type economicsOverview struct {
	PeriodStart        string  `json:"period_start"`
	RawCostUSDMicro    int64   `json:"raw_cost_usd_micro"`
	LoadedCostUSDMicro int64   `json:"loaded_cost_usd_micro"`
	CreditsBurned      int64   `json:"credits_burned"`
	Calls              int64   `json:"calls"`
	SuccessCalls       int64   `json:"success_calls"`
	AvgRawCostPerCall  float64 `json:"avg_raw_cost_per_call_usd"`

	// Extended fields (PR4): sub-objects for clean PR5 contract + unified totals.
	AI                      *aiEconomics       `json:"ai,omitempty"`
	Resource                *resourceEconomics `json:"resource,omitempty"`
	TotalCreditsBurned      int64              `json:"total_credits_burned"`
	TotalRawCostUSDMicro    int64              `json:"total_raw_cost_usd_micro"`
	TotalLoadedCostUSDMicro int64              `json:"total_loaded_cost_usd_micro"`
	UnitEconomics           *unitEconomics     `json:"unit_economics,omitempty"`
}

type aiEconomics struct {
	CreditsBurned      int64           `json:"credits_burned"`
	RawCostUSDMicro    int64           `json:"raw_cost_usd_micro"`
	LoadedCostUSDMicro int64           `json:"loaded_cost_usd_micro"`
	PricingCoverage    pricingCoverage `json:"pricing_coverage"`
}

type pricingCoverage struct {
	PricedCalls              int64 `json:"priced_calls"`
	EstimatedCalls           int64 `json:"estimated_calls"`
	UnpricedCalls            int64 `json:"unpriced_calls"`
	PricedRawCostUSDMicro    int64 `json:"priced_raw_cost_usd_micro"`
	EstimatedRawCostUSDMicro int64 `json:"estimated_raw_cost_usd_micro"`
}

type resourceEconomics struct {
	CreditsBurned            int64                `json:"credits_burned"`
	RawCostUSDMicro          int64                `json:"raw_cost_usd_micro"`
	LoadedCostUSDMicro       int64                `json:"loaded_cost_usd_micro"`
	BrowserRawCostUSDMicro   int64                `json:"browser_raw_cost_usd_micro"`
	RenderRawCostUSDMicro    int64                `json:"render_raw_cost_usd_micro"`
	BrowserDurationMS        int64                `json:"browser_duration_ms"`
	BrowserEvents            int64                `json:"browser_events"`
	RenderEvents             int64                `json:"render_events"`
	ServerUnpricedMS         int64                `json:"server_unpriced_ms"`
	ServerWorkEvents         int64                `json:"server_work_events"`
	ServerWorkDurationMS     int64                `json:"server_work_duration_ms"`
	ServerWorkUnpricedEvents int64                `json:"server_work_unpriced_events"`
	ServerWorkCategories     []serverWorkCategory `json:"server_work_categories"`
	// Present only when an admin supplies a measured infrastructure rate for a
	// what-if estimate. It is never stored, billed or added to the totals.
	ServerWorkScenarioUSDPerHour *float64 `json:"server_work_scenario_usd_per_hour,omitempty"`
	ServerWorkScenarioCostMicro  *int64   `json:"server_work_scenario_cost_usd_micro,omitempty"`
}

type serverWorkCategory struct {
	Category       string `json:"category"`
	Events         int64  `json:"events"`
	DurationMS     int64  `json:"duration_ms"`
	UnpricedEvents int64  `json:"unpriced_events"`
}

type unitEconomics struct {
	FailedAttributedEvents        int64   `json:"failed_attributed_events"`
	FailedAttributedCostMicro     int64   `json:"failed_attributed_cost_usd_micro"`
	AttributedCacheReads          int64   `json:"attributed_cache_read_events"`
	EstimatedAttributedCostMicro  int64   `json:"estimated_attributed_cost_usd_micro"`
	AttributedApplications        int64   `json:"attributed_applications"`
	AttributedRawCostUSDMicro     int64   `json:"attributed_raw_cost_usd_micro"`
	UnpricedAttributedEvents      int64   `json:"unpriced_attributed_events"`
	RawCostPerApplicationUSD      float64 `json:"raw_cost_per_application_usd"`
	SuccessfulDocuments           int64   `json:"successful_documents"`
	PricedDocuments               int64   `json:"priced_documents"`
	UnpricedDocuments             int64   `json:"unpriced_documents"`
	DocumentRenderRawCostUSDMicro int64   `json:"document_render_raw_cost_usd_micro"`
	RawCostPerDocumentUSD         float64 `json:"raw_cost_per_document_usd"`
}

type economicsTaskRow struct {
	Task               string   `json:"task"`
	Calls              int64    `json:"calls"`
	RawCostUSDMicro    int64    `json:"raw_cost_usd_micro"`
	LoadedCostUSDMicro int64    `json:"loaded_cost_usd_micro"`
	CreditsBurned      int64    `json:"credits_burned"`
	AvgLatencyMS       float64  `json:"avg_latency_ms"`
	ErrorRate          *float64 `json:"error_rate,omitempty"`
	ErrorRateAvailable bool     `json:"error_rate_available"`
}

// GET /api/admin/economics/overview?period=30d|7d|today|all
func (h *AdminHandlers) EconomicsOverview(w http.ResponseWriter, r *http.Request) {
	period := adminPeriod(r)
	since, allTime := adminSince(period)
	var out economicsOverview
	out.PeriodStart = since.Format(time.RFC3339)
	if allTime {
		out.PeriodStart = "all"
	}
	var coverage pricingCoverage
	err := h.svc.DB.QueryRowContext(r.Context(), `
		SELECT
			COALESCE(SUM(raw_cost_usd_micro),0),
			COALESCE(SUM(loaded_cost_usd_micro),0),
			COALESCE(SUM(credits_burned),0),
			COUNT(*),
			COALESCE(SUM(CASE WHEN success=1 THEN 1 ELSE 0 END),0),
			COALESCE(SUM(CASE WHEN pricing_status='priced' THEN 1 ELSE 0 END),0),
			COALESCE(SUM(CASE WHEN pricing_status='estimated' THEN 1 ELSE 0 END),0),
			COALESCE(SUM(CASE WHEN pricing_status='unpriced' THEN 1 ELSE 0 END),0),
			COALESCE(SUM(CASE WHEN pricing_status='priced' THEN raw_cost_usd_micro ELSE 0 END),0),
			COALESCE(SUM(CASE WHEN pricing_status='estimated' THEN raw_cost_usd_micro ELSE 0 END),0)
		FROM llm_usage_events WHERE `+economicsTimeWhere(allTime), economicsTimeArg(since, allTime)...).Scan(
		&out.RawCostUSDMicro, &out.LoadedCostUSDMicro, &out.CreditsBurned, &out.Calls, &out.SuccessCalls,
		&coverage.PricedCalls, &coverage.EstimatedCalls, &coverage.UnpricedCalls,
		&coverage.PricedRawCostUSDMicro, &coverage.EstimatedRawCostUSDMicro,
	)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": "query failed"})
		return
	}
	if out.Calls > 0 {
		out.AvgRawCostPerCall = float64(out.RawCostUSDMicro) / float64(out.Calls) / 1_000_000
	}
	out.AI = &aiEconomics{
		CreditsBurned:      out.CreditsBurned,
		RawCostUSDMicro:    out.RawCostUSDMicro,
		LoadedCostUSDMicro: out.LoadedCostUSDMicro,
		PricingCoverage:    coverage,
	}

	// Resource sub-object: aggregate browser_automation + document_render.
	resRows, err := h.svc.DB.QueryContext(r.Context(), `
		SELECT resource_type, COALESCE(work_category,''),
			COUNT(*),
			COALESCE(SUM(credits_burned),0),
			COALESCE(SUM(raw_cost_usd_micro),0),
			COALESCE(SUM(loaded_cost_usd_micro),0),
			COALESCE(SUM(duration_ms),0),
 COALESCE(SUM(CASE WHEN pricing_status='unpriced' AND unit='server_wall_ms' THEN duration_ms ELSE 0 END),0),
			COALESCE(SUM(CASE WHEN pricing_status='unpriced' THEN 1 ELSE 0 END),0)
		FROM resource_usage_events
		WHERE `+economicsTimeWhere(allTime)+`
		GROUP BY resource_type, work_category`,
		resourceTimeArg(since, allTime)...,
	)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": "query failed"})
		return
	}
	defer func() { _ = resRows.Close() }()
	res := &resourceEconomics{}
	res.ServerWorkCategories = make([]serverWorkCategory, 0)
	for resRows.Next() {
		var rt string
		var workCategory string
		var events, credits, raw, loaded, durationMS, unpricedMS, unpriced int64
		if err := resRows.Scan(&rt, &workCategory, &events, &credits, &raw, &loaded, &durationMS, &unpricedMS, &unpriced); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"message": "resource aggregation failed"})
			return
		}
		res.CreditsBurned += credits
		res.RawCostUSDMicro += raw
		res.LoadedCostUSDMicro += loaded
		switch rt {
		case "browser_automation":
			res.BrowserEvents += events
			res.BrowserDurationMS += durationMS
			res.BrowserRawCostUSDMicro += raw
		case "document_render":
			res.RenderEvents += events
			res.RenderRawCostUSDMicro += raw
		case "server_compute":
			res.ServerWorkEvents += events
			res.ServerWorkDurationMS += durationMS
			res.ServerWorkUnpricedEvents += unpriced
			res.ServerUnpricedMS += unpricedMS
			res.ServerWorkCategories = append(res.ServerWorkCategories, serverWorkCategory{
				Category: workCategory, Events: events, DurationMS: durationMS, UnpricedEvents: unpriced,
			})
		}
	}
	if err := resRows.Err(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": "query failed"})
		return
	}
	if rate, ok := serverScenarioRate(r); ok {
		cost, valid := scenarioCost(res.ServerUnpricedMS, rate)
		if !valid {
			writeJSON(w, http.StatusBadRequest, map[string]string{"message": "server estimate out of range"})
			return
		}
		res.ServerWorkScenarioUSDPerHour = &rate
		res.ServerWorkScenarioCostMicro = &cost
	}
	out.Resource = res
	out.TotalCreditsBurned = out.CreditsBurned + res.CreditsBurned
	out.TotalRawCostUSDMicro = out.RawCostUSDMicro + res.RawCostUSDMicro
	out.TotalLoadedCostUSDMicro = out.LoadedCostUSDMicro + res.LoadedCostUSDMicro
	out.UnitEconomics, err = h.economicsUnitMetrics(r, since, allTime)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": "unit economics query failed"})
		return
	}

	writeJSON(w, http.StatusOK, out)
}

// Round once after aggregating only unpriced server wall time.
func scenarioCost(ms int64, rate float64) (int64, bool) {
	estimate := math.Round(float64(ms) * rate / 3.6)
	if estimate < 0 || estimate >= math.MaxInt64 {
		return 0, false
	}
	return int64(estimate), true
}

// serverScenarioRate reads an optional admin-supplied USD-per-hour rate. Invalid,
// negative or non-finite values are ignored, so no rate is ever assumed.
func serverScenarioRate(r *http.Request) (float64, bool) {
	raw := r.URL.Query().Get("server_usd_per_hour")
	if raw == "" {
		return 0, false
	}
	rate, err := strconv.ParseFloat(raw, 64)
	if err != nil || rate < 0 || math.IsNaN(rate) || math.IsInf(rate, 0) {
		return 0, false
	}
	return rate, true
}

func (h *AdminHandlers) economicsUnitMetrics(r *http.Request, since time.Time, allTime bool) (*unitEconomics, error) {
	timeWhere := economicsTimeWhere(allTime)
	llmArgs := economicsTimeArg(since, allTime)
	resourceArgs := resourceTimeArg(since, allTime)
	var out unitEconomics
	err := h.svc.DB.QueryRowContext(r.Context(), `
		SELECT COUNT(*), COALESCE(SUM(failed),0), COALESCE(SUM(failed_cost),0),
			COALESCE(SUM(cache_reads),0), COALESCE(SUM(estimated_cost),0),
			COALESCE(SUM(known_cost),0), COALESCE(SUM(unpriced),0)
		FROM (
		SELECT user_id, application_id,
			count(*) FILTER (WHERE success=0) AS failed,
			sum(raw_cost_usd_micro) FILTER (WHERE success=0 AND pricing_status IN ('priced','estimated')) AS failed_cost,
			sum(cache_read) AS cache_reads,
			sum(raw_cost_usd_micro) FILTER (WHERE pricing_status='estimated') AS estimated_cost,
			COALESCE(SUM(CASE WHEN pricing_status IN ('priced','estimated') THEN raw_cost_usd_micro ELSE 0 END),0) AS known_cost,
			COALESCE(SUM(CASE WHEN pricing_status='unpriced' THEN 1 ELSE 0 END),0) AS unpriced
		FROM (
			SELECT user_id, application_id, success, cache_read_tokens>0 AS cache_read, raw_cost_usd_micro, pricing_status FROM llm_usage_events
			WHERE `+timeWhere+` AND COALESCE(application_id,'') != ''
			UNION ALL
			SELECT user_id, application_id, success, 0, raw_cost_usd_micro, pricing_status FROM resource_usage_events
			WHERE `+timeWhere+` AND COALESCE(application_id,'') != ''
		) GROUP BY user_id, application_id)`,
		append(llmArgs, resourceArgs...)...,
	).Scan(&out.AttributedApplications, &out.FailedAttributedEvents, &out.FailedAttributedCostMicro, &out.AttributedCacheReads, &out.EstimatedAttributedCostMicro, &out.AttributedRawCostUSDMicro, &out.UnpricedAttributedEvents)
	if err != nil {
		return nil, err
	}
	if out.AttributedApplications > 0 {
		out.RawCostPerApplicationUSD = float64(out.AttributedRawCostUSDMicro) / float64(out.AttributedApplications) / 1_000_000
	}
	err = h.svc.DB.QueryRowContext(r.Context(), `
		SELECT COALESCE(SUM(CASE WHEN success=1 THEN 1 ELSE 0 END),0),
			COALESCE(SUM(CASE WHEN success=1 AND pricing_status='priced' THEN 1 ELSE 0 END),0),
			COALESCE(SUM(CASE WHEN success=1 AND pricing_status='unpriced' THEN 1 ELSE 0 END),0),
			COALESCE(SUM(CASE WHEN success=1 AND pricing_status='priced' THEN raw_cost_usd_micro ELSE 0 END),0)
		FROM resource_usage_events
		WHERE `+timeWhere+` AND resource_type='document_render'`,
		resourceArgs...,
	).Scan(&out.SuccessfulDocuments, &out.PricedDocuments, &out.UnpricedDocuments, &out.DocumentRenderRawCostUSDMicro)
	if err != nil {
		return nil, err
	}
	if out.PricedDocuments > 0 {
		out.RawCostPerDocumentUSD = float64(out.DocumentRenderRawCostUSDMicro) / float64(out.PricedDocuments) / 1_000_000
	}
	return &out, nil
}

// GET /api/admin/economics/tasks?period=30d
func (h *AdminHandlers) EconomicsTasks(w http.ResponseWriter, r *http.Request) {
	period := adminPeriod(r)
	since, allTime := adminSince(period)
	rows, err := h.svc.DB.QueryContext(r.Context(), `
	 SELECT task, COUNT(*),
	  COALESCE(SUM(raw_cost_usd_micro),0),
	  COALESCE(SUM(loaded_cost_usd_micro),0),
	  COALESCE(SUM(credits_burned),0),
	  COALESCE(AVG(latency_ms),0),
	  COALESCE(SUM(CASE WHEN success=0 THEN 1 ELSE 0 END),0)
	 FROM llm_usage_events WHERE `+economicsTimeWhere(allTime)+`
	 GROUP BY task ORDER BY SUM(raw_cost_usd_micro) DESC`, economicsTimeArg(since, allTime)...)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": "query failed"})
		return
	}
	defer func() { _ = rows.Close() }()
	var failureTracking bool
	_ = h.svc.DB.QueryRowContext(r.Context(), `SELECT EXISTS(SELECT 1 FROM llm_usage_events WHERE success=0 LIMIT 1)`).Scan(&failureTracking)
	var list []economicsTaskRow
	for rows.Next() {
		var row economicsTaskRow
		var fails int64
		if err := rows.Scan(&row.Task, &row.Calls, &row.RawCostUSDMicro, &row.LoadedCostUSDMicro, &row.CreditsBurned, &row.AvgLatencyMS, &fails); err != nil {
			continue
		}
		row.ErrorRateAvailable = failureTracking
		if failureTracking && row.Calls > 0 {
			rate := float64(fails) / float64(row.Calls)
			row.ErrorRate = &rate
		}
		list = append(list, row)
	}
	writeJSON(w, http.StatusOK, map[string]any{"tasks": list, "failure_tracking_enabled": failureTracking})
}

// GET /api/admin/economics/application/{job_id} reports AI and resource costs linked to a job.
func (h *AdminHandlers) EconomicsApplication(w http.ResponseWriter, r *http.Request) {
	jobID := chi.URLParam(r, "job_id")
	if jobID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "job_id required"})
		return
	}
	query, parseErr := url.ParseQuery(r.URL.RawQuery)
	if parseErr != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "invalid application filter"})
		return
	}
	owner, app := query.Get("user_id"), query.Get("application_id")
	if (query.Has("user_id") || query.Has("application_id")) && (owner == "" || app == "" || len(query["user_id"]) != 1 || len(query["application_id"]) != 1) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "supply one user_id and application_id together"})
		return
	}
	// Derive totals and stage rows from one statement so concurrent inserts
	// cannot make the returned stage costs disagree with the overall total.
	rows, err := h.svc.DB.QueryContext(r.Context(), `
		SELECT kind,stage,COUNT(*),SUM(raw),SUM(loaded),SUM(credits),
		       SUM(success=0),SUM(cached),SUM(unpriced),SUM(wall),SUM(pricing_status IS NOT 'priced')
		FROM (
		    SELECT 'ai' kind,task stage,raw_cost_usd_micro raw,loaded_cost_usd_micro loaded,
		           credits_burned credits,success,cache_read_tokens>0 cached,0 unpriced,0 wall,pricing_status
		    FROM llm_usage_events WHERE job_id=? AND (?='' OR (user_id=? AND application_id=?))
		    UNION ALL
		    SELECT 'resource',COALESCE(NULLIF(work_category,''),resource_type),
		           raw_cost_usd_micro,loaded_cost_usd_micro,credits_burned,success,0,
		           resource_type='server_compute' AND pricing_status='unpriced' AND unit='server_wall_ms',
		           CASE WHEN resource_type='server_compute' AND pricing_status='unpriced' AND unit='server_wall_ms' THEN duration_ms ELSE 0 END,pricing_status
		    FROM resource_usage_events WHERE job_id=? AND (?='' OR (user_id=? AND application_id=?))
		) GROUP BY kind,stage ORDER BY kind,stage`, jobID, owner, owner, app, jobID, owner, owner, app)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": "economics query failed"})
		return
	}
	defer func() { _ = rows.Close() }()
	type stageCost struct {
		Kind       string `json:"kind"`
		Stage      string `json:"stage"`
		Events     int64  `json:"events"`
		Raw        int64  `json:"raw_cost_usd_micro"`
		Loaded     int64  `json:"loaded_cost_usd_micro"`
		Credits    int64  `json:"credits_burned"`
		Failures   int64  `json:"failures"`
		CacheReads int64  `json:"cache_reads"`
		Unpriced   int64  `json:"server_unpriced_events"`
		Wall       int64  `json:"server_unpriced_ms"`
		Incomplete int64  `json:"incompletely_priced_events"`
	}
	stages := []stageCost{}
	var raw, loaded, credits, calls, incomplete int64
	var resourceRaw, resourceLoaded, resourceCredits, resourceEvents, serverUnpricedEvents, serverUnpricedMS int64
	for rows.Next() {
		var s stageCost
		if err := rows.Scan(&s.Kind, &s.Stage, &s.Events, &s.Raw, &s.Loaded, &s.Credits, &s.Failures, &s.CacheReads, &s.Unpriced, &s.Wall, &s.Incomplete); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"message": "invalid economics row"})
			return
		}
		stages = append(stages, s)
		incomplete += s.Incomplete
		if s.Kind == "ai" {
			raw += s.Raw
			loaded += s.Loaded
			credits += s.Credits
			calls += s.Events
		} else {
			resourceRaw += s.Raw
			resourceLoaded += s.Loaded
			resourceCredits += s.Credits
			resourceEvents += s.Events
			serverUnpricedEvents += s.Unpriced
			serverUnpricedMS += s.Wall
		}
	}
	if rows.Err() != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": "incomplete economics report"})
		return
	}

	report := map[string]any{
		"job_id": jobID, "calls": calls, "stages": stages,
		"incompletely_priced_events": incomplete,
		"pricing_complete":           calls+resourceEvents > 0 && incomplete == 0,
		"raw_cost_usd_micro":         raw, "loaded_cost_usd_micro": loaded, "credits_burned": credits,
		"resource_events":             resourceEvents,
		"resource_raw_cost_usd_micro": resourceRaw, "resource_loaded_cost_usd_micro": resourceLoaded,
		"resource_credits_burned": resourceCredits,
		"server_unpriced_events":  serverUnpricedEvents, "server_unpriced_ms": serverUnpricedMS,
		"total_raw_cost_usd_micro":    raw + resourceRaw,
		"total_loaded_cost_usd_micro": loaded + resourceLoaded,
		"total_credits_burned":        credits + resourceCredits,
	}
	if rate, ok := serverScenarioRate(r); ok {
		cost, valid := scenarioCost(serverUnpricedMS, rate)
		if !valid {
			writeJSON(w, http.StatusBadRequest, map[string]string{"message": "server estimate out of range"})
			return
		}
		report["server_work_scenario_usd_per_hour"] = rate
		report["server_work_scenario_cost_usd_micro"] = cost
	}
	writeJSON(w, http.StatusOK, report)
}

func economicsTimeWhere(allTime bool) string {
	if allTime {
		return "1=1"
	}
	return "created_at >= ?"
}

func economicsTimeArg(since time.Time, allTime bool) []any {
	if allTime {
		return nil
	}
	return []any{since}
}

// resourceTimeArg returns the time bound for resource_usage_events queries.
// resource_usage_events.created_at is stored as RFC3339 via strftime(), so the
// bound must be a string, not time.Time, to guarantee format-compatible comparison.
func resourceTimeArg(since time.Time, allTime bool) []any {
	if allTime {
		return nil
	}
	return []any{since.UTC().Format(time.RFC3339)}
}

// GET /api/admin/economics/models?period=30d
func (h *AdminHandlers) EconomicsModels(w http.ResponseWriter, r *http.Request) {
	period := adminPeriod(r)
	since, allTime := adminSince(period)
	rows, err := h.svc.DB.QueryContext(r.Context(), `
		SELECT requested_model, actual_model, COUNT(*),
			COALESCE(SUM(input_tokens),0), COALESCE(SUM(output_tokens),0),
			COALESCE(SUM(raw_cost_usd_micro),0), COALESCE(SUM(loaded_cost_usd_micro),0),
			COALESCE(AVG(latency_ms),0), COALESCE(SUM(CASE WHEN success=0 THEN 1 ELSE 0 END),0)
		FROM llm_usage_events WHERE `+economicsTimeWhere(allTime)+`
		GROUP BY requested_model, actual_model ORDER BY COUNT(*) DESC`, economicsTimeArg(since, allTime)...)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": "query failed"})
		return
	}
	defer func() { _ = rows.Close() }()
	var list []map[string]any
	for rows.Next() {
		var req, act string
		var calls, inTok, outTok, raw, loaded, fails int64
		var avgLat float64
		if rows.Scan(&req, &act, &calls, &inTok, &outTok, &raw, &loaded, &avgLat, &fails) != nil {
			continue
		}
		avgCost := 0.0
		if calls > 0 {
			avgCost = float64(raw) / float64(calls) / 1_000_000
		}
		list = append(list, map[string]any{
			"requested_model": req, "actual_model": act, "calls": calls,
			"input_tokens": inTok, "output_tokens": outTok,
			"raw_cost_usd_micro": raw, "loaded_cost_usd_micro": loaded,
			"avg_cost_per_call_usd": avgCost, "avg_latency_ms": avgLat, "failures": fails,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"models": list, "period": period})
}

// GET /api/admin/economics/users?period=30d
func (h *AdminHandlers) EconomicsUsers(w http.ResponseWriter, r *http.Request) {
	period := adminPeriod(r)
	since, allTime := adminSince(period)
	rows, err := h.svc.DB.QueryContext(r.Context(), `
		SELECT user_id, COUNT(*),
			COALESCE(SUM(raw_cost_usd_micro),0), COALESCE(SUM(loaded_cost_usd_micro),0),
			COALESCE(SUM(credits_burned),0)
		FROM llm_usage_events WHERE `+economicsTimeWhere(allTime)+`
		GROUP BY user_id ORDER BY SUM(credits_burned) DESC LIMIT 100`, economicsTimeArg(since, allTime)...)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": "query failed"})
		return
	}
	defer func() { _ = rows.Close() }()
	var list []map[string]any
	for rows.Next() {
		var uid string
		var calls, raw, loaded, credits int64
		if rows.Scan(&uid, &calls, &raw, &loaded, &credits) != nil {
			continue
		}
		list = append(list, map[string]any{
			"user_id": uid, "calls": calls, "raw_cost_usd_micro": raw,
			"loaded_cost_usd_micro": loaded, "credits_burned": credits,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": list, "period": period})
}
