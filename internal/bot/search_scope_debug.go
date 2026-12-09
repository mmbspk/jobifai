package bot

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"

	"github.com/go-rod/rod"
)

// This opt-in operator capture does not authorize a search or enter learned
// methods. Query values stay only in the private diagnostic directory.
func saveSearchScopeDiagnostic(page *rod.Page, req searchRecoveryRequest) string {
	if os.Getenv("JOBIFAI_APPLY_DEBUG_DIR") == "" || page == nil {
		return ""
	}
	current := currentPageURL(page)
	wantedOrigin, err := searchOrigin(req.Platform, req.ExpectedURL)
	if err != nil {
		return ""
	}
	actualOrigin, err := searchOrigin(req.Platform, current)
	if err != nil || actualOrigin != wantedOrigin {
		return ""
	}
	dir := saveAdaptiveDiagnostic(page, req.Platform+"-search-scope")
	if dir == "" {
		return ""
	}
	project := func(raw string) map[string]string {
		u, err := url.Parse(raw)
		if err != nil {
			return nil
		}
		out := map[string]string{"path": u.Path, "origin": u.Scheme + "://" + u.Host}
		for _, key := range []string{"keywords", "location", "geoId", "where", "f_WT", "f_JT", "f_E", "f_TPR", "f_SAL", "worktype", "workarrangement", "daterange"} {
			if u.Query().Has(key) {
				out[key] = u.Query().Get(key)
			}
		}
		return out
	}
	raw, err := json.Marshal(map[string]any{"platform": req.Platform, "expected": project(req.ExpectedURL), "current": project(current)})
	if err == nil {
		_ = os.WriteFile(filepath.Join(dir, "search-intent.json"), raw, 0o600)
	}
	return dir
}
