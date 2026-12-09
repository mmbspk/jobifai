package bot

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
	"github.com/google/uuid"
	"github.com/user/jobifai/internal/browser"
	"github.com/user/jobifai/internal/recovery"
)

type searchRecoveryRequest struct {
	Platform    string
	ExpectedURL string
	Keyword     string
	Location    string
	Filters     map[string]string
	// Action defaults to read. Advance permits only observed next/scroll controls.
	Action string
	Model  recovery.Model
	Store  recovery.Store
	Limits recovery.Limits

	criteriaReuse  *linkedInSearchCriteriaReuse
	criteriaCommit *linkedInSearchCriteriaCommit
}

type searchRecoveryNavigation struct {
	Kind       string `json:"kind"`
	Ref        string `json:"ref"`
	SnapshotID string `json:"snapshot_id"`
}

type searchRecoveryResult struct {
	Jobs        []linkedInJob             `json:"jobs,omitempty"`
	Empty       bool                      `json:"empty,omitempty"`
	End         bool                      `json:"end,omitempty"`
	Loading     bool                      `json:"loading,omitempty"`
	Advanced    bool                      `json:"advanced,omitempty"`
	Scrolled    bool                      `json:"scroll_progress,omitempty"`
	NeedsRescan bool                      `json:"needs_rescan,omitempty"`
	Navigation  *searchRecoveryNavigation `json:"navigation,omitempty"`
	Metrics     recovery.Metrics          `json:"-"`
	MethodID    string                    `json:"-"`
}

type searchRecoveryNode struct {
	Ref            string            `json:"ref"`
	ParentRef      string            `json:"parent_ref,omitempty"`
	Tag            string            `json:"tag"`
	Role           string            `json:"role,omitempty"`
	Text           string            `json:"text,omitempty"`
	Attributes     map[string]string `json:"attributes,omitempty"`
	Href           string            `json:"href,omitempty"`
	JobID          string            `json:"job_id,omitempty"`
	CardPath       string            `json:"card_path,omitempty"` // tag/sibling path inside the outer native card
	Truncated      bool              `json:"truncated,omitempty"`
	CanScroll      bool              `json:"can_scroll,omitempty"`
	DocumentScroll bool              `json:"document_scroll,omitempty"`
	CanNext        bool              `json:"can_next,omitempty"`
	Disabled       bool              `json:"disabled,omitempty"`
	Zero           bool              `json:"zero_results,omitempty"`
	Loading        bool              `json:"loading,omitempty"`
	End            bool              `json:"end_results,omitempty"`
	ScrollTop      float64           `json:"scroll_top,omitempty"`
	ScrollHeight   float64           `json:"scroll_height,omitempty"`
	ClientHeight   float64           `json:"client_height,omitempty"`
}

type searchRecoveryData struct {
	nodeIndex         map[string]searchRecoveryNode
	NativeNavigation  bool                 `json:"native_navigation,omitempty"`
	URL               string               `json:"url"`
	Nodes             []searchRecoveryNode `json:"nodes"`
	Loading           bool                 `json:"loading"`
	Truncated         bool                 `json:"truncated"`
	NavigationPending bool                 `json:"navigation_pending,omitempty"`
	CaptureNodes      int                  `json:"capture_nodes,omitempty"`
	CaptureDepth      int                  `json:"capture_depth,omitempty"`
	TruncationReason  string               `json:"truncation_reason,omitempty"`
}

type searchRecoveryTemplate struct {
	CardRef     string `json:"card_ref"`
	TitleRef    string `json:"title_ref"`
	CompanyRef  string `json:"company_ref"`
	LocationRef string `json:"location_ref,omitempty"`
	LinkRef     string `json:"link_ref"`
}
type searchRecoveryPlan struct {
	Templates   []searchRecoveryTemplate `json:"templates,omitempty"`
	Mode        string                   `json:"mode"`
	ListRef     string                   `json:"list_ref,omitempty"`
	CardRef     string                   `json:"card_ref,omitempty"`
	TitleRef    string                   `json:"title_ref,omitempty"`
	CompanyRef  string                   `json:"company_ref,omitempty"`
	LocationRef string                   `json:"location_ref,omitempty"`
	LinkRef     string                   `json:"link_ref,omitempty"`
	ZeroRef     string                   `json:"zero_ref,omitempty"`
	EndRef      string                   `json:"end_ref,omitempty"`
	ControlRef  string                   `json:"control_ref,omitempty"`
	Amount      int                      `json:"amount,omitempty"`
}

type searchRecoverySelector struct {
	Tag          string            `json:"tag"`
	Role         string            `json:"role,omitempty"`
	Attributes   map[string]string `json:"attributes,omitempty"`
	ParentTag    string            `json:"parent_tag,omitempty"`
	ParentRole   string            `json:"parent_role,omitempty"`
	NativeJobID  bool              `json:"native_job_id,omitempty"`
	OwnsListings bool              `json:"owns_listings,omitempty"`
	CanNext      bool              `json:"can_next,omitempty"`
	CardPath     string            `json:"card_path,omitempty"`
}
type searchRecoveryMethod struct {
	Templates []map[string]searchRecoverySelector `json:"templates,omitempty"`
	Version   int                                 `json:"version"`
	Mode      string                              `json:"mode"`
	Selectors map[string]searchRecoverySelector   `json:"selectors"`
	Amount    int                                 `json:"amount,omitempty"`
}

type searchRecoveryAdapter struct {
	bot                  *Bot
	page                 *rod.Page
	request              searchRecoveryRequest
	scope                recovery.Scope
	navigationPending    bool
	pendingIDs           string
	postActionSnapshotID string
	nativeNavigation     bool
	scrollControl        *rod.Element
	scrollBefore         float64
	scrollAmount         int
	postScrollRef        string
	lastCapture          searchRecoveryData
}

var searchListingID = regexp.MustCompile(`^/(?:jobs/view|job)/([0-9]+)(?:/|$)`)
var searchNumericJobID = regexp.MustCompile(`^[0-9]+$`)
var searchRefPattern = regexp.MustCompile(`^n[0-9]{1,4}$`)
var searchStableValue = regexp.MustCompile(`^[A-Za-z][A-Za-z _.-]{0,95}$`)

func searchOrigin(platform, raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" {
		return "", recovery.Fail(recovery.InvalidScope, nil)
	}
	host := strings.ToLower(u.Hostname())
	if platform == "linkedin" && (host == "linkedin.com" || host == "www.linkedin.com") {
		return "https://www.linkedin.com", nil
	}
	if platform == "seek" {
		switch host {
		case "au.seek.com", "seek.com.au", "www.seek.com.au", "seek.com", "www.seek.com":
			return "https://www.seek.com.au", nil
		case "nz.seek.com", "seek.co.nz", "www.seek.co.nz":
			return "https://www.seek.co.nz", nil
		}
	}
	return "", recovery.Fail(recovery.InvalidScope, nil)
}

func searchQueryMatches(req searchRecoveryRequest, current string) error {
	expected, err := url.Parse(req.ExpectedURL)
	if err != nil {
		return searchScopeMismatch("expected_url_invalid", "", err)
	}
	actual, err := url.Parse(current)
	if err != nil {
		return searchScopeMismatch("current_url_invalid", "", err)
	}
	wantedOrigin, err := searchOrigin(req.Platform, req.ExpectedURL)
	if err != nil {
		return err
	}
	actualOrigin, err := searchOrigin(req.Platform, current)
	if err != nil || wantedOrigin != actualOrigin {
		return searchScopeMismatch("origin_changed", "", err)
	}
	searchPath := func(path string) string {
		path = strings.TrimRight(strings.ToLower(path), "/")
		if req.Platform == "linkedin" && (path == "/jobs/search" || path == "/jobs/search-results") {
			return "linkedin_search"
		}
		return path
	}
	expectedQuery, actualQuery := expected.Query(), actual.Query()
	actualPath := actual.Path
	if req.Platform == "seek" {
		actualPath, actualQuery = normalizeSeekCanonicalSearch(expected, actual)
	}
	if searchPath(expected.Path) != searchPath(actualPath) || req.Platform == "linkedin" && searchPath(actualPath) != "linkedin_search" || req.Platform == "seek" && !strings.HasPrefix(strings.ToLower(actualPath), "/jobs") {
		return searchScopeMismatch("search_path_changed", "", nil)
	}
	ignored := map[string]bool{"start": true, "page": true, "pageNumber": true, "currentJobId": true, "origin": true, "refId": true, "trackingId": true, "ref": true, "referrer": true, "refresh": true, "referralSearchId": true}
	canonical := func(values []string) string {
		copy := append([]string(nil), values...)
		sort.Strings(copy)
		return strings.Join(copy, "\x00")
	}
	for key, values := range expectedQuery {
		if !ignored[key] && canonical(values) != canonical(actualQuery[key]) {
			return searchScopeMismatch("requested_query_changed", key, nil)
		}
	}
	for key, values := range actualQuery {
		if !ignored[key] && canonical(values) != canonical(expectedQuery[key]) {
			return searchScopeMismatch("unexpected_query_changed", key, nil)
		}
	}
	if strings.TrimSpace(req.Keyword) != "" && !strings.EqualFold(strings.TrimSpace(req.Keyword), strings.TrimSpace(expected.Query().Get("keywords"))) {
		return searchScopeMismatch("declared_keyword_mismatch", "keywords", nil)
	}
	if strings.TrimSpace(req.Location) != "" {
		located := expected.Query().Get("location") != "" || expected.Query().Get("geoId") != "" || expected.Query().Get("where") != "" || strings.Contains(strings.ToLower(expected.Path), "/in-")
		if !located {
			return searchScopeMismatch("requested_location_missing", "", nil)
		}
	}
	for key, value := range req.Filters {
		if actualQuery.Get(key) != value || expectedQuery.Get(key) != value {
			return searchScopeMismatch("requested_filter_changed", key, nil)
		}
	}
	return nil
}

// SEEK moves query-based keywords/where into its canonical native path. Only
// an exact rendering of the requested terms can supply an omitted query value;
// contradictory query values and every other filter remain independently checked.
func normalizeSeekCanonicalSearch(expected, actual *url.URL) (string, url.Values) {
	query := actual.Query()
	wanted := expected.Query()
	slug := func(value string) string { return strings.ToLower(strings.Join(strings.Fields(value), "-")) }
	keyword, where := wanted.Get("keywords"), wanted.Get("where")
	expectedPath := strings.TrimRight(strings.ToLower(expected.Path), "/")
	if keyword == "" || len(wanted["keywords"]) != 1 || strings.ContainsAny(keyword, "/"+string(rune(0x5c))) || strings.ContainsAny(where, "/"+string(rune(0x5c))) {
		return actual.Path, query
	}
	suffix := ""
	if where != "" && expectedPath == "/jobs" && len(wanted["where"]) == 1 {
		suffix = "/in-" + slug(where)
	} else if where == "" && strings.HasPrefix(expectedPath, "/jobs/in-") {
		suffix = strings.TrimPrefix(expectedPath, "/jobs")
	} else if expectedPath != "/jobs" || where != "" {
		return actual.Path, query
	}
	canonicalPath := "/" + slug(keyword) + "-jobs" + suffix
	if strings.TrimRight(strings.ToLower(actual.Path), "/") != canonicalPath {
		return actual.Path, query
	}
	if !query.Has("keywords") {
		query.Set("keywords", keyword)
	}
	if where != "" && !query.Has("where") {
		query.Set("where", where)
	}
	return expected.Path, query
}

// Scope failures must be diagnosable without recording the search values,
// applicant facts, current listing URL, or untrusted query parameter names.
func searchScopeMismatch(reason, key string, cause error) error {
	knownKeys := map[string]bool{"keywords": true, "location": true, "geoId": true, "where": true, "distance": true, "f_AL": true, "f_E": true, "f_WT": true, "f_TPR": true, "f_JT": true, "f_SAL": true, "sortBy": true, "sortmode": true, "salaryrange": true, "salarytype": true, "worktype": true, "workarrangement": true}
	if key != "" && !knownKeys[key] {
		key = "other_parameter"
	}
	raw, _ := json.Marshal(struct {
		Reason   string `json:"reason"`
		QueryKey string `json:"query_key,omitempty"`
	}{reason, key})
	return &recovery.Error{Code: recovery.InvalidScope, Cause: cause, Diagnostic: raw}
}

func sanitizedSearchURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	q := u.Query()
	for _, key := range []string{"origin", "refId", "trackingId", "ref", "referrer", "refresh"} {
		q.Del(key)
	}
	u.RawQuery, u.Fragment = q.Encode(), ""
	return u.String()
}

func (b *Bot) recoverSearch(ctx context.Context, page *rod.Page, req searchRecoveryRequest) (searchRecoveryResult, error) {
	var result searchRecoveryResult
	origin, err := searchOrigin(req.Platform, req.ExpectedURL)
	if err != nil {
		return result, err
	}
	if req.Action == "" {
		req.Action = "read"
	}
	if req.Action != "read" && req.Action != "advance" {
		return result, recovery.Fail(recovery.InvalidPlan, nil)
	}
	scope := recovery.Scope{Stage: recovery.Search, Platform: req.Platform, Origin: origin, UserID: b.cfg.UserID, RunID: b.cfg.AutomationRunID}
	adapter := &searchRecoveryAdapter{bot: b, page: page, request: req, scope: scope}
	store := req.Store
	if store == nil {
		store = b.cfg.RecoveryStore
	}
	if store == nil && b.cfg.DB != nil {
		store = &recovery.DBStore{DB: b.cfg.DB}
	}
	model := req.Model
	if model == nil {
		model = b.cfg.RecoveryModel
	}
	requestData, _ := json.Marshal(struct {
		ExpectedURL string `json:"expected_url"`
		Keyword     string `json:"keyword"`
		Location    string `json:"location"`
		Action      string `json:"action"`
	}{sanitizedSearchURL(req.ExpectedURL), req.Keyword, req.Location, req.Action})
	engine := recovery.Engine{Store: store, Model: model, Limits: req.Limits}
	out, err := engine.Recover(ctx, recovery.Request{Scope: scope, Failure: recovery.Failure{Code: recovery.Unrecognized}, Context: requestData}, adapter)
	result.Metrics, result.MethodID = out.Metrics, out.MethodID
	if err != nil {
		b.logSearchRecoveryFailure(req, err, out.Metrics, adapter.lastCapture)
		return result, err
	}
	if err = json.Unmarshal(out.Evidence.Output, &result); err != nil {
		return result, recovery.Fail(recovery.InvalidPlan, err)
	}
	result.Metrics, result.MethodID = out.Metrics, out.MethodID
	return result, nil
}

func (a *searchRecoveryAdapter) check(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := checkRecoveryBrowserGuard(ctx); err != nil {
		return err
	}
	if a.page == nil {
		return recovery.Fail(recovery.InvalidScope, nil)
	}
	if a.bot != nil && a.bot.stopped(ctx) {
		return context.Canceled
	}
	if a.bot != nil && a.bot.cfg.BrowserMeter != nil && !DestructiveActionAllowed(a.bot.cfg.BrowserMeter) {
		if err := a.bot.cfg.BrowserMeter.Err(); err != nil {
			return err
		}
		return recovery.Fail(recovery.BudgetExceeded, nil)
	}
	return nil
}

// CaptureNativeNext observes known native pagination for trusted execution only.
// It never supplies a compact snapshot to a model or activates a recipe.
func (a *searchRecoveryAdapter) CaptureNativeNext(ctx context.Context, request recovery.Request) (recovery.Snapshot, error) {
	if (a.request.Platform != "linkedin" && a.request.Platform != "seek") || a.request.Action != "advance" {
		return recovery.Snapshot{}, recovery.Fail(recovery.InvalidScope, nil)
	}
	a.nativeNavigation = true
	return a.Capture(ctx, request)
}

func (a *searchRecoveryAdapter) Capture(ctx context.Context, request recovery.Request) (recovery.Snapshot, error) {
	var out recovery.Snapshot
	if err := a.check(ctx); err != nil {
		return out, err
	}
	page := a.page.Context(ctx).Timeout(8 * time.Second)
	state, err := browser.PageLoginState(page, a.request.Platform)
	if err != nil {
		return out, recovery.Fail(recovery.InvalidScope, err)
	}
	if state == browser.LoginStateNo {
		return out, recovery.Fail(recovery.AuthRequired, nil)
	}
	info, err := page.Info()
	if err != nil {
		return out, recovery.Fail(recovery.InvalidScope, err)
	}
	if err = searchQueryMatches(a.request, info.URL); err != nil {
		return out, err
	}
	epoch := uuid.NewString()
	script := jsCaptureSearchRecovery
	if a.nativeNavigation {
		script = jsCaptureNativeSearchNavigation
	}
	value, err := page.Eval(script, epoch, a.request.Platform)
	if err != nil {
		return out, recovery.Fail(recovery.InvalidScope, err)
	}
	var captured struct {
		Auth     bool `json:"authenticated"`
		Apply    bool `json:"application"`
		Conflict bool `json:"identity_conflict"`
		searchRecoveryData
	}
	if err = json.Unmarshal([]byte(value.Value.String()), &captured); err != nil {
		return out, recovery.Fail(recovery.InvalidScope, err)
	}
	if captured.Apply {
		return out, recovery.Fail(recovery.InvalidScope, nil)
	}
	if !captured.Auth {
		return out, recovery.Fail(recovery.AuthRequired, nil)
	}
	if captured.Conflict {
		return out, recovery.Fail(recovery.IdentityConflict, nil)
	}
	data := captured.searchRecoveryData
	// Selector compilation asks ancestry questions for many nodes. Share the
	// immutable index across those checks instead of rebuilding it for each
	// pass-by-value searchRecoveryData copy.
	data.nodeIndex = indexSearchNodes(data.Nodes)
	a.lastCapture = data
	data.URL = sanitizedSearchURL(info.URL)
	data.NavigationPending = a.navigationPending
	if data.Truncated {
		metadata := searchRecoveryFailureMetadata(a.request, recovery.Fail(recovery.Unrecognized, nil), recovery.Metrics{}, data)
		diagnostic, _ := json.Marshal(metadata)
		if a.bot != nil {
			a.bot.logSearchRecoveryFailure(a.request, recovery.Fail(recovery.Unrecognized, nil), recovery.Metrics{Captures: 1}, data)
		}
		return out, recovery.FailWithDiagnostic(recovery.Unrecognized, diagnostic)
	}
	raw, _ := json.Marshal(data)
	var shapes []any
	var evidence []any
	for _, node := range data.Nodes {
		selector := searchSelector(data, node)
		var keys []string
		for key := range node.Attributes {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		// Observed attribute values are checked in a bound method, not used as
		// a cache namespace: renamed widgets must invalidate and repair, while
		// a different title/employer cannot change the structural signature.
		shapes = append(shapes, struct {
			Tag, Role, ParentTag, ParentRole string
			Attributes                       []string
		}{selector.Tag, selector.Role, selector.ParentTag, selector.ParentRole, keys})
		evidence = append(evidence, struct {
			Selector                              searchRecoverySelector
			Text, Href, JobID                     string
			Disabled, Loading, Zero, End          bool
			ScrollTop, ScrollHeight, ClientHeight float64
		}{selector, node.Text, node.Href, node.JobID, node.Disabled, node.Loading, node.Zero, node.End, node.ScrollTop, node.ScrollHeight, node.ClientHeight})
	}
	// A set makes repeated rows and different current job counts compatible.
	shapeSet := map[string]bool{}
	for _, shape := range shapes {
		shapeSet[recovery.Signature(shape)] = true
	}
	var ordered []string
	for shape := range shapeSet {
		ordered = append(ordered, shape)
	}
	sort.Strings(ordered)
	out = recovery.Snapshot{ID: epoch, Scope: request.Scope, Signature: recovery.Signature([]any{a.request.Action, ordered}), EvidenceKey: recovery.Signature([]any{data.URL, data.Loading, data.NavigationPending, evidence}), Data: raw}
	return out, nil
}

func searchDecode(raw json.RawMessage, target any) error {
	if len(raw) == 0 || len(raw) > 65536 {
		return recoverySchemaFailure(recovery.InvalidPlan, "search_json_size_invalid", nil)
	}
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return recoverySchemaFailure(recovery.InvalidPlan, "search_json_schema_invalid", err)
	}
	if decoder.Decode(new(any)) != io.EOF {
		return recoverySchemaFailure(recovery.InvalidPlan, "search_json_trailing_value", nil)
	}
	return nil
}

func (a *searchRecoveryAdapter) rejectPlan(reason string) error {
	if a.bot != nil {
		a.bot.log.Warn().Str("platform", a.request.Platform).Str("validation_reason", reason).Msg("search: recovery plan failed validation")
	}
	diagnostic, _ := json.Marshal(map[string]string{"reason": reason})
	return recovery.FailWithDiagnostic(recovery.InvalidPlan, diagnostic)
}
func searchData(snapshot recovery.Snapshot) (searchRecoveryData, error) {
	var data searchRecoveryData
	err := searchDecode(snapshot.Data, &data)
	data.nodeIndex = indexSearchNodes(data.Nodes)
	return data, err
}
func indexSearchNodes(nodes []searchRecoveryNode) map[string]searchRecoveryNode {
	index := make(map[string]searchRecoveryNode, len(nodes))
	for _, node := range nodes {
		if _, exists := index[node.Ref]; !exists {
			index[node.Ref] = node
		}
	}
	return index
}
func searchPlan(plan recovery.Plan) (searchRecoveryPlan, error) {
	var p searchRecoveryPlan
	err := searchDecode(plan.Data, &p)
	return p, err
}
func searchNode(data searchRecoveryData, ref string) (searchRecoveryNode, bool) {
	if data.nodeIndex != nil {
		node, ok := data.nodeIndex[ref]
		return node, ok
	}
	for _, node := range data.Nodes {
		if node.Ref == ref {
			return node, true
		}
	}
	return searchRecoveryNode{}, false
}
func searchWithin(data searchRecoveryData, ref, ancestor string) bool {
	if data.nodeIndex == nil {
		data.nodeIndex = indexSearchNodes(data.Nodes)
	}
	for depth := 0; depth <= len(data.Nodes); depth++ {
		if ref == ancestor {
			return true
		}
		node, ok := searchNode(data, ref)
		if !ok || node.ParentRef == "" {
			return false
		}
		ref = node.ParentRef
	}
	return false
}
func searchScrollOwnsListings(data searchRecoveryData, scroll searchRecoveryNode) bool {
	for _, node := range data.Nodes {
		if (node.JobID != "" || node.Href != "") && searchWithin(data, node.Ref, scroll.Ref) {
			return true
		}
	}
	return false
}
func searchSelector(data searchRecoveryData, node searchRecoveryNode) searchRecoverySelector {
	selector := searchRecoverySelector{Tag: node.Tag, Role: node.Role, Attributes: map[string]string{}, NativeJobID: node.JobID != "", OwnsListings: searchNodeOwnsListings(data, node), CanNext: node.CanNext, CardPath: node.CardPath}
	letters := func(value string) string {
		return strings.Map(func(r rune) rune {
			if r >= 'A' && r <= 'Z' {
				return r + ('a' - 'A')
			}
			if r >= 'a' && r <= 'z' {
				return r
			}
			return -1
		}, value)
	}
	for key, value := range node.Attributes {
		if !searchStableValue.MatchString(value) {
			continue
		}
		private := false
		for _, observed := range data.Nodes {
			fact := letters(observed.Text)
			if len(fact) >= 3 && strings.Contains(letters(value), fact) {
				private = true
				break
			}
		}
		if !private {
			selector.Attributes[key] = value
		}
	}
	if parent, ok := searchNode(data, node.ParentRef); ok {
		selector.ParentTag, selector.ParentRole = parent.Tag, parent.Role
	}
	return selector
}
func searchSelectorMatches(data searchRecoveryData, selector searchRecoverySelector, node searchRecoveryNode) bool {
	if selector.Tag == "" || node.Tag != selector.Tag || node.Role != selector.Role {
		return false
	}
	if selector.NativeJobID && node.JobID == "" {
		return false
	}
	if selector.OwnsListings && !searchNodeOwnsListings(data, node) {
		return false
	}
	if selector.CanNext && !node.CanNext {
		return false
	}
	if selector.CardPath != "" && selector.CardPath != node.CardPath {
		return false
	}
	for key, value := range selector.Attributes {
		if node.Attributes[key] != value {
			return false
		}
	}
	if selector.ParentTag != "" {
		parent, ok := searchNode(data, node.ParentRef)
		if !ok || parent.Tag != selector.ParentTag || parent.Role != selector.ParentRole {
			return false
		}
	}
	return true
}

func searchNodeOwnsListings(data searchRecoveryData, node searchRecoveryNode) bool {
	for _, candidate := range data.Nodes {
		if (candidate.JobID != "" || candidate.Href != "") && searchWithin(data, candidate.Ref, node.Ref) {
			return true
		}
	}
	return false
}
func searchMatches(data searchRecoveryData, selector searchRecoverySelector, within string) []searchRecoveryNode {
	var matches []searchRecoveryNode
	for _, node := range data.Nodes {
		if searchSelectorMatches(data, selector, node) && (within == "" || searchWithin(data, node.Ref, within)) {
			matches = append(matches, node)
		}
	}
	return matches
}

func searchTemplateRefs(t searchRecoveryTemplate) map[string]string {
	return map[string]string{"card": t.CardRef, "title": t.TitleRef, "company": t.CompanyRef, "location": t.LocationRef, "link": t.LinkRef}
}
func searchTemplates(p searchRecoveryPlan) []searchRecoveryTemplate {
	if len(p.Templates) > 0 {
		return p.Templates
	}
	if p.CardRef == "" {
		return nil
	}
	return []searchRecoveryTemplate{{p.CardRef, p.TitleRef, p.CompanyRef, p.LocationRef, p.LinkRef}}
}
func searchPlanRefs(p searchRecoveryPlan) map[string]string {
	refs := map[string]string{"list": p.ListRef, "card": p.CardRef, "title": p.TitleRef, "company": p.CompanyRef, "location": p.LocationRef, "link": p.LinkRef, "zero": p.ZeroRef, "end": p.EndRef, "control": p.ControlRef}
	for i, t := range p.Templates {
		for key, ref := range searchTemplateRefs(t) {
			refs[fmt.Sprintf("template%d_%s", i, key)] = ref
		}
	}
	return refs
}
func compileSearchMethod(data searchRecoveryData, plan searchRecoveryPlan) (searchRecoveryMethod, error) {
	method := searchRecoveryMethod{Version: 3, Mode: plan.Mode, Amount: plan.Amount, Selectors: map[string]searchRecoverySelector{}}
	for key, ref := range map[string]string{"list": plan.ListRef, "zero": plan.ZeroRef, "end": plan.EndRef, "control": plan.ControlRef} {
		if ref == "" {
			continue
		}
		node, ok := searchNode(data, ref)
		if !ok {
			return method, recovery.Fail(recovery.Stale, nil)
		}
		method.Selectors[key] = searchSelector(data, node)
	}
	canonical := map[string]map[string]searchRecoverySelector{}
	for _, t := range searchTemplates(plan) {
		selectors := map[string]searchRecoverySelector{}
		for key, ref := range searchTemplateRefs(t) {
			if ref == "" {
				continue
			}
			node, ok := searchNode(data, ref)
			if !ok {
				return method, recovery.Fail(recovery.Stale, nil)
			}
			selectors[key] = searchSelector(data, node)
		}
		canonical[recovery.Signature(selectors)] = selectors
	}
	var keys []string
	for key := range canonical {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		method.Templates = append(method.Templates, canonical[key])
	}
	return method, nil
}
func bindSearchSelectors(data searchRecoveryData, selectors map[string]searchRecoverySelector, list string) (searchRecoveryTemplate, error) {
	for _, card := range searchMatches(data, selectors["card"], list) {
		refs := map[string]string{"card": card.Ref}
		valid := true
		for _, key := range []string{"title", "company", "location", "link"} {
			selector, ok := selectors[key]
			if !ok {
				continue
			}
			matches := searchMatches(data, selector, card.Ref)
			if len(matches) != 1 {
				valid = false
				break
			}
			refs[key] = matches[0].Ref
		}
		if valid {
			return searchRecoveryTemplate{refs["card"], refs["title"], refs["company"], refs["location"], refs["link"]}, nil
		}
	}
	if data.Loading {
		return searchRecoveryTemplate{}, recovery.Fail(recovery.Stale, nil)
	}
	return searchRecoveryTemplate{}, recovery.Fail(recovery.Rejected, nil)
}
func bindSearchMethod(data searchRecoveryData, method searchRecoveryMethod) (searchRecoveryPlan, error) {
	plan := searchRecoveryPlan{Mode: method.Mode, Amount: method.Amount}
	refs := map[string]string{}
	for _, key := range []string{"list", "zero", "end", "control"} {
		selector, ok := method.Selectors[key]
		if !ok {
			continue
		}
		matches := searchMatches(data, selector, "")
		if len(matches) == 0 {
			if data.Loading {
				return plan, recovery.Fail(recovery.Stale, nil)
			}
			return plan, recovery.Fail(recovery.Rejected, nil)
		}
		if len(matches) != 1 {
			return plan, recovery.Fail(recovery.Rejected, nil)
		}
		refs[key] = matches[0].Ref
	}
	plan.ListRef, plan.ZeroRef, plan.EndRef, plan.ControlRef = refs["list"], refs["zero"], refs["end"], refs["control"]
	templates := method.Templates
	if method.Version == 1 && method.Mode == "results" {
		templates = []map[string]searchRecoverySelector{method.Selectors}
	}
	for _, selectors := range templates {
		t, err := bindSearchSelectors(data, selectors, plan.ListRef)
		if err != nil {
			return plan, err
		}
		plan.Templates = append(plan.Templates, t)
	}
	return plan, nil
}
func (a *searchRecoveryAdapter) Bind(_ context.Context, snapshot recovery.Snapshot, method recovery.Method) (recovery.Plan, error) {
	var definition searchRecoveryMethod
	if err := searchDecode(method.Definition, &definition); err != nil {
		return recovery.Plan{}, err
	}
	if definition.Version != 1 && definition.Version != 2 && definition.Version != 3 {
		return recovery.Plan{}, recovery.Fail(recovery.InvalidPlan, nil)
	}
	data, err := searchData(snapshot)
	if err != nil {
		return recovery.Plan{}, err
	}
	bound, err := bindSearchMethod(data, definition)
	if err != nil {
		return recovery.Plan{}, err
	}
	raw, _ := json.Marshal(bound)
	return recovery.Plan{SnapshotID: snapshot.ID, Data: raw}, nil
}

func (a *searchRecoveryAdapter) Validate(ctx context.Context, snapshot recovery.Snapshot, plan recovery.Plan) error {
	if err := a.check(ctx); err != nil {
		return err
	}
	if snapshot.Scope != a.scope || plan.SnapshotID != snapshot.ID {
		return recovery.Fail(recovery.Stale, nil)
	}
	data, err := searchData(snapshot)
	if err != nil {
		return err
	}
	if err = searchQueryMatches(a.request, data.URL); err != nil {
		return err
	}
	p, err := searchPlan(plan)
	if err != nil {
		if a.bot != nil {
			a.bot.log.Warn().Str("platform", a.request.Platform).Str("validation_reason", "plan_schema_invalid").Msg("search: recovery plan failed validation")
		}
		return err
	}
	if data.NativeNavigation {
		if !a.nativeNavigation || (p.Mode != "next" && p.Mode != "end") {
			return a.rejectPlan("native_navigation_mode_invalid")
		}
		if p.Mode == "next" {
			control, ok := searchNode(data, p.ControlRef)
			if !ok || !control.CanNext || (control.Tag != "button" && control.Tag != "a") || (a.request.Platform == "linkedin" && (control.Tag != "button" || control.Attributes["aria-label"] != "View next page" && control.Attributes["data-testid"] != "pagination-controls-next-button-visible")) {
				return a.rejectPlan("native_next_control_invalid")
			}
		}
	}
	for _, ref := range searchPlanRefs(p) {
		if ref != "" {
			node, ok := searchNode(data, ref)
			if !searchRefPattern.MatchString(ref) || !ok || node.Truncated {
				return a.rejectPlan("reference_missing_or_truncated")
			}
		}
	}
	if a.request.Action == "read" && (p.Mode == "next" || p.Mode == "scroll" || p.Mode == "end") {
		return a.rejectPlan("read_action_cannot_advance")
	}
	if a.request.Action == "advance" && p.Mode == "results" {
		return a.rejectPlan("advance_action_cannot_extract")
	}
	if p.Mode != "scroll" && p.Mode != "wait" && p.Amount != 0 {
		return a.rejectPlan("amount_not_allowed_for_mode")
	}
	if len(p.Templates) > 8 || len(p.Templates) > 0 && (p.CardRef != "" || p.TitleRef != "" || p.CompanyRef != "" || p.LocationRef != "" || p.LinkRef != "") {
		return a.rejectPlan("template_schema_conflict")
	}
	if p.Mode != "results" && (len(p.Templates) > 0 || p.ListRef != "" || p.CardRef != "" || p.TitleRef != "" || p.CompanyRef != "" || p.LocationRef != "" || p.LinkRef != "") {
		return a.rejectPlan("result_refs_not_allowed_for_mode")
	}
	if p.Mode != "results" && p.Mode != "next" && p.Mode != "scroll" && p.ControlRef != "" || p.Mode != "empty" && p.ZeroRef != "" || p.Mode != "end" && p.Mode != "results" && p.EndRef != "" {
		return a.rejectPlan("control_refs_not_allowed_for_mode")
	}
	switch p.Mode {
	case "results":
		if data.Loading {
			return recovery.Fail(recovery.Stale, nil)
		}
		if p.ListRef == "" || len(searchTemplates(p)) == 0 {
			return a.rejectPlan("result_list_or_template_missing")
		}
		for _, t := range searchTemplates(p) {
			if t.CardRef == "" || t.TitleRef == "" || t.CompanyRef == "" || t.LinkRef == "" || t.TitleRef == t.CompanyRef || t.CardRef == p.ListRef || !searchWithin(data, t.CardRef, p.ListRef) {
				return a.rejectPlan("card_not_owned_by_list")
			}
			for _, ref := range []string{t.TitleRef, t.CompanyRef, t.LocationRef} {
				if ref != "" && (ref == t.CardRef || !searchWithin(data, ref, t.CardRef)) {
					return a.rejectPlan("field_not_owned_by_card")
				}
			}
			link, _ := searchNode(data, t.LinkRef)
			if !searchWithin(data, t.LinkRef, t.CardRef) || t.LinkRef == t.CardRef && !a.nativeCardLink(data, link) {
				return a.rejectPlan("field_not_owned_by_card")
			}
		}
		jobs, err := a.extract(data, p)
		if err != nil {
			return err
		}
		if len(jobs) == 0 {
			return recovery.Fail(recovery.Rejected, nil)
		}
		if p.ControlRef != "" {
			node, _ := searchNode(data, p.ControlRef)
			if !node.CanNext || node.Disabled {
				return a.rejectPlan("result_next_control_invalid")
			}
		}
		if p.EndRef != "" {
			node, _ := searchNode(data, p.EndRef)
			if !node.End {
				return recovery.Fail(recovery.Rejected, nil)
			}
		}
	case "empty":
		node, ok := searchNode(data, p.ZeroRef)
		if !ok || !node.Zero || data.Loading || searchJobIDs(data) != "" {
			return recovery.Fail(recovery.Rejected, nil)
		}
	case "end":
		node, ok := searchNode(data, p.EndRef)
		if !ok || !node.End || data.Loading {
			return recovery.Fail(recovery.Rejected, nil)
		}
	case "next":
		node, ok := searchNode(data, p.ControlRef)
		if !ok || !node.CanNext || node.Disabled || data.NavigationPending {
			return a.rejectPlan("next_control_invalid_or_pending")
		}
	case "scroll":
		node, ok := searchNode(data, p.ControlRef)
		if !ok || !node.CanScroll || data.Loading || data.NavigationPending || p.Amount < 1 || p.Amount > 1000 || node.ScrollTop+node.ClientHeight >= node.ScrollHeight-1 || !searchScrollOwnsListings(data, node) {
			return a.rejectPlan("scroll_control_invalid_or_pending")
		}
	case "wait":
		if !data.Loading && !data.NavigationPending || p.Amount < 1 || p.Amount > 1500 {
			return a.rejectPlan("wait_requires_loading_and_bounded_amount")
		}
	default:
		return a.rejectPlan("mode_unsupported")
	}
	return nil
}

// A card root can stand in for its listing link only when the current capture
// independently observed a numeric native ID and its matching LinkedIn URL.
// This exception grants reading only; application controls have their own guards.
func (a *searchRecoveryAdapter) nativeCardLink(data searchRecoveryData, node searchRecoveryNode) bool {
	if a.request.Platform != "linkedin" || node.JobID == "" {
		return false
	}
	current, err := url.Parse(data.URL)
	if err != nil {
		return false
	}
	origin, err := searchOrigin("linkedin", data.URL)
	return err == nil && origin == a.scope.Origin && node.Href == current.Scheme+"://"+current.Host+"/jobs/view/"+node.JobID+"/" && searchNumericJobID.MatchString(node.JobID)
}

// LinkedIn includes selection state and its verification badge in the
// accessible card title while rendering the actual listing title separately.
// Strip only those anchored platform adornments at the recovered-card boundary;
// text containing the same words anywhere else remains part of the job title.
func normalizeRecoveredLinkedInTitle(raw string) string {
	title := strings.TrimSpace(deduplicateTitle(raw))
	const selected = "selected,"
	if len(title) >= len(selected) && strings.EqualFold(title[:len(selected)], selected) {
		title = strings.TrimSpace(title[len(selected):])
	}
	const verified = "(verified job)"
	if len(title) >= len(verified) && strings.EqualFold(title[len(title)-len(verified):], verified) {
		title = strings.TrimSpace(title[:len(title)-len(verified)])
	}
	return title
}

// searchCardSpansListings reports whether a card contains native ID markers with
// different IDs in separate subtrees, i.e. it wraps several listings. A marker
// nested inside another marker, or a marker beside a foreign link, is not this.
func searchCardSpansListings(data searchRecoveryData, card searchRecoveryNode) bool {
	var markers []searchRecoveryNode
	for _, node := range data.Nodes {
		if node.JobID != "" && searchWithin(data, node.Ref, card.Ref) {
			markers = append(markers, node)
		}
	}
	for i, x := range markers {
		for _, y := range markers[i+1:] {
			if x.JobID != y.JobID && !searchWithin(data, x.Ref, y.Ref) && !searchWithin(data, y.Ref, x.Ref) {
				return true
			}
		}
	}
	return false
}

func (a *searchRecoveryAdapter) extract(data searchRecoveryData, p searchRecoveryPlan) ([]linkedInJob, error) {
	method, err := compileSearchMethod(data, p)
	if err != nil {
		return nil, err
	}
	// Every observed native listing must be represented. A heterogeneous row or
	// missing required field is an unresolved structure, never a partial success.
	expected := map[string]bool{}
	for _, id := range strings.Split(searchJobIDs(data), ",") {
		if id != "" {
			expected[id] = true
		}
	}
	byCard := map[string]linkedInJob{}
	covered := map[string]bool{}
	for _, selectors := range method.Templates {
		for _, card := range searchMatches(data, selectors["card"], p.ListRef) {
			ownedIDs := map[string]bool{}
			for _, node := range data.Nodes {
				if searchWithin(data, node.Ref, card.Ref) {
					if node.JobID != "" {
						ownedIDs[node.JobID] = true
					}
					u, _ := url.Parse(node.Href)
					if u != nil {
						if m := searchListingID.FindStringSubmatch(u.Path); len(m) == 2 {
							ownedIDs[m[1]] = true
						}
					}
				}
			}
			if len(ownedIDs) == 0 {
				continue
			}
			if len(ownedIDs) != 1 {
				// A wrapper around several separate listings is a repairable plan
				// error; contradictory evidence inside one listing stays a hold.
				if searchCardSpansListings(data, card) {
					return nil, a.rejectPlan("card_owns_multiple_listings")
				}
				return nil, recovery.Fail(recovery.IdentityConflict, nil)
			}
			values := map[string]searchRecoveryNode{}
			valid := true
			for _, key := range []string{"title", "company", "link", "location"} {
				selector, exists := selectors[key]
				if !exists {
					continue
				}
				matches := searchMatches(data, selector, card.Ref)
				if len(matches) != 1 || matches[0].Truncated {
					valid = false
					break
				}
				if matches[0].Ref == card.Ref && (key != "link" || !a.nativeCardLink(data, matches[0])) {
					valid = false
					break
				}
				values[key] = matches[0]
			}
			if !valid {
				continue
			} // Another explicitly observed template may own this row.
			href := values["link"].Href
			u, parseErr := url.Parse(href)
			if href == "" || parseErr != nil {
				continue
			}
			m := searchListingID.FindStringSubmatch(u.Path)
			origin, originErr := searchOrigin(a.request.Platform, href)
			if len(m) != 2 || originErr != nil || origin != a.scope.Origin {
				continue
			}
			id := m[1]
			for _, node := range data.Nodes {
				if node.JobID != "" && (searchWithin(data, node.Ref, card.Ref) || searchWithin(data, card.Ref, node.Ref) && searchWithin(data, node.Ref, p.ListRef)) && node.JobID != id {
					return nil, recovery.Fail(recovery.IdentityConflict, nil)
				}
			}
			title := deduplicateTitle(values["title"].Text)
			if a.request.Platform == "linkedin" {
				title = normalizeRecoveredLinkedInTitle(title)
			}
			if !ownedIDs[id] || title == "" || strings.TrimSpace(values["company"].Text) == "" {
				continue
			}
			// Scope normalizes same-country host aliases for recipe reuse,
			// but navigation keeps the exact observed authenticated host.
			canonical := href
			job := linkedInJob{ID: id, Title: title, Company: strings.TrimSpace(values["company"].Text), Location: strings.TrimSpace(values["location"].Text), URL: canonical}
			for _, node := range data.Nodes {
				if searchWithin(data, node.Ref, card.Ref) {
					text := strings.ToLower(strings.TrimSpace(node.Text))
					job.EasyApply = job.EasyApply || text == "easy apply" || text == "quick apply"
					job.AlreadyApplied = job.AlreadyApplied || text == "applied" || strings.HasPrefix(text, "you applied") || strings.HasPrefix(text, "applied on ")
				}
			}
			if previous, exists := byCard[card.Ref]; exists && previous != job {
				return nil, recovery.Fail(recovery.Rejected, nil)
			}
			byCard[card.Ref] = job
			covered[id] = true
		}
	}
	if len(covered) != len(expected) {
		var missing []string
		for id := range expected {
			if !covered[id] {
				missing = append(missing, id)
			}
		}
		sort.Strings(missing)
		diagnostic, _ := json.Marshal(struct {
			Reason     string   `json:"reason"`
			MissingIDs []string `json:"missing_native_listing_ids"`
		}{"incomplete_listing_coverage", missing})
		return nil, recovery.FailWithDiagnostic(recovery.Rejected, diagnostic)
	}
	var jobs []linkedInJob
	seen := map[string]linkedInJob{}
	for _, node := range data.Nodes {
		if job, ok := byCard[node.Ref]; ok {
			if previous, exists := seen[job.ID]; exists {
				if previous != job {
					return nil, recovery.Fail(recovery.IdentityConflict, nil)
				}
				continue
			}
			seen[job.ID] = job
			jobs = append(jobs, job)
		}
	}
	if len(jobs) > 50 {
		return nil, recovery.Fail(recovery.Unrecognized, nil)
	}
	return jobs, nil
}
func searchJobIDs(data searchRecoveryData) string {
	set := map[string]bool{}
	for _, node := range data.Nodes {
		if node.JobID != "" {
			set[node.JobID] = true
		}
		if node.Href != "" {
			u, err := url.Parse(node.Href)
			if err == nil {
				if m := searchListingID.FindStringSubmatch(u.Path); len(m) == 2 {
					set[m[1]] = true
				}
			}
		}
	}
	var ids []string
	for id := range set {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return strings.Join(ids, ",")
}

func (a *searchRecoveryAdapter) PlanKey(_ context.Context, snapshot recovery.Snapshot, plan recovery.Plan) (string, error) {
	if a.nativeNavigation {
		return "", recovery.Fail(recovery.InvalidPlan, nil)
	}
	data, err := searchData(snapshot)
	if err != nil {
		return "", err
	}
	p, err := searchPlan(plan)
	if err != nil {
		return "", err
	}
	method, err := compileSearchMethod(data, p)
	return recovery.Signature(method), err
}
func (*searchRecoveryAdapter) ActionCount(_ context.Context, _ recovery.Snapshot, plan recovery.Plan) (int, error) {
	p, err := searchPlan(plan)
	if err != nil {
		return 0, err
	}
	if p.Mode == "next" || p.Mode == "scroll" || p.Mode == "wait" {
		return 1, nil
	}
	return 0, nil
}

func (a *searchRecoveryAdapter) nextPoint(ctx context.Context, control *rod.Element) (*proto.Point, error) {
	if a.request.Platform == "linkedin" && !a.page.IsIframe() {
		// CDP can report this button's own ::after overlay as a different
		// node. Resolve its actual DOM receiver, as native Apply already does.
		return linkedInNativeClickPoint(ctx, control)
	}
	return control.Context(ctx).Interactable()
}

func (a *searchRecoveryAdapter) Execute(ctx context.Context, snapshot recovery.Snapshot, plan recovery.Plan) (recovery.Evidence, error) {
	if err := a.check(ctx); err != nil {
		return recovery.Evidence{}, err
	}
	data, err := searchData(snapshot)
	if err != nil {
		return recovery.Evidence{}, err
	}
	p, err := searchPlan(plan)
	if err != nil {
		return recovery.Evidence{}, err
	}
	info, err := a.page.Context(ctx).Info()
	if err != nil {
		return recovery.Evidence{}, err
	}
	if err = searchQueryMatches(a.request, info.URL); err != nil {
		return recovery.Evidence{}, err
	}
	probe, err := a.page.Context(ctx).Eval(jsCheckSearchRecovery, snapshot.ID)
	if err != nil || probe == nil || !probe.Value.Bool() {
		return recovery.Evidence{}, recovery.Fail(recovery.Stale, err)
	}
	result := searchRecoveryResult{}
	switch p.Mode {
	case "results":
		result.Jobs, err = a.extract(data, p)
		if err != nil {
			return recovery.Evidence{}, err
		}
		result.End = p.EndRef != ""
	case "empty":
		result.Empty = true
	case "end":
		result.End = true
	case "next", "scroll", "wait":
		before := searchJobIDs(data)
		if a.navigationPending {
			before = a.pendingIDs
		}
		if p.Mode == "wait" {
			select {
			case <-ctx.Done():
				return recovery.Evidence{}, ctx.Err()
			case <-time.After(time.Duration(p.Amount) * time.Millisecond):
			}
		}
		if p.Mode == "scroll" {
			if err = a.check(ctx); err != nil {
				return recovery.Evidence{}, err
			}
			node, _ := searchNode(data, p.ControlRef)
			a.scrollControl, err = a.page.Context(ctx).ElementByJS(rod.Eval(jsSearchRecoveryScrollElement, snapshot.ID, p.ControlRef))
			if err != nil {
				return recovery.Evidence{}, recovery.Fail(recovery.Stale, err)
			}
			a.scrollBefore, a.scrollAmount, a.postScrollRef = node.ScrollTop, p.Amount, ""
			a.navigationPending, a.pendingIDs = true, before
			value, e := a.page.Context(ctx).Eval(jsScrollSearchRecovery, snapshot.ID, p.ControlRef, p.Amount)
			if e != nil || value == nil || !value.Value.Bool() {
				return recovery.Evidence{}, recovery.Fail(recovery.Stale, e)
			}
		}
		if p.Mode == "next" {
			preflight, cancelPreflight := context.WithTimeout(ctx, 5*time.Second)
			defer cancelPreflight()
			control, e := a.page.Context(preflight).Sleeper(rod.NotFoundSleeper).ElementByJS(rod.Eval(jsSearchRecoveryElement, snapshot.ID, p.ControlRef))
			if e != nil {
				return recovery.Evidence{}, recovery.Fail(recovery.Stale, e)
			}
			// Native SDUI can freeze RAF or replace an off-screen control.
			// Scroll synchronously, then verify the fresh owned control; never
			// wait indefinitely on the stale node's animation/visibility.
			if _, e = control.Context(preflight).Eval(`()=>{this.scrollIntoView({block:'center',behavior:'instant'});return true;}`); e != nil {
				return recovery.Evidence{}, recovery.Fail(recovery.Stale, e)
			}
			point, e := a.nextPoint(preflight, control)
			if e != nil {
				return recovery.Evidence{}, recovery.Fail(recovery.Stale, e)
			}
			if e = moveBoundedMouse(preflight, a.page, *point); e != nil {
				return recovery.Evidence{}, e
			}
			if e = a.check(preflight); e != nil {
				return recovery.Evidence{}, e
			}
			currentURL, e := a.page.Context(preflight).Info()
			if e != nil {
				return recovery.Evidence{}, e
			}
			if e = searchQueryMatches(a.request, currentURL.URL); e != nil {
				return recovery.Evidence{}, e
			}
			point, e = a.nextPoint(preflight, control)
			if e != nil {
				return recovery.Evidence{}, recovery.Fail(recovery.Stale, e)
			}
			current, e := a.page.Context(preflight).Eval(jsCheckSearchRecovery, snapshot.ID)
			if e != nil || current == nil || !current.Value.Bool() {
				return recovery.Evidence{}, recovery.Fail(recovery.Stale, e)
			}
			a.navigationPending, a.pendingIDs = true, before
			if e = clickBoundedMouse(ctx, a.page, *point); e != nil {
				return recovery.Evidence{}, recovery.Fail(recovery.NoProgress, e)
			}
		}
		var fresh recovery.Snapshot
		var after searchRecoveryData
		scrolled := false
		for attempt := 0; attempt < 12; attempt++ {
			if err = a.check(ctx); err != nil {
				return recovery.Evidence{}, err
			}
			select {
			case <-ctx.Done():
				return recovery.Evidence{}, ctx.Err()
			case <-time.After(200 * time.Millisecond):
			}
			if p.Mode == "next" && a.nativeNavigation && a.navigationPending && a.request.Platform == "linkedin" {
				current := currentPageURL(a.page.Context(ctx))
				if scopeErr := searchQueryMatches(a.request, current); scopeErr != nil {
					if !linkedInNativePaginationScopePending(a.request, current) {
						return recovery.Evidence{}, scopeErr
					}
					state, loginErr := browser.PageLoginState(a.page.Context(ctx).Timeout(2*time.Second), "linkedin")
					if loginErr != nil {
						return recovery.Evidence{}, loginErr
					}
					if state == browser.LoginStateNo {
						return recovery.Evidence{}, recovery.Fail(recovery.AuthRequired, nil)
					}
					continue
				}
			}
			fresh, err = a.Capture(ctx, recovery.Request{Scope: a.scope})
			if err != nil {
				return recovery.Evidence{}, err
			}
			after, err = searchData(fresh)
			if err != nil {
				return recovery.Evidence{}, err
			}
			if p.Mode == "scroll" {
				original, _ := searchNode(data, p.ControlRef)
				matches := searchMatches(after, searchSelector(data, original), "")
				if len(matches) == 1 && matches[0].ScrollTop > a.scrollBefore && matches[0].ScrollTop <= a.scrollBefore+float64(p.Amount)+1 && searchScrollOwnsListings(after, matches[0]) {
					scrolled, a.postScrollRef = true, matches[0].Ref
				}
			}
			if scrolled || !after.Loading && (searchJobIDs(after) != before && searchJobIDs(after) != "" || p.Mode == "wait" && data.Loading && !a.navigationPending) {
				break
			}
		}
		advanced := searchJobIDs(after) != before && searchJobIDs(after) != "" && !after.Loading
		settled := p.Mode == "wait" && data.Loading && !a.navigationPending && !after.Loading
		if !advanced && !settled && !scrolled {
			return recovery.Evidence{}, recovery.Fail(recovery.NoProgress, nil)
		}
		a.navigationPending, a.pendingIDs = false, ""
		a.postActionSnapshotID = fresh.ID
		result.Advanced, result.NeedsRescan = advanced, true
		result.Scrolled, result.Loading = scrolled && !advanced, after.Loading
	}
	if p.Mode == "results" && p.ControlRef != "" {
		result.Navigation = &searchRecoveryNavigation{Kind: "next", Ref: p.ControlRef, SnapshotID: snapshot.ID}
	}
	raw, _ := json.Marshal(result)
	return recovery.Evidence{Progress: len(result.Jobs) > 0 || result.Empty || result.End || result.Advanced || result.NeedsRescan, Learnable: p.Mode != "wait" && !a.nativeNavigation, Output: raw}, nil
}
func (a *searchRecoveryAdapter) Verify(ctx context.Context, snapshot recovery.Snapshot, plan recovery.Plan, evidence recovery.Evidence) error {
	if err := a.check(ctx); err != nil {
		return err
	}
	var result searchRecoveryResult
	if err := searchDecode(evidence.Output, &result); err != nil {
		return err
	}
	if !evidence.Progress {
		return recovery.Fail(recovery.NoProgress, nil)
	}
	info, err := a.page.Context(ctx).Info()
	if err != nil {
		return err
	}
	if err = searchQueryMatches(a.request, info.URL); err != nil {
		return err
	}
	p, err := searchPlan(plan)
	if err != nil {
		return err
	}
	if p.Mode == "next" || p.Mode == "scroll" || p.Mode == "wait" {
		if result.Scrolled {
			if p.Mode != "scroll" || result.Advanced || !result.NeedsRescan || result.End || result.Empty || len(result.Jobs) != 0 || a.scrollControl == nil || a.postScrollRef == "" {
				return recovery.Fail(recovery.NoProgress, nil)
			}
			valid, e := a.scrollControl.Context(ctx).Eval(jsVerifySearchRecoveryScroll, a.postActionSnapshotID, a.postScrollRef, a.scrollBefore, a.scrollAmount)
			if e != nil || valid == nil || !valid.Value.Bool() {
				return recovery.Fail(recovery.Stale, e)
			}
		} else if !result.Advanced && (p.Mode != "wait" || !result.NeedsRescan) {
			return recovery.Fail(recovery.NoProgress, nil)
		}
		probe, e := a.page.Context(ctx).Eval(jsCheckSearchRecovery, a.postActionSnapshotID)
		if e != nil || probe == nil || !probe.Value.Bool() {
			return recovery.Fail(recovery.Stale, e)
		}
		return nil
	}
	value, err := a.page.Context(ctx).Eval(jsCheckSearchRecovery, snapshot.ID)
	if err != nil || value == nil || !value.Value.Bool() {
		return recovery.Fail(recovery.Stale, err)
	}
	return a.Validate(ctx, snapshot, plan)
}
func (a *searchRecoveryAdapter) Definition(_ context.Context, snapshot recovery.Snapshot, plan recovery.Plan) (json.RawMessage, error) {
	if a.nativeNavigation {
		return nil, recovery.ErrNotReusable
	}
	data, err := searchData(snapshot)
	if err != nil {
		return nil, err
	}
	p, err := searchPlan(plan)
	if err != nil {
		return nil, err
	}
	if p.Mode == "wait" {
		return nil, recovery.ErrNotReusable
	}
	definition, err := compileSearchMethod(data, p)
	if err != nil {
		return nil, err
	}
	bound, err := bindSearchMethod(data, definition)
	if err != nil {
		return nil, recovery.ErrNotReusable
	}
	if p.Mode == "results" {
		original, err := a.extract(data, p)
		if err != nil {
			return nil, err
		}
		replayed, err := a.extract(data, bound)
		if err != nil {
			return nil, recovery.ErrNotReusable
		}
		left, _ := json.Marshal(original)
		right, _ := json.Marshal(replayed)
		if string(left) != string(right) || bound.ListRef != p.ListRef || bound.ControlRef != p.ControlRef || bound.EndRef != p.EndRef {
			return nil, recovery.ErrNotReusable
		}
	}
	raw, err := json.Marshal(definition)
	return raw, err
}

// verifiedSearchZeroResults never interprets absence of recognized cards as zero.
func (b *Bot) verifiedSearchZeroResults(ctx context.Context, page *rod.Page, req searchRecoveryRequest) (bool, error) {
	origin, err := searchOrigin(req.Platform, req.ExpectedURL)
	if err != nil {
		return false, err
	}
	scope := recovery.Scope{Stage: recovery.Search, Platform: req.Platform, Origin: origin, UserID: b.cfg.UserID, RunID: b.cfg.AutomationRunID}
	a := &searchRecoveryAdapter{bot: b, page: page, request: req, scope: scope}
	snap, err := a.Capture(ctx, recovery.Request{Scope: scope})
	if err != nil {
		return false, err
	}
	data, err := searchData(snap)
	if err != nil {
		return false, err
	}
	if data.Loading || searchJobIDs(data) != "" {
		return false, nil
	}
	for _, node := range data.Nodes {
		if node.Zero {
			return true, nil
		}
	}
	return false, nil
}

var _ recovery.Adapter = (*searchRecoveryAdapter)(nil)

func validateSearchJobIdentities(req searchRecoveryRequest, jobs []linkedInJob) error {
	origin, err := searchOrigin(req.Platform, req.ExpectedURL)
	if err != nil {
		return err
	}
	for _, job := range jobs {
		parsed, err := url.Parse(job.URL)
		if err != nil {
			return recovery.Fail(recovery.IdentityConflict, nil)
		}
		observed, err := searchOrigin(req.Platform, job.URL)
		id := searchListingID.FindStringSubmatch(parsed.Path)
		pathMatches := req.Platform == "linkedin" && strings.HasPrefix(parsed.Path, "/jobs/view/") || req.Platform == "seek" && strings.HasPrefix(parsed.Path, "/job/")
		if err != nil || observed != origin || !pathMatches || len(id) != 2 || id[1] != job.ID {
			return recovery.Fail(recovery.IdentityConflict, nil)
		}
	}
	return nil
}
