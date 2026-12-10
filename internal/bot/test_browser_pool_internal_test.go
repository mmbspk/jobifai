package bot

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
	"github.com/stretchr/testify/require"
)

func TestPooledTestBrowserReusesProcessWithoutLeakingState(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte("<html><body>origin</body></html>"))
	}))
	t.Cleanup(srv.Close)
	testBrowsers.closeAll()

	var first *rod.Browser
	t.Run("writer", func(t *testing.T) {
		br := launchTestBrowser(t)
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
		br := launchTestBrowser(t)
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

	testBrowsers.mu.Lock()
	processes := len(testBrowsers.all)
	testBrowsers.mu.Unlock()
	require.Equal(t, 1, processes, "sequential tests share one Chromium process")
}

func TestPooledTestBrowserReplacesAProcessThatDied(t *testing.T) {
	testBrowsers.closeAll()
	t.Run("crash", func(t *testing.T) {
		br := launchTestBrowser(t)
		require.NoError(t, (proto.BrowserClose{}).Call(br))
	})
	t.Run("next", func(t *testing.T) {
		br := launchTestBrowser(t)
		navigateAndWait(t, br, "about:blank")
	})
}
