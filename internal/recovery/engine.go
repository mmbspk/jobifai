package recovery

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"time"
)

type Engine struct {
	Store  Store
	Model  Model
	Limits Limits
}

func (e Engine) Recover(ctx context.Context, request Request, adapter Adapter) (out Result, err error) {
	started := time.Now()
	defer func() { out.Metrics.DurationMS = time.Since(started).Milliseconds() }()
	if err = request.Scope.Validate(); err != nil {
		return out, err
	}
	if request.Failure.Code != "" && !Recoverable(Fail(request.Failure.Code, nil)) {
		return out, Fail(request.Failure.Code, nil)
	}
	limits := e.Limits
	if limits == (Limits{}) {
		limits = DefaultLimits()
	}
	if adapter == nil || limits.Rounds < 1 || limits.Requests < 1 || limits.Actions < 0 || limits.SnapshotBytes < 1 || limits.Duration <= 0 {
		return out, Fail(BudgetExceeded, nil)
	}
	ctx, cancel := context.WithTimeout(ctx, limits.Duration)
	defer cancel()
	request.Context = append(json.RawMessage(nil), request.Context...)
	request.Failure.Diagnostic = append(json.RawMessage(nil), request.Failure.Diagnostic...)
	if request.Failure.Previous != nil {
		p := clonePlan(*request.Failure.Previous)
		request.Failure.Previous = &p
	}
	requestBytes := len(request.Context) + len(request.Failure.Diagnostic)
	if request.Failure.Previous != nil {
		requestBytes += len(request.Failure.Previous.Data) + len(request.Failure.Previous.SnapshotID)
	}
	if requestBytes > limits.SnapshotBytes {
		return out, Fail(BudgetExceeded, nil)
	}
	if len(request.Context) > 0 && !json.Valid(request.Context) || len(request.Failure.Diagnostic) > 0 && !json.Valid(request.Failure.Diagnostic) {
		return out, Fail(InvalidPlan, nil)
	}
	localRequests, localActions := 0, 0
	rejected := map[string]bool{}
	lastFailure := request.Failure.Code
	for round := 0; round < limits.Rounds; round++ {
		if err = context.Cause(ctx); err != nil {
			return out, err
		}
		request.Failure.Code = lastFailure
		snapshot, captureErr := adapter.Capture(ctx, request)
		out.Metrics.Captures++
		if captureErr != nil {
			if !Recoverable(captureErr) {
				return out, captureErr
			}
			lastFailure = ErrorCode(captureErr)
			request.Failure.Diagnostic = errorDiagnostic(captureErr)
			continue
		}
		if snapshot.Scope != request.Scope || snapshot.ID == "" || snapshot.Signature == "" || snapshot.EvidenceKey == "" || !json.Valid(snapshot.Data) || len(snapshot.Data) > limits.SnapshotBytes {
			return out, Fail(InvalidScope, nil)
		}
		out.Snapshot = snapshot
		if e.Store != nil {
			methods, lookupErr := e.Store.Lookup(ctx, request.Scope, snapshot.Signature)
			if lookupErr != nil {
				return out, Fail(PersistenceFailed, lookupErr)
			}
			for _, method := range methods {
				if err = context.Cause(ctx); err != nil {
					return out, err
				}
				if !validMethod(method) || method.UserID != request.Scope.UserID || method.ScopeKey != request.Scope.Key() || method.Signature != snapshot.Signature {
					continue
				}
				plan, bindErr := adapter.Bind(ctx, snapshot, method)
				if bindErr == nil {
					bindErr = validateEnvelope(snapshot, plan, limits)
				}
				if bindErr == nil {
					bindErr = adapter.Validate(ctx, snapshot, plan)
				}
				if bindErr != nil {
					if !Recoverable(bindErr) {
						return out, bindErr
					}
					if ErrorCode(bindErr) != Stale {
						if invalidateErr := e.Store.Invalidate(ctx, request.Scope, method.ID, ErrorCode(bindErr)); invalidateErr != nil {
							return out, Fail(PersistenceFailed, invalidateErr)
						}
					}
					lastFailure = ErrorCode(bindErr)
					request.Failure.Diagnostic = errorDiagnostic(bindErr)
					if ErrorCode(bindErr) == Stale {
						snapshot, captureErr = adapter.Capture(ctx, request)
						out.Metrics.Captures++
						if captureErr != nil {
							return out, captureErr
						}
						if snapshot.Scope != request.Scope || snapshot.ID == "" || snapshot.Signature == "" || snapshot.EvidenceKey == "" || !json.Valid(snapshot.Data) || len(snapshot.Data) > limits.SnapshotBytes {
							return out, Fail(InvalidScope, nil)
						}
						out.Snapshot = snapshot
						break
					}
					continue
				}
				evidence, executeErr := execute(ctx, adapter, snapshot, plan, limits, &localActions)
				out.Metrics.Actions = localActions
				if executeErr == nil {
					executeErr = adapter.Verify(ctx, snapshot, plan, evidence)
				}
				if executeErr == nil && evidence.Progress {
					out.Plan, out.Evidence, out.MethodID = plan, evidence, method.ID
					out.Metrics.MethodHits++
					return out, nil
				}
				if executeErr == nil {
					executeErr = Fail(NoProgress, nil)
				}
				if !Recoverable(executeErr) {
					return out, executeErr
				}
				if invalidateErr := e.Store.Invalidate(ctx, request.Scope, method.ID, ErrorCode(executeErr)); invalidateErr != nil {
					return out, Fail(PersistenceFailed, invalidateErr)
				}
				lastFailure = ErrorCode(executeErr)
				request.Failure.Diagnostic = errorDiagnostic(executeErr)
				// An attempted operation can render a different page. Never send the old
				// observation to a model after a failed replay.
				snapshot, captureErr = adapter.Capture(ctx, request)
				out.Metrics.Captures++
				if captureErr != nil {
					return out, captureErr
				}
				if snapshot.Scope != request.Scope || snapshot.ID == "" || snapshot.Signature == "" || snapshot.EvidenceKey == "" || !json.Valid(snapshot.Data) || len(snapshot.Data) > limits.SnapshotBytes {
					return out, Fail(InvalidScope, nil)
				}
				out.Snapshot = snapshot
				break
			}
		}
		if e.Model == nil {
			return out, Fail(Unrecognized, nil)
		}
		if localRequests >= limits.Requests {
			return out, Fail(BudgetExceeded, nil)
		}
		if err = ReserveRequest(ctx); err != nil {
			return out, err
		}
		localRequests++
		out.Metrics.Proposals++
		request.Failure.Code = lastFailure
		plan, proposalErr := e.Model.Propose(ctx, request, snapshot)
		if proposalErr != nil {
			if !Recoverable(proposalErr) {
				return out, proposalErr
			}
			lastFailure = ErrorCode(proposalErr)
			request.Failure.Diagnostic = errorDiagnostic(proposalErr)
			continue
		}
		if err = validateEnvelope(snapshot, plan, limits); err == nil {
			err = adapter.Validate(ctx, snapshot, plan)
		}
		if err != nil {
			if !Recoverable(err) {
				return out, err
			}
			lastFailure = ErrorCode(err)
			request.Failure.Diagnostic = errorDiagnostic(err)
			copy := clonePlan(plan)
			request.Failure.Previous = &copy
			continue
		}
		key, keyErr := adapter.PlanKey(ctx, snapshot, plan)
		if keyErr != nil {
			return out, keyErr
		}
		if key == "" {
			return out, Fail(InvalidPlan, nil)
		}
		fingerprint := snapshot.EvidenceKey + "/" + key
		if rejected[fingerprint] {
			lastFailure = Unchanged
			continue
		}
		if localRequests >= limits.Requests {
			return out, Fail(BudgetExceeded, nil)
		}
		if err = ReserveRequest(ctx); err != nil {
			return out, err
		}
		localRequests++
		out.Metrics.Verifications++
		if err = e.Model.Verify(ctx, request, snapshot, plan); err != nil {
			if !Recoverable(err) {
				return out, err
			}
			// Search verdict schema failures provide no semantic verdict. They may
			// be repaired within the same request/round budget before any action.
			if ErrorCode(err) != InvalidVerdict {
				rejected[fingerprint] = true
			}
			lastFailure = ErrorCode(err)
			request.Failure.Diagnostic = errorDiagnostic(err)
			copy := clonePlan(plan)
			request.Failure.Previous = &copy
			continue
		}
		evidence, executeErr := execute(ctx, adapter, snapshot, plan, limits, &localActions)
		out.Metrics.Actions = localActions
		if executeErr == nil {
			executeErr = adapter.Verify(ctx, snapshot, plan, evidence)
		}
		if executeErr != nil || !evidence.Progress {
			if executeErr == nil {
				executeErr = Fail(NoProgress, nil)
			}
			if !Recoverable(executeErr) {
				return out, executeErr
			}
			rejected[fingerprint] = true
			lastFailure = ErrorCode(executeErr)
			request.Failure.Diagnostic = errorDiagnostic(executeErr)
			copy := clonePlan(plan)
			request.Failure.Previous = &copy
			continue
		}
		out.Plan, out.Evidence = clonePlan(plan), evidence
		definition, definitionErr := adapter.Definition(ctx, snapshot, plan)
		if definitionErr == ErrNotReusable {
			return out, nil
		}
		if definitionErr != nil {
			return out, definitionErr
		}
		if len(definition) == 0 || len(definition) > 32768 || !json.Valid(definition) {
			return out, Fail(InvalidPlan, nil)
		}
		method := newMethod(request.Scope, snapshot.Signature, definition)
		out.candidate = &method
		if evidence.Learnable && e.Store != nil {
			if saveErr := e.Store.SaveVerified(ctx, method); saveErr != nil {
				return out, Fail(PersistenceFailed, saveErr)
			}
			out.MethodID = method.ID
			out.Metrics.Learned = true
			out.candidate = nil
		}
		return out, nil
	}
	return out, Fail(Exhausted, Fail(lastFailure, nil))
}

func validateEnvelope(s Snapshot, p Plan, l Limits) error {
	if p.SnapshotID != s.ID {
		return Fail(Stale, nil)
	}
	if len(p.Data) == 0 || len(p.Data) > l.SnapshotBytes || !json.Valid(p.Data) {
		return Fail(InvalidPlan, nil)
	}
	return nil
}
func clonePlan(p Plan) Plan { p.Data = append(json.RawMessage(nil), p.Data...); return p }
func execute(ctx context.Context, a Adapter, s Snapshot, p Plan, l Limits, used *int) (Evidence, error) {
	if err := context.Cause(ctx); err != nil {
		return Evidence{}, err
	}
	count, err := a.ActionCount(ctx, s, p)
	if err != nil {
		return Evidence{}, err
	}
	if count < 0 || count > l.Actions-*used {
		return Evidence{}, Fail(BudgetExceeded, nil)
	}
	if err = ReserveActions(ctx, count); err != nil {
		return Evidence{}, err
	}
	*used += count
	// Local validation is repeated immediately before executing, including warm
	// replay. Model approval never supplies mutation or submission authority.
	if err = a.Validate(ctx, s, p); err != nil {
		return Evidence{}, err
	}
	return a.Execute(ctx, s, p)
}
func newMethod(scope Scope, signature string, definition json.RawMessage) Method {
	raw, _ := json.Marshal([]string{scope.Key(), signature, string(definition)})
	m := Method{UserID: scope.UserID, ID: fmt.Sprintf("arm1:%x", sha256.Sum256(raw)), ScopeKey: scope.Key(), Signature: signature, Version: 1, Definition: append(json.RawMessage(nil), definition...), VerifiedAt: time.Now().UTC()}
	m.seal = methodSeal(m)
	return m
}
