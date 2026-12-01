package bot

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/recovery"
)

func TestSeekSearchAuthenticationDistinguishesPrimaryAndFooterLogin(t *testing.T) {
	for _, tc := range []struct {
		name, header, footer string
		guest                bool
	}{
		{"signed-in header with footer login", `<header data-automation='signed-in-nav'>Current account</header>`, `<footer><a data-automation='sign-in' href='/oauth/login'>Sign in</a></footer>`, false},
		{"primary login with account template", `<header><span data-automation='account name'>Current account</span><a href='/oauth/login'>Sign in</a></header>`, "", true},
		{"shared sign-in-register wrapper with signed-in avatar", `<header><div data-automation='sign-in-register'><button data-automation='account name' aria-label='Profile Avatar' style='width:32px;height:32px'><span aria-hidden='true'>Avatar</span></button></div></header>`, "", false},
		{"shared sign-in-register wrapper with guest action", `<header><div data-automation='sign-in-register'><button aria-label='Sign in or register'>Sign in</button></div><span style='display:none' data-automation='account name'>Account template</span></header>`, "", true},
		{"hidden guest wrapper with signed-in avatar", `<header><div style='display:none' data-automation='sign-in-register'><a href='/oauth/login'>Sign in</a></div><button data-automation='account name' aria-label='Profile Avatar'>Avatar</button></header>`, "", false},
		{"shared wrapper primary login overrides visible account", `<header><span data-automation='account name'>Current account</span><div data-automation='sign-in-register'><button>Log in</button></div></header>`, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			html := pipelineGuardKnownHTML("seek")
			html = strings.Replace(html, `<header data-automation="signed-in-nav">Signed in</header>`, tc.header, 1)
			html = strings.Replace(html, "</body>", tc.footer+"</body>", 1)
			model := &searchFixtureModel{}
			b := New(Config{UserID: "seek-visible-auth", RecoveryModel: model})
			br := workerFixtureBrowser(t, func(string) string { return html })
			req := searchFixtureRequest("seek")
			page := navigateAndWait(t, br, req.ExpectedURL)
			jobs, empty, err := b.readSearchBatch(t.Context(), page, req, "Adelaide")
			if tc.guest {
				require.Equal(t, recovery.AuthRequired, recovery.ErrorCode(err))
				require.Empty(t, jobs)
			} else {
				require.NoError(t, err)
				require.Len(t, jobs, 1)
			}
			require.False(t, empty)
			require.Zero(t, model.proposals.Load())
			require.Zero(t, model.verifications.Load())
		})
	}
}
