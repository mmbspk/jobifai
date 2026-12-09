package recovery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

type fixturePlan struct{ Method, Node string }

func planFor(s Snapshot, name string) Plan {
	raw, _ := json.Marshal(fixturePlan{Method: name, Node: s.ID})
	return Plan{SnapshotID: s.ID, Data: raw}
}
func decodeFixturePlan(p Plan) fixturePlan {
	var f fixturePlan
	_ = json.Unmarshal(p.Data, &f)
	return f
}
func fixtureScope() Scope {
	return Scope{Stage: Search, Platform: "seek", Origin: "https://www.seek.com.au", UserID: "owner", RunID: "run-one", AttemptID: "attempt-one"}
}

type fixtureAdapter struct {
	captures, binds, validations, executions, checks, definitions int
	events                                                        []string
	capture                                                       func(int, Request) (Snapshot, error)
	bind                                                          func(Snapshot, Method) (Plan, error)
	validate                                                      func(Snapshot, Plan) error
	execute                                                       func(Snapshot, Plan) (Evidence, error)
	verify                                                        func(Snapshot, Plan, Evidence) error
	definition                                                    func(Snapshot, Plan) (json.RawMessage, error)
	learnable                                                     bool
}

func newFixtureAdapter() *fixtureAdapter { return &fixtureAdapter{learnable: true} }
func (a *fixtureAdapter) Capture(_ context.Context, r Request) (Snapshot, error) {
	a.captures++
	a.events = append(a.events, fmt.Sprintf("capture:%d", a.captures))
	if a.capture != nil {
		return a.capture(a.captures, r)
	}
	raw, _ := json.Marshal(map[string]any{"fresh_result": fmt.Sprintf("listing-%d", a.captures)})
	return Snapshot{ID: fmt.Sprintf("epoch-%d", a.captures), Scope: r.Scope, Signature: "layout-cards", EvidenceKey: fmt.Sprintf("content-%d", a.captures), Data: raw}, nil
}
func (a *fixtureAdapter) Bind(_ context.Context, s Snapshot, m Method) (Plan, error) {
	a.binds++
	a.events = append(a.events, "bind:"+s.ID)
	if a.bind != nil {
		return a.bind(s, m)
	}
	var definition fixturePlan
	_ = json.Unmarshal(m.Definition, &definition)
	return planFor(s, definition.Method), nil
}
func (a *fixtureAdapter) Validate(_ context.Context, s Snapshot, p Plan) error {
	a.validations++
	a.events = append(a.events, "validate:"+s.ID)
	if a.validate != nil {
		return a.validate(s, p)
	}
	if decodeFixturePlan(p).Node != s.ID {
		return Fail(Stale, nil)
	}
	return nil
}
func (a *fixtureAdapter) PlanKey(_ context.Context, _ Snapshot, p Plan) (string, error) {
	return decodeFixturePlan(p).Method, nil
}
func (a *fixtureAdapter) ActionCount(context.Context, Snapshot, Plan) (int, error) { return 1, nil }
func (a *fixtureAdapter) Execute(_ context.Context, s Snapshot, p Plan) (Evidence, error) {
	a.executions++
	a.events = append(a.events, "execute:"+s.ID)
	if a.execute != nil {
		return a.execute(s, p)
	}
	return Evidence{Progress: true, Learnable: a.learnable, Output: append(json.RawMessage(nil), s.Data...)}, nil
}
func (a *fixtureAdapter) Verify(_ context.Context, s Snapshot, p Plan, e Evidence) error {
	a.checks++
	if a.verify != nil {
		return a.verify(s, p, e)
	}
	return nil
}
func (a *fixtureAdapter) Definition(_ context.Context, s Snapshot, p Plan) (json.RawMessage, error) {
	a.definitions++
	if a.definition != nil {
		return a.definition(s, p)
	}
	raw, _ := json.Marshal(fixturePlan{Method: decodeFixturePlan(p).Method})
	return raw, nil
}

type fixtureModel struct {
	proposals, verifications int
	propose                  func(int, Request, Snapshot) (Plan, error)
	verify                   func(int, Request, Snapshot, Plan) error
}

func (m *fixtureModel) Propose(_ context.Context, r Request, s Snapshot) (Plan, error) {
	m.proposals++
	if m.propose != nil {
		return m.propose(m.proposals, r, s)
	}
	return planFor(s, "cards"), nil
}
func (m *fixtureModel) Verify(_ context.Context, r Request, s Snapshot, p Plan) error {
	m.verifications++
	if m.verify != nil {
		return m.verify(m.verifications, r, s, p)
	}
	return nil
}

func TestEngineColdLearningReplaysCurrentEvidenceWithoutModel(t *testing.T) {
	ctx := t.Context()
	scope := fixtureScope()
	store := &MemoryStore{}
	model := &fixtureModel{}
	adapter := newFixtureAdapter()
	engine := Engine{Store: store, Model: model}
	cold, err := engine.Recover(ctx, Request{Scope: scope, Failure: Failure{Code: Unrecognized}}, adapter)
	require.NoError(t, err)
	require.True(t, cold.Metrics.Learned)
	require.NotEmpty(t, cold.MethodID)
	require.Equal(t, 1, model.proposals)
	require.Equal(t, 1, model.verifications)
	require.Equal(t, 1, adapter.executions)
	require.Equal(t, 1, adapter.checks)
	methods, err := store.Lookup(ctx, scope, "layout-cards")
	require.NoError(t, err)
	require.Len(t, methods, 1)
	require.NotContains(t, string(methods[0].Definition), "epoch-1")
	require.NotContains(t, string(methods[0].Definition), "listing-1")
	scope.RunID, scope.AttemptID = "run-two", "attempt-two"
	warm, err := (Engine{Store: store}).Recover(ctx, Request{Scope: scope}, adapter)
	require.NoError(t, err)
	require.Equal(t, cold.MethodID, warm.MethodID)
	require.Equal(t, 1, warm.Metrics.MethodHits)
	require.Zero(t, warm.Metrics.Proposals)
	require.Zero(t, warm.Metrics.Verifications)
	require.Equal(t, "epoch-2", warm.Plan.SnapshotID)
	require.Contains(t, string(warm.Evidence.Output), "listing-2")
	require.NotEqual(t, cold.Evidence.Output, warm.Evidence.Output)
	require.Equal(t, 2, adapter.executions)
}

func TestEngineRejectionSuppliesCorrectionAndRequiresIndependentApproval(t *testing.T) {
	adapter := newFixtureAdapter()
	store := &MemoryStore{}
	model := &fixtureModel{}
	model.propose = func(n int, r Request, s Snapshot) (Plan, error) {
		if n == 1 {
			return planFor(s, "wrong-cards"), nil
		}
		require.Equal(t, Rejected, r.Failure.Code)
		require.NotNil(t, r.Failure.Previous)
		require.Equal(t, "wrong-cards", decodeFixturePlan(*r.Failure.Previous).Method)
		require.NotEqual(t, r.Failure.Previous.SnapshotID, s.ID)
		return planFor(s, "correct-cards"), nil
	}
	model.verify = func(n int, _ Request, _ Snapshot, p Plan) error {
		if n == 1 {
			return Fail(Rejected, errors.New("private verification diagnosis"))
		}
		require.Equal(t, "correct-cards", decodeFixturePlan(p).Method)
		return nil
	}
	result, err := (Engine{Store: store, Model: model}).Recover(t.Context(), Request{Scope: fixtureScope()}, adapter)
	require.NoError(t, err)
	require.Equal(t, 2, result.Metrics.Captures)
	require.Equal(t, 2, result.Metrics.Proposals)
	require.Equal(t, 2, result.Metrics.Verifications)
	require.Equal(t, 1, adapter.executions)
	require.True(t, result.Metrics.Learned)
	require.Equal(t, "correct-cards", decodeFixturePlan(result.Plan).Method)
}

func TestEngineRecaptureCannotReapproveUnchangedRejectedEvidence(t *testing.T) {
	adapter := newFixtureAdapter()
	adapter.capture = func(n int, r Request) (Snapshot, error) {
		raw, _ := json.Marshal(map[string]any{"node": fmt.Sprintf("epoch-%d", n), "observed_fact": "unchanged"})
		return Snapshot{ID: fmt.Sprintf("epoch-%d", n), Scope: r.Scope, Signature: "layout-cards", EvidenceKey: "same-current-facts", Data: raw}, nil
	}
	store := &MemoryStore{}
	model := &fixtureModel{verify: func(int, Request, Snapshot, Plan) error { return Fail(Rejected, nil) }}
	result, err := (Engine{Store: store, Model: model}).Recover(t.Context(), Request{Scope: fixtureScope()}, adapter)
	require.Equal(t, Exhausted, ErrorCode(err))
	require.Equal(t, Unchanged, ErrorCode(errors.Unwrap(err)))
	require.Equal(t, 3, model.proposals)
	require.Equal(t, 1, model.verifications)
	require.Zero(t, adapter.executions)
	require.Empty(t, result.MethodID)
	require.False(t, result.Metrics.Learned)
	methods, lookupErr := store.Lookup(t.Context(), fixtureScope(), "layout-cards")
	require.NoError(t, lookupErr)
	require.Empty(t, methods)
}

func TestEngineSearchMalformedVerdictRetriesWithinOriginalBudget(t *testing.T) {
	for _, neverValid := range []bool{false, true} {
		t.Run(fmt.Sprint(neverValid), func(t *testing.T) {
			adapter := newFixtureAdapter()
			adapter.capture = func(n int, r Request) (Snapshot, error) {
				return Snapshot{ID: fmt.Sprint(n), Scope: r.Scope, Signature: "layout", EvidenceKey: "unchanged-evidence", Data: json.RawMessage(`{}`)}, nil
			}
			model := &fixtureModel{verify: func(n int, _ Request, _ Snapshot, _ Plan) error {
				require.Zero(t, adapter.executions, "no action precedes a valid verdict")
				if neverValid || n == 1 {
					return Fail(InvalidVerdict, errors.New("malformed search verdict"))
				}
				return nil
			}}
			result, err := (Engine{Model: model, Store: &MemoryStore{}}).Recover(t.Context(), Request{Scope: fixtureScope()}, adapter)
			if neverValid {
				require.Equal(t, Exhausted, ErrorCode(err))
				require.Equal(t, 3, model.proposals)
				require.Equal(t, 3, model.verifications)
				require.Zero(t, adapter.executions)
				require.False(t, result.Metrics.Learned)
			} else {
				require.NoError(t, err)
				require.Equal(t, 2, model.proposals)
				require.Equal(t, 2, model.verifications)
				require.Equal(t, 1, adapter.executions)
				require.True(t, result.Metrics.Learned)
			}
		})
	}
}

func TestEngineSearchInvalidPlanVerdictRemainsRejected(t *testing.T) {
	adapter := newFixtureAdapter()
	adapter.capture = func(n int, r Request) (Snapshot, error) {
		return Snapshot{ID: fmt.Sprint(n), Scope: r.Scope, Signature: "layout", EvidenceKey: "unchanged-evidence", Data: json.RawMessage([]byte("{\"node\":\"same\"}"))}, nil
	}
	model := &fixtureModel{verify: func(int, Request, Snapshot, Plan) error {
		return Fail(InvalidPlan, errors.New("verifier rejected the plan structure"))
	}}
	result, err := (Engine{Model: model, Store: &MemoryStore{}}).Recover(t.Context(), Request{Scope: fixtureScope()}, adapter)
	require.Equal(t, Exhausted, ErrorCode(err))
	require.Equal(t, Unchanged, ErrorCode(errors.Unwrap(err)))
	require.Equal(t, 3, model.proposals)
	require.Equal(t, 1, model.verifications)
	require.Zero(t, adapter.executions)
	require.False(t, result.Metrics.Learned)
}

func TestEngineChangedObservedFactsCanVerifyPreviouslyRejectedMethod(t *testing.T) {
	adapter := newFixtureAdapter()
	adapter.capture = func(n int, r Request) (Snapshot, error) {
		raw, _ := json.Marshal(map[string]int{"observed_fact": n})
		return Snapshot{ID: fmt.Sprintf("epoch-%d", n), Scope: r.Scope, Signature: "layout-cards", EvidenceKey: fmt.Sprintf("changed-fact-%d", n), Data: raw}, nil
	}
	model := &fixtureModel{verify: func(n int, _ Request, _ Snapshot, _ Plan) error {
		if n == 1 {
			return Fail(Rejected, nil)
		}
		return nil
	}}
	result, err := (Engine{Store: &MemoryStore{}, Model: model}).Recover(t.Context(), Request{Scope: fixtureScope()}, adapter)
	require.NoError(t, err)
	require.Equal(t, 2, model.verifications)
	require.Equal(t, 1, adapter.executions)
	require.True(t, result.Metrics.Learned)
}

func TestEngineFormDiscoveryRequiresDeferredObservedWitness(t *testing.T) {
	ctx := t.Context()
	scope := fixtureScope()
	scope.Stage = Form
	store := &MemoryStore{}
	adapter := newFixtureAdapter()
	adapter.learnable = false
	result, err := (Engine{Store: store, Model: &fixtureModel{}}).Recover(ctx, Request{Scope: scope}, adapter)
	require.NoError(t, err)
	require.Empty(t, result.MethodID)
	require.False(t, result.Metrics.Learned)
	methods, err := store.Lookup(ctx, scope, "layout-cards")
	require.NoError(t, err)
	require.Empty(t, methods)
	witnessErr := Fail(NoProgress, nil)
	require.ErrorIs(t, result.Promote(ctx, store, func(context.Context) error { return witnessErr }), witnessErr)
	methods, err = store.Lookup(ctx, scope, "layout-cards")
	require.NoError(t, err)
	require.Empty(t, methods)
	witnessCalls := 0
	require.NoError(t, result.Promote(ctx, store, func(context.Context) error { witnessCalls++; return nil }))
	require.Equal(t, 1, witnessCalls)
	require.True(t, result.Metrics.Learned)
	require.NotEmpty(t, result.MethodID)
	require.ErrorIs(t, result.Promote(ctx, store, func(context.Context) error { t.Fatal("a promoted result cannot reuse its witness"); return nil }), ErrNotReusable)
	methods, err = store.Lookup(ctx, scope, "layout-cards")
	require.NoError(t, err)
	require.Len(t, methods, 1)
	warm, err := (Engine{Store: store}).Recover(ctx, Request{Scope: scope}, newFixtureAdapter())
	require.NoError(t, err)
	require.Equal(t, 1, warm.Metrics.MethodHits)
}

func TestEngineFailedReplayInvalidatesThenRecapturesBeforeNewProposal(t *testing.T) {
	ctx := t.Context()
	scope := fixtureScope()
	store := &MemoryStore{}
	old := newMethod(scope, "layout-cards", json.RawMessage(`{"Method":"old-cards"}`))
	require.NoError(t, store.SaveVerified(ctx, old))
	adapter := newFixtureAdapter()
	adapter.capture = func(n int, r Request) (Snapshot, error) {
		return Snapshot{ID: fmt.Sprintf("epoch-%d", n), Scope: r.Scope, Signature: fmt.Sprintf("layout-%s", map[bool]string{true: "cards", false: "changed"}[n == 1]), EvidenceKey: fmt.Sprintf("content-%d", n), Data: json.RawMessage(`{"current":true}`)}, nil
	}
	adapter.execute = func(s Snapshot, p Plan) (Evidence, error) {
		if decodeFixturePlan(p).Method == "old-cards" {
			return Evidence{}, Fail(NoProgress, nil)
		}
		return Evidence{Progress: true, Learnable: true, Output: s.Data}, nil
	}
	model := &fixtureModel{propose: func(_ int, r Request, s Snapshot) (Plan, error) {
		require.Equal(t, "epoch-2", s.ID, "failed replay must recapture before model planning")
		require.Equal(t, NoProgress, r.Failure.Code)
		return planFor(s, "new-cards"), nil
	}}
	result, err := (Engine{Store: store, Model: model}).Recover(ctx, Request{Scope: scope}, adapter)
	require.NoError(t, err)
	require.Equal(t, 2, result.Metrics.Captures)
	require.Equal(t, 2, result.Metrics.Actions)
	require.Equal(t, 1, model.proposals)
	require.Equal(t, "layout-changed", result.Snapshot.Signature)
	require.NotEqual(t, old.ID, result.MethodID)
	methods, err := store.Lookup(ctx, scope, "layout-cards")
	require.NoError(t, err)
	require.Empty(t, methods)
	methods, err = store.Lookup(ctx, scope, "layout-changed")
	require.NoError(t, err)
	require.Len(t, methods, 1)
}

func TestEngineStaleBindingRecapturesBeforeModelOrExecution(t *testing.T) {
	ctx := t.Context()
	scope := fixtureScope()
	store := &MemoryStore{}
	method := newMethod(scope, "layout-cards", json.RawMessage(`{"Method":"cards"}`))
	require.NoError(t, store.SaveVerified(ctx, method))
	adapter := newFixtureAdapter()
	adapter.bind = func(s Snapshot, _ Method) (Plan, error) {
		if s.ID == "epoch-1" {
			return Plan{}, Fail(Stale, nil)
		}
		return planFor(s, "cards"), nil
	}
	model := &fixtureModel{propose: func(_ int, _ Request, s Snapshot) (Plan, error) {
		require.NotEqual(t, "epoch-1", s.ID, "stale bindings require a fresh observation before planning")
		return planFor(s, "correct-cards"), nil
	}}
	result, err := (Engine{Store: store, Model: model}).Recover(ctx, Request{Scope: scope}, adapter)
	require.NoError(t, err)
	require.GreaterOrEqual(t, result.Metrics.Captures, 2)
	require.NotEqual(t, "epoch-1", result.Plan.SnapshotID)
	require.NotContains(t, strings.Join(adapter.events, ","), "execute:epoch-1")
}

func TestEngineTerminalFailuresAndInvalidScopePerformNoMutationOrModelWork(t *testing.T) {
	for _, code := range []Code{AuthRequired, IdentityConflict, SubmissionUnknown, ProviderFailed, PersistenceFailed, BudgetExceeded} {
		t.Run(string(code), func(t *testing.T) {
			adapter := newFixtureAdapter()
			model := &fixtureModel{}
			cause := errors.New("private operational cause")
			adapter.capture = func(int, Request) (Snapshot, error) { return Snapshot{}, Fail(code, cause) }
			_, err := (Engine{Store: &MemoryStore{}, Model: model}).Recover(t.Context(), Request{Scope: fixtureScope()}, adapter)
			require.Equal(t, code, ErrorCode(err))
			require.ErrorIs(t, err, cause)
			require.NotContains(t, err.Error(), "private operational cause")
			require.Equal(t, 1, adapter.captures)
			require.Zero(t, model.proposals)
			require.Zero(t, model.verifications)
			require.Zero(t, adapter.executions)
		})
	}
	for _, origin := range []string{"http://www.seek.com.au", "https://www.seek.com.au/account", "https://attacker.test", "https://www.seek.com.au:443", "https://www.seek.com.au?token=secret"} {
		t.Run(origin, func(t *testing.T) {
			adapter := newFixtureAdapter()
			model := &fixtureModel{}
			scope := fixtureScope()
			scope.Origin = origin
			_, err := (Engine{Model: model}).Recover(t.Context(), Request{Scope: scope}, adapter)
			require.Equal(t, InvalidScope, ErrorCode(err))
			require.Zero(t, adapter.captures)
			require.Zero(t, model.proposals)
			require.Zero(t, adapter.executions)
		})
	}
}

func TestEngineKnownTerminalFailureDoesNotCaptureOrPlan(t *testing.T) {
	for _, code := range []Code{AuthRequired, IdentityConflict, SubmissionUnknown, ProviderFailed, PersistenceFailed, BudgetExceeded} {
		t.Run(string(code), func(t *testing.T) {
			adapter := newFixtureAdapter()
			model := &fixtureModel{}
			_, err := (Engine{Model: model}).Recover(t.Context(), Request{Scope: fixtureScope(), Failure: Failure{Code: code}}, adapter)
			require.Equal(t, code, ErrorCode(err))
			require.Zero(t, adapter.captures)
			require.Zero(t, model.proposals)
			require.Zero(t, adapter.executions)
		})
	}
}

func TestEngineCancellationAndFinalLocalValidationCannotCreateMethod(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	adapter := newFixtureAdapter()
	model := &fixtureModel{}
	_, err := (Engine{Model: model}).Recover(ctx, Request{Scope: fixtureScope()}, adapter)
	require.ErrorIs(t, err, context.Canceled)
	require.Zero(t, adapter.captures)
	require.Zero(t, model.proposals)
	adapter = newFixtureAdapter()
	adapter.validate = func(Snapshot, Plan) error {
		if adapter.validations >= 2 {
			return Fail(IdentityConflict, nil)
		}
		return nil
	}
	store := &MemoryStore{}
	model = &fixtureModel{}
	_, err = (Engine{Store: store, Model: model}).Recover(t.Context(), Request{Scope: fixtureScope()}, adapter)
	require.Equal(t, IdentityConflict, ErrorCode(err))
	require.Equal(t, 1, model.verifications)
	require.Zero(t, adapter.executions)
	methods, lookupErr := store.Lookup(t.Context(), fixtureScope(), "layout-cards")
	require.NoError(t, lookupErr)
	require.Empty(t, methods)
}

func TestEngineLocalRequestAndActionLimitsHoldVerifiedButUnexecutedPlans(t *testing.T) {
	for _, test := range []struct {
		name              string
		requests, actions int
	}{{"no verifier reservation", 1, 1}, {"no execution reservation", 2, 0}} {
		t.Run(test.name, func(t *testing.T) {
			limits := DefaultLimits()
			limits.Requests, limits.Actions = test.requests, test.actions
			store := &MemoryStore{}
			adapter := newFixtureAdapter()
			model := &fixtureModel{}
			result, err := (Engine{Store: store, Model: model, Limits: limits}).Recover(t.Context(), Request{Scope: fixtureScope()}, adapter)
			require.Equal(t, BudgetExceeded, ErrorCode(err))
			require.Equal(t, 1, model.proposals)
			require.Equal(t, test.requests-1, model.verifications)
			require.Zero(t, adapter.executions)
			require.Empty(t, result.MethodID)
			require.False(t, result.Metrics.Learned)
			methods, lookupErr := store.Lookup(t.Context(), fixtureScope(), "layout-cards")
			require.NoError(t, lookupErr)
			require.Empty(t, methods)
		})
	}
}

func TestEngineInvalidSnapshotEnvelopeCannotReachModelOrExecution(t *testing.T) {
	for _, test := range []struct {
		name   string
		mutate func(*Snapshot)
	}{{"scope changed", func(s *Snapshot) { s.Scope.UserID = "other" }}, {"no epoch", func(s *Snapshot) { s.ID = "" }}, {"no signature", func(s *Snapshot) { s.Signature = "" }}, {"no evidence key", func(s *Snapshot) { s.EvidenceKey = "" }}, {"invalid JSON", func(s *Snapshot) { s.Data = json.RawMessage("untrusted response") }}, {"oversized evidence", func(s *Snapshot) { s.Data = json.RawMessage(`"` + strings.Repeat("x", 100) + `"`) }}} {
		t.Run(test.name, func(t *testing.T) {
			adapter := newFixtureAdapter()
			adapter.capture = func(_ int, r Request) (Snapshot, error) {
				s := Snapshot{ID: "epoch", Scope: r.Scope, Signature: "layout", EvidenceKey: "current", Data: json.RawMessage(`{}`)}
				test.mutate(&s)
				return s, nil
			}
			model := &fixtureModel{}
			limits := DefaultLimits()
			limits.SnapshotBytes = 64
			_, err := (Engine{Model: model, Limits: limits}).Recover(t.Context(), Request{Scope: fixtureScope()}, adapter)
			require.Equal(t, InvalidScope, ErrorCode(err))
			require.Zero(t, model.proposals)
			require.Zero(t, model.verifications)
			require.Zero(t, adapter.executions)
		})
	}
}

func TestResultPublicSuccessFlagsAndCanceledWitnessCannotPromote(t *testing.T) {
	store := &MemoryStore{}
	claimed := Result{MethodID: "model-claimed-method", Metrics: Metrics{Learned: true}}
	require.ErrorIs(t, claimed.Promote(t.Context(), store, func(context.Context) error { t.Fatal("public flags are not a promotion witness"); return nil }), ErrNotReusable)
	scope := fixtureScope()
	scope.Stage = Form
	adapter := newFixtureAdapter()
	adapter.learnable = false
	result, err := (Engine{Store: store, Model: &fixtureModel{}}).Recover(t.Context(), Request{Scope: scope}, adapter)
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.ErrorIs(t, result.Promote(ctx, store, func(context.Context) error { t.Fatal("canceled promotion cannot collect a witness"); return nil }), context.Canceled)
	methods, err := store.Lookup(t.Context(), scope, "layout-cards")
	require.NoError(t, err)
	require.Empty(t, methods)
}
