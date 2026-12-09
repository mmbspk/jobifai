package recovery

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

type fixtureStageContextKey struct{}

func TestBudgetWithBudgetIsIdempotentAcrossStagesAndCannotReplenish(t *testing.T) {
	base := WithBudget(t.Context(), 2, 3)
	derived := WithBudget(context.WithValue(base, fixtureStageContextKey{}, Listing), 200, 300)
	require.Same(t, base.Value(budgetKey{}), derived.Value(budgetKey{}))
	require.NoError(t, ReserveRequest(base))
	require.NoError(t, ReserveRequest(derived))
	require.Equal(t, BudgetExceeded, ErrorCode(ReserveRequest(WithBudget(derived, 2000, 3000))))
	require.NoError(t, ReserveActions(base, 2))
	require.NoError(t, ReserveActions(derived, 1))
	require.Equal(t, BudgetExceeded, ErrorCode(ReserveActions(WithBudget(derived, 2000, 3000), 1)))
	require.NoError(t, ReserveActions(derived, 0))
	require.Equal(t, BudgetExceeded, ErrorCode(ReserveActions(derived, -1)))
}

func TestBudgetConcurrentReservationsNeverOverspend(t *testing.T) {
	ctx := WithBudget(t.Context(), 17, 11)
	var requests, actions atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	errorsSeen := make(chan error, 512)
	for i := 0; i < 256; i++ {
		wg.Go(func() {
			<-start
			stageCtx := WithBudget(ctx, 1000, 1000)
			if err := ReserveRequest(stageCtx); err == nil {
				requests.Add(1)
			} else {
				errorsSeen <- err
			}
			if err := ReserveActions(stageCtx, 1); err == nil {
				actions.Add(1)
			} else {
				errorsSeen <- err
			}
		})
	}
	close(start)
	wg.Wait()
	close(errorsSeen)
	require.Equal(t, int32(17), requests.Load())
	require.Equal(t, int32(11), actions.Load())
	for err := range errorsSeen {
		require.Equal(t, BudgetExceeded, ErrorCode(err))
	}
}

func TestBudgetCanceledCauseDoesNotBecomeGenericCancellation(t *testing.T) {
	cause := errors.New("billing guard stopped the run")
	parent, cancel := context.WithCancelCause(t.Context())
	ctx := WithBudget(parent, 2, 2)
	cancel(cause)
	require.ErrorIs(t, ReserveRequest(ctx), cause)
	require.ErrorIs(t, ReserveActions(ctx, 1), cause)
	budget := ctx.Value(budgetKey{}).(*Budget)
	require.Zero(t, budget.requests)
	require.Zero(t, budget.actions)
}

type observedBudgetContext struct {
	context.Context
	checked chan struct{}
	once    sync.Once
}

func (c *observedBudgetContext) Value(key any) any {
	value := c.Context.Value(key)
	if _, ok := key.(budgetKey); ok {
		c.once.Do(func() { close(c.checked) })
	}
	return value
}
func TestBudgetCancellationWhileWaitingForLockCannotConsumeReservation(t *testing.T) {
	parent, cancel := context.WithCancel(t.Context())
	ctx := WithBudget(parent, 1, 1)
	budget := ctx.Value(budgetKey{}).(*Budget)
	monitored := &observedBudgetContext{Context: ctx, checked: make(chan struct{})}
	budget.mu.Lock()
	result := make(chan error, 1)
	go func() { result <- ReserveRequest(monitored) }()
	<-monitored.checked
	cancel()
	budget.mu.Unlock()
	require.ErrorIs(t, <-result, context.Canceled)
	require.Zero(t, budget.requests, "cancellation observed under the lock prevents consuming run budget")
}

func TestEngineSharedBudgetContinuesAcrossSearchListingAndForm(t *testing.T) {
	ctx := WithBudget(t.Context(), 4, 2)
	for _, stage := range []Stage{Search, Listing} {
		scope := fixtureScope()
		scope.Stage = stage
		result, err := (Engine{Model: &fixtureModel{}}).Recover(WithBudget(ctx, 100, 100), Request{Scope: scope}, newFixtureAdapter())
		require.NoError(t, err)
		require.Equal(t, 1, result.Metrics.Proposals)
		require.Equal(t, 1, result.Metrics.Verifications)
	}
	model := &fixtureModel{}
	scope := fixtureScope()
	scope.Stage = Form
	adapter := newFixtureAdapter()
	_, err := (Engine{Model: model}).Recover(WithBudget(ctx, 100, 100), Request{Scope: scope}, adapter)
	require.Equal(t, BudgetExceeded, ErrorCode(err))
	require.Zero(t, model.proposals)
	require.Zero(t, model.verifications)
	require.Zero(t, adapter.executions)
}
