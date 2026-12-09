package bot

import (
	"net/url"
	"reflect"
	"strings"

	"github.com/user/jobifai/internal/domain"
)

// A trusted native Next press can first publish the same keyword/geography
// without its filter parameters, then hydrate the complete accepted URL. This
// permits only waiting in that already dispatched operation, never extraction
// or adopting incomplete criteria. Contradictory or extra values stay held.
func linkedInNativePaginationScopePending(req searchRecoveryRequest, current string) bool {
	if req.Platform != "linkedin" || validateLinkedInCriteriaRequest(req) != nil {
		return false
	}
	wanted, err := url.Parse(req.ExpectedURL)
	if err != nil {
		return false
	}
	actual, err := url.Parse(current)
	if err != nil || strings.TrimRight(actual.Path, "/") != "/jobs/search-results" {
		return false
	}
	origin, err := searchOrigin(req.Platform, req.ExpectedURL)
	currentOrigin, currentErr := searchOrigin(req.Platform, current)
	if err != nil || currentErr != nil || origin != currentOrigin {
		return false
	}
	want, got := wanted.Query(), actual.Query()
	if len(want["keywords"]) != 1 || want.Get("keywords") == "" || len(got["keywords"]) != 1 || want.Get("keywords") != got.Get("keywords") || len(want["geoId"]) != 1 || !linkedInGeoID(want.Get("geoId")) || len(got["geoId"]) != 1 || want.Get("geoId") != got.Get("geoId") {
		return false
	}
	ignored := map[string]bool{"start": true, "page": true, "pageNumber": true, "currentJobId": true, "origin": true, "refId": true, "trackingId": true, "ref": true, "referrer": true, "refresh": true, "referralSearchId": true}
	missingAllowed := map[string]bool{"f_TPR": true, "f_WT": true, "f_E": true, "f_JT": true, "f_SAL": true}
	missing := false
	for key, values := range want {
		if ignored[key] {
			continue
		}
		if !got.Has(key) && missingAllowed[key] && len(values) == 1 && values[0] != "" {
			missing = true
			continue
		}
		if !reflect.DeepEqual(values, got[key]) {
			return false
		}
	}
	for key := range got {
		if !ignored[key] && !want.Has(key) {
			return false
		}
	}
	return missing
}

// The semantic search redirect can coerce a multi-choice legacy workplace
// parameter into an opaque facet before native preflight gets control. One
// read-only navigation without that parameter avoids adopting the guessed
// facet. The original request still governs exact native setup and all cards.
func linkedInNativeWorkplaceNavigationURL(req searchRecoveryRequest, current string) string {
	if req.Platform != "linkedin" || req.criteriaReuse != nil || validateLinkedInCriteriaRequest(req) != nil {
		return ""
	}
	wanted, err := url.Parse(req.ExpectedURL)
	if err != nil || wanted.Query().Get("f_WT") == "" {
		return ""
	}
	if _, err := linkedInRequestedLabels(linkedInCriteriaGroups[0], wanted.Query().Get("f_WT")); err != nil {
		return ""
	}
	actual, err := url.Parse(current)
	if err != nil || actual.Query().Has("f_WT") || len(actual.Query()["f_SAL"]) != 1 {
		return ""
	}
	facets, valid := linkedInNativeFacetSet(actual.Query().Get("f_SAL"))
	if !valid || len(facets) != 1 {
		return ""
	}
	q := actual.Query()
	q.Del("f_SAL")
	actual.RawQuery = q.Encode()
	if !linkedInCriteriaRestorable(req, actual.String()) {
		return ""
	}
	q = wanted.Query()
	q.Del("f_WT")
	wanted.RawQuery = q.Encode()
	return wanted.String()
}

// Native criteria setup is bounded per declared query as well as by the run.
// Fix the ceiling once from the configured plan, without replenishing it on
// stage/query transitions. Model requests and account/billing limits compose
// independently. Oversized search plans retain an explicit overall ceiling.
func (b *Bot) runRecoveryActionAllowance() int {
	const recoveryActions = 80
	const maxNativeQueries = 64
	queries := len(b.cfg.Preferences.Positions)
	if b.cfg.Platform != domain.PlatformLinkedIn || queries == 0 {
		return recoveryActions
	}
	targets := len(b.cfg.Preferences.EffectiveSearchTargets())
	if targets == 0 {
		return recoveryActions
	}
	if queries > maxNativeQueries || targets > maxNativeQueries/queries {
		queries = maxNativeQueries
	} else {
		queries *= targets
	}
	return recoveryActions + linkedInCriteriaActionLimit*queries
}
