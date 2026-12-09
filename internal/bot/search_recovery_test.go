package bot

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-rod/rod"
	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/recovery"
)

type searchFixtureModel struct {
	mode          string
	multi         bool
	waitPending   bool
	badFirst      bool
	proposals     atomic.Int32
	verifications atomic.Int32
}

type searchValidationFeedbackModel struct {
	fixture searchFixtureModel
	t       *testing.T
	calls   int
}

func (m *searchValidationFeedbackModel) Propose(ctx context.Context, req recovery.Request, snap recovery.Snapshot) (recovery.Plan, error) {
	m.calls++
	if m.calls == 1 {
		return recovery.Plan{SnapshotID: snap.ID, Data: json.RawMessage(`{"mode":"unsupported"}`)}, nil
	}
	var diagnostic struct {
		Reason string `json:"reason"`
	}
	require.NoError(m.t, json.Unmarshal(req.Failure.Diagnostic, &diagnostic))
	require.Equal(m.t, "mode_unsupported", diagnostic.Reason)
	require.NotNil(m.t, req.Failure.Previous)
	require.Equal(m.t, recovery.InvalidPlan, req.Failure.Code)
	return m.fixture.Propose(ctx, req, snap)
}

func (m *searchValidationFeedbackModel) Verify(ctx context.Context, req recovery.Request, snap recovery.Snapshot, plan recovery.Plan) error {
	return m.fixture.Verify(ctx, req, snap, plan)
}

func TestSearchRecovery_ValidationFeedbackRepairsInCurrentRun(t *testing.T) {
	database := openMappingDB(t)
	model := &searchValidationFeedbackModel{t: t}
	ensureRecoveryFixtureUser(t, database, "feedback-user")
	b := New(Config{UserID: "feedback-user", AutomationRunID: "feedback-run", DB: database, RecoveryModel: model})
	br := workerFixtureBrowser(t, func(string) string { return searchFixtureHTML("seek", "111", "Engineer", "Employer", "article") })
	req := searchFixtureRequest("seek")
	page := navigateAndWait(t, br, req.ExpectedURL)
	result, err := b.recoverSearch(t.Context(), page, req)
	require.NoError(t, err)
	require.Len(t, result.Jobs, 1)
	require.EqualValues(t, 2, result.Metrics.Proposals)
	require.EqualValues(t, 1, result.Metrics.Verifications)
	require.True(t, result.Metrics.Learned)
}

func (m *searchFixtureModel) Propose(ctx context.Context, req recovery.Request, snap recovery.Snapshot) (recovery.Plan, error) {
	if err := ctx.Err(); err != nil {
		return recovery.Plan{}, err
	}
	attempt := m.proposals.Add(1)
	data, err := searchData(snap)
	if err != nil {
		return recovery.Plan{}, err
	}
	p := searchRecoveryPlan{Mode: m.mode}
	if p.Mode == "wait" {
		p.Amount = 100
	}
	if m.waitPending && data.NavigationPending {
		p.Mode = "wait"
		p.Amount = 100
	}
	if p.Mode == "" {
		p.Mode = "results"
	}
	for _, node := range data.Nodes {
		if p.Mode == "results" {
			if node.Attributes["data-component"] == "vacancy-list" {
				p.ListRef = node.Ref
			}
			if p.CardRef == "" && node.Role == "article" {
				p.CardRef = node.Ref
			}
		} else {
			if p.Mode == "empty" && node.Zero {
				p.ZeroRef = node.Ref
			}
			if p.Mode == "end" && node.End {
				p.EndRef = node.Ref
			}
			if p.Mode == "next" && node.CanNext {
				p.ControlRef = node.Ref
			}
			if p.Mode == "scroll" && node.CanScroll {
				p.ControlRef = node.Ref
				p.Amount = 500
			}
		}
	}
	if p.Mode == "results" {
		for _, node := range data.Nodes {
			if !searchWithin(data, node.Ref, p.CardRef) {
				continue
			}
			switch node.Attributes["data-part"] {
			case "title":
				p.TitleRef, p.LinkRef = node.Ref, node.Ref
			case "employer", "organization":
				p.CompanyRef = node.Ref
			case "location":
				p.LocationRef = node.Ref
			}
		}
		if m.multi {
			for _, card := range data.Nodes {
				if card.Role != "article" {
					continue
				}
				t := searchRecoveryTemplate{CardRef: card.Ref}
				for _, node := range data.Nodes {
					if !searchWithin(data, node.Ref, card.Ref) {
						continue
					}
					switch node.Attributes["data-part"] {
					case "title":
						t.TitleRef, t.LinkRef = node.Ref, node.Ref
					case "employer", "organization":
						t.CompanyRef = node.Ref
					case "location":
						t.LocationRef = node.Ref
					}
				}
				p.Templates = append(p.Templates, t)
			}
			p.CardRef, p.TitleRef, p.CompanyRef, p.LinkRef, p.LocationRef = "", "", "", "", ""
		}
		if m.badFirst && attempt == 1 {
			p.CompanyRef = p.LocationRef
		}
	}
	raw, _ := json.Marshal(p)
	return recovery.Plan{SnapshotID: snap.ID, Data: raw}, nil
}
func (m *searchFixtureModel) Verify(ctx context.Context, _ recovery.Request, snap recovery.Snapshot, plan recovery.Plan) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.verifications.Add(1)
	p, err := searchPlan(plan)
	if err != nil {
		return err
	}
	data, err := searchData(snap)
	if err != nil {
		return err
	}
	if p.Mode == "results" {
		for _, template := range searchTemplates(p) {
			node, ok := searchNode(data, template.CompanyRef)
			if !ok || node.Attributes["data-part"] != "employer" && node.Attributes["data-part"] != "organization" {
				return recovery.Fail(recovery.Rejected, nil)
			}
		}
	}
	return nil
}

func searchFixtureHTML(platform, id, title, company, cardTag string) string {
	header := `<header id="global-nav">Signed in</header>`
	url := "https://www.linkedin.com/jobs/view/" + id + "/"
	if platform == "seek" {
		header = `<header data-automation="signed-in-nav">Signed in</header>`
		url = "https://au.seek.com/job/" + id
	}
	return fmt.Sprintf(`<!DOCTYPE html><html><body>%s<main><h1>Current search results</h1><section role="list" data-component="vacancy-list"><%s role="article"><h2><a data-part="title" href="%s">%s</a></h2><p data-part="employer">%s</p><span data-part="location">Adelaide</span><span>Easy Apply</span></%s></section></main></body></html>`, header, cardTag, url, title, company, cardTag)
}
func searchFixtureRequest(platform string) searchRecoveryRequest {
	base := "https://www.linkedin.com/jobs/search/?keywords=Engineer&location=Adelaide"
	if platform == "seek" {
		base = "https://au.seek.com/jobs?keywords=Engineer&where=Adelaide"
	}
	return searchRecoveryRequest{Platform: platform, ExpectedURL: base, Keyword: "Engineer", Location: "Adelaide"}
}

func TestSearchRecovery_ColdWarmCurrentJobsAndChangedLayout(t *testing.T) {
	for _, platform := range []string{"linkedin", "seek"} {
		t.Run(platform, func(t *testing.T) {
			database := openMappingDB(t)
			model := &searchFixtureModel{}
			ensureRecoveryFixtureUser(t, database, "search-fixture")
			b := New(Config{UserID: "search-fixture", AutomationRunID: "one-run", DB: database, RecoveryModel: model})
			html := searchFixtureHTML(platform, "111", "First engineer", "First employer", "article")
			br := workerFixtureBrowser(t, func(string) string { return html })
			req := searchFixtureRequest(platform)
			page := navigateAndWait(t, br, req.ExpectedURL)
			first, err := b.recoverSearch(t.Context(), page, req)
			require.NoError(t, err)
			require.Len(t, first.Jobs, 1)
			require.Equal(t, "111", first.Jobs[0].ID)
			if platform == "seek" {
				require.Equal(t, "https://au.seek.com/job/111", first.Jobs[0].URL)
			}
			require.NotEmpty(t, first.MethodID)
			require.True(t, first.Metrics.Learned)
			require.EqualValues(t, 1, model.proposals.Load())
			require.EqualValues(t, 1, model.verifications.Load())
			html = searchFixtureHTML(platform, "222", "Different engineer", "Different employer", "article")
			req.ExpectedURL = strings.Replace(req.ExpectedURL, "Engineer", "Platform", 1)
			req.Keyword = "Platform"
			require.NoError(t, page.Navigate(req.ExpectedURL))
			require.NoError(t, page.Timeout(5*time.Second).WaitLoad())
			b.cfg.RecoveryModel = nil
			warm, err := b.recoverSearch(t.Context(), page, req)
			require.NoError(t, err)
			require.Len(t, warm.Jobs, 1)
			require.Equal(t, "222", warm.Jobs[0].ID)
			require.Equal(t, "Different employer", warm.Jobs[0].Company)
			require.Equal(t, first.MethodID, warm.MethodID)
			require.Equal(t, 1, warm.Metrics.MethodHits)
			require.EqualValues(t, 1, model.proposals.Load())
			var definition string
			require.NoError(t, database.QueryRow("SELECT definition_json FROM automation_recovery_methods WHERE id=?", first.MethodID).Scan(&definition))
			for _, private := range []string{"111", "222", "First employer", "Different employer", "Engineer&", "n0", "snapshot_id"} {
				require.NotContains(t, definition, private)
			}
			html = searchFixtureHTML(platform, "333", "New layout engineer", "Current employer", "section")
			require.NoError(t, page.Navigate(req.ExpectedURL))
			require.NoError(t, page.Timeout(5*time.Second).WaitLoad())
			b.cfg.RecoveryModel = model
			changed, err := b.recoverSearch(t.Context(), page, req)
			require.NoError(t, err)
			require.Equal(t, "333", changed.Jobs[0].ID)
			require.NotEqual(t, first.MethodID, changed.MethodID)
			require.EqualValues(t, 2, model.proposals.Load())
			require.EqualValues(t, 2, model.verifications.Load())
		})
	}
}

func TestSearchRecovery_RejectedMeaningCorrectedInSameRun(t *testing.T) {
	model := &searchFixtureModel{badFirst: true}
	store := &recovery.MemoryStore{}
	b := New(Config{UserID: "search-correction", AutomationRunID: "same-run", RecoveryModel: model, RecoveryStore: store})
	req := searchFixtureRequest("linkedin")
	br := workerFixtureBrowser(t, func(string) string {
		return searchFixtureHTML("linkedin", "123", "Engineer", "Actual employer", "article")
	})
	page := navigateAndWait(t, br, req.ExpectedURL)
	result, err := b.recoverSearch(t.Context(), page, req)
	require.NoError(t, err)
	require.Equal(t, "Actual employer", result.Jobs[0].Company)
	require.EqualValues(t, 2, model.proposals.Load())
	require.EqualValues(t, 2, model.verifications.Load())
	require.NotEmpty(t, result.MethodID)
}

func TestSearchRecovery_QueryAuthenticationAndBudgetHolds(t *testing.T) {
	req := searchFixtureRequest("linkedin")
	for _, tc := range []struct {
		name, url, html string
		code            recovery.Code
		cancel, budget  bool
	}{
		{name: "query mismatch", url: strings.Replace(req.ExpectedURL, "Engineer", "Accountant", 1), html: searchFixtureHTML("linkedin", "111", "Engineer", "Employer", "article"), code: recovery.InvalidScope},
		{name: "location mismatch", url: strings.Replace(req.ExpectedURL, "Adelaide", "Sydney", 1), html: searchFixtureHTML("linkedin", "111", "Engineer", "Employer", "article"), code: recovery.InvalidScope},
		{name: "login gate", url: req.ExpectedURL, html: `<html><body><form class="login__form"><input name="session_key"><input type="password"></form></body></html>`, code: recovery.AuthRequired},
		{name: "hidden authentication template", url: req.ExpectedURL, html: `<html><body><header id="global-nav" style="display:none">Signed in</header><main><h1>Search results</h1></main></body></html>`, code: recovery.AuthRequired},
		{name: "cancelled", url: req.ExpectedURL, html: searchFixtureHTML("linkedin", "111", "Engineer", "Employer", "article"), cancel: true},
		{name: "budget", url: req.ExpectedURL, html: searchFixtureHTML("linkedin", "111", "Engineer", "Employer", "article"), budget: true, code: recovery.BudgetExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			model := &searchFixtureModel{}
			b := New(Config{UserID: "held-search", RecoveryModel: model})
			br := workerFixtureBrowser(t, func(string) string { return tc.html })
			page := navigateAndWait(t, br, tc.url)
			ctx := t.Context()
			if tc.cancel {
				cancelled, cancel := context.WithCancel(ctx)
				cancel()
				ctx = cancelled
			}
			if tc.budget {
				ctx = recovery.WithBudget(ctx, 0, 0)
			}
			result, err := b.recoverSearch(ctx, page, req)
			require.Error(t, err)
			if tc.cancel {
				require.ErrorIs(t, err, context.Canceled)
			} else {
				require.Equal(t, tc.code, recovery.ErrorCode(err))
			}
			require.Empty(t, result.Jobs)
			require.EqualValues(t, 0, model.proposals.Load())
			require.EqualValues(t, 0, model.verifications.Load())
		})
	}
}

func TestSearchRecovery_ExplicitZeroAndForeignCards(t *testing.T) {
	req := searchFixtureRequest("linkedin")
	model := &searchFixtureModel{mode: "empty"}
	b := New(Config{UserID: "zero-search", RecoveryModel: model})
	html := `<html><body><header id="global-nav">Signed in</header><main><p role="status">No jobs found</p></main></body></html>`
	br := workerFixtureBrowser(t, func(string) string { return html })
	page := navigateAndWait(t, br, req.ExpectedURL)
	zero, err := b.verifiedSearchZeroResults(t.Context(), page, req)
	require.NoError(t, err)
	require.True(t, zero)
	result, err := b.recoverSearch(t.Context(), page, req)
	require.NoError(t, err)
	require.True(t, result.Empty)
	require.False(t, result.End)
	html = `<html><body><header id="global-nav">Signed in</header><main><p role="status" style="display:none">No jobs found</p><h1>Results are unavailable</h1></main></body></html>`
	require.NoError(t, page.Navigate(req.ExpectedURL))
	require.NoError(t, page.Timeout(5*time.Second).WaitLoad())
	zero, err = b.verifiedSearchZeroResults(t.Context(), page, req)
	require.NoError(t, err)
	require.False(t, zero)
	result, err = b.recoverSearch(t.Context(), page, req)
	require.Error(t, err)
	require.False(t, result.Empty)
	require.False(t, result.End)
	html = searchFixtureHTML("linkedin", "123", "Engineer", "Employer", "article")
	foreign := `<article role="article"><h2><a data-part="title" href="https://foreign.example/jobs/view/999/">Foreign role</a></h2><p data-part="employer">Foreign employer</p><span data-part="location">Elsewhere</span></article>`
	html = strings.Replace(html, "</section>", foreign+`<aside><a href="https://www.linkedin.com/jobs/view/888/">Recommendation</a></aside><input value="private-token">`+"</section>", 1)
	require.NoError(t, page.Navigate(req.ExpectedURL))
	require.NoError(t, page.Timeout(5*time.Second).WaitLoad())
	b.cfg.RecoveryModel = &searchFixtureModel{}
	result, err = b.recoverSearch(t.Context(), page, req)
	require.NoError(t, err)
	require.Len(t, result.Jobs, 1)
	require.Equal(t, "123", result.Jobs[0].ID)
	state, _ := page.Eval(`()=>JSON.stringify(globalThis.__jobifaiSearchRecoveryV1.data)`)
	require.NotContains(t, state.Value.String(), "private-token")
	require.NotContains(t, state.Value.String(), "foreign.example")
	require.NotContains(t, state.Value.String(), "Recommendation")
}

func TestSearchRecovery_SeekNoMatchingSearchResultsNeedsVisibleOwnedWitness(t *testing.T) {
	for _, mode := range []string{"visible", "hidden", "outside", "with-jobs"} {
		t.Run(mode, func(t *testing.T) {
			marker := "<h3>No matching search results</h3>"
			if mode == "hidden" {
				marker = `<h3 style="display:none">No matching search results</h3>`
			}
			content := marker
			if mode == "outside" {
				content = "<aside>" + marker + "</aside>"
			}
			if mode == "with-jobs" {
				content += `<article data-job-id="111"><h3><a data-automation="jobTitle" href="https://au.seek.com/job/111">Engineer</a></h3><p data-automation="jobCompany">Employer</p><p data-automation="jobLocation">Adelaide SA</p></article>`
			}
			html := `<html><body><header data-automation="signed-in-nav">Signed in</header><main>` + content + "</main></body></html>"
			model := &searchFixtureModel{mode: "empty"}
			b := New(Config{UserID: "zero-search", RecoveryModel: model})
			br := workerFixtureBrowser(t, func(string) string { return html })
			req := searchFixtureRequest("seek")
			page := navigateAndWait(t, br, req.ExpectedURL)
			jobs, empty, err := b.readSearchBatch(t.Context(), page, req, "Adelaide")
			if mode == "visible" {
				require.NoError(t, err)
				require.True(t, empty)
				require.Empty(t, jobs)
				require.Zero(t, model.proposals.Load())
			} else {
				require.False(t, empty)
				if mode == "with-jobs" {
					require.NoError(t, err)
					require.Len(t, jobs, 1)
				} else {
					require.Error(t, err)
				}
			}
		})
	}
}

func TestSearchRecovery_CardIdentityConflict(t *testing.T) {
	req := searchFixtureRequest("linkedin")
	html := strings.Replace(searchFixtureHTML("linkedin", "123", "Engineer", "Employer", "article"), `role="article"`, `role="article" data-job-id="456"`, 1)
	model := &searchFixtureModel{}
	b := New(Config{UserID: "card-conflict", RecoveryModel: model})
	br := workerFixtureBrowser(t, func(string) string { return html })
	page := navigateAndWait(t, br, req.ExpectedURL)
	result, err := b.recoverSearch(t.Context(), page, req)
	require.Error(t, err)
	require.Equal(t, recovery.IdentityConflict, recovery.ErrorCode(err))
	require.Empty(t, result.Jobs)
	require.EqualValues(t, 0, model.verifications.Load())
}

func TestSearchRecovery_PaginationMustAdvanceAndNeverInventEnd(t *testing.T) {
	for _, success := range []bool{false, true} {
		t.Run(fmt.Sprint(success), func(t *testing.T) {
			req := searchFixtureRequest("linkedin")
			req.Action = "advance"
			model := &searchFixtureModel{mode: "next"}
			store := &recovery.MemoryStore{}
			b := New(Config{UserID: "paging-search", RecoveryModel: model, RecoveryStore: store})
			html := searchFixtureHTML("linkedin", "111", "Engineer", "Employer", "article")
			onclick := `window.clicks=(window.clicks||0)+1`
			if success {
				onclick += `;document.querySelector('[data-part="title"]').href='https://www.linkedin.com/jobs/view/222/';history.pushState({},'','?keywords=Engineer&location=Adelaide&page=2')`
			}
			html = strings.Replace(html, "</main>", fmt.Sprintf(`<nav aria-label="Pagination"><button aria-label="Next page" onclick="%s">Next</button></nav></main>`, strings.ReplaceAll(onclick, `"`, "&quot;")), 1)
			br := workerFixtureBrowser(t, func(string) string { return html })
			page := navigateAndWait(t, br, req.ExpectedURL)
			result, err := b.recoverSearch(t.Context(), page, req)
			clicks, readErr := page.Eval(`()=>window.clicks||0`)
			require.NoError(t, readErr)
			require.Equal(t, 1, clicks.Value.Int())
			if success {
				require.NoError(t, err)
				require.True(t, result.Advanced)
				require.True(t, result.NeedsRescan)
				require.False(t, result.End)
				require.NotEmpty(t, result.MethodID)
			} else {
				require.Error(t, err)
				require.False(t, result.End)
				require.False(t, result.Empty)
				require.False(t, result.Advanced)
			}
		})
	}
}

func searchFixtureCard(html, tag string) string {
	start := strings.Index(html, "<"+tag+" role=\"article\"")
	end := strings.Index(html[start:], "</"+tag+">") + len("</"+tag+">")
	return html[start : start+end]
}

func TestSearchRecovery_MixedTemplatesCompleteCoverageAndWarmReplay(t *testing.T) {
	req := searchFixtureRequest("linkedin")
	html := searchFixtureHTML("linkedin", "111", "First engineer", "First employer", "article")
	second := strings.ReplaceAll(searchFixtureCard(searchFixtureHTML("linkedin", "222", "Second engineer", "Second employer", "article"), "article"), "data-part=\"employer\"", "data-part=\"organization\"")
	html = strings.Replace(html, "</section>", second+"</section>", 1)
	br := workerFixtureBrowser(t, func(string) string { return html })
	page := navigateAndWait(t, br, req.ExpectedURL)
	single := &searchFixtureModel{}
	b := New(Config{UserID: "mixed-search", RecoveryModel: single, RecoveryStore: &recovery.MemoryStore{}})
	partial, err := b.recoverSearch(t.Context(), page, req)
	require.Error(t, err)
	require.Empty(t, partial.Jobs)
	require.EqualValues(t, 0, single.verifications.Load())
	multi := &searchFixtureModel{multi: true}
	b.cfg.RecoveryModel = multi
	complete, err := b.recoverSearch(t.Context(), page, req)
	require.NoError(t, err)
	require.Len(t, complete.Jobs, 2)
	require.Equal(t, "111", complete.Jobs[0].ID)
	require.Equal(t, "222", complete.Jobs[1].ID)
	require.NotEmpty(t, complete.MethodID)
	html = strings.ReplaceAll(strings.ReplaceAll(html, "111", "333"), "222", "444")
	html = strings.ReplaceAll(html, "First employer", "Current first employer")
	html = strings.ReplaceAll(html, "Second employer", "Current second employer")
	require.NoError(t, page.Navigate(req.ExpectedURL))
	require.NoError(t, page.Timeout(5*time.Second).WaitLoad())
	b.cfg.RecoveryModel = nil
	warm, err := b.recoverSearch(t.Context(), page, req)
	require.NoError(t, err)
	require.Len(t, warm.Jobs, 2)
	require.Equal(t, complete.MethodID, warm.MethodID)
	require.Equal(t, "333", warm.Jobs[0].ID)
	require.Equal(t, "Current second employer", warm.Jobs[1].Company)
	require.EqualValues(t, 1, multi.proposals.Load())
}

func TestSearchRecovery_HeadersRemainOwnedAndIncompleteCardsAreRejected(t *testing.T) {
	for _, variant := range []string{"owned header", "missing employer", "blank title"} {
		t.Run(variant, func(t *testing.T) {
			req := searchFixtureRequest("linkedin")
			html := searchFixtureHTML("linkedin", "111", "Engineer", "Employer", "article")
			switch variant {
			case "owned header":
				html = strings.Replace(html, "<h2>", "<header><h2>", 1)
				html = strings.Replace(html, "</p>", "</p></header>", 1)
			case "missing employer", "blank title":
				card := searchFixtureCard(searchFixtureHTML("linkedin", "222", "Second engineer", "Second employer", "article"), "article")
				if variant == "missing employer" {
					card = strings.Replace(card, `<p data-part="employer">Second employer</p>`, "", 1)
				} else {
					card = strings.Replace(card, ">Second engineer</a>", "></a>", 1)
				}
				html = strings.Replace(html, "</section>", card+"</section>", 1)
			}
			model := &searchFixtureModel{}
			b := New(Config{UserID: "owned-search", RecoveryModel: model})
			br := workerFixtureBrowser(t, func(string) string { return html })
			page := navigateAndWait(t, br, req.ExpectedURL)
			result, err := b.recoverSearch(t.Context(), page, req)
			if variant == "owned header" {
				require.NoError(t, err)
				require.Equal(t, "Employer", result.Jobs[0].Company)
			} else {
				require.Error(t, err)
				require.Empty(t, result.Jobs)
				require.False(t, result.Empty)
				require.EqualValues(t, 0, model.verifications.Load())
			}
		})
	}
}

func TestSearchRecovery_StaleSameShapeMethodInvalidatesAndRepairs(t *testing.T) {
	req := searchFixtureRequest("linkedin")
	database := openMappingDB(t)
	model := &searchFixtureModel{}
	ensureRecoveryFixtureUser(t, database, "stale-search")
	b := New(Config{UserID: "stale-search", DB: database, RecoveryModel: model})
	html := searchFixtureHTML("linkedin", "111", "Engineer", "First employer", "article")
	br := workerFixtureBrowser(t, func(string) string { return html })
	page := navigateAndWait(t, br, req.ExpectedURL)
	first, err := b.recoverSearch(t.Context(), page, req)
	require.NoError(t, err)
	require.NotEmpty(t, first.MethodID)
	html = strings.ReplaceAll(searchFixtureHTML("linkedin", "222", "Other engineer", "Current employer", "article"), `data-part="employer"`, `data-part="organization"`)
	require.NoError(t, page.Navigate(req.ExpectedURL))
	require.NoError(t, page.Timeout(5*time.Second).WaitLoad())
	repaired, err := b.recoverSearch(t.Context(), page, req)
	require.NoError(t, err)
	require.Equal(t, "Current employer", repaired.Jobs[0].Company)
	require.NotEqual(t, first.MethodID, repaired.MethodID)
	require.EqualValues(t, 2, model.proposals.Load())
	var state string
	require.NoError(t, database.QueryRow("SELECT state FROM automation_recovery_methods WHERE id=?", first.MethodID).Scan(&state))
	require.Equal(t, "invalidated", state)
	b.cfg.RecoveryModel = nil
	warm, err := b.recoverSearch(t.Context(), page, req)
	require.NoError(t, err)
	require.Equal(t, repaired.MethodID, warm.MethodID)
}

func TestSearchRecovery_SemanticDepthTruncationIsExplicit(t *testing.T) {
	for _, depth := range []int{20, 40} {
		t.Run(fmt.Sprint(depth), func(t *testing.T) {
			req := searchFixtureRequest("linkedin")
			html := searchFixtureHTML("linkedin", "111", "Engineer", "Employer", "article")
			html = strings.Replace(html, `<section role="list"`, strings.Repeat(`<div role="group">`, depth)+`<section role="list"`, 1)
			html = strings.Replace(html, "</section>", "</section>"+strings.Repeat("</div>", depth), 1)
			model := &searchFixtureModel{}
			b := New(Config{UserID: "depth-search", RecoveryModel: model})
			br := workerFixtureBrowser(t, func(string) string { return html })
			page := navigateAndWait(t, br, req.ExpectedURL)
			result, err := b.recoverSearch(t.Context(), page, req)
			if depth == 20 {
				require.NoError(t, err)
				require.Len(t, result.Jobs, 1)
			} else {
				require.Error(t, err)
				require.Empty(t, result.Jobs)
				require.EqualValues(t, 0, model.proposals.Load())
				state, e := page.Eval(`()=>globalThis.__jobifaiSearchRecoveryV1.data.truncated`)
				require.NoError(t, e)
				require.True(t, state.Value.Bool())
			}
		})
	}
}

func TestSearchRecovery_DocumentInfiniteScrollLearnsAndReuses(t *testing.T) {
	req := searchFixtureRequest("seek")
	req.Action = "advance"
	model := &searchFixtureModel{mode: "scroll"}
	b := New(Config{UserID: "scroll-search", RecoveryModel: model, RecoveryStore: &recovery.MemoryStore{}})
	html := searchFixtureHTML("seek", "111", "Engineer", "Employer", "article")
	html = strings.Replace(html, "<main>", `<main style="min-height:1600px">`, 1)
	html = strings.Replace(html, "</body>", `<script>window.addEventListener('scroll',()=>{window.scrolls=(window.scrolls||0)+1;const a=document.querySelector('[data-part="title"]');a.href='https://au.seek.com/job/'+(Number(a.href.match(/job\/(\d+)/)[1])+1)},{once:true})</script></body>`, 1)
	br := workerFixtureBrowser(t, func(string) string { return html })
	page := navigateAndWait(t, br, req.ExpectedURL)
	first, err := b.recoverSearch(t.Context(), page, req)
	require.NoError(t, err)
	require.True(t, first.Advanced)
	require.True(t, first.NeedsRescan)
	require.NotEmpty(t, first.MethodID)
	html = strings.ReplaceAll(html, "111", "333")
	require.NoError(t, page.Navigate(req.ExpectedURL))
	require.NoError(t, page.Timeout(5*time.Second).WaitLoad())
	b.cfg.RecoveryModel = nil
	warm, err := b.recoverSearch(t.Context(), page, req)
	require.NoError(t, err)
	require.True(t, warm.Advanced)
	require.Equal(t, first.MethodID, warm.MethodID)
	require.EqualValues(t, 1, model.proposals.Load())
}

func TestSearchRecovery_PaginationMethodReusesCurrentControl(t *testing.T) {
	req := searchFixtureRequest("linkedin")
	req.Action = "advance"
	model := &searchFixtureModel{mode: "next"}
	b := New(Config{UserID: "next-replay", RecoveryModel: model, RecoveryStore: &recovery.MemoryStore{}})
	html := searchFixtureHTML("linkedin", "111", "Engineer", "Employer", "article")
	html = strings.Replace(html, "</main>", `<nav aria-label="Pagination"><button aria-label="Next page" onclick="const a=document.querySelector('[data-part=&quot;title&quot;]');a.href='https://www.linkedin.com/jobs/view/'+(Number(a.href.match(/view\/(\d+)/)[1])+1)+'/'">Next</button></nav></main>`, 1)
	br := workerFixtureBrowser(t, func(string) string { return html })
	page := navigateAndWait(t, br, req.ExpectedURL)
	first, err := b.recoverSearch(t.Context(), page, req)
	require.NoError(t, err)
	require.True(t, first.Advanced)
	html = strings.ReplaceAll(html, "111", "333")
	require.NoError(t, page.Navigate(req.ExpectedURL))
	require.NoError(t, page.Timeout(5*time.Second).WaitLoad())
	b.cfg.RecoveryModel = nil
	warm, err := b.recoverSearch(t.Context(), page, req)
	require.NoError(t, err)
	require.True(t, warm.Advanced)
	require.Equal(t, first.MethodID, warm.MethodID)
	require.EqualValues(t, 1, model.proposals.Load())
}

func TestSearchRecovery_PendingWaitUsesOriginalListingIDs(t *testing.T) {
	req := searchFixtureRequest("linkedin")
	req.Action = "advance"
	model := &searchFixtureModel{mode: "wait", waitPending: true}
	b := New(Config{UserID: "pending-search"})
	br := workerFixtureBrowser(t, func(string) string {
		return searchFixtureHTML("linkedin", "222", "Current engineer", "Current employer", "article")
	})
	page := navigateAndWait(t, br, req.ExpectedURL)
	origin, err := searchOrigin(req.Platform, req.ExpectedURL)
	require.NoError(t, err)
	scope := recovery.Scope{Stage: recovery.Search, Platform: req.Platform, Origin: origin, UserID: b.cfg.UserID}
	adapter := &searchRecoveryAdapter{bot: b, page: page, request: req, scope: scope, navigationPending: true, pendingIDs: "111"}
	result, err := (&recovery.Engine{Model: model}).Recover(t.Context(), recovery.Request{Scope: scope}, adapter)
	require.NoError(t, err)
	var output searchRecoveryResult
	require.NoError(t, json.Unmarshal(result.Evidence.Output, &output))
	require.True(t, output.Advanced)
	require.False(t, adapter.navigationPending)
	require.EqualValues(t, 1, model.proposals.Load())
}

func TestSearchRecovery_WaitSettlesExistingRowsWithoutInventingAdvance(t *testing.T) {
	req := searchFixtureRequest("linkedin")
	model := &searchFixtureModel{mode: "wait"}
	b := New(Config{UserID: "loading-search", RecoveryModel: model})
	html := strings.Replace(searchFixtureHTML("linkedin", "111", "Engineer", "Employer", "article"), "<main>", `<main aria-busy="true">`, 1)
	br := workerFixtureBrowser(t, func(string) string { return html })
	page := navigateAndWait(t, br, req.ExpectedURL)
	// Change loading state after the initial captured observation and proposal.
	modelAfter := &searchWaitSettledModel{searchFixtureModel: model, page: page}
	req.Model = modelAfter
	result, err := b.recoverSearch(t.Context(), page, req)
	require.NoError(t, err)
	require.True(t, result.NeedsRescan)
	require.False(t, result.Advanced)
	require.False(t, result.Empty)
	require.Empty(t, result.MethodID)
}

type searchWaitSettledModel struct {
	*searchFixtureModel
	page *rod.Page
}

func (m *searchWaitSettledModel) Verify(ctx context.Context, req recovery.Request, snap recovery.Snapshot, plan recovery.Plan) error {
	if err := m.searchFixtureModel.Verify(ctx, req, snap, plan); err != nil {
		return err
	}
	_, err := m.page.Context(ctx).Eval(`()=>setTimeout(()=>document.querySelector('main').removeAttribute('aria-busy'),150)`)
	return err
}

func TestSearchRecovery_HiddenDescendantTextAndSubjectAncestorConflicts(t *testing.T) {
	req := searchFixtureRequest("linkedin")
	for _, conflict := range []bool{false, true} {
		t.Run(fmt.Sprint(conflict), func(t *testing.T) {
			html := searchFixtureHTML("linkedin", "111", "Engineer", "Employer", "article")
			html = strings.Replace(html, ">Engineer</a>", `>Engineer<span style="display:none">private-hidden-value</span><script type="application/json">private-script-value</script></a>`, 1)
			if conflict {
				html = strings.Replace(html, `<article role="article">`, `<li data-job-id="999"><article role="article">`, 1)
				html = strings.Replace(html, "</article>", "</article></li>", 1)
			}
			model := &searchFixtureModel{}
			b := New(Config{UserID: "subject-search", RecoveryModel: model})
			br := workerFixtureBrowser(t, func(string) string { return html })
			page := navigateAndWait(t, br, req.ExpectedURL)
			result, err := b.recoverSearch(t.Context(), page, req)
			if conflict {
				require.Error(t, err)
				require.Equal(t, recovery.IdentityConflict, recovery.ErrorCode(err))
				require.Empty(t, result.Jobs)
			} else {
				require.NoError(t, err)
				require.Equal(t, "Engineer", result.Jobs[0].Title)
			}
			state, e := page.Eval(`()=>JSON.stringify(globalThis.__jobifaiSearchRecoveryV1.data)`)
			require.NoError(t, e)
			require.NotContains(t, state.Value.String(), "private-hidden-value")
			require.NotContains(t, state.Value.String(), "private-script-value")
		})
	}
}

func TestSearchRecovery_SEEKSameCountryAliasesAndCrossCountryIdentity(t *testing.T) {
	req := searchFixtureRequest("seek")
	for _, tc := range []struct {
		url   string
		valid bool
	}{
		{"https://au.seek.com/job/111", true}, {"https://www.seek.com.au/job/111", true}, {"https://seek.com.au/job/111", true}, {"https://www.seek.co.nz/job/111", false}, {"https://au.seek.com/jobs/view/111", false}, {"https://au.seek.com/job/222", false},
	} {
		err := validateSearchJobIdentities(req, []linkedInJob{{ID: "111", URL: tc.url}})
		if tc.valid {
			require.NoError(t, err, tc.url)
		} else {
			require.Error(t, err, tc.url)
		}
	}
}

func TestSearchRecovery_EndNeedsAffirmativeVisibleSignal(t *testing.T) {
	for _, tc := range []struct {
		name, extra string
		end         bool
	}{
		{"explicit end", `<p role="status">No more jobs</p>`, true},
		{"disabled forward", `<button aria-label="Next page" disabled>Next</button>`, true},
		{"missing forward", "", false},
		{"hidden end", `<p role="status" style="display:none">No more jobs</p>`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := searchFixtureRequest("linkedin")
			req.Action = "advance"
			html := strings.Replace(searchFixtureHTML("linkedin", "111", "Engineer", "Employer", "article"), "</main>", tc.extra+"</main>", 1)
			model := &searchFixtureModel{mode: "end"}
			b := New(Config{UserID: "end-search", RecoveryModel: model})
			br := workerFixtureBrowser(t, func(string) string { return html })
			page := navigateAndWait(t, br, req.ExpectedURL)
			result, err := b.recoverSearch(t.Context(), page, req)
			if tc.end {
				require.NoError(t, err)
				require.True(t, result.End)
			} else {
				require.Error(t, err)
				require.False(t, result.End)
				require.False(t, result.Empty)
				require.EqualValues(t, 0, model.verifications.Load())
			}
		})
	}
}

func TestSearchRecovery_NumericForwardLinkPreservesRequestedQuery(t *testing.T) {
	for _, broadens := range []bool{false, true} {
		t.Run(fmt.Sprint(broadens), func(t *testing.T) {
			req := searchFixtureRequest("linkedin")
			req.Action = "advance"
			target := "?keywords=Engineer&location=Adelaide&page=2"
			if broadens {
				target = "?keywords=Engineer&page=2"
			}
			html := strings.Replace(searchFixtureHTML("linkedin", "111", "Engineer", "Employer", "article"), "</main>", fmt.Sprintf(`<nav aria-label="Pagination"><a href="%s" onclick="window.navigationClicked=true">2</a></nav></main>`, target), 1)
			model := &searchFixtureModel{mode: "next"}
			b := New(Config{UserID: "numeric-page-search", RecoveryModel: model})
			br := workerFixtureBrowser(t, func(raw string) string {
				if strings.Contains(raw, "page=2") {
					return strings.ReplaceAll(html, "111", "222")
				}
				return html
			})
			page := navigateAndWait(t, br, req.ExpectedURL)
			result, err := b.recoverSearch(t.Context(), page, req)
			if broadens {
				require.Error(t, err)
				require.False(t, result.Advanced)
				clicked, e := page.Eval(`()=>!!window.navigationClicked`)
				require.NoError(t, e)
				require.False(t, clicked.Value.Bool())
				require.EqualValues(t, 0, model.verifications.Load())
			} else {
				require.NoError(t, err)
				require.True(t, result.Advanced)
			}
		})
	}
}
