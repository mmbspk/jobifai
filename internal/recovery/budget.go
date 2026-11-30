package recovery

import (
	"context"
	"sync"
)

type budgetKey struct{}
type Budget struct {
	mu                                         sync.Mutex
	requests, actions, maxRequests, maxActions int
}

// WithBudget is idempotent: moving to another query, listing or form stage does
// not silently grant a fresh run budget. Account/provider billing is additional.
func WithBudget(ctx context.Context, maxRequests, maxActions int) context.Context {
	if ctx.Value(budgetKey{}) != nil {
		return ctx
	}
	return context.WithValue(ctx, budgetKey{}, &Budget{maxRequests: maxRequests, maxActions: maxActions})
}
func ReserveRequest(ctx context.Context) error        { return reserve(ctx, 1, 0) }
func ReserveActions(ctx context.Context, n int) error { return reserve(ctx, 0, n) }
func reserve(ctx context.Context, requests, actions int) error {
	if err := context.Cause(ctx); err != nil {
		return err
	}
	if requests < 0 || actions < 0 {
		return Fail(BudgetExceeded, nil)
	}
	if b, ok := ctx.Value(budgetKey{}).(*Budget); ok {
		b.mu.Lock()
		defer b.mu.Unlock()
		if err := context.Cause(ctx); err != nil {
			return err
		}
		if requests > b.maxRequests-b.requests || actions > b.maxActions-b.actions {
			return Fail(BudgetExceeded, nil)
		}
		b.requests += requests
		b.actions += actions
	}
	return nil
}
