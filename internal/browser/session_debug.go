package browser

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/go-rod/rod"
)

// Session diagnostics are opt-in private operator artifacts. They do not
// authorize persistence or export browser cookies or storage.
func saveSessionProbeDiagnostic(page *rod.Page, platform string, state LoginState) {
	root := os.Getenv("JOBIFAI_APPLY_DEBUG_DIR")
	if root == "" || page == nil || state != LoginStateNo {
		return
	}
	page = page.Timeout(4 * time.Second)
	info, err := page.Info()
	if err != nil || !platformHostMatch(platform, info.URL) {
		return
	}
	u, err := url.Parse(info.URL)
	if err != nil {
		return
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		return
	}
	dir, err := os.MkdirTemp(root, platform+"-session-probe-")
	if err != nil {
		return
	}
	metadata, err := json.Marshal(map[string]string{
		"platform": platform, "state": string(state),
		"origin": u.Scheme + "://" + u.Host, "path": u.Path,
	})
	if err == nil {
		_ = os.WriteFile(filepath.Join(dir, "probe.json"), metadata, 0o600)
	}
	if html, err := page.HTML(); err == nil {
		_ = os.WriteFile(filepath.Join(dir, "page.html"), []byte(html), 0o600)
	}
	if png, err := page.Screenshot(false, nil); err == nil {
		_ = os.WriteFile(filepath.Join(dir, "page.png"), png, 0o600)
	}
}
