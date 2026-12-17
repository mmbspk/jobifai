package browser

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
	"github.com/stretchr/testify/require"
)

func managedCaptureBrowser(t *testing.T) *rod.Browser {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	t.Cleanup(cancel)
	launch := NewLauncher().Context(ctx).Headless(true).NoSandbox(os.Getenv("CI") != "").Leakless(false).UserDataDir(t.TempDir())
	endpoint, err := launch.Launch()
	require.NoError(t, err, "session capture regressions require installed headless Chromium")
	br := rod.New().ControlURL(endpoint)
	require.NoError(t, br.Connect())
	t.Cleanup(func() { _ = br.Close(); launch.Cleanup() })
	router := br.HijackRequests()
	router.MustAdd("*", func(request *rod.Hijack) {
		html := `<header><a href='/oauth/login'>Sign in</a><div style='display:none' data-automation='profile-link'>Profile</div></header>`
		if request.Request.URL().Path == "/signed-in" {
			html = `<header><div data-automation='sign-in-register'><button data-automation='account name' aria-label='Profile Avatar'>Profile Avatar</button></div></header><script>window.initialSessionState=localStorage.getItem('auth-fixture')</script>`
		}
		request.Response.SetHeader("Content-Type", "text/html")
		request.Response.SetBody("<!doctype html><html><body>" + html + "</body></html>")
	})
	go router.Run()
	t.Cleanup(func() { _ = router.Stop() })
	require.NoError(t, br.SetCookies([]*proto.NetworkCookieParam{{Name: "fixture-session", Value: "fixture-value", Domain: "au.seek.com", Path: "/", Secure: true}}))
	return br
}

func capturePage(t *testing.T, br *rod.Browser, target string) {
	t.Helper()
	page, err := br.Page(proto.TargetCreateTarget{URL: target})
	require.NoError(t, err)
	require.NoError(t, page.Timeout(5*time.Second).WaitLoad())
}

func TestManagedCapturePreservesRetryAndCommitsBeforeClosing(t *testing.T) {
	br := managedCaptureBrowser(t)
	capturePage(t, br, "https://au.seek.com/guest")
	m := NewManager()
	m.sessions["pending"] = &Session{ID: "pending", UserID: "owner", Platform: "seek", Browser: br}
	commits := 0
	_, err := m.CaptureCookiesWithCommit(t.Context(), "owner", "pending", func([]byte) error { commits++; return nil })
	require.ErrorIs(t, err, ErrNotLoggedIn)
	require.Zero(t, commits)
	id, pending := m.PendingSession("owner", "seek")
	require.True(t, pending)
	require.Equal(t, "pending", id)
	_, err = br.Timeout(time.Second).Pages()
	require.NoError(t, err, "failed save must leave the login browser open")

	// The old guest tab remains open while authentication finishes in a new tab.
	capturePage(t, br, "https://au.seek.com/signed-in")
	storageFailure := errors.New("fixture storage unavailable")
	_, err = m.CaptureCookiesWithCommit(t.Context(), "owner", "pending", func([]byte) error { return storageFailure })
	require.ErrorIs(t, err, storageFailure)
	_, pending = m.PendingSession("owner", "seek")
	require.True(t, pending, "storage failure must retain the same pending connection")
	_, err = br.Timeout(time.Second).Pages()
	require.NoError(t, err)

	cookies, err := m.CaptureCookiesWithCommit(t.Context(), "owner", "pending", func(data []byte) error {
		commits++
		parsed, parseErr := UnmarshalCookies(data)
		require.NoError(t, parseErr)
		require.NotEmpty(t, parsed)
		return nil
	})
	require.NoError(t, err)
	require.NotEmpty(t, cookies)
	require.Equal(t, 1, commits)
	_, pending = m.PendingSession("owner", "seek")
	require.False(t, pending)
	require.Eventually(t, func() bool {
		pages, pageErr := br.Timeout(time.Second).Pages()
		return pageErr != nil || len(pages) == 0
	}, 3*time.Second, 25*time.Millisecond, "successful durable save should close the login browser")
}

func TestManagedCaptureCannotUseForeignTabOrAnotherUser(t *testing.T) {
	br := managedCaptureBrowser(t)
	capturePage(t, br, "https://au.seek.com/guest")
	capturePage(t, br, "https://foreign.example/signed-in?next=seek.com")
	m := NewManager()
	m.sessions["pending"] = &Session{ID: "pending", UserID: "owner", Platform: "seek", Browser: br}
	_, err := m.CaptureCookies(t.Context(), "other", "pending")
	require.ErrorIs(t, err, ErrSessionOwnership)
	_, err = m.CaptureCookiesWithCommit(t.Context(), "owner", "pending", func([]byte) error { t.Fatal("foreign tab cannot authorize a saved session"); return nil })
	require.ErrorIs(t, err, ErrNotLoggedIn)
	_, pending := m.PendingSession("owner", "seek")
	require.True(t, pending)
}

func TestSeekStorageTransfersToIsolatedBrowserBeforePageScripts(t *testing.T) {
	source := managedCaptureBrowser(t)
	capturePage(t, source, "https://au.seek.com/signed-in")
	pages, err := source.Pages()
	require.NoError(t, err)
	_, err = pages[0].Eval(`() => localStorage.setItem('auth-fixture', 'saved-state')`)
	require.NoError(t, err)
	m := NewManager()
	m.sessions["pending"] = &Session{ID: "pending", UserID: "owner", Platform: "seek", Browser: source}
	raw, err := m.CaptureCookiesWithCommit(t.Context(), "owner", "pending", func([]byte) error { return nil })
	require.NoError(t, err)
	state, err := UnmarshalSession(raw)
	require.NoError(t, err)
	require.Equal(t, "saved-state", state.LocalStorage["https://au.seek.com"]["auth-fixture"])

	dest := managedCaptureBrowser(t)
	page, err := dest.Page(proto.TargetCreateTarget{URL: "about:blank"})
	require.NoError(t, err)
	remove, err := RestoreSessionStorage(page, "seek", state)
	require.NoError(t, err)
	require.NoError(t, page.Navigate("https://au.seek.com/signed-in"))
	require.NoError(t, page.WaitLoad())
	value, err := page.Eval(`() => window.initialSessionState`)
	require.NoError(t, err)
	require.Equal(t, "saved-state", value.Value.String())
	require.NoError(t, remove())
	_, err = page.Eval(`() => localStorage.setItem('auth-fixture', 'rotated-state')`)
	require.NoError(t, err)
	require.NoError(t, page.Navigate("https://au.seek.com/signed-in"))
	require.NoError(t, page.WaitLoad())
	value, err = page.Eval(`() => localStorage.getItem('auth-fixture')`)
	require.NoError(t, err)
	require.Equal(t, "rotated-state", value.Value.String(), "navigation must not replay consumed tokens")
	state.LocalStorage["https://foreign.example"] = map[string]string{"auth-fixture": "must-not-transfer"}
	remove, err = RestoreSessionStorage(page, "seek", state)
	require.NoError(t, err)
	require.NoError(t, page.Navigate("https://foreign.example/signed-in"))
	require.NoError(t, page.WaitLoad())
	value, err = page.Eval(`() => localStorage.getItem('auth-fixture')`)
	require.NoError(t, err)
	require.True(t, value.Value.Nil())
	require.NoError(t, remove())
}

func TestSessionSeekRecoveryTargetPreservesNativeContinuation(t *testing.T) {
	target, err := sessionSeekRecoveryTarget("https://au.seek.com/browser-upgrade?continue=%2Fjob%2F123%2Fapply")
	require.NoError(t, err)
	require.Equal(t, "https://au.seek.com/job/123/apply", target)
	for _, raw := range []string{"https://au.seek.com/browser-upgrade?continue=https%3A%2F%2Fforeign.example%2F", "https://au.seek.com/browser-upgrade?continue=https%3A%2F%2Fnz.seek.com%2Fjob%2F123", "https://au.seek.com/browser-upgrade?continue=%2Fbrowser-upgrade"} {
		_, err = sessionSeekRecoveryTarget(raw)
		require.ErrorIs(t, err, ErrSeekBrowserUnsupported)
	}
}
