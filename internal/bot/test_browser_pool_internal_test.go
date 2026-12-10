package bot

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
	"github.com/stretchr/testify/require"
)

// These tests use their own pool so they never close processes that other
// tests hold from the shared pool.
func newIsolatedTestBrowserPool(t *testing.T) *testBrowserPool {
	p := &testBrowserPool{maxIdle: 1}
	t.Cleanup(p.closeAll)
	return p
}

func TestPooledTestBrowserReusesProcessWithoutLeakingState(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte("<html><body>origin</body></html>"))
	}))
	t.Cleanup(srv.Close)
	pool := newIsolatedTestBrowserPool(t)

	var first *rod.Browser
	t.Run("writer", func(t *testing.T) {
		br := pool.launch(t)
		first = br
		router := br.HijackRequests()
		router.MustAdd("*", func(h *rod.Hijack) {
			h.Response.SetHeader("Content-Type", "text/html; charset=utf-8")
			h.Response.SetBody("<html><body>hijacked</body></html>")
		})
		go router.Run()
		t.Cleanup(func() { _ = router.Stop() })
		page := navigateAndWait(t, br, srv.URL)
		require.Equal(t, "hijacked", page.MustElement("body").MustText())
		page.MustEval(`()=>{localStorage.setItem('leak','1');document.cookie='leak=1; path=/'}`)
	})

	t.Run("reader", func(t *testing.T) {
		br := pool.launch(t)
		require.NotEqual(t, first.BrowserContextID, br.BrowserContextID)
		pages, err := br.Pages()
		require.NoError(t, err)
		for _, page := range pages {
			info, err := page.Info()
			require.NoError(t, err)
			require.NotEqual(t, first.BrowserContextID, info.BrowserContextID, "the earlier context's pages are closed")
		}
		page := navigateAndWait(t, br, srv.URL)
		require.Equal(t, "origin", page.MustElement("body").MustText(), "request interception does not carry over")
		state := page.MustEval(`()=>String(localStorage.getItem('leak'))+'|'+document.cookie`).String()
		require.Equal(t, "null|", state)
		cookies, err := br.GetCookies()
		require.NoError(t, err)
		require.Empty(t, cookies)
	})

	require.Equal(t, 1, pool.processes(), "sequential tests share one Chromium process")
}

func TestPooledTestBrowserReplacesAProcessThatDied(t *testing.T) {
	pool := newIsolatedTestBrowserPool(t)
	t.Run("crash", func(t *testing.T) {
		br := pool.launch(t)
		require.NoError(t, (proto.BrowserClose{}).Call(br))
	})
	t.Run("next", func(t *testing.T) {
		br := pool.launch(t)
		navigateAndWait(t, br, "about:blank")
	})
	require.Equal(t, 1, pool.processes(), "the dead process is no longer tracked")
}

func TestPooledTestBrowserReleasedWhenUntrackedIsClosedNotReused(t *testing.T) {
	pool := newIsolatedTestBrowserPool(t)
	base := pool.acquire(t)
	// A process launched while closeAll ran is live but no longer tracked.
	pool.mu.Lock()
	pool.all = nil
	pool.mu.Unlock()
	pool.release(base)
	require.Eventually(t, func() bool { return !testBrowserAlive(base) }, 10*time.Second, 50*time.Millisecond, "an untracked process is closed so CloseTestBrowsers cannot miss it")
	pool.mu.Lock()
	idle := len(pool.idle)
	pool.mu.Unlock()
	require.Zero(t, idle)
}
