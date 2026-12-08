package bot

import (
	"context"
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"time"
)

// A native filter may encode its accepted selection under a new opaque facet
// key. This binding comes only from a scoped native commit and fresh UI
// confirmation, never from a model or a requested-value echo.
type linkedInNativeFilterBinding struct{ Key, Value string }

var linkedInNativeFacetPattern = regexp.MustCompile(`^(f_SA_id_[0-9]{1,20}):[A-Za-z0-9_,.:-]{1,512}$`)

func linkedInNativeFacetSet(value string) (map[string]string, bool) {
	parts := strings.Split(value, "$")
	if len(parts) > 8 {
		return nil, false
	}
	fields := map[string]string{}
	for _, part := range parts {
		match := linkedInNativeFacetPattern.FindStringSubmatch(part)
		if len(match) != 2 || fields[match[1]] != "" {
			return nil, false
		}
		fields[match[1]] = part
	}
	return fields, true
}
func linkedInNativeFacetsPreserved(before, current string) bool {
	old, a := linkedInNativeFacetSet(before)
	next, b := linkedInNativeFacetSet(current)
	if !a || !b {
		return false
	}
	for key, value := range old {
		if next[key] != value {
			return false
		}
	}
	return true
}
func linkedInNativeFacetAppend(before, current string) bool {
	old, a := linkedInNativeFacetSet(before)
	next, b := linkedInNativeFacetSet(current)
	return a && b && len(next) == len(old)+1 && linkedInNativeFacetsPreserved(before, current)
}
func linkedInNativeFacetEquivalent(before, current string) bool {
	old, a := linkedInNativeFacetSet(before)
	next, b := linkedInNativeFacetSet(current)
	return a && b && len(old) == len(next) && linkedInNativeFacetsPreserved(before, current)
}

func linkedInNativeFilterCandidate(req searchRecoveryRequest, before, current string, group linkedInCriteriaGroup, known ...map[string]linkedInNativeFilterBinding) (searchRecoveryRequest, linkedInNativeFilterBinding, error) {
	original := req
	fail := func() (searchRecoveryRequest, linkedInNativeFilterBinding, error) {
		return original, linkedInNativeFilterBinding{}, searchScopeMismatch("native_filter_commit_conflict", group.Key, nil)
	}
	if req.Platform != "linkedin" {
		return fail()
	}
	old, e := url.Parse(before)
	if e != nil {
		return fail()
	}
	next, e := url.Parse(current)
	if e != nil {
		return fail()
	}
	expected, e := url.Parse(req.ExpectedURL)
	if e != nil {
		return fail()
	}
	a, e := searchOrigin("linkedin", before)
	if e != nil {
		return fail()
	}
	b, e := searchOrigin("linkedin", current)
	if e != nil || a != b {
		return fail()
	}
	if strings.TrimRight(next.Path, "/") != "/jobs/search-results" {
		return fail()
	}
	wantedOrigin, scopeErr := searchOrigin("linkedin", req.ExpectedURL)
	if scopeErr != nil || wantedOrigin != a || !expected.Query().Has(group.Key) {
		return fail()
	}
	oldQ, newQ := old.Query(), next.Query()
	ignored := map[string]bool{"start": true, "page": true, "pageNumber": true, "currentJobId": true, "origin": true, "refId": true, "trackingId": true, "ref": true, "referrer": true, "refresh": true, "referralSearchId": true}
	sharedAppend := func(key string) bool {
		if len(known) != 1 || len(oldQ[key]) != 1 || len(newQ[key]) != 1 || !linkedInNativeFacetAppend(oldQ.Get(key), newQ.Get(key)) {
			return false
		}
		for _, binding := range known[0] {
			if binding.Key == key && binding.Value == oldQ.Get(key) {
				return true
			}
		}
		return false
	}
	changed := ""
	for key, values := range oldQ {
		if ignored[key] {
			continue
		}
		if reflect.DeepEqual(values, newQ[key]) {
			continue
		}
		if key != group.Key && !sharedAppend(key) {
			return fail()
		}
	}
	for key, values := range newQ {
		if ignored[key] || reflect.DeepEqual(values, oldQ[key]) {
			continue
		}
		if changed != "" || !strings.HasPrefix(key, "f_") || len(key) > 40 || len(values) != 1 || values[0] == "" || len(values[0]) > 1024 {
			return fail()
		}
		// Another declared filter cannot be consumed as this group's encoding.
		if key != group.Key && expected.Query().Has(key) && !sharedAppend(key) {
			return fail()
		}
		changed = key
	}
	if changed == "" {
		return req, linkedInNativeFilterBinding{}, searchScopeMismatch("native_filter_commit_pending", group.Key, nil)
	}
	q := expected.Query()
	q.Del(group.Key)
	q.Set(changed, newQ.Get(changed))
	expected.Path = next.Path
	expected.Host = next.Host
	expected.RawQuery = q.Encode()
	req.ExpectedURL = expected.String()
	req.Filters = linkedInCriteriaFilterCopy(req.Filters)
	if req.Filters != nil {
		delete(req.Filters, group.Key)
		req.Filters[changed] = newQ.Get(changed)
	}
	if !linkedInCriteriaRestorable(req, current) && searchQueryMatches(req, current) != nil {
		return fail()
	}
	return req, linkedInNativeFilterBinding{Key: changed, Value: newQ.Get(changed)}, nil
}

func (r *linkedInCriteriaRecovery) dismissOwnedNativeFilter(ctx context.Context, group linkedInCriteriaGroup) error {
	// LinkedIn's manual popover does not consistently handle a synthetic
	// Escape key. Re-capture the single expanded owning filter control and
	// close it with the same bounded native press used to open it.
	frame, e := r.capture(ctx, "opener", group.Name, nil)
	if e != nil {
		return e
	}
	if len(frame.Nodes) != 1 || !frame.Nodes[0].Selected {
		return searchScopeMismatch("native_filter_opener_unverified", group.Key, nil)
	}
	return r.click(ctx, frame, frame.Nodes[0])
}

func (r *linkedInCriteriaRecovery) acceptNativeFilterCommit(ctx context.Context, group linkedInCriteriaGroup, wanted []string, before string) error {
	var binding linkedInNativeFilterBinding
	for attempt := 0; attempt < 30; attempt++ {
		current := currentPageURL(r.page.Context(ctx))
		candidate, b, e := linkedInNativeFilterCandidate(r.request, before, current, group, r.nativeBindings)
		if e == nil {
			r.request = candidate
			binding = b
			if r.nativeBindings == nil {
				r.nativeBindings = map[string]linkedInNativeFilterBinding{}
			}
			r.nativeBindings[group.Key] = binding
			break
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if current != before {
			// The native link can first navigate to its observed bare route,
			// then publish the accepted facet/date state asynchronously. Wait
			// only on that exact declared destination; no input or jobs are
			// allowed until the final receipt preserves the full intent.
			pending := searchRecoveryRequest{Platform: "linkedin", ExpectedURL: r.lastCommitDestination, Keyword: r.request.Keyword}
			if r.lastCommitDestination == "" || searchQueryMatches(pending, current) != nil {
				return e
			}
		}
		if e := r.b.checkAdaptiveSideEffect(); e != nil {
			return e
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
	}
	if binding.Key == "" {
		return searchScopeMismatch("native_filter_commit_pending", group.Key, nil)
	}
	// Some native commits update results but leave the owned popover open.
	// Dismiss only that still-owned popup after the receipt has preserved
	// the full query; a detached/unknown popup never authorizes Escape.
	owned, popupErr := r.page.Context(ctx).Eval("()=>{const s=globalThis.__jobifaiLinkedInCriteriaV1;if(!s?.root?.isConnected)return false;const r=s.root.getBoundingClientRect();return r.width>0&&r.height>0&&s.root.matches('[popover],[role=dialog],[role=listbox]')}")
	if popupErr != nil {
		return popupErr
	}
	if owned != nil && owned.Value.Bool() {
		if e := r.dismissOwnedNativeFilter(ctx, group); e != nil {
			return e
		}
	}
	if e := r.waitClosed(ctx); e != nil {
		return e
	}
	// Reopen the current native group and independently inspect its complete
	// selection. A changed URL alone is not acceptance evidence.
	if e := r.open(ctx, group.Name); e != nil {
		return e
	}
	return r.verifyNativeGroupSelection(ctx, group, wanted)
}

// Reuse also inspects the complete current selection; it never toggles a saved
// category merely because its previously verified URL still appears unchanged.
func (r *linkedInCriteriaRecovery) verifyNativeGroupSelection(ctx context.Context, group linkedInCriteriaGroup, wanted []string) error {
	var all []string
	for _, label := range group.Labels {
		all = append(all, label)
	}
	want := map[string]bool{}
	for _, label := range wanted {
		want[strings.ToLower(label)] = true
	}
	reopened := false
	observed := map[string]bool{}
	for attempt := 0; attempt < 15; attempt++ {
		frame, e := r.capture(ctx, "options", group.Name, all)
		if e != nil {
			return e
		}
		observed = make(map[string]bool, len(frame.Nodes))
		accepted := len(frame.Nodes) > 0
		for _, node := range frame.Nodes {
			name := strings.ToLower(node.Name)
			observed[name] = node.Selected
			if node.Selected != want[name] {
				accepted = false
			}
		}
		for label := range want {
			if !observed[label] {
				accepted = false
			}
		}
		if accepted {
			r.lastCommitDestination = ""
			if e = r.dismissOwnedNativeFilter(ctx, group); e != nil {
				return e
			}
			return r.waitClosed(ctx)
		}
		// Native navigation may replace the toolbar and close the popup
		// while its accepted selection hydrates. Rebind/open it once from
		// fresh ownership; selection verification never replays a toggle.
		if len(frame.Nodes) == 0 && !reopened {
			if e = r.open(ctx, group.Name); e != nil {
				return e
			}
			reopened = true
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
	}
	r.b.log.Warn().Str("criteria_group", group.Name).Interface("observed_options", observed).Msg("linkedin: native filter persisted selection changed")
	return searchScopeMismatch("native_filter_selection_unverified", group.Key, nil)
}
