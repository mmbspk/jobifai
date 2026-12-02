package bot

import (
	"context"
	"encoding/json"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/input"
	"github.com/go-rod/rod/lib/proto"
	"github.com/google/uuid"
	"github.com/user/jobifai/internal/browser"
	"github.com/user/jobifai/internal/recovery"
)

type linkedInCriteriaGroup struct {
	Key, Name string
	Labels    map[string]string
}

var linkedInCriteriaGroups = []linkedInCriteriaGroup{
	{"f_WT", "Workplace type", map[string]string{"1": "On-site", "2": "Remote", "3": "Hybrid"}},
	{"f_E", "Experience level", map[string]string{"1": "Internship", "2": "Entry level", "3": "Associate", "4": "Mid-Senior level", "5": "Director", "6": "Executive"}},
	{"f_JT", "Employment type", map[string]string{"F": "Full-time", "P": "Part-time", "C": "Contract", "T": "Temporary", "I": "Internship", "V": "Volunteer", "O": "Other"}},
}

type linkedInCriteriaNode struct {
	Ref      string `json:"ref"`
	Name     string `json:"name"`
	Selected bool   `json:"selected"`
	Value    string `json:"value,omitempty"`
	Kind     string `json:"kind,omitempty"`
}
type linkedInCriteriaFrame struct {
	ID            string                 `json:"id"`
	URL           string                 `json:"url"`
	Nodes         []linkedInCriteriaNode `json:"nodes"`
	Authenticated bool                   `json:"authenticated"`
	Conflict      bool                   `json:"conflict"`
}

// LinkedIn's semantic search can discard the legacy URL location/filters.
// Recovery is allowed only on that native search surface, with unchanged
// keyword/date and no contradictory query values. It never broadens intent.
func validateLinkedInCriteriaRequest(req searchRecoveryRequest) error {
	if err := searchQueryMatches(req, req.ExpectedURL); err != nil {
		return err
	}
	expected, err := url.Parse(req.ExpectedURL)
	if err != nil {
		return err
	}
	location := expected.Query().Get("location")
	if strings.TrimSpace(req.Location) != "" && location != "" && !strings.EqualFold(strings.TrimSpace(req.Location), strings.TrimSpace(location)) {
		return searchScopeMismatch("declared_location_mismatch", "location", nil)
	}
	return nil
}

func linkedInCriteriaRestorable(req searchRecoveryRequest, current string) bool {
	if validateLinkedInCriteriaRequest(req) != nil {
		return false
	}
	expected, e := url.Parse(req.ExpectedURL)
	actual, a := url.Parse(current)
	if e != nil || a != nil || req.Platform != "linkedin" || strings.TrimRight(actual.Path, "/") != "/jobs/search-results" {
		return false
	}
	wantedOrigin, e := searchOrigin(req.Platform, req.ExpectedURL)
	actualOrigin, a := searchOrigin(req.Platform, current)
	if e != nil || a != nil || wantedOrigin != actualOrigin {
		return false
	}
	want, got := expected.Query(), actual.Query()
	if want.Get("keywords") == "" || got.Get("keywords") != want.Get("keywords") {
		return false
	}
	restorable := map[string]bool{"location": true, "f_WT": true, "f_E": true, "f_JT": true}
	ignored := map[string]bool{"start": true, "page": true, "pageNumber": true, "currentJobId": true, "origin": true, "refId": true, "trackingId": true, "ref": true, "referrer": true, "refresh": true}
	for key, values := range want {
		if ignored[key] {
			continue
		}
		if len(values) != 1 {
			return false
		}
		if !got.Has(key) && restorable[key] {
			continue
		}
		if len(got[key]) != 1 || got.Get(key) != values[0] && !linkedInCriteriaValuesEquivalent(key, values[0], got.Get(key)) {
			return false
		}
	}
	for key := range got {
		if ignored[key] || want.Has(key) {
			continue
		}
		// A geoId may replace a requested textual location only after the
		// exact full selected location is independently read from the UI.
		if key != "geoId" || want.Get("location") == "" || want.Has("geoId") || len(got[key]) != 1 || !linkedInGeoID(got.Get(key)) {
			return false
		}
	}
	return true
}

func linkedInGeoID(value string) bool {
	if len(value) < 1 || len(value) > 20 {
		return false
	}
	for _, r := range value {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func linkedInRequestedLabels(group linkedInCriteriaGroup, value string) ([]string, error) {
	if value == "" {
		return nil, nil
	}
	seen := map[string]bool{}
	var labels []string
	for _, code := range strings.Split(value, ",") {
		label, ok := group.Labels[code]
		if !ok || seen[code] {
			return nil, searchScopeMismatch("unsupported_native_filter", group.Key, nil)
		}
		seen[code] = true
		labels = append(labels, label)
	}
	sort.Strings(labels)
	return labels, nil
}

// Only the closed native filter vocabulary has set semantics. Other query
// values retain the general search guard's exact comparison.
func linkedInCriteriaValuesEquivalent(key, left, right string) bool {
	for _, group := range linkedInCriteriaGroups {
		if group.Key != key {
			continue
		}
		a, aErr := linkedInRequestedLabels(group, left)
		b, bErr := linkedInRequestedLabels(group, right)
		return aErr == nil && bErr == nil && strings.Join(a, "|") == strings.Join(b, "|")
	}
	return false
}

func linkedInCriteriaFilterCopy(filters map[string]string) map[string]string {
	if filters == nil {
		return nil
	}
	copy := make(map[string]string, len(filters))
	for key, value := range filters {
		copy[key] = value
	}
	return copy
}

type linkedInCriteriaRecovery struct {
	b             *Bot
	page          *rod.Page
	request       searchRecoveryRequest
	actions       int
	activeGroup   *linkedInCriteriaGroup
	locationGeoID string
}

func (r *linkedInCriteriaRecovery) check(ctx context.Context) error {
	a := &searchRecoveryAdapter{bot: r.b, page: r.page, request: r.request}
	if err := a.check(ctx); err != nil {
		return err
	}
	current := currentPageURL(r.page.Context(ctx))
	if r.locationGeoID != "" {
		actual, err := url.Parse(current)
		if err != nil || len(actual.Query()["geoId"]) != 1 || actual.Query().Get("geoId") != r.locationGeoID || actual.Query().Has("location") {
			return searchScopeMismatch("native_location_witness_changed", "geoId", err)
		}
	}
	guardRequest := r.request
	if r.activeGroup != nil {
		expected, _ := url.Parse(r.request.ExpectedURL)
		actual, err := url.Parse(current)
		if err != nil {
			return searchScopeMismatch("native_criteria_scope_changed", "", err)
		}
		want, err := linkedInRequestedLabels(*r.activeGroup, expected.Query().Get(r.activeGroup.Key))
		if err != nil {
			return err
		}
		got, err := linkedInRequestedLabels(*r.activeGroup, actual.Query().Get(r.activeGroup.Key))
		if err != nil {
			return err
		}
		allowed := map[string]bool{}
		for _, label := range want {
			allowed[label] = true
		}
		for _, label := range got {
			if !allowed[label] {
				return searchScopeMismatch("native_filter_transition_changed", r.activeGroup.Key, nil)
			}
		}
		// A multi-select may render the requested subset after each native
		// checkbox press. Permit only that subset during this owned group
		// operation; exact complete selection remains required afterwards.
		if len(got) > 0 {
			q := expected.Query()
			q.Set(r.activeGroup.Key, actual.Query().Get(r.activeGroup.Key))
			expected.RawQuery = q.Encode()
			guardRequest.ExpectedURL = expected.String()
			if _, ok := guardRequest.Filters[r.activeGroup.Key]; ok {
				guardRequest.Filters = linkedInCriteriaFilterCopy(guardRequest.Filters)
				guardRequest.Filters[r.activeGroup.Key] = actual.Query().Get(r.activeGroup.Key)
			}
		}
	}
	if !linkedInCriteriaRestorable(guardRequest, current) && searchQueryMatches(guardRequest, current) != nil {
		return searchScopeMismatch("native_criteria_scope_changed", "", nil)
	}
	state, err := browser.PageLoginState(r.page.Context(ctx).Timeout(3*time.Second), "linkedin")
	if err != nil {
		return err
	}
	if state == browser.LoginStateNo {
		return recovery.Fail(recovery.AuthRequired, nil)
	}
	return nil
}
func (r *linkedInCriteriaRecovery) capture(ctx context.Context, mode, name string, labels []string) (linkedInCriteriaFrame, error) {
	var frame linkedInCriteriaFrame
	if err := r.check(ctx); err != nil {
		return frame, err
	}
	value, err := r.page.Context(ctx).Timeout(3*time.Second).Eval(jsLinkedInCriteriaCapture, uuid.NewString(), mode, name, labels)
	if err != nil {
		return frame, err
	}
	if err = json.Unmarshal([]byte(value.Value.String()), &frame); err != nil {
		return frame, err
	}
	if !frame.Authenticated {
		return frame, recovery.Fail(recovery.AuthRequired, nil)
	}
	if frame.Conflict {
		return frame, searchScopeMismatch("ambiguous_native_criteria", "", nil)
	}
	return frame, nil
}
func (r *linkedInCriteriaRecovery) reserve(ctx context.Context) error {
	if err := r.check(ctx); err != nil {
		return err
	}
	if r.actions >= 24 {
		return recovery.Fail(recovery.BudgetExceeded, nil)
	}
	if err := r.b.checkAdaptiveSideEffect(); err != nil {
		return err
	}
	if err := recovery.ReserveActions(ctx, 1); err != nil {
		return err
	}
	r.actions++
	return nil
}
func (r *linkedInCriteriaRecovery) click(ctx context.Context, frame linkedInCriteriaFrame, node linkedInCriteriaNode) error {
	if err := r.reserve(ctx); err != nil {
		return err
	}
	el, err := r.page.Context(ctx).ElementByJS(rod.Eval(jsLinkedInCriteriaElement, frame.ID, node.Ref))
	if err != nil {
		return recovery.Fail(recovery.Stale, err)
	}
	if err = el.ScrollIntoView(); err != nil {
		return recovery.Fail(recovery.Stale, err)
	}
	point, err := el.Interactable()
	if err != nil {
		return recovery.Fail(recovery.Stale, err)
	}
	if err = moveBoundedMouse(ctx, r.page, *point); err != nil {
		return err
	}
	if err = r.check(ctx); err != nil {
		return err
	}
	valid, err := r.page.Context(ctx).Eval(jsLinkedInCriteriaCheck, frame.ID, node.Ref)
	if err != nil || valid == nil || !valid.Value.Bool() {
		return recovery.Fail(recovery.Stale, err)
	}
	point, err = el.Interactable()
	if err != nil {
		return recovery.Fail(recovery.Stale, err)
	}
	return clickBoundedMouse(ctx, r.page, *point)
}
func (r *linkedInCriteriaRecovery) wait(ctx context.Context, mode, name string, labels []string) (linkedInCriteriaFrame, error) {
	for attempt := 0; attempt < 15; attempt++ {
		frame, err := r.capture(ctx, mode, name, labels)
		if err != nil {
			return frame, err
		}
		if len(frame.Nodes) > 0 {
			return frame, nil
		}
		select {
		case <-ctx.Done():
			return frame, ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
	}
	return linkedInCriteriaFrame{}, searchScopeMismatch("native_criteria_not_observed", "", nil)
}
func (r *linkedInCriteriaRecovery) open(ctx context.Context, name string) error {
	frame, err := r.capture(ctx, "opener", name, nil)
	if err != nil {
		return err
	}
	if len(frame.Nodes) != 1 {
		return searchScopeMismatch("native_criteria_opener_missing", "", nil)
	}
	if frame.Nodes[0].Selected {
		return nil
	}
	return r.click(ctx, frame, frame.Nodes[0])
}
func (r *linkedInCriteriaRecovery) waitClosed(ctx context.Context) error {
	for attempt := 0; attempt < 15; attempt++ {
		if err := r.check(ctx); err != nil {
			return err
		}
		value, err := r.page.Context(ctx).Eval(jsLinkedInCriteriaClosed)
		if err != nil {
			return err
		}
		if value.Value.Bool() {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
	}
	return searchScopeMismatch("native_criteria_did_not_close", "", nil)
}
func (r *linkedInCriteriaRecovery) close(ctx context.Context, name string) error {
	frame, err := r.capture(ctx, "close", name, nil)
	if err != nil {
		return err
	}
	if len(frame.Nodes) == 1 {
		return r.click(ctx, frame, frame.Nodes[0])
	}
	if len(frame.Nodes) > 1 {
		return searchScopeMismatch("ambiguous_native_criteria_close", "", nil)
	}
	// Native filter popovers commonly apply immediately and dismiss with Escape.
	if err = r.reserve(ctx); err != nil {
		return err
	}
	return r.page.Context(ctx).Keyboard.Press(input.Escape)
}

func (r *linkedInCriteriaRecovery) waitSelected(ctx context.Context, group linkedInCriteriaGroup, labels []string, name string, selected bool) (linkedInCriteriaFrame, error) {
	for attempt := 0; attempt < 15; attempt++ {
		frame, err := r.capture(ctx, "options", group.Name, labels)
		if err != nil {
			return frame, err
		}
		for _, node := range frame.Nodes {
			if strings.EqualFold(node.Name, name) && node.Selected == selected {
				return frame, nil
			}
		}
		select {
		case <-ctx.Done():
			return frame, ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
	}
	return linkedInCriteriaFrame{}, searchScopeMismatch("native_filter_selection_unverified", group.Key, nil)
}

func (r *linkedInCriteriaRecovery) waitFilterURL(ctx context.Context, group linkedInCriteriaGroup, wanted []string) error {
	for attempt := 0; attempt < 15; attempt++ {
		if err := r.check(ctx); err != nil {
			return err
		}
		actual, err := url.Parse(currentPageURL(r.page.Context(ctx)))
		if err != nil {
			return err
		}
		got, err := linkedInRequestedLabels(group, actual.Query().Get(group.Key))
		if err != nil {
			return err
		}
		if strings.Join(got, "|") == strings.Join(wanted, "|") {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
	}
	return searchScopeMismatch("native_filter_url_unverified", group.Key, nil)
}

func (r *linkedInCriteriaRecovery) restoreGroup(ctx context.Context, group linkedInCriteriaGroup, wanted []string) error {
	if err := r.open(ctx, group.Name); err != nil {
		return err
	}
	r.activeGroup = &group
	defer func() { r.activeGroup = nil }()
	var all []string
	for _, label := range group.Labels {
		all = append(all, label)
	}
	sort.Strings(all)
	frame, err := r.wait(ctx, "options", group.Name, all)
	if err != nil {
		return err
	}
	set := map[string]bool{}
	for _, label := range wanted {
		set[strings.ToLower(label)] = true
	}
	seen := map[string]bool{}
	for _, node := range frame.Nodes {
		seen[strings.ToLower(node.Name)] = true
	}
	for label := range set {
		if !seen[label] {
			return searchScopeMismatch("native_filter_option_missing", group.Key, nil)
		}
	}
	for attempt := 0; attempt < len(all)+1; attempt++ {
		changed := false
		for _, node := range frame.Nodes {
			if node.Selected != set[strings.ToLower(node.Name)] {
				if err = r.click(ctx, frame, node); err != nil {
					return err
				}
				// Wait for the accepted state from this press. An unchanged
				// transient frame cannot authorize replaying the click.
				frame, err = r.waitSelected(ctx, group, all, node.Name, set[strings.ToLower(node.Name)])
				if err != nil {
					return err
				}
				changed = true
				break
			}
		}
		if !changed {
			break
		}
	}
	selected := map[string]bool{}
	for _, node := range frame.Nodes {
		if node.Selected != set[strings.ToLower(node.Name)] {
			return searchScopeMismatch("native_filter_selection_unverified", group.Key, nil)
		}
		if node.Selected {
			selected[strings.ToLower(node.Name)] = true
		}
	}
	if len(selected) != len(set) {
		return searchScopeMismatch("native_filter_selection_unverified", group.Key, nil)
	}
	if err = r.close(ctx, group.Name); err != nil {
		return err
	}
	if err = r.waitClosed(ctx); err != nil {
		return err
	}
	return r.waitFilterURL(ctx, group, wanted)
}

func (r *linkedInCriteriaRecovery) waitLocationURL(ctx context.Context, before string) error {
	previous, err := url.Parse(before)
	if err != nil {
		return err
	}
	for attempt := 0; attempt < 15; attempt++ {
		if err := r.check(ctx); err != nil {
			return err
		}
		actual, err := url.Parse(currentPageURL(r.page.Context(ctx)))
		if err != nil {
			return err
		}
		q := actual.Query()
		if len(q["geoId"]) == 1 && !q.Has("location") && linkedInGeoID(q.Get("geoId")) && q.Get("geoId") != previous.Query().Get("geoId") {
			r.locationGeoID = q.Get("geoId")
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
	}
	return searchScopeMismatch("native_location_url_unverified", "geoId", nil)
}

func (r *linkedInCriteriaRecovery) waitLocationValue(ctx context.Context, wanted string) error {
	for attempt := 0; attempt < 15; attempt++ {
		frame, err := r.capture(ctx, "location_input", "Location", nil)
		if err != nil {
			return err
		}
		if len(frame.Nodes) == 1 && strings.EqualFold(strings.TrimSpace(frame.Nodes[0].Value), strings.TrimSpace(wanted)) {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
	}
	return searchScopeMismatch("native_location_selection_unverified", "location", nil)
}

func (r *linkedInCriteriaRecovery) restoreLocation(ctx context.Context, wanted string) error {
	if err := r.open(ctx, "Location"); err != nil {
		return err
	}
	frame, err := r.wait(ctx, "location_input", "Location", nil)
	if err != nil {
		return err
	}
	if len(frame.Nodes) != 1 {
		return searchScopeMismatch("ambiguous_native_location_input", "location", nil)
	}
	node := frame.Nodes[0]
	// Always select an exact native suggestion. A pre-existing text value
	// could be an uncommitted user edit and cannot establish its geoId.
	if err = r.reserve(ctx); err != nil {
		return err
	}
	el, e := r.page.Context(ctx).ElementByJS(rod.Eval(jsLinkedInCriteriaElement, frame.ID, node.Ref))
	if e != nil {
		return recovery.Fail(recovery.Stale, e)
	}
	if node.Kind == "rich_text" {
		if e = el.Focus(); e != nil {
			return e
		}
		// Chromium's closed editing command selects the owned editor across
		// host platforms without assuming an input's select() method.
		if e = (proto.InputDispatchKeyEvent{Type: proto.InputDispatchKeyEventTypeRawKeyDown, Key: "a", Code: "KeyA", Commands: []string{"selectAll"}}).Call(r.page.Context(ctx)); e != nil {
			return e
		}
	} else {
		if e = el.SelectAllText(); e != nil {
			return e
		}
	}
	valid, e := r.page.Context(ctx).Eval(jsLinkedInCriteriaCheck, frame.ID, node.Ref)
	if e != nil || valid == nil || !valid.Value.Bool() {
		return recovery.Fail(recovery.Stale, e)
	}
	if e = el.Input(wanted); e != nil {
		return e
	}
	choices, e := r.wait(ctx, "location_options", "Location", []string{wanted})
	if e != nil {
		return e
	}
	if len(choices.Nodes) != 1 {
		return searchScopeMismatch("exact_native_location_missing", "location", nil)
	}
	if e = r.click(ctx, choices, choices.Nodes[0]); e != nil {
		return e
	}
	if e = r.waitClosed(ctx); e != nil {
		return e
	}
	// A persisted label must not adopt an old geoId while its native URL
	// update is still pending. An unchanged opaque geoId stays unverified.
	if e = r.waitLocationURL(ctx, choices.URL); e != nil {
		return e
	}
	// Reopen and read the complete persisted native value; a city-only
	// header or the typed search text is not enough to establish geography.
	if e = r.open(ctx, "Location"); e != nil {
		return e
	}
	if e = r.waitLocationValue(ctx, wanted); e != nil {
		return e
	}
	if e = r.close(ctx, "Location"); e != nil {
		return e
	}
	return r.waitClosed(ctx)
}

// The returned URL is tied to independently observed native selections for this
// request. Existing card/transition recovery still performs its normal exact
// URL, authentication, identity and snapshot checks before exposing any jobs.
func (b *Bot) restoreLinkedInSearchCriteria(ctx context.Context, page *rod.Page, req searchRecoveryRequest) (resolved searchRecoveryRequest, err error) {
	if err := ctx.Err(); err != nil {
		return req, err
	}
	if req.Platform != "linkedin" {
		return req, nil
	}
	if err := validateLinkedInCriteriaRequest(req); err != nil {
		return req, err
	}
	diagnosticContext, diagnosticRequest := ctx, req
	defer func() {
		if err != nil {
			if dir := saveSearchScopeDiagnostic(page.Context(diagnosticContext), diagnosticRequest); dir != "" {
				b.log.Info().Str("path", dir).Msg("linkedin: private native criteria diagnostic saved")
			}
		}
	}()
	current := currentPageURL(page.Context(ctx))
	if searchQueryMatches(req, current) == nil {
		return req, nil
	}
	if !linkedInCriteriaRestorable(req, current) {
		return req, searchQueryMatches(req, current)
	}
	ctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	r := linkedInCriteriaRecovery{b: b, page: page, request: req}
	u, _ := url.Parse(req.ExpectedURL)
	want := u.Query()
	labels := map[string][]string{}
	for _, group := range linkedInCriteriaGroups {
		value, err := linkedInRequestedLabels(group, want.Get(group.Key))
		if err != nil {
			return req, err
		}
		labels[group.Key] = value
	}
	if location := want.Get("location"); location != "" {
		if err := r.restoreLocation(ctx, location); err != nil {
			return req, err
		}
	}
	for _, group := range linkedInCriteriaGroups {
		if !want.Has(group.Key) {
			continue
		}
		if err := r.restoreGroup(ctx, group, labels[group.Key]); err != nil {
			return req, err
		}
	}
	actual, err := url.Parse(currentPageURL(page.Context(ctx)))
	if err != nil {
		return req, err
	}
	q := actual.Query()
	for _, group := range linkedInCriteriaGroups {
		if !want.Has(group.Key) {
			continue
		}
		got, e := linkedInRequestedLabels(group, q.Get(group.Key))
		if e != nil || strings.Join(got, "|") != strings.Join(labels[group.Key], "|") {
			return req, searchScopeMismatch("native_filter_url_unverified", group.Key, e)
		}
	}
	canonical := *u
	canonical.Path = actual.Path
	canonical.Host = actual.Host
	if location := want.Get("location"); location != "" && !q.Has("location") {
		if !linkedInGeoID(q.Get("geoId")) {
			return req, searchScopeMismatch("native_location_url_unverified", "geoId", nil)
		}
		want.Del("location")
		want.Set("geoId", q.Get("geoId"))
	}
	for _, group := range linkedInCriteriaGroups {
		if want.Has(group.Key) {
			want.Set(group.Key, q.Get(group.Key))
		}
	}
	// Canonicalize a caller's separate filter declaration only after full
	// native selected-set and URL proof; keep its original map immutable.
	req.Filters = linkedInCriteriaFilterCopy(req.Filters)
	for _, group := range linkedInCriteriaGroups {
		if _, ok := req.Filters[group.Key]; ok {
			req.Filters[group.Key] = q.Get(group.Key)
		}
	}
	canonical.RawQuery = want.Encode()
	req.ExpectedURL = canonical.String()
	if err = searchQueryMatches(req, actual.String()); err != nil {
		return req, err
	}
	if err = r.check(ctx); err != nil {
		return req, err
	}
	b.log.Info().Int("actions", r.actions).Msg("linkedin: restored and verified native search criteria")
	return req, nil
}
