package bot

import (
	"os"
	"sync"
	"testing"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/launcher"
	"github.com/go-rod/rod/lib/proto"
)

// Starting Chromium dominates the cost of most browser fixtures. Tests reuse
// idle processes instead: each test holds one exclusively, because rod's
// browser-level request hijacking applies to every context in the process,
// and receives a fresh incognito context so cookies, storage and pages never
// carry over. Fixtures that close or reconnect the browser, or hand its
// endpoint to production code, use launchDedicatedTestBrowser. Settings applied
// to the whole process rather than the context (for example download
// behaviour) are not reset between tests and also need a dedicated browser.
var testBrowsers = &testBrowserPool{maxIdle: 4}

type testBrowserPool struct {
	mu      sync.Mutex
	idle    []*rod.Browser
	all     []*rod.Browser
	maxIdle int
}

// CloseTestBrowsers stops every pooled Chromium process. TestMain calls it
// after the run so no process outlives the test binary.
func CloseTestBrowsers() {
	testBrowsers.closeAll()
}

func (p *testBrowserPool) acquire(t *testing.T) *rod.Browser {
	t.Helper()
	for {
		p.mu.Lock()
		if len(p.idle) == 0 {
			p.mu.Unlock()
			br, _ := startTestChromium(t)
			p.mu.Lock()
			p.all = append(p.all, br)
			p.mu.Unlock()
			return br
		}
		br := p.idle[len(p.idle)-1]
		p.idle = p.idle[:len(p.idle)-1]
		p.mu.Unlock()
		if testBrowserAlive(br) {
			return br
		}
		p.discard(br)
	}
}

// release returns a browser only when the previous test left no interception
// enabled; anything uncertain, or no longer tracked after closeAll, is closed
// rather than reused.
func (p *testBrowserPool) release(br *rod.Browser) {
	if !testBrowserAlive(br) || (proto.FetchDisable{}).Call(br) != nil {
		p.discard(br)
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.tracks(br) {
		go func() { _ = br.Close() }()
		return
	}
	if len(p.idle) >= p.maxIdle {
		go p.discard(br)
		return
	}
	p.idle = append(p.idle, br)
}

// tracks reports whether br is one of the pool's live processes. Callers hold mu.
func (p *testBrowserPool) tracks(br *rod.Browser) bool {
	for _, known := range p.all {
		if known == br {
			return true
		}
	}
	return false
}

func (p *testBrowserPool) processes() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.all)
}

func (p *testBrowserPool) discard(br *rod.Browser) {
	_ = br.Close()
	p.mu.Lock()
	defer p.mu.Unlock()
	for i, known := range p.all {
		if known == br {
			p.all = append(p.all[:i], p.all[i+1:]...)
			break
		}
	}
}

func (p *testBrowserPool) closeAll() {
	p.mu.Lock()
	all := p.all
	p.all, p.idle = nil, nil
	p.mu.Unlock()
	for _, br := range all {
		_ = br.Close()
	}
}

func testBrowserAlive(br *rod.Browser) bool {
	_, err := br.Timeout(2 * time.Second).Version()
	return err == nil
}

// launchTestBrowser returns an isolated incognito context on a pooled
// Chromium. Closing the returned browser closes only that context. Skips the
// test locally (fails it in CI) when Chromium cannot be launched.
func launchTestBrowser(t *testing.T) *rod.Browser {
	t.Helper()
	return testBrowsers.launch(t)
}

func (p *testBrowserPool) launch(t *testing.T) *rod.Browser {
	t.Helper()
	for attempt := 1; ; attempt++ {
		base := p.acquire(t)
		br, err := isolatedTestContext(base)
		if err != nil {
			// A process can still answer Version while it shuts down after a
			// crash or Close, so only a context that opens a tab is handed out.
			p.discard(base)
			if attempt == 3 {
				t.Fatalf("create isolated browser context: %v", err)
			}
			continue
		}
		t.Cleanup(func() {
			_ = br.Close()
			p.release(base)
		})
		return br
	}
}

func isolatedTestContext(base *rod.Browser) (*rod.Browser, error) {
	br, err := base.Incognito()
	if err != nil {
		return nil, err
	}
	probe, err := br.Timeout(10 * time.Second).Page(proto.TargetCreateTarget{})
	if err == nil {
		err = probe.Close()
	}
	if err != nil {
		_ = br.Close()
		return nil, err
	}
	return br, nil
}

// launchDedicatedTestBrowser starts a Chromium process owned by one test, for
// fixtures that close or reconnect the browser on purpose.
func launchDedicatedTestBrowser(t *testing.T) *rod.Browser {
	br, _ := launchTestBrowserEndpoint(t)
	return br
}

// launchTestBrowserEndpoint starts a dedicated Chromium process and returns its
// control URL for fixtures that hand the endpoint to production code.
func launchTestBrowserEndpoint(t *testing.T) (*rod.Browser, string) {
	t.Helper()
	br, u := startTestChromium(t)
	t.Cleanup(func() { _ = br.Close() })
	return br, u
}

func startTestChromium(t *testing.T) (*rod.Browser, string) {
	t.Helper()
	l := launcher.New().Headless(true).NoSandbox(os.Getenv("CI") != "")
	if bin := os.Getenv("ROD_BROWSER_BIN"); bin != "" {
		l = l.Bin(bin)
	}
	u, err := l.Launch()
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatalf("Chromium required in CI: %v", err)
		}
		t.Skipf("skip browser fixture test: cannot launch Chromium: %v", err)
	}
	return rod.New().ControlURL(u).MustConnect(), u
}
