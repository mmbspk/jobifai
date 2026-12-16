package handler

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/launcher"
	"github.com/go-rod/rod/lib/proto"
	"github.com/stretchr/testify/require"
)

func TestLinkedInMember(t *testing.T) {
	require.Equal(t, "https://www.linkedin.com/in/a-b/", memberURL("linkedin.com/in/a-b?trk=x"))
	for _, v := range []string{"http://linkedin.com/in/me", "https://linkedin.com.evil.com/in/me", "https://user@linkedin.com/in/me", "linkedin.com/jobs", "linkedin.com/in/a%2Fb", "linkedin.com:443/in/a"} {
		require.Empty(t, memberURL(v))
	}
	require.Empty(t, memberHTML(strings.NewReader("<main><h1>Sign in</h1></main>")))
	require.Equal(t, "Alex\nDeveloper", memberHTML(strings.NewReader(`<main><h1>Alex</h1><section class="experience">Developer<script>secret</script></section><aside>Other</aside></main>`)))
}

func TestConnectedMemberSections(t *testing.T) {
	if testing.Short() {
		t.Skip("browser fixture")
	}
	bin, ok := launcher.LookPath()
	if !ok {
		t.Skip("Chrome not installed")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	l := launcher.New().Bin(bin).Context(ctx).Headless(true).NoSandbox(true)
	control, err := l.Launch()
	require.NoError(t, err)
	defer l.Cleanup()
	defer l.Kill()
	b := rod.New().ControlURL(control).Context(ctx)
	require.NoError(t, b.Connect())
	defer func() { _ = b.Close() }()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, `<main><section><h2>Alex</h2><a href="/in/alex/edit/intro/">Edit</a></section>
 <section><h2>Dashboard</h2>Private</section>
 <section><h2>Experience</h2>Engineer</section>
 <section><h2>Skills (2)</h2>Go and SQL</section>
 <aside><section><h2>Experience</h2>Other person</section></aside>
 <section><h2>Following</h2>Unrelated</section><footer>Footer</footer></main>`)
	}))
	defer srv.Close()
	page, err := b.Page(proto.TargetCreateTarget{URL: srv.URL + "/in/alex/"})
	require.NoError(t, err)
	require.NoError(t, page.WaitLoad())
	mismatch, err := page.Eval(memberScript, srv.URL+"/in/other/")
	require.NoError(t, err)
	require.Empty(t, mismatch.Value.Str())
	result, err := page.Eval(memberScript, srv.URL+"/in/alex/")
	require.NoError(t, err)
	require.Contains(t, result.Value.Str(), "Engineer")
	require.Contains(t, result.Value.Str(), "Go and SQL")
	for _, skip := range []string{"Private", "Other person", "Unrelated", "Footer"} {
		require.NotContains(t, result.Value.Str(), skip)
	}
}
