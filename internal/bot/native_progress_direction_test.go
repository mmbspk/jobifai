package bot

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNativeNavigation_RequiresForwardProgress(t *testing.T) {
	for _, platform := range []string{"linkedin", "seek"} {
		for _, next := range []int{3, 1} {
			t.Run(fmt.Sprintf("%s/2-to-%d", platform, next), func(t *testing.T) {
				container := `<div role="dialog" class="jobs-easy-apply-modal">%s</div>`
				if platform == "seek" {
					container = `<form data-testid="quick-apply-form">%s</form>`
				}
				html := `<html><body>` + fmt.Sprintf(container, `<h2>Questions</h2><progress id="step" aria-valuenow="2" max="4"></progress><button type="button" id="next">Continue</button>`) + fmt.Sprintf(`<script>window.clicks=0;document.getElementById('next').onclick=()=>{window.clicks++;document.getElementById('step').setAttribute('aria-valuenow','%d');};</script></body></html>`, next)
				page := rodTestPage(t, html)
				var filler FieldFiller = &linkedInRodFiller{page: page, bot: newTestBot(t)}
				if platform == "seek" {
					filler = &seekRodFiller{page: page}
				}
				advanced, err := filler.NavigateNext(context.Background())
				assert.Equal(t, next > 2, advanced)
				if next > 2 {
					require.NoError(t, err)
				} else {
					require.Error(t, err)
				}
				clicks, err := page.Eval(`()=>window.clicks`)
				require.NoError(t, err)
				assert.Equal(t, 1, clicks.Value.Int())
			})
		}
	}
}

func TestNativeNavigation_ReviewSubmitSignalWithoutProgress(t *testing.T) {
	html := `<html><body><div role="dialog" class="jobs-easy-apply-modal">
		<h2 id="heading">Questions</h2>
		<progress id="step" aria-valuenow="87" max="100"></progress>
		<button type="button" id="review">Review</button>
		</div><script>
		window.clicks = 0;
		document.getElementById('review').onclick = () => {
			window.clicks++;
			document.getElementById('heading').textContent = 'Review';
			document.getElementById('step').remove();
			document.getElementById('review').textContent = 'Submit application';
		};
		</script></body></html>`
	page := rodTestPage(t, html)
	filler := &linkedInRodFiller{page: page, bot: newTestBot(t)}
	advanced, err := filler.NavigateNext(context.Background())
	require.NoError(t, err)
	assert.True(t, advanced)
	clicks, err := page.Eval(`()=>window.clicks`)
	require.NoError(t, err)
	assert.Equal(t, 1, clicks.Value.Int(), "navigation must not click Submit")
}

func TestNativeNavigation_UsesTrustedInputAndNeverSelectsSubmit(t *testing.T) {
	t.Run("trusted review", func(t *testing.T) {
		html := `<html><body><div role="dialog" class="jobs-easy-apply-modal">
			<progress id="step" aria-valuenow="87" max="100"></progress>
			<button type="button" id="review">Review</button>
			</div><script>
			window.clicks = [];
			document.getElementById('review').onclick = event => {
				window.clicks.push(event.isTrusted);
				if (event.isTrusted) document.getElementById('step').setAttribute('aria-valuenow', '100');
			};
			</script></body></html>`
		page := rodTestPage(t, html)
		filler := &linkedInRodFiller{page: page, bot: newTestBot(t)}
		advanced, err := filler.NavigateNext(context.Background())
		require.NoError(t, err)
		assert.True(t, advanced)
		clicks, err := page.Eval(`()=>window.clicks`)
		require.NoError(t, err)
		assert.Equal(t, `[true]`, clicks.Value.String())
	})
	t.Run("submit marker wins over stale next attribute", func(t *testing.T) {
		html := `<html><body><div role="dialog" class="jobs-easy-apply-modal">
			<button type="button" id="submit" data-easy-apply-next-button>Submit application</button>
			</div><script>window.clicks=0;document.getElementById('submit').onclick=()=>window.clicks++;</script></body></html>`
		page := rodTestPage(t, html)
		b := newTestBot(t)
		_, kind, found, _, err := b.peekEasyApplyPrimary(page)
		require.NoError(t, err)
		assert.True(t, found)
		assert.Equal(t, "submit", kind)
		_, clicked, err := b.clickEasyApplyNavigation(context.Background(), page, nil)
		require.Error(t, err)
		assert.False(t, clicked)
		clicks, err := page.Eval(`()=>window.clicks`)
		require.NoError(t, err)
		assert.Zero(t, clicks.Value.Int())
	})
	t.Run("ambiguous navigation controls are not clicked", func(t *testing.T) {
		html := `<html><body><div role="dialog" class="jobs-easy-apply-modal">
			<button type="button" onclick="window.clicks++">Review</button>
			<button type="button" onclick="window.clicks++">Review</button>
			</div><script>window.clicks=0;</script></body></html>`
		page := rodTestPage(t, html)
		_, clicked, err := newTestBot(t).clickEasyApplyNavigation(context.Background(), page, nil)
		require.Error(t, err)
		assert.False(t, clicked)
		clicks, err := page.Eval(`()=>window.clicks`)
		require.NoError(t, err)
		assert.Zero(t, clicks.Value.Int())
	})
}

func TestNativeNavigation_RebindsAfterHoverRerenderBeforeOneClick(t *testing.T) {
	html := `<html><body><div role="dialog" class="jobs-easy-apply-modal">
		<progress id="step" aria-valuenow="87" max="100"></progress>
		<button type="button" id="review">Review</button>
		</div><script>
		window.clicks = 0;
		const old = document.getElementById('review');
		old.onmouseover = () => {
			const fresh = old.cloneNode(true);
			old.replaceWith(fresh);
			fresh.onclick = event => {
				if (!event.isTrusted) return;
				window.clicks++;
				document.getElementById('step').setAttribute('aria-valuenow', '100');
			};
		};
		old.onclick = () => window.clicks += 100;
		</script></body></html>`
	page := rodTestPage(t, html)
	filler := &linkedInRodFiller{page: page, bot: newTestBot(t)}
	advanced, err := filler.NavigateNext(context.Background())
	require.NoError(t, err)
	assert.True(t, advanced)
	clicks, err := page.Eval(`()=>window.clicks`)
	require.NoError(t, err)
	assert.Equal(t, 1, clicks.Value.Int())
}

func TestNativeNavigation_OverlaySettlingPreservesDispatchGuards(t *testing.T) {
	for _, mode := range []string{"initial overlay", "overlay after hover", "persistent overlay", "facts change while covered", "action changes while covered", "navigation kind changes while covered", "navigation label changes while covered"} {
		t.Run(mode, func(t *testing.T) {
			changedAction := map[string]string{
				"action changes while covered":           "Submit application",
				"navigation kind changes while covered":  "Review",
				"navigation label changes while covered": "Next step",
			}[mode]
			page := rodTestPage(t, `<html><body><div role="dialog" class="jobs-easy-apply-modal">
				<button id="next">Next</button></div><script>
				window.clicks=[];window.factsValid=true;
				document.getElementById('next').onclick=e=>window.clicks.push(e.isTrusted);
				window.coverAction=(persistent,invalidate,changeAction)=>{
					const cover=document.createElement('div');
					cover.id='cover';cover.setAttribute('role','status');
					cover.style='position:fixed;inset:0;z-index:100;background:white';
					document.body.appendChild(cover);
					if(!persistent)setTimeout(()=>{
						if(invalidate)window.factsValid=false;
						if(changeAction)document.getElementById('next').textContent=changeAction;
						cover.remove();
					},150);
				};</script></body></html>`)
			if mode == "initial overlay" || mode == "persistent overlay" {
				_, err := page.Eval(`persistent=>window.coverAction(persistent,false)`, mode == "persistent overlay")
				require.NoError(t, err)
			}
			checks := 0
			verify := func(context.Context) error {
				checks++
				if checks == 1 && (mode == "overlay after hover" || mode == "facts change while covered" || changedAction != "") {
					_, err := page.Eval(`(invalidate,changeAction)=>window.coverAction(false,invalidate,changeAction)`, mode == "facts change while covered", changedAction)
					return err
				}
				facts, err := page.Eval(`()=>window.factsValid`)
				if err != nil {
					return err
				}
				if !facts.Value.Bool() {
					return errors.New("application facts changed")
				}
				return nil
			}
			_, clicked, err := newTestBot(t).clickEasyApplyNavigation(t.Context(), page, verify)
			clicks, readErr := page.Eval(`()=>window.clicks`)
			require.NoError(t, readErr)
			switch mode {
			case "persistent overlay":
				require.ErrorContains(t, err, "unrelated_overlay")
				require.ErrorContains(t, err, "blocker=DIV, blocker_role=status")
				require.False(t, clicked)
				require.Empty(t, clicks.Value.Arr())
			case "facts change while covered":
				require.ErrorContains(t, err, "application facts changed")
				require.False(t, clicked)
				require.Empty(t, clicks.Value.Arr())
			case "action changes while covered", "navigation kind changes while covered", "navigation label changes while covered":
				require.Error(t, err)
				require.False(t, clicked)
				require.Empty(t, clicks.Value.Arr())
			default:
				require.NoError(t, err)
				require.True(t, clicked)
				require.Len(t, clicks.Value.Arr(), 1)
				require.True(t, clicks.Value.Get("0").Bool())
			}
		})
	}
}
