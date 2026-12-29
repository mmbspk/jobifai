package handler_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/handler"
)

// ─── helpers ─────────────────────────────────────────────────────────────────

func adminTokenAndRouter(t *testing.T) (http.Handler, string) {
	t.Helper()
	svc, db := newTestServices(t)
	router := handler.NewRouter(svc)
	tok := adminTokenFor(t, router, db, fmt.Sprintf("admin-res-%s@example.com", uuid.NewString()[:8]))
	return router, tok
}

// ─── ResourceUsageSummary tests ───────────────────────────────────────────────

// TestResourceUsageSummary_Empty verifies that empty resource_usage_events
// returns a zero-value summary without error.
func TestResourceUsageSummary_Empty(t *testing.T) {
	router, tok := adminTokenAndRouter(t)

	w := authGet(t, router, "/api/admin/resource-usage/summary?period=30d", tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	var resp map[string]any
	require.NoError(t, json.NewDecoder(w.Body).Decode(&resp))
	assert.EqualValues(t, 0, resp["total_credits_burned"])
	assert.EqualValues(t, 0, resp["total_raw_cost_usd_micro"])
	assert.EqualValues(t, 0, resp["total_loaded_cost_usd_micro"])
	assert.Nil(t, resp["browser_automation"])
	assert.Nil(t, resp["document_render"])
	assert.Nil(t, resp["server_compute"])
}

// TestResourceUsageSummary_KnownEvents inserts events and verifies the aggregate
// response includes correct per-type and total values.
func TestResourceUsageSummary_KnownEvents(t *testing.T) {
	svc, db := newTestServices(t)
	router := handler.NewRouter(svc)
	tok := adminTokenFor(t, router, db, "admin-res-known@example.com")
	userID := createTestUser(t, db)

	now := time.Now().UTC()
	// Browser: 2 events, 1 credit each, 30000ms each.
	seedResourceEvent(t, db, userID, "browser_automation", isoFmt(now.Add(-1*time.Hour)), 1, 30000, true)
	seedResourceEvent(t, db, userID, "browser_automation", isoFmt(now.Add(-2*time.Hour)), 1, 30000, true)
	// Render: 1 event, 2 credits.
	seedResourceEvent(t, db, userID, "document_render", isoFmt(now.Add(-3*time.Hour)), 2, 0, true)
	seedResourceEvent(t, db, userID, "server_compute", isoFmt(now.Add(-4*time.Hour)), 0, 1500, true)
	_, err := db.Exec(`UPDATE resource_usage_events
		SET raw_cost_usd_micro=0, loaded_cost_usd_micro=0, pricing_status='unpriced',
			work_category='profile_projection', unit='server_wall_ms'
		WHERE user_id=? AND resource_type='server_compute'`, userID)
	require.NoError(t, err)

	w := authGet(t, router, "/api/admin/resource-usage/summary?period=30d", tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	var resp map[string]any
	require.NoError(t, json.NewDecoder(w.Body).Decode(&resp))
	assert.EqualValues(t, 4, resp["total_credits_burned"])
	server := resp["server_compute"].(map[string]any)
	assert.EqualValues(t, 1, server["events"])
	assert.EqualValues(t, 1500, server["duration_ms"])
	assert.EqualValues(t, 1, server["unpriced_events"])

	ba := resp["browser_automation"].(map[string]any)
	assert.EqualValues(t, 2, ba["events"])
	assert.EqualValues(t, 2, ba["credits_burned"])
	assert.EqualValues(t, 60000, ba["duration_ms"])
	assert.InDelta(t, 1.0, ba["duration_minutes"].(float64), 0.01)

	dr := resp["document_render"].(map[string]any)
	assert.EqualValues(t, 1, dr["events"])
	assert.EqualValues(t, 2, dr["credits_burned"])
}

func TestResourceUsageEvents_ReportsUnpricedServerWork(t *testing.T) {
	svc, db := newTestServices(t)
	router := handler.NewRouter(svc)
	tok := adminTokenFor(t, router, db, "admin-res-server-work@example.com")
	userID := createTestUser(t, db)
	seedResourceEvent(t, db, userID, "server_compute", isoFmt(time.Now().UTC()), 0, 250, true)
	_, err := db.Exec(`UPDATE resource_usage_events
		SET raw_cost_usd_micro=0, loaded_cost_usd_micro=0, pricing_status='unpriced',
			work_category='profile_projection', unit='server_wall_ms'
		WHERE user_id=? AND resource_type='server_compute'`, userID)
	require.NoError(t, err)

	w := authGet(t, router, "/api/admin/resource-usage/events?period=30d&resource_type=server_compute", tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var resp struct {
		Events []map[string]any `json:"events"`
	}
	require.NoError(t, json.NewDecoder(w.Body).Decode(&resp))
	require.Len(t, resp.Events, 1)
	assert.Equal(t, "unpriced", resp.Events[0]["pricing_status"])
	assert.Equal(t, "profile_projection", resp.Events[0]["work_category"])
	assert.Equal(t, "server_wall_ms", resp.Events[0]["unit"])
}

// TestResourceUsageSummary_PeriodFilter verifies that events outside the
// requested period are excluded.
func TestResourceUsageSummary_PeriodFilter(t *testing.T) {
	svc, db := newTestServices(t)
	router := handler.NewRouter(svc)
	tok := adminTokenFor(t, router, db, "admin-res-period@example.com")
	userID := createTestUser(t, db)

	// Event inside 7d window.
	seedResourceEvent(t, db, userID, "browser_automation",
		isoFmt(time.Now().UTC().Add(-3*24*time.Hour)), 5, 30000, true)
	// Event 40 days ago — outside 30d, outside 7d.
	seedResourceEvent(t, db, userID, "browser_automation",
		isoFmt(time.Now().UTC().Add(-40*24*time.Hour)), 999, 30000, true)

	w := authGet(t, router, "/api/admin/resource-usage/summary?period=7d", tok)
	require.Equal(t, http.StatusOK, w.Code)
	var resp map[string]any
	require.NoError(t, json.NewDecoder(w.Body).Decode(&resp))
	assert.EqualValues(t, 5, resp["total_credits_burned"],
		"only in-period events must contribute to the summary")
}

// ─── ResourceUsageEvents tests ────────────────────────────────────────────────

// TestResourceUsageEvents_Empty verifies empty DB returns empty events list.
func TestResourceUsageEvents_Empty(t *testing.T) {
	router, tok := adminTokenAndRouter(t)

	w := authGet(t, router, "/api/admin/resource-usage/events?period=30d", tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	var resp map[string]any
	require.NoError(t, json.NewDecoder(w.Body).Decode(&resp))
	assert.EqualValues(t, 0, resp["total"])
	events := resp["events"].([]any)
	assert.Empty(t, events)
}

// TestResourceUsageEvents_DiagnosticFields verifies that success, error_code,
// application_id, automation_run_id, and job_id are returned in each event row.
func TestResourceUsageEvents_DiagnosticFields(t *testing.T) {
	svc, db := newTestServices(t)
	router := handler.NewRouter(svc)
	tok := adminTokenFor(t, router, db, "admin-res-diag@example.com")
	userID := createTestUser(t, db)

	evID := uuid.NewString()
	_, err := db.Exec(`
		INSERT INTO resource_usage_events
			(id, user_id, resource_type, quantity, unit, duration_ms,
			 raw_cost_usd_micro, loaded_cost_usd_micro, credits_burned,
			 success, error_code, automation_run_id, application_id, job_id, created_at)
		VALUES (?, ?, 'browser_automation', 1.0, 'increment', 30000,
			100, 150, 1, 0, 'quota_exceeded', 'run-abc', 'app-xyz', 'job-123', datetime('now'))`,
		evID, userID,
	)
	require.NoError(t, err)

	w := authGet(t, router, "/api/admin/resource-usage/events?period=30d", tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	var resp map[string]any
	require.NoError(t, json.NewDecoder(w.Body).Decode(&resp))
	events := resp["events"].([]any)
	require.Len(t, events, 1)

	ev := events[0].(map[string]any)
	assert.Equal(t, evID, ev["id"])
	assert.Equal(t, false, ev["success"])
	assert.Equal(t, "quota_exceeded", ev["error_code"])
	assert.Equal(t, "run-abc", ev["automation_run_id"])
	assert.Equal(t, "app-xyz", ev["application_id"])
	assert.Equal(t, "job-123", ev["job_id"])
}

// TestResourceUsageEvents_NoPrivateFields verifies that metadata_json,
// idempotency_key, and operation_id are NOT present in the event row.
func TestResourceUsageEvents_NoPrivateFields(t *testing.T) {
	svc, db := newTestServices(t)
	router := handler.NewRouter(svc)
	tok := adminTokenFor(t, router, db, "admin-res-noprivate@example.com")
	userID := createTestUser(t, db)

	seedResourceEvent(t, db, userID, "document_render", isoFmt(time.Now().UTC()), 1, 0, true)

	w := authGet(t, router, "/api/admin/resource-usage/events?period=30d", tok)
	require.Equal(t, http.StatusOK, w.Code)

	var resp map[string]any
	require.NoError(t, json.NewDecoder(w.Body).Decode(&resp))
	events := resp["events"].([]any)
	require.Len(t, events, 1)
	ev := events[0].(map[string]any)

	_, hasMetadata := ev["metadata_json"]
	_, hasIdempotency := ev["idempotency_key"]
	_, hasOperation := ev["operation_id"]
	assert.False(t, hasMetadata, "metadata_json must not be exposed")
	assert.False(t, hasIdempotency, "idempotency_key must not be exposed")
	assert.False(t, hasOperation, "operation_id must not be exposed")
}

// TestResourceUsageEvents_Pagination verifies total, limit, offset fields and
// that page contents match the expected subset.
func TestResourceUsageEvents_Pagination(t *testing.T) {
	svc, db := newTestServices(t)
	router := handler.NewRouter(svc)
	tok := adminTokenFor(t, router, db, "admin-res-page@example.com")
	userID := createTestUser(t, db)

	// Insert 5 events at different times so ORDER BY created_at DESC is deterministic.
	for i := 0; i < 5; i++ {
		seedResourceEvent(t, db, userID, "browser_automation",
			isoFmt(time.Now().UTC().Add(-time.Duration(i+1)*time.Hour)), 1, 30000, true)
	}

	// Page 1: limit=2, offset=0 → 2 events.
	w := authGet(t, router, "/api/admin/resource-usage/events?period=30d&limit=2&offset=0", tok)
	require.Equal(t, http.StatusOK, w.Code)
	var page1 map[string]any
	require.NoError(t, json.NewDecoder(w.Body).Decode(&page1))
	assert.EqualValues(t, 5, page1["total"])
	assert.EqualValues(t, 2, page1["limit"])
	assert.EqualValues(t, 0, page1["offset"])
	assert.Len(t, page1["events"].([]any), 2)

	// Page 3: limit=2, offset=4 → 1 remaining event.
	w2 := authGet(t, router, "/api/admin/resource-usage/events?period=30d&limit=2&offset=4", tok)
	require.Equal(t, http.StatusOK, w2.Code)
	var page3 map[string]any
	require.NoError(t, json.NewDecoder(w2.Body).Decode(&page3))
	assert.EqualValues(t, 5, page3["total"])
	assert.Len(t, page3["events"].([]any), 1)
}

// TestResourceUsageEvents_UserFilter verifies that the user_id query param
// restricts results to that user's events.
func TestResourceUsageEvents_UserFilter(t *testing.T) {
	svc, db := newTestServices(t)
	router := handler.NewRouter(svc)
	tok := adminTokenFor(t, router, db, "admin-res-ufilt@example.com")
	userA := createTestUser(t, db)
	userB := createTestUser(t, db)

	now := time.Now().UTC()
	seedResourceEvent(t, db, userA, "browser_automation", isoFmt(now.Add(-1*time.Hour)), 5, 30000, true)
	seedResourceEvent(t, db, userB, "document_render", isoFmt(now.Add(-2*time.Hour)), 3, 0, true)

	w := authGet(t, router, "/api/admin/resource-usage/events?period=30d&user_id="+userA, tok)
	require.Equal(t, http.StatusOK, w.Code)
	var resp map[string]any
	require.NoError(t, json.NewDecoder(w.Body).Decode(&resp))
	assert.EqualValues(t, 1, resp["total"], "filter must return only user A's events")
	events := resp["events"].([]any)
	require.Len(t, events, 1)
	assert.Equal(t, userA, events[0].(map[string]any)["user_id"])
}

// ─── EconomicsOverview unified totals test ────────────────────────────────────

// TestEconomicsOverview_UnifiedTotals verifies that the extended economics
// overview includes ai, resource sub-objects and total_* unified fields.
func TestEconomicsOverview_UnifiedTotals(t *testing.T) {
	svc, db := newTestServices(t)
	router := handler.NewRouter(svc)
	tok := adminTokenFor(t, router, db, "admin-eco-totals@example.com")
	userID := createTestUser(t, db)

	now := time.Now().UTC()
	// AI event: 10 credits.
	seedLLMEvent(t, db, userID, isoFmt(now.Add(-1*time.Hour)), 10, false)
	// Browser event: 3 credits.
	seedResourceEvent(t, db, userID, "browser_automation", isoFmt(now.Add(-2*time.Hour)), 3, 30000, true)
	// Render event: 2 credits.
	seedResourceEvent(t, db, userID, "document_render", isoFmt(now.Add(-3*time.Hour)), 2, 0, true)

	w := authGet(t, router, "/api/admin/economics/overview?period=30d", tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var resp map[string]any
	require.NoError(t, json.NewDecoder(w.Body).Decode(&resp))

	// Legacy fields still present.
	assert.NotNil(t, resp["credits_burned"], "legacy credits_burned must remain")
	assert.NotNil(t, resp["calls"], "legacy calls must remain")

	// ai sub-object.
	ai := resp["ai"].(map[string]any)
	assert.EqualValues(t, 10, ai["credits_burned"])

	// resource sub-object.
	res := resp["resource"].(map[string]any)
	assert.EqualValues(t, 5, res["credits_burned"]) // 3 + 2
	assert.EqualValues(t, 1, res["browser_events"])
	assert.EqualValues(t, 1, res["render_events"])
	assert.EqualValues(t, 30000, res["browser_duration_ms"])

	// Unified totals: ai (10) + resource (5) = 15.
	assert.EqualValues(t, 15, resp["total_credits_burned"])
}

func TestEconomicsOverview_MixedOwnerRetryAndCachedUsage(t *testing.T) {
	svc, db := newTestServices(t)
	router := handler.NewRouter(svc)
	tok := adminTokenFor(t, router, db, "admin-reconciliation@example.com")
	a, b := createTestUser(t, db), createTestUser(t, db)
	type overviewResult struct {
		Metrics         map[string]float64 `json:"unit_economics"`
		TotalRawCost    int64              `json:"total_raw_cost_usd_micro"`
		TotalLoadedCost int64              `json:"total_loaded_cost_usd_micro"`
		TotalCredits    int64              `json:"total_credits_burned"`
		Resource        map[string]any     `json:"resource"`
	}
	read := func() overviewResult {
		w := authGet(t, router, "/api/admin/economics/overview?period=30d", tok)
		require.Equal(t, http.StatusOK, w.Code)
		var result overviewResult
		require.NoError(t, json.NewDecoder(w.Body).Decode(&result))
		return result
	}
	require.Zero(t, read().Metrics["raw_cost_per_application_usd"])
	_, err := db.Exec(`INSERT INTO llm_usage_events
		(id,user_id,application_id,operation_id,attempt_id,task,provider,requested_model,actual_model,success,logical_op,cache_read_tokens,pricing_status,raw_cost_usd_micro,loaded_cost_usd_micro,credits_burned)
		VALUES ('failed',?,'same','op','attempt-primary','score','claude','m','m',0,0,0,'priced',15,0,0),
		('retry',?,'same','op','attempt-fallback','score','openai-compatible','m','fallback-model',1,1,8,'estimated',10,15,2),
		('other',?,'same','op-other','attempt-only','score','mock','m','m',1,1,0,'priced',5,8,1)`, a, a, b)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO resource_usage_events
		(id,user_id,application_id,resource_type,pricing_status,raw_cost_usd_micro,loaded_cost_usd_micro,credits_burned)
		VALUES ('render',?,'same','document_render','priced',11,17,3),
		('local',?,'same','server_compute','unpriced',0,0,0)`, a, b)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO resource_usage_events
		(id,user_id,application_id,operation_id,idempotency_key,resource_type,unit,duration_ms,success,error_code,pricing_status,work_category)
		VALUES ('cancelled',?,'same','cancelled-op','server-work:cancelled-op','server_compute','server_wall_ms',75,0,'processing_failed','unpriced','validation')`, a)
	require.NoError(t, err)
	got := read()
	for key, want := range map[string]float64{"attributed_applications": 2, "attributed_raw_cost_usd_micro": 41,
		"failed_attributed_events": 2, "failed_attributed_cost_usd_micro": 15, "attributed_cache_read_events": 1,
		"estimated_attributed_cost_usd_micro": 10, "unpriced_attributed_events": 2, "raw_cost_per_application_usd": 0.0000205} {
		require.InDelta(t, want, got.Metrics[key], 1e-12, key)
	}
	require.EqualValues(t, 41, got.TotalRawCost)
	require.EqualValues(t, 40, got.TotalLoadedCost)
	require.EqualValues(t, 6, got.TotalCredits)
	require.EqualValues(t, 2, got.Resource["server_work_unpriced_events"])
	require.EqualValues(t, 75, got.Resource["server_unpriced_ms"])
}

func TestEconomicsApplicationScopedStages(t *testing.T) {
	svc, db := newTestServices(t)
	router := handler.NewRouter(svc)
	tok := adminTokenFor(t, router, db, "admin-stage@example.com")
	a, b := createTestUser(t, db), createTestUser(t, db)
	_, err := db.Exec(`INSERT INTO llm_usage_events(id,user_id,job_id,application_id,task,provider,requested_model,actual_model,success,cache_read_tokens,raw_cost_usd_micro)
	VALUES ('a',?,'job','app','score','mock','m','m',0,0,3),('r',?,'job','app','score','mock','m','m',1,5,4),
	('b',?,'job','app','score','mock','m','m',1,0,55),('c',?,'job','other','score','mock','m','m',1,0,77)`, a, a, b, a)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO resource_usage_events(id,user_id,job_id,application_id,resource_type,raw_cost_usd_micro) VALUES ('d',?,'job','app','document_render',8),('e',?,'job','app','document_render',22)`, a, b)
	require.NoError(t, err)
	const path = "/api/admin/economics/application/job?"
	for _, q := range []string{"application_id=app", "user_id=" + a, "application_id=&user_id=", "user_id=" + a + "&application_id=app&application_id=other"} {
		require.Equal(t, 400, authGet(t, router, path+q, tok).Code)
	}
	w := authGet(t, router, path+"user_id="+a+"&application_id=app", tok)
	require.Equal(t, 200, w.Code, w.Body.String())
	var report struct {
		Total  int `json:"total_raw_cost_usd_micro"`
		Stages []struct {
			Events, Failures int
			Reads            int `json:"cache_reads"`
			Raw              int `json:"raw_cost_usd_micro"`
		} `json:"stages"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &report))
	require.Len(t, report.Stages, 2)
	require.Equal(t, 15, report.Total)
	require.Equal(t, report.Total, report.Stages[0].Raw+report.Stages[1].Raw)
	require.Equal(t, 2, report.Stages[0].Events)
	require.Equal(t, 1, report.Stages[0].Failures)
	require.Equal(t, 1, report.Stages[0].Reads)
	require.NotContains(t, w.Body.String(), a)
	_, err = db.Exec(`INSERT INTO resource_usage_events(id,user_id,job_id,application_id,resource_type,pricing_status,unit,duration_ms,credits_burned)
	VALUES ('s1',?,'job','app','server_compute','unpriced','server_wall_ms',1,0),
	('s2',?,'job','app','server_compute','unpriced','server_wall_ms',1,0),
	('s3',?,'job','app','server_compute','unpriced','server_wall_ms',9000,0),
	('s4',?,'job','app','browser_automation','priced','ms',30000,2)`, a, a, b, a)
	require.NoError(t, err)
	for _, tc := range []struct {
		app                    string
		estimate, raw, credits float64
	}{{"app", 1, 15, 2}, {"empty", 0, 0, 0}} {
		url := path + "user_id=" + a + "&application_id=" + tc.app
		read := func(suffix string) map[string]any {
			w := authGet(t, router, url+suffix, tok)
			require.Equal(t, 200, w.Code, w.Body.String())
			var v map[string]any
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &v))
			return v
		}
		base := read("")
		require.NotContains(t, base, "server_work_scenario_cost_usd_micro")
		scenario := read("&server_usd_per_hour=1")
		require.Equal(t, tc.estimate, scenario["server_work_scenario_cost_usd_micro"])
		require.Equal(t, false, scenario["pricing_complete"])
		if tc.app == "app" {
			require.GreaterOrEqual(t, scenario["incompletely_priced_events"].(float64), 2.0)
		} else {
			require.Equal(t, 0.0, scenario["incompletely_priced_events"])
		}
		require.Equal(t, tc.raw, scenario["total_raw_cost_usd_micro"])
		require.Equal(t, tc.credits, scenario["total_credits_burned"])
		require.Equal(t, base, read(""))
	}
}

func TestEconomicsApplication_IncludesResourceCosts(t *testing.T) {
	svc, db := newTestServices(t)
	router := handler.NewRouter(svc)
	tok := adminTokenFor(t, router, db, "admin-economics-application@example.com")
	userID := createTestUser(t, db)
	now := isoFmt(time.Now().UTC())

	seedLLMEvent(t, db, userID, now, 2, false)
	_, err := db.Exec(`UPDATE llm_usage_events
		SET job_id='job-cost-1', raw_cost_usd_micro=100, loaded_cost_usd_micro=150
		WHERE user_id=?`, userID)
	require.NoError(t, err)

	seedResourceEvent(t, db, userID, "browser_automation", now, 1, 100, true)
	_, err = db.Exec(`UPDATE resource_usage_events
		SET job_id='job-cost-1', raw_cost_usd_micro=40, loaded_cost_usd_micro=60,
			unit='increment', pricing_status='priced'
		WHERE user_id=? AND resource_type='browser_automation'`, userID)
	require.NoError(t, err)

	seedResourceEvent(t, db, userID, "document_render", now, 1, 1, true)
	_, err = db.Exec(`UPDATE resource_usage_events
		SET job_id='job-cost-1', raw_cost_usd_micro=25, loaded_cost_usd_micro=38,
			unit='render', pricing_status='priced'
		WHERE user_id=? AND resource_type='document_render'`, userID)
	require.NoError(t, err)

	seedResourceEvent(t, db, userID, "server_compute", now, 0, 125, false)
	_, err = db.Exec(`UPDATE resource_usage_events
		SET job_id='job-cost-1', raw_cost_usd_micro=0, loaded_cost_usd_micro=0,
			credits_burned=0, pricing_status='unpriced',
			work_category='document_readiness', unit='server_wall_ms'
		WHERE user_id=? AND resource_type='server_compute'`, userID)
	require.NoError(t, err)

	seedResourceEvent(t, db, userID, "browser_automation", now, 90, 999, true)
	_, err = db.Exec(`UPDATE resource_usage_events
		SET job_id='different-job', raw_cost_usd_micro=900, loaded_cost_usd_micro=1000
		WHERE user_id=? AND resource_type='browser_automation' AND duration_ms=999`, userID)
	require.NoError(t, err)

	w := authGet(t, router, "/api/admin/economics/application/job-cost-1", tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var resp struct {
		JobID                      string `json:"job_id"`
		Calls                      int64  `json:"calls"`
		RawCostUSDMicro            int64  `json:"raw_cost_usd_micro"`
		LoadedCostUSDMicro         int64  `json:"loaded_cost_usd_micro"`
		CreditsBurned              int64  `json:"credits_burned"`
		ResourceEvents             int64  `json:"resource_events"`
		ResourceRawCostUSDMicro    int64  `json:"resource_raw_cost_usd_micro"`
		ResourceLoadedCostUSDMicro int64  `json:"resource_loaded_cost_usd_micro"`
		ResourceCreditsBurned      int64  `json:"resource_credits_burned"`
		ServerUnpricedEvents       int64  `json:"server_unpriced_events"`
		ServerUnpricedMS           int64  `json:"server_unpriced_ms"`
		TotalRawCostUSDMicro       int64  `json:"total_raw_cost_usd_micro"`
		TotalLoadedCostUSDMicro    int64  `json:"total_loaded_cost_usd_micro"`
		TotalCreditsBurned         int64  `json:"total_credits_burned"`
	}
	require.NoError(t, json.NewDecoder(w.Body).Decode(&resp))
	assert.Equal(t, "job-cost-1", resp.JobID)
	assert.EqualValues(t, 1, resp.Calls)
	assert.EqualValues(t, 100, resp.RawCostUSDMicro)
	assert.EqualValues(t, 150, resp.LoadedCostUSDMicro)
	assert.EqualValues(t, 2, resp.CreditsBurned)
	assert.EqualValues(t, 3, resp.ResourceEvents)
	assert.EqualValues(t, 65, resp.ResourceRawCostUSDMicro)
	assert.EqualValues(t, 98, resp.ResourceLoadedCostUSDMicro)
	assert.EqualValues(t, 2, resp.ResourceCreditsBurned)
	assert.EqualValues(t, 1, resp.ServerUnpricedEvents)
	assert.EqualValues(t, 125, resp.ServerUnpricedMS)
	assert.EqualValues(t, 165, resp.TotalRawCostUSDMicro)
	assert.EqualValues(t, 248, resp.TotalLoadedCostUSDMicro)
	assert.EqualValues(t, 4, resp.TotalCreditsBurned)
}

func TestEconomicsOverview_PricingCoverage(t *testing.T) {
	svc, db := newTestServices(t)
	router := handler.NewRouter(svc)
	tok := adminTokenFor(t, router, db, "admin-eco-pricing@example.com")
	userID := createTestUser(t, db)

	seedLLMEvent(t, db, userID, isoFmt(time.Now().UTC()), 0, false)
	_, err := db.Exec(`UPDATE llm_usage_events SET pricing_status='priced' WHERE user_id=?`, userID)
	require.NoError(t, err)
	_, err = db.Exec(`
		INSERT INTO llm_usage_events
			(id, user_id, task, provider, requested_model, actual_model, pricing_status,
			 raw_cost_usd_micro, loaded_cost_usd_micro, credits_burned)
		VALUES ('estimated-event', ?, 'job_scoring', 'claude', 'unknown', 'unknown', 'estimated', 125, 0, 0),
		       ('unpriced-event', ?, 'job_scoring', 'ollama', 'local', 'local', 'unpriced', 0, 0, 0)`,
		userID, userID,
	)
	require.NoError(t, err)

	w := authGet(t, router, "/api/admin/economics/overview?period=30d", tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var resp struct {
		AI struct {
			PricingCoverage struct {
				PricedCalls              int64 `json:"priced_calls"`
				EstimatedCalls           int64 `json:"estimated_calls"`
				UnpricedCalls            int64 `json:"unpriced_calls"`
				PricedRawCostUSDMicro    int64 `json:"priced_raw_cost_usd_micro"`
				EstimatedRawCostUSDMicro int64 `json:"estimated_raw_cost_usd_micro"`
			} `json:"pricing_coverage"`
		} `json:"ai"`
	}
	require.NoError(t, json.NewDecoder(w.Body).Decode(&resp))
	assert.EqualValues(t, 1, resp.AI.PricingCoverage.PricedCalls)
	assert.EqualValues(t, 1, resp.AI.PricingCoverage.EstimatedCalls)
	assert.EqualValues(t, 1, resp.AI.PricingCoverage.UnpricedCalls)
	assert.EqualValues(t, 10, resp.AI.PricingCoverage.PricedRawCostUSDMicro)
	assert.EqualValues(t, 125, resp.AI.PricingCoverage.EstimatedRawCostUSDMicro)
}

func TestEconomicsOverview_UnitEconomicsAndUnpricedServerWork(t *testing.T) {
	svc, db := newTestServices(t)
	router := handler.NewRouter(svc)
	tok := adminTokenFor(t, router, db, "admin-eco-units@example.com")
	userID := createTestUser(t, db)
	now := time.Now().UTC()

	seedLLMEvent(t, db, userID, isoFmt(now.Add(-time.Hour)), 0, false)
	_, err := db.Exec(`UPDATE llm_usage_events
		SET application_id='app-1', raw_cost_usd_micro=1000, pricing_status='priced'
		WHERE user_id=?`, userID)
	require.NoError(t, err)
	seedResourceEvent(t, db, userID, "document_render", isoFmt(now.Add(-time.Hour)), 0, 0, true)
	_, err = db.Exec(`UPDATE resource_usage_events
		SET application_id='app-1', raw_cost_usd_micro=500, pricing_status='priced', unit='render'
		WHERE user_id=? AND resource_type='document_render'`, userID)
	require.NoError(t, err)
	seedResourceEvent(t, db, userID, "server_compute", isoFmt(now.Add(-time.Hour)), 0, 125, true)
	_, err = db.Exec(`UPDATE resource_usage_events
		SET raw_cost_usd_micro=0, loaded_cost_usd_micro=0, pricing_status='unpriced',
			work_category='profile_projection', unit='server_wall_ms'
		WHERE user_id=? AND resource_type='server_compute'`, userID)
	require.NoError(t, err)

	w := authGet(t, router, "/api/admin/economics/overview?period=30d", tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var resp struct {
		Resource struct {
			ServerWorkEvents         int64 `json:"server_work_events"`
			ServerWorkDurationMS     int64 `json:"server_work_duration_ms"`
			ServerWorkUnpricedEvents int64 `json:"server_work_unpriced_events"`
			ServerWorkCategories     []struct {
				Category string `json:"category"`
				Events   int64  `json:"events"`
			} `json:"server_work_categories"`
		} `json:"resource"`
		UnitEconomics struct {
			AttributedApplications        int64   `json:"attributed_applications"`
			AttributedRawCostUSDMicro     int64   `json:"attributed_raw_cost_usd_micro"`
			UnpricedAttributedEvents      int64   `json:"unpriced_attributed_events"`
			RawCostPerApplicationUSD      float64 `json:"raw_cost_per_application_usd"`
			SuccessfulDocuments           int64   `json:"successful_documents"`
			PricedDocuments               int64   `json:"priced_documents"`
			UnpricedDocuments             int64   `json:"unpriced_documents"`
			DocumentRenderRawCostUSDMicro int64   `json:"document_render_raw_cost_usd_micro"`
			RawCostPerDocumentUSD         float64 `json:"raw_cost_per_document_usd"`
		} `json:"unit_economics"`
	}
	require.NoError(t, json.NewDecoder(w.Body).Decode(&resp))
	assert.EqualValues(t, 1, resp.Resource.ServerWorkEvents)
	assert.EqualValues(t, 125, resp.Resource.ServerWorkDurationMS)
	assert.EqualValues(t, 1, resp.Resource.ServerWorkUnpricedEvents)
	require.Len(t, resp.Resource.ServerWorkCategories, 1)
	assert.Equal(t, "profile_projection", resp.Resource.ServerWorkCategories[0].Category)
	assert.EqualValues(t, 1, resp.UnitEconomics.AttributedApplications)
	assert.EqualValues(t, 1500, resp.UnitEconomics.AttributedRawCostUSDMicro)
	assert.Zero(t, resp.UnitEconomics.UnpricedAttributedEvents)
	assert.InDelta(t, 0.0015, resp.UnitEconomics.RawCostPerApplicationUSD, 1e-12)
	assert.EqualValues(t, 1, resp.UnitEconomics.SuccessfulDocuments)
	assert.EqualValues(t, 1, resp.UnitEconomics.PricedDocuments)
	assert.Zero(t, resp.UnitEconomics.UnpricedDocuments)
	assert.EqualValues(t, 500, resp.UnitEconomics.DocumentRenderRawCostUSDMicro)
	assert.InDelta(t, 0.0005, resp.UnitEconomics.RawCostPerDocumentUSD, 1e-12)

	// Failed work in another category also counts. Already priced work must not be estimated twice.
	seedResourceEvent(t, db, userID, "server_compute", isoFmt(now.Add(-2*time.Hour)), 0, 75, false)
	seedResourceEvent(t, db, userID, "server_compute", isoFmt(now.Add(-3*time.Hour)), 0, 400, true)
	_, err = db.Exec(`UPDATE resource_usage_events SET work_category='validation',unit='server_wall_ms',
pricing_status=CASE WHEN duration_ms=75 THEN 'unpriced' ELSE 'priced' END,
raw_cost_usd_micro=CASE WHEN duration_ms=75 THEN 0 ELSE 80 END WHERE user_id=? AND resource_type='server_compute' AND duration_ms<>125`, userID)
	require.NoError(t, err)
	w = authGet(t, router, "/api/admin/economics/overview?period=30d&server_usd_per_hour=36", tok)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var scenario struct {
		Resource struct {
			Duration     int64  `json:"server_work_duration_ms"`
			ScenarioCost *int64 `json:"server_work_scenario_cost_usd_micro"`
		} `json:"resource"`
		TotalRawCostUSDMicro int64 `json:"total_raw_cost_usd_micro"`
	}
	require.NoError(t, json.NewDecoder(w.Body).Decode(&scenario))
	require.NotNil(t, scenario.Resource.ScenarioCost)
	assert.EqualValues(t, 600, scenario.Resource.Duration)
	assert.EqualValues(t, 2000, *scenario.Resource.ScenarioCost)
	assert.EqualValues(t, 1580, scenario.TotalRawCostUSDMicro, "scenario never changes priced totals")

	w = authGet(t, router, "/api/admin/economics/overview?period=30d&server_usd_per_hour=-5", tok)
	require.Equal(t, http.StatusOK, w.Code)
	assert.NotContains(t, w.Body.String(), "server_work_scenario")
}
