package browser

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
	"github.com/stretchr/testify/require"
)

type managedCaptureResult struct {
	cookies []byte
	err     error
}

// The fixture notice acknowledges a real native press but leaves navigation
// under test control, so lifetime assertions run at a deterministic point.
func managedGatedCapture(t *testing.T) (*Manager, *rod.Page) {
	t.Helper()
	br := managedCaptureBrowser(t)
	page, err := br.Page(proto.TargetCreateTarget{URL: "https://au.seek.com/browser-upgrade?continue=%2Fsigned-in"})
	require.NoError(t, err)
	require.NoError(t, page.Timeout(5*time.Second).WaitLoad())
	_, err = page.Eval(`() => {
		document.body.innerHTML = '<button onclick="this.disabled=true;window.fixtureCapturePressed=true">Continue and remind me later</button>';
	}`)
	require.NoError(t, err)
	m := NewManager()
	m.sessions["pending"] = &Session{ID: "pending", UserID: "owner", Platform: "seek", Browser: br}
	return m, page
}

func awaitManagedCapturePress(t *testing.T, page *rod.Page) {
	t.Helper()
	require.Eventually(t, func() bool {
		value, err := page.Timeout(250 * time.Millisecond).Eval(`() => window.fixtureCapturePressed === true`)
		return err == nil && value != nil && value.Value.Bool()
	}, 5*time.Second, 10*time.Millisecond, "capture must reach the native acknowledgement before lifetime changes")
}

func awaitManagedCaptureResult(t *testing.T, result <-chan managedCaptureResult) managedCaptureResult {
	t.Helper()
	select {
	case value := <-result:
		return value
	case <-time.After(15 * time.Second):
		t.Fatal("session capture did not finish")
		return managedCaptureResult{}
	}
}

func TestManagedCaptureRejectsConcurrentDuplicateSave(t *testing.T) {
	m, page := managedGatedCapture(t)
	var commits, duplicateCommits atomic.Int32
	result := make(chan managedCaptureResult, 1)
	go func() {
		cookies, err := m.CaptureCookiesWithCommit(t.Context(), "owner", "pending", func([]byte) error { commits.Add(1); return nil })
		result <- managedCaptureResult{cookies, err}
	}()
	awaitManagedCapturePress(t, page)

	_, err := m.CaptureCookiesWithCommit(t.Context(), "owner", "pending", func([]byte) error { duplicateCommits.Add(1); return nil })
	require.ErrorContains(t, err, "already in progress")
	require.Zero(t, duplicateCommits.Load(), "a duplicate save cannot persist the same session")
	id, pending := m.PendingSession("owner", "seek")
	require.True(t, pending)
	require.Equal(t, "pending", id)

	require.NoError(t, page.Navigate("https://au.seek.com/signed-in"))
	first := awaitManagedCaptureResult(t, result)
	require.NoError(t, first.err)
	require.NotEmpty(t, first.cookies)
	require.EqualValues(t, 1, commits.Load(), "only the original successful capture persists")
	_, pending = m.PendingSession("owner", "seek")
	require.False(t, pending)
}

func TestManagedCaptureRequestCancellationRemainsRetryable(t *testing.T) {
	m, page := managedGatedCapture(t)
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	var commits atomic.Int32
	result := make(chan managedCaptureResult, 1)
	go func() {
		cookies, err := m.CaptureCookiesWithCommit(ctx, "owner", "pending", func([]byte) error { commits.Add(1); return nil })
		result <- managedCaptureResult{cookies, err}
	}()
	awaitManagedCapturePress(t, page)
	cancel()
	interrupted := awaitManagedCaptureResult(t, result)
	require.ErrorIs(t, interrupted.err, context.Canceled)
	require.Empty(t, interrupted.cookies)
	require.Zero(t, commits.Load(), "request cancellation cannot persist a partial capture")
	id, pending := m.PendingSession("owner", "seek")
	require.True(t, pending)
	require.Equal(t, "pending", id)

	require.NoError(t, page.Navigate("https://au.seek.com/signed-in"))
	require.NoError(t, page.Timeout(5*time.Second).WaitLoad())
	_, err := m.CaptureCookiesWithCommit(t.Context(), "owner", "pending", func([]byte) error { commits.Add(1); return nil })
	require.NoError(t, err, "cancellation must release the capture flag without closing the connection")
	require.EqualValues(t, 1, commits.Load())
}

func TestManagedCaptureAlreadyCancelledRequestRetainsPendingConnection(t *testing.T) {
	br := managedCaptureBrowser(t)
	capturePage(t, br, "https://au.seek.com/signed-in")
	m := NewManager()
	m.sessions["pending"] = &Session{ID: "pending", UserID: "owner", Platform: "seek", Browser: br}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	commits := 0
	_, err := m.CaptureCookiesWithCommit(ctx, "owner", "pending", func([]byte) error { commits++; return nil })
	require.ErrorIs(t, err, context.Canceled)
	require.Zero(t, commits)
	_, pending := m.PendingSession("owner", "seek")
	require.True(t, pending)
	_, err = m.CaptureCookiesWithCommit(t.Context(), "owner", "pending", func([]byte) error { commits++; return nil })
	require.NoError(t, err, "cancelled page enumeration must release the capture flag for retry")
	require.Equal(t, 1, commits)
}

func TestManagedCaptureClosedPendingSessionCannotPersistOrResurrect(t *testing.T) {
	m, page := managedGatedCapture(t)
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	var commits atomic.Int32
	result := make(chan managedCaptureResult, 1)
	go func() {
		cookies, err := m.CaptureCookiesWithCommit(ctx, "owner", "pending", func([]byte) error { commits.Add(1); return nil })
		result <- managedCaptureResult{cookies, err}
	}()
	awaitManagedCapturePress(t, page)
	require.True(t, m.ClosePendingSession("owner", "seek"))
	// End the cancelled HTTP work promptly after the browser is closed; the
	// session-removal assertion must also hold after the capture's defer runs.
	cancel()
	interrupted := awaitManagedCaptureResult(t, result)
	require.Error(t, interrupted.err)
	require.Empty(t, interrupted.cookies)
	require.Zero(t, commits.Load(), "closing a pending connection invalidates in-flight persistence")
	_, pending := m.PendingSession("owner", "seek")
	require.False(t, pending, "capture cleanup cannot resurrect the cancelled connection")
	_, err := m.CaptureCookiesWithCommit(t.Context(), "owner", "pending", func([]byte) error { commits.Add(1); return nil })
	require.ErrorIs(t, err, ErrNotFound)
	require.Zero(t, commits.Load())
}
