package bot

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/llm"
	"github.com/user/jobifai/internal/recovery"
)

func TestAutomationRecoveryModel_IndependentCallsPreservePrivateAttribution(t *testing.T) {
	var observed []llm.UsageObservation
	var sent []byte
	var sentMu sync.Mutex
	server := newCountingServer(t, func(body []byte) string {
		sentMu.Lock()
		sent = append(sent, body...)
		sentMu.Unlock()
		if serverVerificationPayload(body) {
			return `{"supported":false,"complete":false,"reason":"current options do not belong to this control"}`
		}
		return `{"snapshot_id":"epoch","data":{"fields":[]}}`
	})
	client := server.newClient(t).WithBilling(llm.BillingHooks{EvalObserver: func(o llm.UsageObservation) { observed = append(observed, o) }})
	model := &automationRecoveryModel{client: func(stage recovery.Stage) (*llm.Client, error) {
		require.Equal(t, recovery.Form, stage)
		return client, nil
	}}
	ctx := llm.WithCallContext(context.Background(), domain.LLMCallContext{UserID: "private-user", AutomationRunID: "private-run", ApplyAttemptID: "private-attempt", JobID: "123", CorrelationID: "private-correlation"})
	request := recovery.Request{Scope: recovery.Scope{Stage: recovery.Form, Platform: "linkedin", Origin: "https://www.linkedin.com", UserID: "private-user", RunID: "private-run"}, Failure: recovery.Failure{Code: recovery.Unrecognized}}
	snap := recovery.Snapshot{ID: "epoch", Scope: request.Scope, Signature: "shape", EvidenceKey: "content", Data: json.RawMessage(`{"nodes":[]}`)}
	plan, err := model.Propose(ctx, request, snap)
	require.NoError(t, err)
	require.Equal(t, "epoch", plan.SnapshotID)
	err = model.Verify(ctx, request, snap, plan)
	require.Equal(t, recovery.Rejected, recovery.ErrorCode(err))
	require.NotContains(t, err.Error(), "options do not belong")
	require.Equal(t, int32(2), server.requests.Load())
	require.Len(t, observed, 2)
	for _, usage := range observed {
		require.Equal(t, "private-user", usage.Call.UserID)
		require.Equal(t, "private-run", usage.Call.AutomationRunID)
		require.Equal(t, "private-attempt", usage.Call.ApplyAttemptID)
		require.Equal(t, "private-correlation", usage.Call.CorrelationID)
		require.Equal(t, domain.TaskFormAnswer, usage.Call.Task)
		require.True(t, usage.Call.BypassReuse)
	}
	require.NotEqual(t, observed[0].Call.OperationID, observed[1].Call.OperationID)
	sentMu.Lock()
	payload := string(sent)
	sentMu.Unlock()
	for _, private := range []string{"private-user", "private-run", "private-attempt", "private-correlation"} {
		require.NotContains(t, payload, private)
	}
}
func serverVerificationPayload(body []byte) bool {
	var req struct {
		Messages []struct {
			Content string `json:"content"`
		} `json:"messages"`
	}
	if json.Unmarshal(body, &req) != nil {
		return false
	}
	for _, message := range req.Messages {
		var payload struct {
			Proposed *recovery.Plan `json:"proposal_to_verify"`
		}
		if json.Unmarshal([]byte(message.Content), &payload) == nil && payload.Proposed != nil {
			return true
		}
	}
	return false
}
func TestAutomationRecoveryModel_CancellationAndMalformedEnvelope(t *testing.T) {
	hold := errors.New("fixture billing stop")
	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(hold)
	model := &automationRecoveryModel{client: func(recovery.Stage) (*llm.Client, error) {
		t.Fatal("canceled work must not resolve or call a provider")
		return nil, nil
	}}
	_, err := model.Propose(ctx, recovery.Request{}, recovery.Snapshot{})
	require.ErrorIs(t, err, hold)
	var p recovery.Plan
	require.Error(t, decodeRecoveryJSON(`{"snapshot_id":"epoch","data":{}} {"data":{}}`, &p))
	require.Error(t, decodeRecoveryJSON(`{"snapshot_id":"epoch","data":{},"execute_js":"forbidden"}`, &p))
}
