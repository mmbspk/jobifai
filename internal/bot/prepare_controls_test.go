package bot

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestWaitForPrepareControlsReadOnly(t *testing.T) {
	page := rodTestPage(t, `<html><body><div class="jobs-easy-apply-modal" role="dialog"><h2>Apply to Example</h2></div></body></html>`)
	b := newTestBot(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.ErrorIs(t, b.waitForPrepareControls(ctx, page), context.Canceled)
	page.MustEval(`()=>{window.clicks=0;setTimeout(()=>{document.querySelector('[role=dialog]').insertAdjacentHTML('beforeend','<button data-easy-apply-submit-button type="button" onclick="window.clicks++">Submit application</button>')},350)}`)
	require.NoError(t, b.waitForPrepareControls(t.Context(), page))
	require.True(t, page.MustEval(`()=>!!document.querySelector('[data-easy-apply-submit-button]')`).Bool())
	require.Zero(t, page.MustEval(`()=>window.clicks`).Int())
}
