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
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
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
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if r.URL.Path == "/in/alex/details/skills/" {
			_, _ = io.WriteString(w, `<main style="height:2000px"><section>
            <script>
              window.addEventListener('scroll', () => {
                const section = document.querySelector('section')
                // The first row arrives after the normal seven idle polls.
                setTimeout(() => section.insertAdjacentHTML('beforeend', '<div>Go<a href="/in/alex/details/skills/edit/forms/1/"></a></div>'), 3000)
                setTimeout(() => section.insertAdjacentHTML('beforeend', '<div>SQL<a href="/in/alex/details/skills/edit/forms/2/"></a></div>'), 3400)
              }, { once: true })
            </script>
            <a href="/in/alex/details/skills/edit/forms/new/">Add</a>
            <a href="/in/bob/details/skills/edit/forms/3/">Other</a></section></main>`)
			return
		}
		_, _ = io.WriteString(w, `<main><section><h2>Alex</h2><a href="/in/alex/edit/intro/">Edit</a></section>
 <section><h2>Dashboard</h2>Private</section>
 <section><h2>Experience</h2>Engineer<button onclick="this.replaceWith('Expanded responsibilities')">… more</button></section>
 <section><h2>Skills (2)</h2>Go<a href="/in/alex/details/skills/">Show all</a></section>
 <aside><section><h2>Experience</h2>Other person</section></aside>
 <section><h2>Following</h2>Unrelated</section><footer>Footer</footer></main>`)
	}))
	defer srv.Close()
	page, err := b.Page(proto.TargetCreateTarget{URL: srv.URL + "/in/alex/"})
	require.NoError(t, err)
	require.NoError(t, page.WaitLoad())
	mismatch, err := page.Eval(memberScript, srv.URL+"/in/other/")
	require.NoError(t, err)
	require.Empty(t, mismatch.Value.Arr())
	member, err := readMemberSections(page, srv.URL+"/in/alex/")
	require.NoError(t, err)
	require.Contains(t, member.Text, "Expanded responsibilities")
	require.Equal(t, []string{"Go", "SQL"}, member.Skills)
	require.NoError(t, page.Navigate(srv.URL+"/in/alex/"))
	require.NoError(t, page.WaitLoad())
	_, err = page.Eval(`()=>{[...document.querySelectorAll('h2')].find(h=>h.innerText.startsWith('Skills')).innerText='Skills (3)'}`)
	require.NoError(t, err)
	_, err = readMemberSections(page, srv.URL+"/in/alex/")
	require.ErrorIs(t, err, errPartialMember)
	for _, skip := range []string{"Private", "Other person", "Unrelated", "Footer", "Show all"} {
		require.NotContains(t, member.Text, skip)
	}
}
