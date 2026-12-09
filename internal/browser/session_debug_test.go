package browser

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-rod/rod/lib/proto"
	"github.com/stretchr/testify/require"
)

func TestSessionDiagnosticsBoundRetentionWithoutDeletingOtherArtifacts(t *testing.T) {
	root := t.TempDir()
	now := time.Now()
	for i := 0; i < 25; i++ {
		path := filepath.Join(root, fmt.Sprintf("seek-session-probe-%02d", i))
		require.NoError(t, os.Mkdir(path, 0700))
		at := now.Add(-time.Duration(i) * time.Minute)
		require.NoError(t, os.Chtimes(path, at, at))
	}
	old := filepath.Join(root, "linkedin-session-probe-expired")
	require.NoError(t, os.Mkdir(old, 0700))
	at := now.Add(-49 * time.Hour)
	require.NoError(t, os.Chtimes(old, at, at))
	unrelated := filepath.Join(root, "other-diagnostic")
	require.NoError(t, os.Mkdir(unrelated, 0700))
	require.NoError(t, os.Chtimes(unrelated, at, at))
	require.NoError(t, pruneSessionDiagnostics(root, now))
	entries, err := os.ReadDir(root)
	require.NoError(t, err)
	require.Len(t, entries, 21)
	_, err = os.Stat(unrelated)
	require.NoError(t, err)
	_, err = os.Stat(old)
	require.True(t, os.IsNotExist(err))
}

func TestSessionDiagnosticHTMLExcludesCredentialsScriptsAndQueryTokens(t *testing.T) {
	root := t.TempDir()
	t.Setenv("JOBIFAI_APPLY_DEBUG_DIR", root)
	br := managedCaptureBrowser(t)
	page, err := br.Page(proto.TargetCreateTarget{URL: "https://au.seek.com/signed-out"})
	require.NoError(t, err)
	require.NoError(t, page.WaitLoad())
	require.NoError(t, page.SetDocumentContent(`<html><body><header id=header data-automation=sign-in-register><a href="https://au.seek.com/oauth/login?token=fixture-query-secret">Sign in</a></header><input type=password value=fixture-password><textarea>fixture-draft</textarea><div contenteditable=true>fixture-editor</div><div data-auth-token=fixture-attribute-secret>Public caption</div><script>window.fixtureToken='fixture-script-secret';</script></body></html>`))
	saveSessionProbeDiagnostic(page, "seek", LoginStateNo)
	entries, err := os.ReadDir(root)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	directory := filepath.Join(root, entries[0].Name())
	raw, err := os.ReadFile(filepath.Join(directory, "page.html"))
	require.NoError(t, err)
	for _, private := range []string{"fixture-password", "fixture-draft", "fixture-editor", "fixture-query-secret", "fixture-attribute-secret", "fixture-script-secret"} {
		require.NotContains(t, string(raw), private)
	}
	require.Contains(t, string(raw), "sign-in-register")
	require.Contains(t, string(raw), "Public caption")
	for _, name := range []string{"page.html", "probe.json", "page.png"} {
		info, err := os.Stat(filepath.Join(directory, name))
		require.NoError(t, err)
		require.Equal(t, os.FileMode(0600), info.Mode().Perm())
	}
	require.False(t, strings.Contains(string(raw), "<script"))
}
