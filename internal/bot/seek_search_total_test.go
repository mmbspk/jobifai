package bot

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/recovery"
)

func TestSeekSearchLoadNavigationRaceUsesOnlyCurrentVerifiedDOM(t *testing.T) {
	for _, mode := range []string{"native", "foreign"} {
		t.Run(mode, func(t *testing.T) {
			first := `<html><body><img src="/slow.png"><script>setTimeout(()=>{const u=new URL(location.href);u.searchParams.set('ref','ready');DESTINATION;location.replace(u);},100);</script></body></html>`
			destination := ""
			if mode == "foreign" {
				destination = "u.host='outside.example';"
			}
			first = strings.Replace(first, "DESTINATION;", destination, 1)
			br := workerFixtureBrowser(t, func(target string) string {
				if strings.HasSuffix(target, "/slow.png") {
					time.Sleep(800 * time.Millisecond)
					return "image"
				}
				if strings.Contains(target, "ref=ready") {
					return pipelineGuardKnownHTML("seek")
				}
				return first
			})
			page := br.MustPage("")
			b := New(Config{Settings: domain.GeneralSettings{MaxJobsPerKeyword: 1}})
			var events bytes.Buffer
			b.log = zerolog.New(&events)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			jobs, err := b.scrapeSeekJobs(ctx, page, "Engineer", "Adelaide", domain.SearchTarget{Location: "Adelaide"})
			if mode == "native" {
				require.NoError(t, err)
				require.Len(t, jobs, 1)
				require.Contains(t, events.String(), "WaitLoad did not finish")
			} else {
				require.Error(t, err)
				require.Empty(t, jobs)
				require.Equal(t, recovery.InvalidScope, recovery.ErrorCode(err))
			}
		})
	}
}

func TestSeekNativeSearchExactTotalEstablishesSinglePageEnd(t *testing.T) {
	for _, tc := range []struct {
		name, counter string
		end           bool
	}{
		{"exact total", "1 job", true},
		{"incomplete total", "2 jobs", false},
		{"approximate total", "1+ jobs", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			html := strings.Replace(pipelineGuardKnownHTML("seek"), "</main>", "<span data-automation=jobCounter>"+tc.counter+"</span></main>", 1)
			br := workerFixtureBrowser(t, func(string) string { return html })
			req := searchFixtureRequest("seek")
			page := navigateAndWait(t, br, req.ExpectedURL)
			advanced, end, err := New(Config{}).advanceSearchResults(t.Context(), page, req)
			require.False(t, advanced)
			require.Equal(t, tc.end, end)
			if tc.end {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
			}
		})
	}
}

func TestSeekNativeSearchNumberedLinksDoNotCompeteWithNext(t *testing.T) {
	req := searchFixtureRequest("seek")
	first := strings.Replace(pipelineGuardKnownHTML("seek"), "</main>", `<nav aria-label="Pagination"><a href="?keywords=Engineer&amp;where=Adelaide&amp;page=2">2</a><a href="?keywords=Engineer&amp;where=Adelaide&amp;page=3">3</a><a href="?keywords=Engineer&amp;where=Adelaide&amp;page=2" onclick="localStorage.setItem('nativeNext',String(event.isTrusted))">Next</a></nav></main>`, 1)
	last := strings.ReplaceAll(pipelineGuardKnownHTML("seek"), "111", "222")
	br := workerFixtureBrowser(t, func(target string) string {
		if strings.Contains(target, "page=2") {
			return last
		}
		return first
	})
	page := navigateAndWait(t, br, req.ExpectedURL)
	advanced, end, err := New(Config{}).advanceSearchResults(t.Context(), page, req)
	require.NoError(t, err)
	require.True(t, advanced)
	require.False(t, end)
	state, err := page.Eval(`()=>localStorage.getItem('nativeNext')`)
	require.NoError(t, err)
	require.Equal(t, "true", state.Value.String())
}

func TestSeekNativeSearchConflictingNextDestinationsRemainHeld(t *testing.T) {
	req := searchFixtureRequest("seek")
	html := strings.Replace(pipelineGuardKnownHTML("seek"), "</main>", `<nav><a href="?keywords=Engineer&amp;where=Adelaide&amp;page=2" onclick="window.unexpected=true;event.preventDefault()">Next</a><a href="?keywords=Engineer&amp;where=Adelaide&amp;pageNumber=2" onclick="window.unexpected=true;event.preventDefault()">Next</a></nav></main>`, 1)
	br := workerFixtureBrowser(t, func(string) string { return html })
	page := navigateAndWait(t, br, req.ExpectedURL)
	advanced, end, err := New(Config{}).advanceSearchResults(t.Context(), page, req)
	require.Equal(t, recovery.InvalidPlan, recovery.ErrorCode(err))
	require.False(t, advanced)
	require.False(t, end)
	state, err := page.Eval(`()=>!!window.unexpected`)
	require.NoError(t, err)
	require.False(t, state.Value.Bool())
}
