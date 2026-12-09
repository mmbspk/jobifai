package bot

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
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

func TestRecoveryEnvelopeDiagnosticKindsDoNotExposeReturnedKeysOrValues(t *testing.T) {
	unknown, err := json.Marshal(map[string]string{"private-returned-key": "private-returned-value"})
	require.NoError(t, err)
	for _, tc := range []struct{ raw, kind string }{{"{", "invalid_json"}, {"[]", "invalid_type"}, {string(unknown), "unknown_field"}, {"{} {}", "invalid_envelope"}} {
		var plan recovery.Plan
		err := decodeRecoveryJSON(tc.raw, &plan)
		require.Error(t, err)
		require.Equal(t, tc.kind, recoveryEnvelopeErrorKind(err))
	}
	require.Contains(t, searchRecoveryProposalSchema, "title/company/location refs MUST be strict descendants of that same card_ref")
	require.Contains(t, searchRecoveryProposalSchema, "link_ref must also belong to that card")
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

func TestAutomationRecoveryModel_SearchVerdictFormatIsNotSemanticRejection(t *testing.T) {
	for _, tc := range []struct {
		name, raw string
		stage     recovery.Stage
		code      recovery.Code
	}{
		{"search prose", `Looking at the current page, it is supported.`, recovery.Search, recovery.InvalidVerdict},
		{"search extra property", `{"supported":true,"complete":true,"reason":"owned","plan":{}}`, recovery.Search, recovery.InvalidVerdict},
		{"search semantic rejection", `{"supported":false,"complete":false,"reason":"wrong card"}`, recovery.Search, recovery.Rejected},
		{"form unchanged", `Looking at the current page, it is supported.`, recovery.Form, recovery.Rejected},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := newCountingServer(t, func([]byte) string { return tc.raw })
			client := server.newClient(t)
			model := &automationRecoveryModel{client: func(recovery.Stage) (*llm.Client, error) { return client, nil }}
			request := recovery.Request{Scope: recovery.Scope{Stage: tc.stage, Platform: "linkedin", Origin: "https://www.linkedin.com", UserID: "verdict-user"}}
			snapshot := recovery.Snapshot{ID: "verdict", Scope: request.Scope, Signature: "shape", EvidenceKey: "evidence", Data: json.RawMessage(`{"nodes":[]}`)}
			err := model.Verify(t.Context(), request, snapshot, recovery.Plan{SnapshotID: snapshot.ID, Data: json.RawMessage(`{}`)})
			require.Equal(t, tc.code, recovery.ErrorCode(err))
			require.EqualValues(t, 1, server.requests.Load())
		})
	}
}

func TestRecoveryJSONAcceptsOnlyCompleteStrictJSONFence(t *testing.T) {
	valid := `{"snapshot_id":"epoch","data":{"mode":"wait"}}`
	var plan recovery.Plan
	require.NoError(t, decodeRecoveryJSON("```json\n"+valid+"\n```", &plan))
	require.Equal(t, "epoch", plan.SnapshotID)
	for _, raw := range []string{
		"Explanation\n```json\n" + valid + "\n```",
		"```json\n" + valid + "\n``` trailing content",
		"```json\n" + valid + valid + "\n```",
		"```javascript\n" + valid + "\n```",
		"```json\n{\"snapshot_id\":\"epoch\",\"data\":{},\"execute_js\":\"forbidden\"}\n```",
	} {
		require.Error(t, decodeRecoveryJSON(raw, &plan))
	}
}

func TestAutomationRecoveryModel_EnvelopeFailureProvidesBoundedCorrectionFeedback(t *testing.T) {
	server := newCountingServer(t, func(body []byte) string {
		if strings.Contains(string(body), "invalid_recovery_envelope") {
			return `{"snapshot_id":"epoch","data":{"mode":"wait","amount":100}}`
		}
		return "```json\n{\"snapshot_id\":\"epoch\",\"data\":{},\"execute_js\":\"forbidden\"}\n```"
	})
	client := server.newClient(t)
	model := &automationRecoveryModel{client: func(recovery.Stage) (*llm.Client, error) { return client, nil }}
	req := recovery.Request{Scope: recovery.Scope{Stage: recovery.Search, Platform: "seek", Origin: "https://au.seek.com", UserID: "feedback-user", RunID: "feedback-run"}}
	snap := recovery.Snapshot{ID: "epoch", Scope: req.Scope, Signature: "shape", EvidenceKey: "content", Data: json.RawMessage(`{"nodes":[],"loading":true}`)}
	_, err := model.Propose(t.Context(), req, snap)
	var failure *recovery.Error
	require.ErrorAs(t, err, &failure)
	require.Equal(t, recovery.InvalidPlan, failure.Code)
	require.LessOrEqual(t, len(failure.Diagnostic), 4096)
	require.Contains(t, string(failure.Diagnostic), "parser_error")
	require.NotContains(t, err.Error(), "parser_error")
	req.Failure = recovery.Failure{Code: failure.Code, Diagnostic: failure.Diagnostic}
	plan, err := model.Propose(t.Context(), req, snap)
	require.NoError(t, err)
	require.Equal(t, "epoch", plan.SnapshotID)
	require.EqualValues(t, 2, server.requests.Load())
}
