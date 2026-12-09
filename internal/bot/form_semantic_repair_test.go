package bot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/llm"
	"github.com/user/jobifai/internal/pricing"
	"github.com/user/jobifai/internal/quota"
	"github.com/user/jobifai/internal/usage"
)

func semanticExperienceFixture(t *testing.T) (*domain.ResumeProfile, StepSnapshot, string, string) {
	t.Helper()
	profile := groundedFixtureProfile()
	profile.ExperienceDetails = []domain.ExperienceDetail{{Position: "Software engineer", EmploymentPeriod: "January 2016 - January 2025", SkillsAcquired: []string{"TypeScript"}}}
	snap := makeSnap(SnapField{Ref: "f0", Label: "How many completed years of TypeScript experience do you have?", HelpText: "Count only years using TypeScript.", Type: SnapTypeNumber, Required: true, MinValue: "0", MaxValue: "50", JobContext: "vacancy-one"})
	snap.EmployerKey = "issuer-one"
	proposal := func(value string) string {
		raw, err := json.Marshal([]LLMFieldProposal{{Ref: "f0", Action: "fill", IntentType: FieldIntentLLM, Value: value, Evidence: []ProfileEvidence{{Path: "/experience_details/0/employment_period", Quote: "January 2016 - January 2025"}, {Path: "/experience_details/0/skills_acquired/0", Quote: "TypeScript"}}}})
		require.NoError(t, err)
		return string(raw)
	}
	return profile, snap, proposal("8"), proposal("9")
}

const semanticExperienceRejection = `[{"ref":"f0","supported":false,"answers_question":true,"missing_fact":false,"reason":"The January 2016 to January 2025 TypeScript role establishes 9 completed years; 8 undercounts the dated period."}]`
const semanticExperienceApproval = `[{"ref":"f0","supported":true,"answers_question":true,"missing_fact":false}]`

func TestFormSemanticRepairPromptUsesSanitizedConfirmedFacts(t *testing.T) {
	profile := confirmedFixtureProfile()
	profile.ConfirmedAnswers[0].Original.FieldSignature = "private-signature"
	profile.ConfirmedAnswers[0].Original.ContextKey = `{"Values":"private-values","OptionsHash":"private-hash","Country":"Australia"}`
	snap := makeSnap(SnapField{Ref: "f0", Label: "Consent question", Type: SnapTypeText})
	prompt, err := buildFormSemanticRepairPrompt(profile, snap, []formAnswerRejection{{Ref: "f0"}})
	require.NoError(t, err)
	require.Contains(t, prompt, profile.ConfirmedAnswers[0].Meaning.Statement)
	for _, private := range []string{"private-signature", "private-values", "private-hash"} {
		require.NotContains(t, prompt, private)
	}
	require.Equal(t, "private-signature", profile.ConfirmedAnswers[0].Original.FieldSignature, "prompt sanitization must not mutate authoritative facts")
}

func TestFormSemanticRepair_OneInterpretationCorrectsEightToNine(t *testing.T) {
	profile, snap, eight, nine := semanticExperienceFixture(t)
	client := &formJSONStubClient{}
	client.run = func(_ context.Context, messages []llm.Message, validate func(string) (string, error)) (string, error) {
		prompt := messages[0].Content
		switch client.calls {
		case 1:
			return validate(eight)
		case 2:
			require.Contains(t, prompt, `"answer":"8"`)
			return validate(semanticExperienceRejection)
		case 3:
			require.Contains(t, prompt, "FORM_SEMANTIC_ANSWER_CORRECTION_V1")
			require.Contains(t, prompt, profile.Summary, "full profile remains available")
			require.Contains(t, prompt, snap.Fields[0].Label)
			require.Contains(t, prompt, snap.Fields[0].HelpText)
			require.Contains(t, prompt, `"missing_fact":false`)
			require.Contains(t, prompt, `"code":"unsupported_answer"`)
			require.Contains(t, prompt, "8 undercounts")
			return validate(nine)
		case 4:
			require.Contains(t, prompt, "VERIFY_GROUNDED_FORM_ANSWERS_V1")
			require.Contains(t, prompt, `"answer":"9"`)
			require.NotContains(t, prompt, "8 undercounts", "diagnosis cannot approve the independent verdict")
			return validate(semanticExperienceApproval)
		default:
			t.Fatal("bounded correction")
			return "", nil
		}
	}
	proposals, err := (&LLMFormInterpreter{client: client}).InterpretFields(t.Context(), profile, snap, []string{"f0"})
	require.NoError(t, err)
	require.Equal(t, 4, client.calls)
	require.Len(t, proposals, 1)
	require.Equal(t, "9", proposals[0].Value)
	require.NotNil(t, proposals[0].grounded)
	resolutions := validateLLMProposals(proposals, []string{"f0"}, snap, profile)
	require.False(t, resolutions[0].Pending)
	require.Equal(t, ProvenanceVerifiedByModel, resolutions[0].Provenance)
	raw, err := json.Marshal(proposals)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "undercounts", "private diagnostics cannot escape in public proposals")
}

func TestFormSemanticRepair_StillRejectedOrUnchangedCannotObtainProof(t *testing.T) {
	profile, snap, eight, nine := semanticExperienceFixture(t)
	for _, kind := range []string{"corrected rejected", "identical", "cosmetic", "numeric typography", "evidence reordered", "intent alias", "missing fact", "duplicate", "unrequested"} {
		t.Run(kind, func(t *testing.T) {
			correction, calls := nine, 4
			switch kind {
			case "identical":
				correction, calls = eight, 3
			case "cosmetic":
				correction, calls = strings.Replace(eight, `"8"`, `"  8  "`, 1), 3
			case "numeric typography":
				correction, calls = strings.Replace(eight, `"8"`, `"8.0"`, 1), 3
			case "evidence reordered":
				var proposals []LLMFieldProposal
				require.NoError(t, json.Unmarshal([]byte(eight), &proposals))
				proposals[0].Evidence[0], proposals[0].Evidence[1] = proposals[0].Evidence[1], proposals[0].Evidence[0]
				raw, err := json.Marshal(proposals)
				require.NoError(t, err)
				correction, calls = string(raw), 3
			case "intent alias":
				correction, calls = strings.Replace(eight, `"intent_type":"llm"`, `"intent_type":"profile"`, 1), 3
			case "missing fact":
				correction, calls = `[{"ref":"f0","action":"skip","intent_type":"llm","value":""}]`, 3
			case "duplicate":
				correction, calls = strings.TrimSuffix(nine, "]")+","+strings.TrimPrefix(nine, "["), 3
			case "unrequested":
				correction, calls = strings.Replace(nine, `"f0"`, `"f99"`, 1), 3
			}
			client := &formJSONStubClient{}
			client.run = func(_ context.Context, _ []llm.Message, validate func(string) (string, error)) (string, error) {
				require.LessOrEqual(t, client.calls, calls)
				return validate([]string{eight, semanticExperienceRejection, correction, semanticExperienceRejection}[client.calls-1])
			}
			proposals, err := (&LLMFormInterpreter{client: client}).InterpretFields(t.Context(), profile, snap, []string{"f0"})
			require.NoError(t, err)
			require.Equal(t, calls, client.calls)
			require.Nil(t, proposals[0].grounded)
			require.Equal(t, "8", proposals[0].Value, "rejected correction cannot overwrite the held claim")
			require.True(t, validateLLMProposals(proposals, []string{"f0"}, snap, profile)[0].Pending)
		})
	}
}

func TestFormSemanticRepair_LocalOptionAndEvidenceFailuresUseCurrentData(t *testing.T) {
	profile := groundedFixtureProfile()
	snap := makeSnap(SnapField{Ref: "f0", Label: "When can you start?", Type: SnapTypeRadio, Required: true, Options: []string{"Immediately Available", "Next month"}})
	for _, kind := range []string{"invalid_option", "invalid_profile_evidence"} {
		t.Run(kind, func(t *testing.T) {
			value, path := "Unlisted choice", "/application_defaults/notice_period"
			if kind == "invalid_profile_evidence" {
				value, path = "Immediately Available", "/invented_fact"
			}
			proposal := func(value, path string) string {
				raw, err := json.Marshal([]LLMFieldProposal{{Ref: "f0", Action: "fill", IntentType: FieldIntentLLM, Value: value, Evidence: []ProfileEvidence{{Path: path, Quote: profile.ApplicationDefaults.NoticePeriod}}}})
				require.NoError(t, err)
				return string(raw)
			}
			client := &formJSONStubClient{}
			client.run = func(_ context.Context, messages []llm.Message, validate func(string) (string, error)) (string, error) {
				switch client.calls {
				case 1:
					return validate(proposal(value, path))
				case 2:
					require.Contains(t, messages[0].Content, `"code":"`+kind+`"`)
					require.Contains(t, messages[0].Content, `"options":["Immediately Available","Next month"]`)
					return validate(proposal("Immediately Available", "/application_defaults/notice_period"))
				case 3:
					require.Contains(t, messages[0].Content, "VERIFY_GROUNDED_FORM_ANSWERS_V1")
					return validate(semanticExperienceApproval)
				default:
					t.Fatal("bounded local correction")
					return "", nil
				}
			}
			proposals, err := (&LLMFormInterpreter{client: client}).InterpretFields(t.Context(), profile, snap, []string{"f0"})
			require.NoError(t, err)
			require.Equal(t, 3, client.calls)
			require.NotNil(t, proposals[0].grounded)
		})
	}
}

func TestFormSemanticRepair_OperationalFailuresNeverRequestAnotherRound(t *testing.T) {
	profile, snap, eight, nine := semanticExperienceFixture(t)
	for _, cause := range []error{context.Canceled, context.DeadlineExceeded, llm.ErrBillingPersistFailed, quota.ErrExceeded, errors.New("private-provider-detail")} {
		for failedCall := 1; failedCall <= 4; failedCall++ {
			t.Run(fmt.Sprintf("%s/%d", cause, failedCall), func(t *testing.T) {
				client := &formJSONStubClient{}
				client.run = func(_ context.Context, _ []llm.Message, validate func(string) (string, error)) (string, error) {
					if client.calls == failedCall {
						return "", cause
					}
					return validate([]string{eight, semanticExperienceRejection, nine, semanticExperienceApproval}[client.calls-1])
				}
				proposals, err := (&LLMFormInterpreter{client: client}).InterpretFields(t.Context(), profile, snap, []string{"f0"})
				require.ErrorIs(t, err, cause)
				require.Empty(t, proposals)
				require.Equal(t, failedCall, client.calls)
				require.NotContains(t, err.Error(), "private-provider-detail")
			})
		}
		ctx, cancel := context.WithCancelCause(t.Context())
		client := &formJSONStubClient{}
		client.run = func(_ context.Context, _ []llm.Message, validate func(string) (string, error)) (string, error) {
			if client.calls == 2 {
				cancel(cause)
				return validate(semanticExperienceRejection)
			}
			return validate(eight)
		}
		proposals, err := (&LLMFormInterpreter{client: client}).InterpretFields(ctx, profile, snap, []string{"f0"})
		require.ErrorIs(t, err, cause)
		require.Empty(t, proposals)
		require.Equal(t, 2, client.calls, "cancellation after verdict prevents correction")
	}
}

func TestFormSemanticRepair_ReservationsAndOperationsStayInSameAttempt(t *testing.T) {
	profile, snap, eight, nine := semanticExperienceFixture(t)
	for maxCalls := 1; maxCalls <= 4; maxCalls++ {
		t.Run(fmt.Sprint(maxCalls), func(t *testing.T) {
			client := &formJSONStubClient{run: func(_ context.Context, _ []llm.Message, validate func(string) (string, error)) (string, error) {
				return "", nil
			}}
			client.run = func(_ context.Context, _ []llm.Message, validate func(string) (string, error)) (string, error) {
				return validate([]string{eight, semanticExperienceRejection, nine, semanticExperienceApproval}[client.calls-1])
			}
			budget := &adaptiveRunBudget{maxCalls: maxCalls}
			ctx := context.WithValue(t.Context(), adaptiveBudgetKey{}, budget)
			proposals, err := boundFormLLM(&LLMFormInterpreter{client: client}).InterpretFields(ctx, profile, snap, []string{"f0"})
			if maxCalls < 4 {
				require.ErrorIs(t, err, ErrLLMLimitExceeded)
				require.Empty(t, proposals)
			} else {
				require.NoError(t, err)
				require.NotNil(t, proposals[0].grounded)
			}
			require.Equal(t, maxCalls, client.calls)
			require.Equal(t, maxCalls, budget.calls)
		})
	}
	deadlineCtx, done := context.WithTimeout(t.Context(), time.Second)
	defer done()
	deadline, _ := deadlineCtx.Deadline()
	ctx := llm.WithCallContext(deadlineCtx, domain.LLMCallContext{UserID: "owner", JobID: "job", ApplicationID: "application", AutomationRunID: "run", CorrelationID: "trace", ApplyAttemptID: "apply-attempt", Engine: "adaptive", Platform: "fixture", OperationID: "parent-operation", Attempt: 7})
	operations := map[string]bool{}
	client := &formJSONStubClient{}
	client.run = func(callCtx context.Context, _ []llm.Message, validate func(string) (string, error)) (string, error) {
		call := llm.CallContextFrom(callCtx)
		currentDeadline, exists := callCtx.Deadline()
		require.True(t, exists)
		require.Equal(t, deadline, currentDeadline)
		require.Equal(t, "owner", call.UserID)
		require.Equal(t, "job", call.JobID)
		require.Equal(t, "application", call.ApplicationID)
		require.Equal(t, "run", call.AutomationRunID)
		require.Equal(t, "trace", call.CorrelationID)
		require.Equal(t, "apply-attempt", call.ApplyAttemptID)
		require.Equal(t, domain.ApplyEngineMode("adaptive"), call.Engine)
		require.Equal(t, "fixture", call.Platform)
		require.Equal(t, domain.TaskFormAnswer, call.Task)
		require.NotEmpty(t, call.OperationID)
		require.False(t, operations[call.OperationID])
		operations[call.OperationID] = true
		if client.calls == 1 {
			require.Equal(t, "parent-operation", call.OperationID)
		} else {
			require.Zero(t, call.Attempt)
		}
		require.Equal(t, client.calls >= 3, call.BypassReuse, "correction and its verifier contact provider")
		return validate([]string{eight, semanticExperienceRejection, nine, semanticExperienceApproval}[client.calls-1])
	}
	_, err := (&LLMFormInterpreter{client: client}).InterpretFields(ctx, profile, snap, []string{"f0"})
	require.NoError(t, err)
	require.Len(t, operations, 4)
}

type semanticConcurrentClient struct {
	calls       atomic.Int32
	entered     *atomic.Int32
	eight, nine string
}

func (c *semanticConcurrentClient) ChatValidated(ctx context.Context, _ []llm.Message, validate func(string) (string, error)) (string, error) {
	call := int(c.calls.Add(1))
	if call == 1 {
		for c.entered.Load() < 8 {
			select {
			case <-ctx.Done():
				return "", context.Cause(ctx)
			case <-time.After(time.Millisecond):
			}
		}
		time.Sleep(30 * time.Millisecond)
	}
	return validate([]string{c.eight, semanticExperienceRejection, c.nine, semanticExperienceApproval}[(call-1)%4])
}
func TestFormSemanticRepair_ConcurrentMissesShareCorrectedProofWithoutWarmActivation(t *testing.T) {
	profile, snap, eight, nine := semanticExperienceFixture(t)
	var entered atomic.Int32
	client := &semanticConcurrentClient{entered: &entered, eight: eight, nine: nine}
	adapter := &LLMFormInterpreter{client: client, learning: &FormLearningCoordinator{}, scope: "owner/model"}
	var wg sync.WaitGroup
	start := make(chan struct{})
	results := make(chan []LLMFieldProposal, 8)
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Go(func() {
			<-start
			entered.Add(1)
			proposals, err := adapter.InterpretFields(t.Context(), profile, snap, []string{"f0"})
			results <- proposals
			errs <- err
		})
	}
	close(start)
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	for proposals := range results {
		require.Len(t, proposals, 1)
		require.Equal(t, "9", proposals[0].Value)
		require.NotNil(t, proposals[0].grounded)
	}
	require.Equal(t, int32(4), client.calls.Load())
	_, err := adapter.InterpretFields(t.Context(), profile, snap, []string{"f0"})
	require.NoError(t, err)
	require.Equal(t, int32(8), client.calls.Load(), "in-flight learning cannot activate a later warm answer")
}

func TestFormSemanticRepair_ActualBillingAndMappingNeedObservedFill(t *testing.T) {
	profile, snap, eight, nine := semanticExperienceFixture(t)
	var calls atomic.Int32
	server := newCountingServer(t, func([]byte) string {
		call := int(calls.Add(1))
		return []string{eight, semanticExperienceRejection, nine, semanticExperienceApproval}[(call-1)%4]
	})
	store := &DBMappingStore{DB: openMappingDB(t), UserID: "__default__"}
	ledger := &usage.Ledger{DB: store.DB, Catalog: pricing.DefaultCatalog()}
	client := llm.New(domain.LLMConfig{Provider: "claude", Model: "claude-sonnet-4-6", UseProxy: true, ProxyURL: server.server.URL}, "mock-not-a-real-key").WithUserID("__default__").WithBilling(llm.BillingHooks{Ledger: ledger})
	budget := &adaptiveRunBudget{maxCalls: 4}
	ctx := context.WithValue(llm.WithCallContext(t.Context(), domain.LLMCallContext{ApplicationID: "same-application", AutomationRunID: "same-run", JobID: "same-job", ApplyAttemptID: "same-attempt", OperationID: "parent-operation"}), adaptiveBudgetKey{}, budget)
	result, err := (&StepInterpreter{LLM: boundFormLLM(NewLLMFormInterpreter(client)), Mapping: store}).InterpretStep(ctx, snap, profile)
	require.NoError(t, err)
	require.False(t, result.Paused)
	require.Equal(t, "9", result.Fields[0].Value)
	require.Equal(t, 4, budget.calls)
	require.Equal(t, int32(4), server.requests.Load())
	var events, operations int
	require.NoError(t, store.DB.QueryRow("SELECT count(*),count(DISTINCT idempotency_key) FROM llm_usage_events WHERE user_id='__default__' AND application_id='same-application' AND automation_run_id='same-run' AND job_id='same-job' AND apply_attempt_id='same-attempt'").Scan(&events, &operations))
	require.Equal(t, 4, events)
	require.Equal(t, 4, operations)
	_, cached := store.LookupField(snap.Fields[0].FieldSignature(snap.Platform), snap.EmployerKey)
	require.False(t, cached, "verified correction cannot publish before observed fill")
	writeVerifiedFilledStep(ctx, store, snap, result, StepExecResult{})
	_, cached = store.LookupField(snap.Fields[0].FieldSignature(snap.Platform), snap.EmployerKey)
	require.False(t, cached)
	writeVerifiedFilledStep(ctx, store, snap, result, StepExecResult{FilledRefs: []string{"f0"}})
	warm, err := (&StepInterpreter{Mapping: store}).InterpretStep(t.Context(), snap, profile)
	require.NoError(t, err)
	require.False(t, warm.Paused)
	require.Equal(t, "9", warm.Fields[0].Value)
	require.Equal(t, SourceMapping, warm.Fields[0].Source)
	require.Equal(t, int32(4), server.requests.Load())
}

func TestFormSemanticRepair_MixedBatchKeepsApprovedFieldsAndRepairsOnlyRejectedRefs(t *testing.T) {
	profile, snap, eight, nine := semanticExperienceFixture(t)
	snap.Fields = append(snap.Fields, SnapField{Ref: "f1", Label: "What is your notice period?", Type: SnapTypeText, Required: true})
	var initial []LLMFieldProposal
	require.NoError(t, json.Unmarshal([]byte(eight), &initial))
	initial = append(initial, LLMFieldProposal{Ref: "f1", Action: "fill", IntentType: FieldIntentProfile, BindingKey: "application_defaults.notice_period"})
	initialJSON, err := json.Marshal(initial)
	require.NoError(t, err)
	client := &formJSONStubClient{}
	client.run = func(_ context.Context, messages []llm.Message, validate func(string) (string, error)) (string, error) {
		switch client.calls {
		case 1:
			return validate(string(initialJSON))
		case 2:
			return validate(strings.TrimSuffix(semanticExperienceRejection, "]") + `,{"ref":"f1","supported":true,"answers_question":true,"missing_fact":false}]`)
		case 3:
			require.NotContains(t, messages[0].Content, snap.Fields[1].Label, "approved field cannot be reproposed")
			return validate(strings.TrimSuffix(nine, "]") + `,{"ref":"f1","action":"fill","intent_type":"llm","value":"Next month","evidence":[{"path":"/application_defaults/notice_period","quote":"Immediately Available"}]}]`)
		case 4:
			require.NotContains(t, messages[0].Content, `"ref":"f1"`, "only a materially corrected rejected field needs verification")
			return validate(semanticExperienceApproval)
		default:
			t.Fatal("bounded mixed batch")
			return "", nil
		}
	}
	proposals, err := (&LLMFormInterpreter{client: client}).InterpretFields(t.Context(), profile, snap, []string{"f0", "f1"})
	require.NoError(t, err)
	require.Len(t, proposals, 2)
	require.Equal(t, 4, client.calls)
	require.Equal(t, "9", proposals[0].Value)
	require.NotNil(t, proposals[0].grounded)
	require.Equal(t, "application_defaults.notice_period", proposals[1].BindingKey)
	require.NotNil(t, proposals[1].grounded)
	resolutions := validateLLMProposals(proposals, []string{"f0", "f1"}, snap, profile)
	require.False(t, resolutions[0].Pending)
	require.False(t, resolutions[1].Pending)
	require.Equal(t, "Immediately Available", resolutions[1].Value)
}

func TestFormSemanticRepair_ChangingOnlyBindingRepresentationCannotReverify(t *testing.T) {
	profile := groundedFixtureProfile()
	snap := makeSnap(textField("f0", "What is your notice period?"))
	client := &formJSONStubClient{}
	client.run = func(_ context.Context, _ []llm.Message, validate func(string) (string, error)) (string, error) {
		switch client.calls {
		case 1:
			return validate(`[{"ref":"f0","action":"fill","intent_type":"profile","binding_key":"application_defaults.notice_period","value":""}]`)
		case 2:
			return validate(`[{"ref":"f0","supported":false,"answers_question":true,"missing_fact":false,"reason":"Rejected claim"}]`)
		case 3:
			return validate(`[{"ref":"f0","action":"fill","intent_type":"llm","binding_key":"","value":"Immediately Available","evidence":[{"path":"/application_defaults/notice_period","quote":"Immediately Available"}]}]`)
		default:
			t.Fatal("same authoritative claim cannot be reverified")
			return "", nil
		}
	}
	proposals, err := (&LLMFormInterpreter{client: client}).InterpretFields(t.Context(), profile, snap, []string{"f0"})
	require.NoError(t, err)
	require.Equal(t, 3, client.calls)
	require.Nil(t, proposals[0].grounded)
}

func TestFormSemanticRepair_FormattingCorrectionWithinRoundStaysAccountedAndBounded(t *testing.T) {
	profile, snap, eight, nine := semanticExperienceFixture(t)
	client := &formJSONStubClient{}
	budget := &adaptiveRunBudget{maxCalls: 5}
	ctx := context.WithValue(t.Context(), adaptiveBudgetKey{}, budget)
	client.run = func(_ context.Context, messages []llm.Message, validate func(string) (string, error)) (string, error) {
		switch client.calls {
		case 1:
			return validate(eight)
		case 2:
			return validate(semanticExperienceRejection)
		case 3:
			return validate("malformed-correction-output")
		case 4:
			require.Contains(t, messages[0].Content, "FORM_JSON_FORMAT_REPAIR_PROPOSAL_V1")
			require.Contains(t, messages[0].Content, "FORM_SEMANTIC_ANSWER_CORRECTION_V1")
			require.NotContains(t, messages[0].Content, "malformed-correction-output")
			return validate(nine)
		case 5:
			return validate(semanticExperienceApproval)
		default:
			t.Fatal("one semantic round with one syntax repair")
			return "", nil
		}
	}
	proposals, err := boundFormLLM(&LLMFormInterpreter{client: client}).InterpretFields(ctx, profile, snap, []string{"f0"})
	require.NoError(t, err)
	require.Equal(t, 5, budget.calls)
	require.Equal(t, 5, client.calls)
	require.NotNil(t, proposals[0].grounded)
	require.Equal(t, "9", proposals[0].Value)
}

func TestFormSemanticRepair_GenuinelyMissingRequiredFactRemainsOnHold(t *testing.T) {
	profile, snap, eight, _ := semanticExperienceFixture(t)
	snap.Fields[0].Label = "How many completed years of Python experience do you have?"
	client := &formJSONStubClient{}
	client.run = func(_ context.Context, messages []llm.Message, validate func(string) (string, error)) (string, error) {
		switch client.calls {
		case 1:
			return validate(eight)
		case 2:
			return validate(`[{"ref":"f0","supported":false,"answers_question":false,"missing_fact":true,"reason":"No dated Python roles are established."}]`)
		case 3:
			require.Contains(t, messages[0].Content, `"code":"missing_required_fact"`)
			require.Contains(t, messages[0].Content, `"missing_fact":true`)
			return validate(`[{"ref":"f0","action":"skip","intent_type":"llm","binding_key":"","value":""}]`)
		default:
			t.Fatal("missing facts cannot be repaired by approving an unchanged claim")
			return "", nil
		}
	}
	proposals, err := (&LLMFormInterpreter{client: client}).InterpretFields(t.Context(), profile, snap, []string{"f0"})
	require.NoError(t, err)
	require.Equal(t, 3, client.calls)
	require.Nil(t, proposals[0].grounded)
	resolutions := validateLLMProposals(proposals, []string{"f0"}, snap, profile)
	require.True(t, resolutions[0].Pending)
	require.Empty(t, resolutions[0].Value)
}

func TestFormSemanticRepair_DuplicateEquivalentCitationsCannotReopenRejectedClaim(t *testing.T) {
	for _, reordered := range []bool{false, true} {
		t.Run(fmt.Sprint(reordered), func(t *testing.T) {
			profile := groundedFixtureProfile()
			snap := makeSnap(SnapField{Ref: "f0", Label: "Describe your relevant experience for this role", Type: SnapTypeTextarea, Required: true})
			snap.EmployerKey = "duplicate-evidence-issuer"
			original := LLMFieldProposal{Ref: "f0", Action: "fill", IntentType: FieldIntentLLM, Value: "I coordinate client projects.", Evidence: []ProfileEvidence{{Path: "/summary", Quote: "coordinate"}}}
			correction := original
			correction.Evidence = []ProfileEvidence{{Path: "/summary", Quote: "coordinate"}, {Path: "/summary", Quote: " coordinate "}}
			if reordered {
				correction.Evidence[0], correction.Evidence[1] = correction.Evidence[1], correction.Evidence[0]
			}
			require.True(t, supportedProfileEvidence(profile, correction.Evidence), "the exact distinct excerpts pass local evidence validation; equivalence must be caught by the material-change gate")
			originalJSON, err := json.Marshal([]LLMFieldProposal{original})
			require.NoError(t, err)
			correctionJSON, err := json.Marshal([]LLMFieldProposal{correction})
			require.NoError(t, err)
			client := &formJSONStubClient{}
			client.run = func(_ context.Context, _ []llm.Message, validate func(string) (string, error)) (string, error) {
				switch client.calls {
				case 1:
					return validate(string(originalJSON))
				case 2:
					return validate(`[{"ref":"f0","supported":false,"answers_question":false,"missing_fact":false,"reason":"The response does not answer the question sufficiently."}]`)
				case 3:
					return validate(string(correctionJSON))
				default:
					t.Fatal("duplicate equivalent citations cannot request another verdict on the same claim")
					return "", nil
				}
			}
			proposals, err := (&LLMFormInterpreter{client: client}).InterpretFields(t.Context(), profile, snap, []string{"f0"})
			require.NoError(t, err)
			require.Equal(t, 3, client.calls)
			require.Nil(t, proposals[0].grounded)
			resolutions := validateLLMProposals(proposals, []string{"f0"}, snap, profile)
			require.True(t, resolutions[0].Pending)
			require.Empty(t, resolutions[0].Value)
			store := &DBMappingStore{DB: openMappingDB(t), UserID: "duplicate-evidence-candidate"}
			interpretation := StepInterpretation{SnapshotSig: snap.SemanticSignature(), Fields: resolutions, Paused: true}
			require.Empty(t, writeVerifiedFilledStep(t.Context(), store, snap, interpretation, StepExecResult{FilledRefs: []string{"f0"}}))
			_, cached := store.LookupField(snap.Fields[0].FieldSignature(snap.Platform), snap.EmployerKey)
			require.False(t, cached)
		})
	}
}
