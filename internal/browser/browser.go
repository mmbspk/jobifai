// Package browser manages visible Chrome windows for manual job-site login
// and captures the resulting cookies for reuse by the automation bot.
package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
	"github.com/google/uuid"
	"github.com/user/jobifai/internal/domain"
)

// PlatformURL is the login page opened for each platform.
var PlatformURL = map[string]string{
	"linkedin": "https://www.linkedin.com/login",
	"seek":     "https://au.seek.com",
}

// Cookie is a serialisable browser cookie.
type Cookie struct {
	Name     string  `json:"name"`
	Value    string  `json:"value"`
	Domain   string  `json:"domain"`
	Path     string  `json:"path"`
	Expires  float64 `json:"expires"`
	HTTPOnly bool    `json:"http_only"`
	Secure   bool    `json:"secure"`
	SameSite string  `json:"same_site"`
}

// SessionState includes origin-scoped SPA authentication state, encrypted
// alongside cookies by SessionStore.
type SessionState struct {
	Cookies      []Cookie                     `json:"cookies"`
	LocalStorage map[string]map[string]string `json:"local_storage,omitempty"`
}

// Session represents an open browser window awaiting cookie capture.
type Session struct {
	ID        string
	Platform  string
	UserID    string
	Browser   *rod.Browser
	CreatedAt time.Time
	capturing bool
}

// Manager keeps track of open browser sessions (one per API call).
type Manager struct {
	mu       sync.Mutex
	sessions map[string]*Session
}

func NewManager() *Manager {
	return &Manager{sessions: make(map[string]*Session)}
}

// ErrAlreadyOpen is returned when a session for the same platform is already open.
var ErrAlreadyOpen = fmt.Errorf("browser: a session is already open for this platform: %w", domain.ErrAlreadyOpen)

// ErrNotFound is returned when the session ID is unknown.
var ErrNotFound = fmt.Errorf("browser: session not found: %w", domain.ErrNotFound)

// ErrSessionOwnership is returned when a session belongs to a different user.
var ErrSessionOwnership = fmt.Errorf("browser: session belongs to a different user: %w", domain.ErrSessionOwnership)

// ErrNotLoggedIn is returned when CaptureCookies runs but the page is still logged out.
var ErrNotLoggedIn = fmt.Errorf("browser: not logged in: %w", domain.ErrNotLoggedIn)

// ProfileDir returns the Chrome user-data-dir to use for a platform session.
// When configured is non-empty it wins; otherwise a stable per-user path under
// data/chrome-profiles/ is used so Auth0/localStorage survives across launches.
func ProfileDir(userID, platform, configured string) string {
	if configured != "" {
		return configured
	}
	return filepath.Join("data", "chrome-profiles", userID, platform)
}

// chromeLockPID reads data/chrome-profiles/.../SingletonLock (a symlink whose
// target ends in -<pid>) and returns that pid, or 0 if unreadable.
func chromeLockPID(dir string) int {
	target, err := os.Readlink(filepath.Join(dir, "SingletonLock"))
	if err != nil {
		return 0
	}
	i := strings.LastIndex(target, "-")
	if i < 0 || i+1 >= len(target) {
		return 0
	}
	pid, err := strconv.Atoi(target[i+1:])
	if err != nil || pid <= 0 {
		return 0
	}
	return pid
}

func processAlive(pid int) bool {
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	return p.Signal(syscall.Signal(0)) == nil
}

func removeChromeSingletonFiles(dir string) {
	for _, name := range []string{"SingletonLock", "SingletonSocket", "SingletonCookie"} {
		_ = os.Remove(filepath.Join(dir, name))
	}
}

// ClearStaleChromeProfileLocks removes SingletonLock/Socket/Cookie when the
// locking Chrome process is no longer running. Safe no-op if the lock is live.
func ClearStaleChromeProfileLocks(dir string) {
	if dir == "" {
		return
	}
	pid := chromeLockPID(dir)
	if pid == 0 {
		return
	}
	if processAlive(pid) {
		return
	}
	removeChromeSingletonFiles(dir)
}

// ForceUnlockChromeProfile kills a live Chrome still holding jobifai's profile
// lock (dedicated data/chrome-profiles path only) then removes lock files.
// Use before a retry when Launch fails with SingletonLock "File exists".
func ForceUnlockChromeProfile(dir string) {
	if dir == "" {
		return
	}
	if pid := chromeLockPID(dir); pid > 0 && processAlive(pid) {
		if p, err := os.FindProcess(pid); err == nil {
			_ = p.Kill()
			time.Sleep(500 * time.Millisecond)
		}
	}
	removeChromeSingletonFiles(dir)
}

// PrepareChromeProfileDir ensures the profile directory exists and clears a
// stale SingletonLock so a new Chrome can launch after a crash / abrupt stop.
func PrepareChromeProfileDir(dir string) {
	if dir == "" {
		return
	}
	_ = os.MkdirAll(dir, 0o750)
	ClearStaleChromeProfileLocks(dir)
}

// ProfileInUse reports a live owner of Chrome's singleton lock. Read-only
// consumers must not force-unlock an active application browser.
func ProfileInUse(dir string) bool {
	pid := chromeLockPID(dir)
	return pid > 0 && processAlive(pid)
}

// ReleaseProfileForLaunch stops any Chrome still holding dir and clears singleton
// files so a fresh visible window can open (Settings → Connect browser).
func ReleaseProfileForLaunch(dir string) {
	ForceUnlockChromeProfile(dir)
	time.Sleep(400 * time.Millisecond)
}

// PendingSession returns the open connect-browser session ID for userID+platform, if any.
func (m *Manager) PendingSession(userID, platform string) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.sessions {
		if s.UserID == userID && s.Platform == platform {
			return s.ID, true
		}
	}
	return "", false
}

func (m *Manager) closeSessionLocked(sess *Session) {
	delete(m.sessions, sess.ID)
	if sess.Browser != nil {
		_ = sess.Browser.Close()
	}
}

// ClosePendingSession closes an in-progress connect-browser window for userID+platform.
func (m *Manager) ClosePendingSession(userID, platform string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.sessions {
		if s.UserID == userID && s.Platform == platform {
			m.closeSessionLocked(s)
			return true
		}
	}
	return false
}

// Launch opens a visible Chrome window for manual login. When force is false and a
// session is already open for this user+platform, the existing session ID is returned.
// When force is true, any existing session is closed first.
func (m *Manager) Launch(userID, platform, profilePath string, useProfile bool, force bool) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	for _, s := range m.sessions {
		if s.UserID == userID && s.Platform == platform {
			if force {
				m.closeSessionLocked(s)
			} else {
				return s.ID, nil
			}
			break
		}
	}

	loginURL, ok := PlatformURL[platform]
	if !ok {
		return "", fmt.Errorf("browser: unknown platform %q", platform)
	}

	l := NewLauncher().
		Headless(false).
		Set("--disable-blink-features", "AutomationControlled").
		Set("--exclude-switches", "enable-automation").
		Set("--no-sandbox").
		Set("--disable-gpu").
		Set("--disable-dev-shm-usage")

	profileDir := ""
	if useProfile {
		profileDir = ProfileDir(userID, platform, profilePath)
		PrepareChromeProfileDir(profileDir)
		l = l.UserDataDir(profileDir)
	}

	url, err := l.Launch()
	if err != nil && profileDir != "" && strings.Contains(err.Error(), "SingletonLock") {
		ForceUnlockChromeProfile(profileDir)
		time.Sleep(400 * time.Millisecond)
		url, err = NewLauncher().
			Headless(false).
			Set("--disable-blink-features", "AutomationControlled").
			Set("--exclude-switches", "enable-automation").
			Set("--no-sandbox").
			Set("--disable-gpu").
			Set("--disable-dev-shm-usage").
			UserDataDir(profileDir).
			Launch()
	}
	if err != nil {
		return "", wrapChromeLaunchErr(err)
	}

	b := rod.New().ControlURL(url).MustConnect()

	// Open a blank page and navigate to the platform — this ensures any future
	// pre-navigation setup (e.g. cookie injection) runs before the login page loads.
	page, pageErr := b.Page(proto.TargetCreateTarget{URL: "about:blank"})
	if pageErr != nil {
		_ = b.Close()
		return "", fmt.Errorf("browser: create page: %w", pageErr)
	}
	if navErr := page.Navigate(loginURL); navErr != nil {
		_ = b.Close()
		return "", fmt.Errorf("browser: navigate to %s: %w", loginURL, navErr)
	}
	if platform == "seek" {
		_ = page.Timeout(15 * time.Second).WaitLoad()
		_ = page.Timeout(3 * time.Second).WaitStable(500 * time.Millisecond)
		if err := RecoverSeekBrowserUpgrade(page, loginURL); err != nil {
			_ = b.Close()
			return "", err
		}
	}

	sess := &Session{
		ID:        uuid.New().String(),
		Platform:  platform,
		UserID:    userID,
		Browser:   b,
		CreatedAt: time.Now(),
	}
	m.sessions[sess.ID] = sess
	return sess.ID, nil
}

// CaptureCookies extracts all cookies and closes the browser only on success.
// Returns ErrSessionOwnership if the session belongs to a different user.
// Returns ErrNotLoggedIn if the page still looks logged out — callers must
// finish login before saving, otherwise a dead session would be persisted.
func (m *Manager) CaptureCookies(ctx context.Context, userID, sessionID string) ([]byte, error) {
	return m.captureCookies(ctx, userID, sessionID, nil)
}

// CaptureCookiesWithCommit retains the pending browser until durable storage
// succeeds. Failed probes and persistence failures remain retryable in place.
func (m *Manager) CaptureCookiesWithCommit(ctx context.Context, userID, sessionID string, commit func([]byte) error) ([]byte, error) {
	if commit == nil {
		return nil, fmt.Errorf("browser: session persistence callback is required")
	}
	return m.captureCookies(ctx, userID, sessionID, commit)
}

func (m *Manager) captureCookies(ctx context.Context, userID, sessionID string, commit func([]byte) error) ([]byte, error) {
	m.mu.Lock()
	sess, ok := m.sessions[sessionID]
	if !ok {
		m.mu.Unlock()
		return nil, ErrNotFound
	}
	if sess.UserID != userID {
		m.mu.Unlock()
		return nil, ErrSessionOwnership
	}
	if sess.capturing {
		m.mu.Unlock()
		return nil, fmt.Errorf("browser: session save is already in progress")
	}
	sess.capturing = true
	m.mu.Unlock()

	committed := false
	defer func() {
		m.mu.Lock()
		if m.sessions[sessionID] == sess {
			sess.capturing = false
		}
		m.mu.Unlock()
		if committed && sess.Browser != nil {
			_ = sess.Browser.Close()
		}
	}()

	if sess.Browser == nil {
		return nil, fmt.Errorf("browser: no browser connection")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	pages, err := sess.Browser.Context(ctx).Timeout(5 * time.Second).Pages()
	if err != nil {
		return nil, fmt.Errorf("browser: list open pages: %w", err)
	}
	if len(pages) == 0 {
		return nil, fmt.Errorf("browser: no pages open")
	}
	page, err := selectSessionCapturePage(ctx, pages, sess.Platform)
	if err != nil {
		return nil, err
	}

	// NetworkGetAllCookies returns every cookie in the browser regardless of domain,
	// including subdomains (id.seek.com, api.seek.com, etc.) that page.Cookies(nil)
	// would miss since that only returns cookies matching the current page URL.
	result, err := proto.NetworkGetAllCookies{}.Call(page.Timeout(5 * time.Second))
	if err != nil {
		return nil, fmt.Errorf("browser: get all cookies: %w", err)
	}

	var out []Cookie
	for _, c := range result.Cookies {
		out = append(out, Cookie{
			Name:     c.Name,
			Value:    c.Value,
			Domain:   string(c.Domain),
			Path:     c.Path,
			Expires:  float64(c.Expires),
			HTTPOnly: c.HTTPOnly,
			Secure:   bool(c.Secure),
			SameSite: string(c.SameSite),
		})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: no cookies captured — finish logging in first", ErrNotLoggedIn)
	}
	// Extra guard for Seek: require at least one cookie on a seek.com host so we
	// don't persist an empty/guest jar after a failed login.
	if sess.Platform == "seek" && !hasSeekHostCookie(out) {
		return nil, fmt.Errorf("%w: no Seek cookies found — finish signing in, then save again", ErrNotLoggedIn)
	}
	encoded, err := MarshalCookies(out)
	if err != nil {
		return nil, err
	}
	if sess.Platform == "seek" {
		storage, err := CaptureLocalStorage(page, sess.Platform)
		if err != nil {
			return nil, err
		}
		encoded, err = json.Marshal(SessionState{Cookies: out, LocalStorage: storage})
		if err != nil {
			return nil, err
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m.mu.Lock()
	if m.sessions[sessionID] != sess {
		m.mu.Unlock()
		return nil, ErrNotFound
	}
	if commit != nil {
		if err := commit(encoded); err != nil {
			m.mu.Unlock()
			return nil, err
		}
	}
	delete(m.sessions, sessionID)
	m.mu.Unlock()
	committed = true
	return encoded, nil
}

func selectSessionCapturePage(ctx context.Context, pages []*rod.Page, platform string) (*rod.Page, error) {
	var unknown *rod.Page
	var probeErr error
	for i := len(pages) - 1; i >= 0; i-- {
		// Probe deadlines are local to each operation. Keep the candidate on the
		// request context so recovery gets its own budget and a retained unknown
		// layout does not expire while other tabs are inspected.
		page := pages[i].Context(ctx)
		info, err := page.Timeout(5 * time.Second).Info()
		if err != nil || !platformHostMatch(platform, info.URL) {
			continue
		}
		u := strings.ToLower(info.URL)
		if platform == "seek" && (strings.Contains(u, "login.seek.com") || strings.Contains(u, "/oauth/login")) || platform == "linkedin" && (strings.Contains(u, "/login") || strings.Contains(u, "/checkpoint")) {
			continue
		}
		if platform == "seek" {
			target, err := sessionSeekRecoveryTarget(info.URL)
			if err != nil {
				probeErr = err
				continue
			}
			if err := RecoverSeekBrowserUpgrade(page, target); err != nil {
				probeErr = err
				continue
			}
		}
		state, err := PageLoginState(page.Timeout(5*time.Second), platform)
		if err != nil {
			probeErr = err
			continue
		}
		saveSessionProbeDiagnostic(page, platform, state)
		if state == LoginStateYes {
			return page, nil
		}
		if state == LoginStateUnknown && unknown == nil {
			unknown = page
		}
	}
	// Manual saving retains the established unknown-layout fallback. A stale
	// guest tab must not override another current signed-in platform tab.
	if unknown != nil {
		return unknown, nil
	}
	if probeErr != nil {
		return nil, probeErr
	}
	return nil, fmt.Errorf("%w: finish logging in to %s in the browser window, then save again", ErrNotLoggedIn, platform)
}

func sessionSeekRecoveryTarget(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || seekIssuer(u) == "" {
		return "", ErrSeekBrowserUnsupported
	}
	if !isSeekBrowserUpgrade(raw) {
		return raw, nil
	}
	if next := u.Query().Get("continue"); next != "" {
		parsed, err := url.Parse(next)
		if err != nil {
			return "", ErrSeekBrowserUnsupported
		}
		target := u.ResolveReference(parsed)
		if seekIssuer(target) != seekIssuer(u) || isSeekBrowserUpgrade(target.String()) {
			return "", ErrSeekBrowserUnsupported
		}
		return target.String(), nil
	}
	// A notice without a continuation has no previous listing authority.
	// Return only to that same issuer's home page for manual authentication.
	u.Path, u.RawPath, u.RawQuery, u.Fragment = "/", "", "", ""
	return u.String(), nil
}

// LoginState is the result of probing whether a platform page looks authenticated.
type LoginState string

const (
	LoginStateYes     LoginState = "yes"
	LoginStateNo      LoginState = "no"
	LoginStateUnknown LoginState = "unknown"
)

// PageLoginState probes the DOM/URL for signed-in indicators on a platform page.
func PageLoginState(page *rod.Page, platform string) (LoginState, error) {
	script := loginStateScript(platform)
	if script == "" {
		return LoginStateUnknown, nil
	}
	res, err := page.Eval(script)
	if err != nil {
		return LoginStateUnknown, err
	}
	switch res.Value.Str() {
	case "yes":
		return LoginStateYes, nil
	case "no":
		return LoginStateNo, nil
	default:
		return LoginStateUnknown, nil
	}
}

// ShouldPersistCookies reports whether a cookie snapshot should be written back
// to the session store. Only persist when we positively see a logged-in UI —
// never overwrite a good session with a guest/unknown jar.
func ShouldPersistCookies(state LoginState, checkErr error) bool {
	if checkErr != nil {
		return false
	}
	return state == LoginStateYes
}

func loginStateScript(platform string) string {
	switch platform {
	case "seek":
		// Seek keeps /oauth/login links in the DOM even when signed in — never
		// treat their mere presence as logged-out. Prefer explicit sign-out /
		// account markers from the live header.
		return `() => {
			const u = (location.href || '').toLowerCase();
			if (u.includes('login.seek.com') || u.includes('/oauth/login') || /\/sign-?in\b/.test(u)) return 'no';
			const visible = el => {
				if (!el || !el.isConnected || el.closest('footer')) return false;
				const rect = el.getBoundingClientRect();
				if (rect.width <= 0 || rect.height <= 0) return false;
				for (let node = el; node; node = node.parentElement) {
					const style = getComputedStyle(node);
					if (node.hidden || node.getAttribute('aria-hidden') === 'true' || style.display === 'none' || style.visibility === 'hidden' || style.visibility === 'collapse' || Number(style.opacity) === 0) return false;
				}
				return true;
			};
			const any = selector => [...document.querySelectorAll(selector)].some(visible);
			const signInAction = el => visible(el) && /^(sign in|log in|sign in or register)$/i.test((el.getAttribute('aria-label') || el.textContent || '').replace(/\s+/g,' ').trim());
			const primarySignIn = [...document.querySelectorAll('header a,header button,[role="banner"] a,[role="banner"] button')].some(signInAction);
			// SEEK uses sign-in-register for the account-avatar container too.
			// Its name alone cannot contradict positive signed-in evidence.
			if (primarySignIn || [...document.querySelectorAll('[data-automation="sign in"], [data-automation="sign-in"], [data-automation="sign-in-register"]')].some(signInAction)) return 'no';
			if (any('[data-automation="sign out"], [data-automation="sign-out"], [data-automation="account name"], [data-automation="mobile-profile-avatar-wrapper"]')) return 'yes';
			if (any('[data-automation="account-nav"], [data-automation="signed-in-nav"], [aria-label="My account"]')) return 'yes';
			if (any('header a[href="/dashboard"],header [data-automation="profile-link"],header [data-automation="profile"],[role="banner"] a[href="/dashboard"],[role="banner"] [data-automation="profile-link"],[role="banner"] [data-automation="profile"]')) return 'yes';
			return 'unknown';
		}`
	case "linkedin":
		return `() => {
			const u = (location.href || '').toLowerCase();
			if (u.includes('authwall') || u.includes('/login') || u.includes('/checkpoint') || u.includes('/uas/login')) return 'no';
			if (document.querySelector('input[name="session_key"], form.login__form, .login__form')) return 'no';
			if (document.querySelector('#global-nav, .global-nav, [data-test-global-nav], .feed-identity-module')) return 'yes';
			if (document.querySelector('.global-nav__me, img.global-nav__me-photo')) return 'yes';
			if (document.querySelector('[componentkey="primaryNavLinksComponentRef"], [componentkey="navBarJobTypeaheadComponentRef"]')) return 'yes';
			if (document.querySelector('[componentkey^="job-card-component-ref-"]')) return 'yes';
			if (/\/jobs\/search(-results)?\//i.test(location.pathname) && /\d+\s+results?/i.test((document.body.innerText || ''))) return 'yes';
			return 'unknown';
		}`
	default:
		return ""
	}
}

func platformHostMatch(platform, pageURL string) bool {
	u, err := url.Parse(pageURL)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" && u.Port() != "443" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	switch platform {
	case "seek":
		return seekHost(host)
	case "linkedin":
		return host == "linkedin.com" || strings.HasSuffix(host, ".linkedin.com")
	default:
		return false
	}
}

func hasSeekHostCookie(cookies []Cookie) bool {
	for _, c := range cookies {
		d := strings.ToLower(c.Domain)
		if strings.Contains(d, "seek.com") {
			return true
		}
	}
	return false
}

// MarshalCookies serialises cookies to JSON bytes ready for encryption.
func MarshalCookies(cookies []Cookie) ([]byte, error) {
	return json.Marshal(cookies)
}

// UnmarshalCookies deserialises cookies from JSON bytes.
func UnmarshalCookies(data []byte) ([]Cookie, error) {
	state, err := UnmarshalSession(data)
	return state.Cookies, err
}

func UnmarshalSession(data []byte) (SessionState, error) {
	if strings.HasPrefix(strings.TrimSpace(string(data)), "{") {
		var state SessionState
		err := json.Unmarshal(data, &state)
		return state, err
	}
	var cookies []Cookie
	if err := json.Unmarshal(data, &cookies); err != nil {
		return SessionState{}, err
	}
	return SessionState{Cookies: cookies}, nil
}

func CaptureLocalStorage(page *rod.Page, platform string) (map[string]map[string]string, error) {
	info, err := page.Timeout(5 * time.Second).Info()
	if err != nil {
		return nil, err
	}
	if !platformHostMatch(platform, info.URL) {
		return nil, fmt.Errorf("browser: cannot capture authentication storage outside the platform")
	}
	storage, err := page.Timeout(5 * time.Second).Eval(`() => ({[location.origin]: Object.fromEntries(Object.entries(localStorage))})`)
	if err != nil {
		return nil, fmt.Errorf("browser: capture authentication storage: %w", err)
	}
	var values map[string]map[string]string
	if err := storage.Value.Unmarshal(&values); err != nil {
		return nil, fmt.Errorf("browser: decode authentication storage: %w", err)
	}
	return values, nil
}

// RestoreSessionStorage seeds only supported platform origins before SPA scripts run.
// Remove the initializer after warm-up so later navigation cannot replay old tokens.
func RestoreSessionStorage(page *rod.Page, platform string, state SessionState) (func() error, error) {
	allowed := map[string]map[string]string{}
	for origin, values := range state.LocalStorage {
		if platformHostMatch(platform, origin) {
			allowed[origin] = values
		}
	}
	raw, err := json.Marshal(allowed)
	if err != nil {
		return nil, err
	}
	return page.EvalOnNewDocument(`(() => {
		const saved = ` + string(raw) + `
		const values = saved[location.origin]
		if (!values) return
		localStorage.clear()
		for (const [key,value] of Object.entries(values)) localStorage.setItem(key,value)
	})()`)
}

// ToCookieParams converts our Cookie type to go-rod's SetCookiesParams so
// the bot can inject them into a new browser session.
// Seek migrated from seek.com.au to seek.com — rewrite legacy domains so
// old saved sessions still work on the new domain.
func ToCookieParams(cookies []Cookie) []*proto.NetworkCookieParam {
	out := make([]*proto.NetworkCookieParam, 0, len(cookies))
	for i := range cookies {
		c := &cookies[i]
		domain := c.Domain
		if strings.Contains(domain, "seek.com.au") {
			domain = strings.ReplaceAll(domain, "seek.com.au", "seek.com")
		}
		p := &proto.NetworkCookieParam{
			Name:     c.Name,
			Value:    c.Value,
			Domain:   domain,
			Path:     c.Path,
			HTTPOnly: c.HTTPOnly,
			Secure:   c.Secure,
			Expires:  proto.TimeSinceEpoch(c.Expires),
			SameSite: proto.NetworkCookieSameSite(c.SameSite),
		}
		out = append(out, p)
	}
	return out
}

func wrapChromeLaunchErr(err error) error {
	msg := err.Error()
	if strings.Contains(msg, "Missing X server") || strings.Contains(msg, "$DISPLAY") || strings.Contains(msg, "ozone_platform_x11") {
		return fmt.Errorf("browser: no display available — run Jobifai via Docker (Xvfb + noVNC) or set DISPLAY to a running Xvfb : %w", err)
	}
	return fmt.Errorf("browser: launch chrome: %w", err)
}
