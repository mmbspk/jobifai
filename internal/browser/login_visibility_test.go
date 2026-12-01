package browser_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/browser"
)

func TestSeekLoginStateRequiresVisibleAccountEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, html string
		want       browser.LoginState
	}{
		{"hidden profile guest", `<header><a href='/oauth/login'>Sign in</a><div style='display:none'><a data-automation='profile-link' href='/dashboard'>Profile</a></div></header>`, browser.LoginStateNo},
		{"hidden account without login marker", `<header><div aria-hidden='true'><span data-automation='account name'>Current account</span></div></header>`, browser.LoginStateUnknown},
		{"contradictory primary login", `<header><span data-automation='account name'>Current account</span><button>Sign in</button></header>`, browser.LoginStateNo},
		{"signed in with footer login", `<header data-automation='signed-in-nav'>Current account</header><footer><a data-automation='sign-in' href='/oauth/login'>Sign in</a></footer>`, browser.LoginStateYes},
		{"signed in account wrapper", `<header><div data-automation='sign-in-register'><button data-automation='account name' aria-label='Profile Avatar'>Profile Avatar</button></div></header>`, browser.LoginStateYes},
		{"guest account wrapper", `<header><div data-automation='sign-in-register'><a href='/oauth/login'>Sign in</a></div></header>`, browser.LoginStateNo},
		{"public profile content", `<main><a data-automation='profile-link' href='/dashboard'>Build your profile</a></main>`, browser.LoginStateUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte("<!doctype html><html><body>" + tc.html + "</body></html>"))
			}))
			t.Cleanup(server.Close)
			launch := browser.NewLauncher().Context(ctx).Headless(true).NoSandbox(os.Getenv("CI") != "").Leakless(false).UserDataDir(t.TempDir())
			endpoint, err := launch.Launch()
			require.NoError(t, err, "these ownership regressions require installed headless Chromium")
			br := rod.New().ControlURL(endpoint)
			require.NoError(t, br.Connect())
			t.Cleanup(func() { _ = br.Close(); launch.Cleanup() })
			page, err := br.Context(ctx).Page(proto.TargetCreateTarget{URL: server.URL})
			require.NoError(t, err)
			require.NoError(t, page.WaitLoad())
			state, err := browser.PageLoginState(page, "seek")
			require.NoError(t, err)
			require.Equal(t, tc.want, state)
			require.Equal(t, tc.want == browser.LoginStateYes, browser.ShouldPersistCookies(state, err))
		})
	}
}
