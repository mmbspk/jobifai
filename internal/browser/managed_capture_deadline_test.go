package browser

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
	"github.com/stretchr/testify/require"
)

func managedDelayedCaptureBrowser(t *testing.T) *rod.Browser {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	t.Cleanup(cancel)
	launch := NewLauncher().Context(ctx).Headless(true).NoSandbox(os.Getenv("CI") != "").Leakless(false).UserDataDir(t.TempDir())
	endpoint, err := launch.Launch()
	require.NoError(t, err)
	br := rod.New().ControlURL(endpoint)
	require.NoError(t, br.Connect())
	t.Cleanup(func() { _ = br.Close(); launch.Cleanup() })
	router := br.HijackRequests()
	router.MustAdd("*", func(request *rod.Hijack) {
		html := `<header data-automation='signed-in-nav'>Current account</header>`
		switch request.Request.URL().Path {
		case "/browser-upgrade":
			html = `<button onclick="this.disabled=true;setTimeout(() => { document.cookie='UpdateBrowserMessage=acknowledged;path=/;Secure'; location.href='/signed-in'; }, 6000)">Continue and remind me later</button>`
		case "/unknown-layout":
			html = `<header>Current account navigation has moved</header><main>Profile settings</main>`
		}
		request.Response.SetHeader("Content-Type", "text/html")
		request.Response.SetBody("<!doctype html><html><body>" + html + "</body></html>")
	})
	go router.Run()
	t.Cleanup(func() { _ = router.Stop() })
	require.NoError(t, br.SetCookies([]*proto.NetworkCookieParam{{Name: "fixture-session", Value: "fixture-value", Domain: "au.seek.com", Path: "/", Secure: true}}))
	return br
}

func TestManagedCaptureAllowsDelayedSeekCompatibilityAcknowledgement(t *testing.T) {
	br := managedDelayedCaptureBrowser(t)
	capturePage(t, br, "https://au.seek.com/browser-upgrade?continue=%2Fsigned-in")
	m := NewManager()
	m.sessions["pending"] = &Session{ID: "pending", UserID: "owner", Platform: "seek", Browser: br}
	committed := false
	cookies, err := m.CaptureCookiesWithCommit(t.Context(), "owner", "pending", func(data []byte) error {
		parsed, parseErr := UnmarshalCookies(data)
		require.NoError(t, parseErr)
		acknowledged := false
		for _, cookie := range parsed {
			if cookie.Name == "UpdateBrowserMessage" && cookie.Value == "acknowledged" {
				acknowledged = true
			}
		}
		require.True(t, acknowledged, "persist only after the delayed native acknowledgement finishes")
		committed = true
		return nil
	})
	require.NoError(t, err, "short DOM probes must not consume the compatibility recovery budget")
	require.NotEmpty(t, cookies)
	require.True(t, committed)
	_, pending := m.PendingSession("owner", "seek")
	require.False(t, pending)
}

func TestManagedCaptureRetainsUnknownLayoutManualFallback(t *testing.T) {
	br := managedDelayedCaptureBrowser(t)
	capturePage(t, br, "https://au.seek.com/unknown-layout")
	m := NewManager()
	m.sessions["pending"] = &Session{ID: "pending", UserID: "owner", Platform: "seek", Browser: br}
	committed := false
	_, err := m.CaptureCookiesWithCommit(t.Context(), "owner", "pending", func([]byte) error {
		committed = true
		return nil
	})
	require.NoError(t, err)
	require.True(t, committed, "manual Save retains the established unknown-layout fallback")
}
