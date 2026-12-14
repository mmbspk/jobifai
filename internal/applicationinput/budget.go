package applicationinput

import (
	"context"
	"sync"
	"time"
)

type budgetKey struct{}

// activeBudget limits working time. Time spent waiting for the candidate
// does not count, so a held application keeps its full working allowance.
type activeBudget struct {
	mu        sync.Mutex
	remaining time.Duration
	started   time.Time
	paused    int
	timer     *time.Timer
	expire    func()
	done      bool
}

type budgetContext struct {
	parent context.Context
	inner  context.Context
	budget *activeBudget
}

func (c *budgetContext) Deadline() (time.Time, bool) { return c.parent.Deadline() }
func (c *budgetContext) Done() <-chan struct{}       { return c.inner.Done() }
func (c *budgetContext) Err() error {
	if c.inner.Err() == nil {
		return nil
	}
	if context.Cause(c.inner) == context.DeadlineExceeded {
		return context.DeadlineExceeded
	}
	return context.Canceled
}

// Value deliberately skips the inner cancel context so children propagate
// this context's Err (DeadlineExceeded when the working budget ends).
func (c *budgetContext) Value(key any) any {
	if key == (budgetKey{}) {
		return c.budget
	}
	return c.parent.Value(key)
}

// WithActiveBudget returns a context that ends after limit of working time.
// Waiting for the candidate (see Coordinator.Await) pauses the clock.
func WithActiveBudget(parent context.Context, limit time.Duration) (context.Context, context.CancelFunc) {
	inner, cancel := context.WithCancelCause(parent)
	b := &activeBudget{remaining: limit, started: time.Now()}
	b.expire = func() { cancel(context.DeadlineExceeded) }
	b.timer = time.AfterFunc(limit, b.expire)
	ctx := &budgetContext{parent: parent, inner: inner, budget: b}
	return ctx, func() {
		b.mu.Lock()
		b.done = true
		if b.timer != nil {
			b.timer.Stop()
		}
		b.mu.Unlock()
		cancel(context.Canceled)
	}
}

// pauseBudget stops the working clock of ctx, if it has one, and returns
// the function that restarts it.
func pauseBudget(ctx context.Context) func() {
	b, _ := ctx.Value(budgetKey{}).(*activeBudget)
	if b == nil {
		return func() {}
	}
	b.mu.Lock()
	if b.paused == 0 && !b.done {
		if b.timer != nil {
			b.timer.Stop()
		}
		b.remaining -= time.Since(b.started)
	}
	b.paused++
	b.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			b.mu.Lock()
			defer b.mu.Unlock()
			b.paused--
			if b.paused > 0 || b.done {
				return
			}
			b.started = time.Now()
			if b.remaining <= 0 {
				go b.expire()
				return
			}
			b.timer = time.AfterFunc(b.remaining, b.expire)
		})
	}
}
