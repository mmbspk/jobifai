package browser_test

import (
	"context"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/browser"
)

func seekUpgradeFixtureBrowser(t *testing.T, body func(string) (string, bool)) *rod.Browser {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	t.Cleanup(cancel)
	launch := browser.NewLauncher().Context(ctx).Headless(true).NoSandbox(os.Getenv("CI") != "").Leakless(false).UserDataDir(t.TempDir())
	endpoint, err := launch.Launch()
	require.NoError(t, err, "SEEK compatibility regressions require installed headless Chromium")
	br := rod.New().ControlURL(endpoint)
	require.NoError(t, br.Connect())
	t.Cleanup(func() { _ = br.Close(); launch.Cleanup() })
	router := br.HijackRequests()
	router.MustAdd("*", func(h *rod.Hijack) {
		h.Response.SetHeader("Content-Type", "text/html")
		html, cookie := body(h.Request.URL().Path)
		if cookie {
			h.Response.SetHeader("Set-Cookie", "UpdateBrowserMessage=1; Path=/; Secure; SameSite=Lax")
		}
		h.Response.SetBody("<!doctype html><html><body>" + html + "</body></html>")
	})
	go router.Run()
	t.Cleanup(func() { router.MustStop() })
	return br
}

func TestSeekUpgradeWaitsForDelayedAcknowledgement(t *testing.T) {
	markup := `<h1>Browser Upgrade</h1><button style='padding:25px' onclick="localStorage.setItem('presses',String(Number(localStorage.getItem('presses')||0)+1));const trusted=event.isTrusted;setTimeout(()=>{document.cookie='UpdateBrowserMessage=1; path=/';localStorage.setItem('ackTrusted',String(trusted));location.href='/'},400)">Continue and remind me later</button>`
	br := seekUpgradeFixtureBrowser(t, func(path string) (string, bool) {
		if path == "/browser-upgrade" {
			return markup, false
		}
		if strings.HasPrefix(path, "/job/") {
			return `<script>if(!document.cookie.includes('UpdateBrowserMessage=1'))location.href='/browser-upgrade?continue='+encodeURIComponent(location.href)</script><h1>Engineer</h1>`, false
		}
		return "<main>SEEK home</main>", false
	})
	target := "https://au.seek.com/job/123"
	page, err := br.Page(proto.TargetCreateTarget{URL: "https://au.seek.com/browser-upgrade?continue=" + url.QueryEscape(target)})
	require.NoError(t, err)
	require.NoError(t, page.WaitLoad())
	require.NoError(t, browser.RecoverSeekBrowserUpgrade(page, target))
	info, err := page.Info()
	require.NoError(t, err)
	require.Equal(t, target, info.URL)
	state, err := page.Eval(`()=>[localStorage.getItem('presses'),localStorage.getItem('ackTrusted'),document.querySelector('h1').textContent]`)
	require.NoError(t, err)
	require.Equal(t, "1", state.Value.Get("0").String())
	require.Equal(t, "true", state.Value.Get("1").String())
	require.Equal(t, "Engineer", state.Value.Get("2").String())
}

func TestSeekUpgradeUsesOnlyVisibleOwnedNativeControl(t *testing.T) {
	for _, tc := range []struct {
		name, markup string
		blocked      bool
	}{
		{"hidden ancestor", `<h1>Browser Upgrade</h1><div style='opacity:0'><button onclick="localStorage.setItem('unexpected','true')">Continue and remind me later</button></div><span role='button' tabindex='0' style='display:inline-block;padding:25px' onclick="localStorage.setItem('ackTrusted',String(event.isTrusted));document.cookie='UpdateBrowserMessage=1; path=/';location.href='/'">Continue and remind me later</span>`, false},
		{"native link", `<h1>Browser Upgrade</h1><a href='/ack' style='display:inline-block;padding:25px' onclick="localStorage.setItem('ackTrusted',String(event.isTrusted))">Continue and remind me later</a>`, false},
		{"external link", `<h1>Browser Upgrade</h1><a href='https://example.org/' onclick="localStorage.setItem('unexpected','true')">Continue and remind me later</a>`, true},
		{"replaced after hover", `<h1>Browser Upgrade</h1><button style='padding:25px' onmouseenter="const next=this.cloneNode(true);next.removeAttribute('onmouseenter');next.onclick=()=>localStorage.setItem('unexpected','true');this.replaceWith(next)">Continue and remind me later</button>`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			br := seekUpgradeFixtureBrowser(t, func(path string) (string, bool) {
				if path == "/browser-upgrade" {
					return tc.markup, false
				}
				return "<h1>Engineer</h1>", path == "/ack"
			})
			page, err := br.Page(proto.TargetCreateTarget{URL: "https://au.seek.com/browser-upgrade"})
			require.NoError(t, err)
			require.NoError(t, page.WaitLoad())
			err = browser.RecoverSeekBrowserUpgrade(page, "https://au.seek.com/job/123")
			if tc.blocked {
				require.ErrorIs(t, err, browser.ErrSeekBrowserUnsupported)
			} else {
				require.NoError(t, err)
			}
			state, err := page.Eval(`()=>[localStorage.getItem('unexpected'),localStorage.getItem('ackTrusted')]`)
			require.NoError(t, err)
			require.NotEqual(t, "true", state.Value.Get("0").String())
			if !tc.blocked {
				require.Equal(t, "true", state.Value.Get("1").String())
			}
		})
	}
}

func TestSeekUpgradeCanonicalAUNoticeRetainsIssuerBoundary(t *testing.T) {
	for _, origin := range []string{"https://seek.com", "https://www.seek.com", "https://www.seek.com.au", "https://nz.seek.com"} {
		t.Run(origin, func(t *testing.T) {
			br := seekUpgradeFixtureBrowser(t, func(path string) (string, bool) {
				if path == "/browser-upgrade" {
					return `<h1>Browser Upgrade</h1><button onclick="document.cookie='UpdateBrowserMessage=1; path=/';location.href='/'">Continue and remind me later</button>`, false
				}
				return "<h1>Engineer</h1>", false
			})
			page, err := br.Page(proto.TargetCreateTarget{URL: origin + "/browser-upgrade"})
			require.NoError(t, err)
			require.NoError(t, page.WaitLoad())
			err = browser.RecoverSeekBrowserUpgrade(page, "https://au.seek.com/job/123")
			if origin == "https://nz.seek.com" {
				require.ErrorIs(t, err, browser.ErrSeekBrowserUnsupported)
				value, err := page.Eval(`()=>document.cookie`)
				require.NoError(t, err)
				require.NotContains(t, value.Value.String(), "UpdateBrowserMessage")
			} else {
				require.NoError(t, err)
				info, err := page.Info()
				require.NoError(t, err)
				require.Equal(t, "https://au.seek.com/job/123", info.URL)
			}
		})
	}
}
