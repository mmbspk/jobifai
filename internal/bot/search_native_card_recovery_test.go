package bot

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/recovery"
)

// No anchors or field attributes: repeated p/span nodes and neutral wrappers
// mirror the observed native card structure, with anonymous fixture content.
func nativeCardRecoveryHTML(id, title, employer string) string {
	return fmt.Sprintf(`<div role="button" componentkey="job-card-component-ref-%s"><div componentkey="job-card-component-ref-%s"><div><figure></figure><div><div><div><div><div><p><span>%s</span></p></div><div><p>%s</p></div><p>Adelaide</p></div><div><button aria-label="Dismiss job"><span></span></button></div></div><div><div><p><span>Fixture metadata</span></p></div><p>Today</p><p>Easy Apply</p></div></div></div></div></div></div>`, id, id, title, employer)
}

func nativeCardSearchHTML(cards string) string {
	// The empty lookalike reproduces the current LinkedIn layout where more
	// than one lazy column shares the same stable selector, but only one owns
	// native listing markers. A learned method must bind to the owning list.
	return `<html><body><header id="global-nav">Signed in</header><main><h1>Search results</h1><div data-testid="lazy-column"></div><div data-testid="lazy-column">` + cards + `</div><button>Unrelated action</button><div><button aria-label="View next page">Next</button></div></main></body></html>`
}

type nativeCardRecoveryModel struct {
	searchFixtureModel
	badRootFirst bool
	wrapperFirst bool
}

func stripVersionThreeSearchSelectorFeatures(method *searchRecoveryMethod) {
	strip := func(selector searchRecoverySelector) searchRecoverySelector {
		selector.NativeJobID = false
		selector.OwnsListings = false
		selector.CanNext = false
		selector.CardPath = ""
		return selector
	}
	for key, selector := range method.Selectors {
		method.Selectors[key] = strip(selector)
	}
	for _, template := range method.Templates {
		for key, selector := range template {
			template[key] = strip(selector)
		}
	}
}

func (m *nativeCardRecoveryModel) Propose(ctx context.Context, _ recovery.Request, snapshot recovery.Snapshot) (recovery.Plan, error) {
	if err := ctx.Err(); err != nil {
		return recovery.Plan{}, err
	}
	attempt := m.proposals.Add(1)
	data, err := searchData(snapshot)
	if err != nil {
		return recovery.Plan{}, err
	}
	p := searchRecoveryPlan{Mode: "results"}
	for _, node := range data.Nodes {
		if node.Attributes["data-testid"] == "lazy-column" {
			p.ListRef = node.Ref
		}
		if node.CanNext {
			p.ControlRef = node.Ref
		}
		if p.CardRef == "" && node.Role == "button" && node.JobID != "" {
			p.CardRef = node.Ref
			p.LinkRef = node.Ref
		}
	}
	for _, node := range data.Nodes {
		if !searchWithin(data, node.Ref, p.CardRef) {
			continue
		}
		switch normalizeRecoveredLinkedInTitle(node.Text) {
		case "First engineer", "Fresh engineer":
			if p.TitleRef == "" || node.Tag == "p" {
				p.TitleRef = node.Ref
			}
		case "First employer", "Fresh employer":
			p.CompanyRef = node.Ref
		case "Adelaide":
			p.LocationRef = node.Ref
		}
	}
	if m.badRootFirst && attempt == 1 {
		p.TitleRef = p.CardRef
	}
	if m.wrapperFirst && attempt == 1 {
		for _, node := range data.Nodes {
			if node.Attributes["data-testid"] == "pair" {
				p.CardRef = node.Ref
			}
		}
	}
	raw, _ := json.Marshal(p)
	return recovery.Plan{SnapshotID: snapshot.ID, Data: raw}, nil
}

func (m *nativeCardRecoveryModel) Verify(ctx context.Context, _ recovery.Request, snapshot recovery.Snapshot, plan recovery.Plan) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.verifications.Add(1)
	data, err := searchData(snapshot)
	if err != nil {
		return err
	}
	p, err := searchPlan(plan)
	if err != nil {
		return err
	}
	title, _ := searchNode(data, p.TitleRef)
	company, _ := searchNode(data, p.CompanyRef)
	if !strings.HasSuffix(normalizeRecoveredLinkedInTitle(title.Text), "engineer") || !strings.HasSuffix(company.Text, "employer") {
		return recovery.Fail(recovery.Rejected, nil)
	}
	return nil
}

func TestSearchRecovery_NativeCardsColdWarmAndSameRunCorrection(t *testing.T) {
	db := openMappingDB(t)
	ensureRecoveryFixtureUser(t, db, "native-card-user")
	model := &nativeCardRecoveryModel{badRootFirst: true}
	b := New(Config{UserID: "native-card-user", AutomationRunID: "native-card-run", DB: db, RecoveryModel: model})
	html := nativeCardSearchHTML(nativeCardRecoveryHTML("111", "First engineer", "First employer") + nativeCardRecoveryHTML("112", "Second engineer", "Second employer"))
	br := workerFixtureBrowser(t, func(string) string { return html })
	req := searchFixtureRequest("linkedin")
	page := navigateAndWait(t, br, req.ExpectedURL)
	cold, err := b.recoverSearch(t.Context(), page, req)
	require.NoError(t, err)
	require.Len(t, cold.Jobs, 2)
	require.Equal(t, "https://www.linkedin.com/jobs/view/111/", cold.Jobs[0].URL)
	require.Equal(t, "Second employer", cold.Jobs[1].Company)
	require.True(t, cold.Jobs[1].EasyApply)
	require.True(t, cold.Metrics.Learned)
	require.EqualValues(t, 2, model.proposals.Load())
	require.EqualValues(t, 1, model.verifications.Load())
	html = nativeCardSearchHTML(nativeCardRecoveryHTML("221", "Fresh engineer", "Fresh employer") + nativeCardRecoveryHTML("222", "Another engineer", "Another employer"))
	require.NoError(t, page.Navigate(req.ExpectedURL))
	require.NoError(t, page.Timeout(5*time.Second).WaitLoad())
	b.cfg.RecoveryModel = nil
	warm, err := b.recoverSearch(t.Context(), page, req)
	require.NoError(t, err)
	require.Len(t, warm.Jobs, 2)
	require.Equal(t, "221", warm.Jobs[0].ID)
	require.Equal(t, "Another employer", warm.Jobs[1].Company)
	require.Equal(t, cold.MethodID, warm.MethodID)
	require.Equal(t, 1, warm.Metrics.MethodHits)
	var definition string
	require.NoError(t, db.QueryRow("SELECT definition_json FROM automation_recovery_methods WHERE id=?", cold.MethodID).Scan(&definition))
	for _, private := range []string{"111", "112", "221", "222", "First employer", "Fresh employer", "job-card-component-ref", "n0", "snapshot_id"} {
		require.NotContains(t, definition, private)
	}
	require.Contains(t, definition, `"version":3`)
	require.Contains(t, definition, `"native_job_id":true`)
	require.Contains(t, definition, `"owns_listings":true`)
	require.Contains(t, definition, `"can_next":true`)
	require.Contains(t, definition, `"card_path"`)
	// Neutral wrapper changes alter the path despite unchanged projected tags.
	html = strings.Replace(html, `<p><span>Fresh engineer</span></p>`, `<strong><p><span>Fresh engineer</span></p></strong>`, 1)
	html = strings.Replace(html, `<p><span>Another engineer</span></p>`, `<strong><p><span>Another engineer</span></p></strong>`, 1)
	require.NoError(t, page.Navigate(req.ExpectedURL))
	require.NoError(t, page.Timeout(5*time.Second).WaitLoad())
	b.cfg.RecoveryModel = model
	repaired, err := b.recoverSearch(t.Context(), page, req)
	require.NoError(t, err)
	require.Len(t, repaired.Jobs, 2)
	require.NotEqual(t, cold.MethodID, repaired.MethodID)
	require.EqualValues(t, 3, model.proposals.Load())
}

func TestSearchRecovery_NativeCardIdentityAndCompletenessHolds(t *testing.T) {
	good := nativeCardRecoveryHTML("111", "First engineer", "First employer")
	for _, tc := range []struct {
		name, html string
		code       recovery.Code
	}{
		{"conflicting inner marker", strings.Replace(good, `<div componentkey="job-card-component-ref-111">`, `<div componentkey="job-card-component-ref-999">`, 1), recovery.IdentityConflict},
		{"conflicting same-node markers", strings.Replace(good, `role="button"`, `role="button" data-job-id="999"`, 1), recovery.IdentityConflict},
		{"foreign root destination", strings.TrimSuffix(strings.Replace(good, `<div role=`, `<a href="https://example.test/jobs/view/111/" role=`, 1), `</div>`) + `</a>`, recovery.InvalidPlan},
		{"incomplete second card", good + nativeCardRecoveryHTML("112", "Second engineer", ""), recovery.Rejected},
		{"conflicting owned native link", strings.Replace(good, `<p>Adelaide</p>`, `<p>Adelaide</p><a href="https://www.linkedin.com/jobs/view/999/">Other listing</a>`, 1), recovery.IdentityConflict},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &recovery.MemoryStore{}
			model := &nativeCardRecoveryModel{}
			b := New(Config{UserID: "card-hold", RecoveryModel: model, RecoveryStore: store})
			html := nativeCardSearchHTML(tc.html)
			br := workerFixtureBrowser(t, func(string) string { return html })
			req := searchFixtureRequest("linkedin")
			page := navigateAndWait(t, br, req.ExpectedURL)
			_, err := b.recoverSearch(t.Context(), page, req)
			require.Error(t, err)
			// Local invalid proposals may exhaust; the underlying hold must remain.
			require.True(t, recovery.ErrorCode(err) == tc.code || recovery.ErrorCode(err) == recovery.Exhausted)
			require.Zero(t, model.verifications.Load())
		})
	}
}

func TestSearchCardSpansListings(t *testing.T) {
	div := func(ref, parent, id string) searchRecoveryNode {
		return searchRecoveryNode{Ref: ref, ParentRef: parent, Tag: "div", JobID: id}
	}
	for _, tc := range []struct {
		name  string
		nodes []searchRecoveryNode
		want  bool
	}{
		{"separate listings", []searchRecoveryNode{div("n0", "", ""), div("n1", "n0", "111"), div("n2", "n0", "222")}, true},
		{"nested contradictory marker", []searchRecoveryNode{div("n0", "", ""), div("n1", "n0", "111"), div("n2", "n1", "999")}, false},
		{"marker beside foreign link", []searchRecoveryNode{div("n0", "", "111"), {Ref: "n1", ParentRef: "n0", Tag: "a", Href: "https://www.linkedin.com/jobs/view/999/"}}, false},
		{"same listing twice", []searchRecoveryNode{div("n0", "", ""), div("n1", "n0", "111"), div("n2", "n0", "111")}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := searchRecoveryData{Nodes: tc.nodes}
			data.nodeIndex = indexSearchNodes(data.Nodes)
			require.Equal(t, tc.want, searchCardSpansListings(data, tc.nodes[0]))
		})
	}
}

func TestSearchRecovery_MultiListingCardIsRepairableNotARunHold(t *testing.T) {
	err := (&searchRecoveryAdapter{}).rejectPlan("card_owns_multiple_listings")
	require.Equal(t, recovery.InvalidPlan, recovery.ErrorCode(err))
	require.True(t, recovery.Recoverable(err))
	require.False(t, searchGlobalHold(t.Context(), err))
	require.True(t, searchGlobalHold(t.Context(), recovery.Fail(recovery.IdentityConflict, nil)))
}

func TestSearchRecovery_NativeWrapperAroundTwoListingsIsRepaired(t *testing.T) {
	model := &nativeCardRecoveryModel{wrapperFirst: true}
	b := New(Config{UserID: "wrapper-card", RecoveryModel: model, RecoveryStore: &recovery.MemoryStore{}})
	html := nativeCardSearchHTML(`<div data-testid="pair">` + nativeCardRecoveryHTML("111", "First engineer", "First employer") + nativeCardRecoveryHTML("112", "Second engineer", "Second employer") + `</div>`)
	br := workerFixtureBrowser(t, func(string) string { return html })
	req := searchFixtureRequest("linkedin")
	page := navigateAndWait(t, br, req.ExpectedURL)
	result, err := b.recoverSearch(t.Context(), page, req)
	require.NoError(t, err)
	require.Len(t, result.Jobs, 2)
	require.EqualValues(t, 2, model.proposals.Load())
	require.EqualValues(t, 1, model.verifications.Load())
}

func TestSearchRecovery_NativeCardFullPageWithinCaptureBudget(t *testing.T) {
	var cards strings.Builder
	for i := 0; i < 25; i++ {
		title, employer := fmt.Sprintf("Engineer number %d", i), fmt.Sprintf("Employer number %d", i)
		if i == 0 {
			title, employer = "First engineer", "First employer"
		}
		cards.WriteString(nativeCardRecoveryHTML(fmt.Sprint(1000+i), title, employer))
	}
	model := &nativeCardRecoveryModel{}
	b := New(Config{UserID: "full-card-page", RecoveryModel: model, RecoveryStore: &recovery.MemoryStore{}})
	br := workerFixtureBrowser(t, func(string) string { return nativeCardSearchHTML(cards.String()) })
	req := searchFixtureRequest("linkedin")
	page := navigateAndWait(t, br, req.ExpectedURL)
	result, err := b.recoverSearch(t.Context(), page, req)
	require.NoError(t, err) // The recovery engine enforces its 64 KiB snapshot cap.
	require.Len(t, result.Jobs, 25)
	require.Equal(t, "1024", result.Jobs[24].ID)
	require.Equal(t, "Employer number 24", result.Jobs[24].Company)
	require.True(t, result.Metrics.Learned)
}

func TestSearchRecovery_NativeDecorativeTitlesPreserveVisibleText(t *testing.T) {
	plain := nativeCardRecoveryHTML("111", "First engineer", "First employer")
	plain = strings.Replace(plain, `<span>First engineer</span>`, `<span>First engineer (Verified job)</span><span aria-hidden="true">First engineer<span> </span><span aria-hidden="true"><svg><title>private-icon-title</title></svg></span></span><span aria-hidden="true" style="display:none">private-hidden-title</span>`, 1)
	decorated := nativeCardRecoveryHTML("112", "Second engineer", "Second employer")
	decorated = strings.Replace(decorated, `<span>Second engineer</span>`, `<span></span><span aria-hidden="true"><span>Second engineer</span><span><svg><title>private-icon-title</title></svg></span></span>`, 1)
	hiddenCard := strings.Replace(nativeCardRecoveryHTML("999", "private-hidden-card", "private-hidden-employer"), `role="button"`, `role="button" aria-hidden="true"`, 1)
	html := nativeCardSearchHTML(plain + decorated + hiddenCard + `<span aria-hidden="true">private-outside-card</span>`)
	model := &nativeCardRecoveryModel{}
	b := New(Config{UserID: "decorative-card", RecoveryModel: model, RecoveryStore: &recovery.MemoryStore{}})
	br := workerFixtureBrowser(t, func(string) string { return html })
	req := searchFixtureRequest("linkedin")
	page := navigateAndWait(t, br, req.ExpectedURL)
	result, err := b.recoverSearch(t.Context(), page, req)
	require.NoError(t, err)
	require.Len(t, result.Jobs, 2)
	require.Equal(t, "First engineer", result.Jobs[0].Title)
	require.Equal(t, "Second engineer", result.Jobs[1].Title)
	state, err := page.Eval(`()=>JSON.stringify(globalThis.__jobifaiSearchRecoveryV1.data)`)
	require.NoError(t, err)
	for _, hidden := range []string{"private-hidden-title", "private-icon-title", "private-hidden-card", "private-hidden-employer", "private-outside-card"} {
		require.NotContains(t, state.Value.String(), hidden)
	}

	warmPlain := nativeCardRecoveryHTML("211", "Fresh engineer", "Fresh employer")
	warmPlain = strings.Replace(warmPlain, `<span>Fresh engineer</span>`, `<span>Selected, Fresh engineer (Verified job)</span><span aria-hidden="true">Fresh engineer<span> </span><span aria-hidden="true"><svg><title>private-icon-title</title></svg></span></span><span aria-hidden="true" style="display:none">private-hidden-title</span>`, 1)
	warmDecorated := nativeCardRecoveryHTML("212", "Another engineer", "Another employer")
	warmDecorated = strings.Replace(warmDecorated, `<span>Another engineer</span>`, `<span></span><span aria-hidden="true"><span>Another engineer</span><span><svg><title>private-icon-title</title></svg></span></span>`, 1)
	html = nativeCardSearchHTML(warmPlain + warmDecorated)
	require.NoError(t, page.Navigate(req.ExpectedURL))
	require.NoError(t, page.Timeout(5*time.Second).WaitLoad())
	b.cfg.RecoveryModel = nil
	warm, err := b.recoverSearch(t.Context(), page, req)
	require.NoError(t, err)
	require.Len(t, warm.Jobs, 2)
	require.Equal(t, "Fresh engineer", warm.Jobs[0].Title)
	require.Equal(t, "Another engineer", warm.Jobs[1].Title)
	require.Equal(t, 1, warm.Metrics.MethodHits)
	require.Zero(t, warm.Metrics.Proposals)

	detail := semanticLinkedInDescriptionFixture("")
	detail = strings.NewReplacer("123", "211", "Engineer", "Fresh engineer", "Acme", "Fresh employer").Replace(detail)
	html = detail
	require.NoError(t, page.Navigate(warm.Jobs[0].URL))
	require.NoError(t, page.Timeout(5*time.Second).WaitLoad())
	resolved, err := readLinkedInDescription(t.Context(), page, warm.Jobs[0])
	require.NoError(t, err)
	require.True(t, resolved.IdentityVerified)
	require.Equal(t, "Fresh engineer", resolved.Title)
	require.Equal(t, "Fresh employer", resolved.Company)
}

func TestNormalizeRecoveredLinkedInTitle_AnchoredPlatformAdornmentsOnly(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want string
	}{
		{"Senior Engineer", "Senior Engineer"},
		{"Senior Engineer (Verified job)", "Senior Engineer"},
		{"Selected, Senior Engineer (VERIFIED JOB)", "Senior Engineer"},
		{" selected,   Senior Engineer   (Verified job)  ", "Senior Engineer"},
		{"Selected Senior Engineer (Verified job)", "Selected Senior Engineer"},
		{"Senior (Verified job) Engineer", "Senior (Verified job) Engineer"},
		{"Senior Engineer (Verified job) contract", "Senior Engineer (Verified job) contract"},
	} {
		require.Equal(t, tc.want, normalizeRecoveredLinkedInTitle(tc.raw), tc.raw)
	}
}

func TestSearchRecovery_NativeCardRootLinkScope(t *testing.T) {
	req := searchFixtureRequest("linkedin")
	origin, err := searchOrigin(req.Platform, req.ExpectedURL)
	require.NoError(t, err)
	a := &searchRecoveryAdapter{request: req, scope: recovery.Scope{Origin: origin}}
	node := searchRecoveryNode{JobID: "111", Href: "https://www.linkedin.com/jobs/view/111/"}
	require.True(t, a.nativeCardLink(searchRecoveryData{URL: req.ExpectedURL}, node))
	for _, raw := range []string{"https://example.test/jobs/search/", "http://www.linkedin.com/jobs/search/", "https://www.linkedin.com:443/jobs/search/", "https://user@www.linkedin.com/jobs/search/"} {
		require.False(t, a.nativeCardLink(searchRecoveryData{URL: raw}, node))
	}
	node.JobID = "999"
	require.False(t, a.nativeCardLink(searchRecoveryData{URL: req.ExpectedURL}, node))
	a.request.Platform = "seek"
	node.JobID = "111"
	require.False(t, a.nativeCardLink(searchRecoveryData{URL: req.ExpectedURL}, node))
}

func TestSearchRecovery_ExplicitLinkMethodVersionCompatibility(t *testing.T) {
	data := searchRecoveryData{Nodes: []searchRecoveryNode{
		{Ref: "n0", Tag: "section", Role: "list"},
		{Ref: "n1", ParentRef: "n0", Tag: "article", Role: "article"},
		{Ref: "n2", ParentRef: "n1", Tag: "a", Href: "https://www.linkedin.com/jobs/view/111/", Text: "Engineer"},
		{Ref: "n3", ParentRef: "n1", Tag: "p", Text: "Employer"},
	}}
	p := searchRecoveryPlan{Mode: "results", ListRef: "n0", CardRef: "n1", TitleRef: "n2", LinkRef: "n2", CompanyRef: "n3"}
	compiled, err := compileSearchMethod(data, p)
	require.NoError(t, err)
	for _, version := range []int{1, 2, 3} {
		clone, err := json.Marshal(compiled)
		require.NoError(t, err)
		var method searchRecoveryMethod
		require.NoError(t, json.Unmarshal(clone, &method))
		method.Version = version
		if version < 3 {
			stripVersionThreeSearchSelectorFeatures(&method)
		}
		if version == 1 {
			flattened := map[string]searchRecoverySelector{"list": method.Selectors["list"]}
			for k, v := range method.Templates[0] {
				flattened[k] = v
			}
			method.Selectors = flattened
			method.Templates = nil
		}
		raw, err := json.Marshal(method)
		require.NoError(t, err)
		if version < 3 {
			for _, field := range []string{"native_job_id", "owns_listings", "can_next", "card_path"} {
				require.NotContains(t, string(raw), field)
			}
		}
		snapshotRaw, err := json.Marshal(data)
		require.NoError(t, err)
		bound, err := (&searchRecoveryAdapter{}).Bind(t.Context(), recovery.Snapshot{ID: "compat", Data: snapshotRaw}, recovery.Method{Definition: raw})
		require.NoError(t, err)
		plan, err := searchPlan(bound)
		require.NoError(t, err)
		require.Equal(t, "n2", searchTemplates(plan)[0].LinkRef)
	}
}

func TestSearchRecovery_StoredVersionTwoMethodReplaysThroughEngine(t *testing.T) {
	database := openMappingDB(t)
	const userID = "stored-v2-search"
	ensureRecoveryFixtureUser(t, database, userID)
	model := &searchFixtureModel{}
	b := New(Config{UserID: userID, AutomationRunID: "learn-v3", DB: database, RecoveryModel: model})
	html := searchFixtureHTML("linkedin", "111", "First engineer", "First employer", "article")
	br := workerFixtureBrowser(t, func(string) string { return html })
	req := searchFixtureRequest("linkedin")
	page := navigateAndWait(t, br, req.ExpectedURL)

	cold, err := b.recoverSearch(t.Context(), page, req)
	require.NoError(t, err)
	require.True(t, cold.Metrics.Learned)
	var signature, definition string
	require.NoError(t, database.QueryRow(
		"SELECT layout_signature,definition_json FROM automation_recovery_methods WHERE id=?",
		cold.MethodID,
	).Scan(&signature, &definition))
	var legacy searchRecoveryMethod
	require.NoError(t, json.Unmarshal([]byte(definition), &legacy))
	legacy.Version = 2
	stripVersionThreeSearchSelectorFeatures(&legacy)
	legacyRaw, err := json.Marshal(legacy)
	require.NoError(t, err)
	for _, field := range []string{"native_job_id", "owns_listings", "can_next", "card_path"} {
		require.NotContains(t, string(legacyRaw), field)
	}
	origin, err := searchOrigin(req.Platform, req.ExpectedURL)
	require.NoError(t, err)
	scope := recovery.Scope{Stage: recovery.Search, Platform: req.Platform, Origin: origin, UserID: userID}
	idInput, err := json.Marshal([]string{scope.Key(), signature, string(legacyRaw)})
	require.NoError(t, err)
	legacyID := fmt.Sprintf("arm1:%x", sha256.Sum256(idInput))
	_, err = database.Exec("DELETE FROM automation_recovery_methods WHERE user_id=?", userID)
	require.NoError(t, err)
	_, err = database.Exec(
		"INSERT INTO automation_recovery_methods(id,user_id,scope_key,layout_signature,version,definition_json,verification_kind,verified_at,state) VALUES(?,?,?,?,1,?,'independent_structure_v1',?,'active')",
		legacyID, userID, scope.Key(), signature, string(legacyRaw), time.Now().UTC().Format(time.RFC3339Nano),
	)
	require.NoError(t, err)

	html = searchFixtureHTML("linkedin", "222", "Fresh engineer", "Fresh employer", "article")
	require.NoError(t, page.Navigate(req.ExpectedURL))
	require.NoError(t, page.Timeout(5*time.Second).WaitLoad())
	b.cfg.RecoveryModel = nil
	warm, err := b.recoverSearch(t.Context(), page, req)
	require.NoError(t, err)
	require.Equal(t, legacyID, warm.MethodID)
	require.Equal(t, 1, warm.Metrics.MethodHits)
	require.Equal(t, "222", warm.Jobs[0].ID)
	require.Equal(t, "Fresh employer", warm.Jobs[0].Company)
}
