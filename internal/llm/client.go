// Package llm provides a single LLM client that dispatches to Claude, OpenAI,
// Ollama, or Gemini based on the GeneralSettings, with optional proxy support.
package llm

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/pricing"
	"github.com/user/jobifai/internal/quota"
)

const contentTypeJSON = "application/json"

type ctxKey struct{}

// nonRetryableError wraps an HTTP 4xx error (excluding 429) that should not be retried.
type nonRetryableError struct{ err error }

func (e *nonRetryableError) Error() string { return e.err.Error() }
func (e *nonRetryableError) Unwrap() error { return e.err }

// Message is a single chat turn.
type Message struct {
	Role    string `json:"role"` // "user" | "assistant" | "system"
	Content string `json:"content"`
	// CacheEphemeral requests Claude ephemeral prompt caching on this block when supported.
	// Cache writes/reads are not guaranteed (model minimum prefix length and request shape apply).
	CacheEphemeral bool `json:"-"`
}

// Client dispatches LLM requests based on the active configuration.
type Client struct {
	cfg              domain.LLMConfig
	apiKey           string
	httpCli          *http.Client
	tracker          *UsageTracker // optional; if set, accumulates token usage per call
	billing          BillingHooks
	guard            quota.LLMGuard
	userID           string
	taskRuntime      TaskRuntime
	costCeiling      *costCeiling
	reuse            *ReuseCoordinator
	personalProvider bool // true when the user's own API key (not the system key) is being used
}

// WithPersonalProvider marks whether this client is using the user's own API key (vs system key).
// This is recorded in usage events to distinguish shared vs personal provider usage.
func (c *Client) WithPersonalProvider(personal bool) *Client {
	c.personalProvider = personal
	return c
}

// IsPersonalProvider reports whether this client is using the user's own API key.
func (c *Client) IsPersonalProvider() bool {
	if c == nil {
		return false
	}
	return c.personalProvider
}

// ProviderName returns the configured provider for this client.
func (c *Client) ProviderName() string {
	if c == nil {
		return ""
	}
	return c.cfg.Provider
}

// WithReuse attaches exact-generation reuse (content-scoped, visual identity separate).
func (c *Client) WithReuse(r *ReuseCoordinator) *Client {
	c.reuse = r
	return c
}

// New creates an LLM client from the current settings.
// ModelName returns the configured model id for this client copy.
func (c *Client) ModelName() string {
	if c == nil {
		return ""
	}
	return c.cfg.Model
}

func New(cfg domain.LLMConfig, apiKey string) *Client {
	return &Client{
		cfg:    cfg,
		apiKey: apiKey,
		httpCli: &http.Client{
			Timeout: 120 * time.Second,
		},
	}
}

// WithTracker attaches a usage tracker that accumulates tokens across calls.
func (c *Client) WithTracker(t *UsageTracker) *Client {
	c.tracker = t
	return c
}

// WithUserID sets billing attribution for this client (independent of quota enforcement).
func (c *Client) WithUserID(userID string) *Client {
	c.userID = userID
	return c
}

// WithQuota attaches quota enforcement for the given user.
func (c *Client) WithQuota(g quota.LLMGuard, userID string) *Client {
	c.guard = g
	return c
}

// WithModel returns a shallow copy of the client with an overridden model and
// optional max-token limit. All other config (provider, proxy, api key,
// tracker) is inherited unchanged. Passing maxTokens=0 keeps the current value.
func (c *Client) WithModel(model string, maxTokens int) *Client {
	cfg := c.cfg
	cfg.Model = model
	if maxTokens > 0 {
		cfg.MaxTokens = maxTokens
	}
	return &Client{
		cfg: cfg, apiKey: c.apiKey, httpCli: c.httpCli, tracker: c.tracker,
		billing: c.billing, guard: c.guard, userID: c.userID,
		taskRuntime: c.taskRuntime, costCeiling: c.costCeiling, reuse: c.reuse,
		personalProvider: c.personalProvider,
	}
}

// WithTaskRuntime attaches resolved per-task options (effort, timeout, mode, etc.).
func (c *Client) WithTaskRuntime(r TaskRuntime) *Client {
	nc := *c
	nc.taskRuntime = r
	return &nc
}

func (c *Client) prepareCallContext(ctx context.Context) context.Context {
	call := CallContextFrom(ctx)
	if call.UserID == "" {
		call.UserID = c.userID
	}
	if call.OperationID == "" {
		call.OperationID = uuid.NewString()
	}
	return WithCallContext(ctx, call)
}

func (c *Client) checkQuota(ctx context.Context, estInputChars int, estOutputTokens int) error {
	if c.guard == nil || c.userID == "" || c.cfg.Provider == "ollama" {
		return nil
	}
	estIn := estInputChars / 4
	if estIn < 1 {
		estIn = 1
	}
	out := estOutputTokens
	if out <= 0 {
		out = 4096
	}
	return c.guard.BeforeLLM(ctx, c.userID, c.cfg.Model, estIn, out)
}

// Chat sends messages and returns the assistant reply.
// Retries up to 3 times total (2 retries) with a 2 s pause between attempts.
// Non-retryable HTTP 4xx errors (except 429 Too Many Requests) are returned immediately.
func (c *Client) Chat(ctx context.Context, msgs []Message) (string, error) {
	return c.chat(ctx, msgs, nil)
}

// ChatValidated keeps validation and cache publication scoped to this call.
// The validator returns the canonical content to cache; failures remain retryable.
func (c *Client) ChatValidated(ctx context.Context, msgs []Message, validate func(string) (string, error)) (string, error) {
	if validate == nil {
		return "", errors.New("document validator required")
	}
	return c.chat(ctx, msgs, validate)
}

// TestConnection sends a minimal message to verify the configured provider and API key.
// It always contacts the provider without customer quota, billing, or response reuse.
// Returns the effective provider, model, round-trip latency, and any error.
func (c *Client) TestConnection(ctx context.Context) (provider, model string, latencyMS int64, err error) {
	if c == nil || c.apiKey == "" {
		return "", "", 0, errors.New("no API key configured")
	}
	// Use a separate diagnostic client: the system settings scope is not a user,
	// and connection checks must not create quota rows or consume customer credits.
	cfg := c.cfg
	cfg.MaxTokens = 32
	probe := New(cfg, c.apiKey).WithUserID(c.userID)
	probe.httpCli = c.httpCli
	start := time.Now()
	resp, chatErr := probe.Chat(ctx, []Message{{Role: "user", Content: "Respond with the word OK and nothing else."}})
	latencyMS = time.Since(start).Milliseconds()
	if chatErr != nil {
		return c.cfg.Provider, c.cfg.Model, latencyMS, chatErr
	}
	if resp == "" {
		return c.cfg.Provider, c.cfg.Model, latencyMS, errors.New("empty response from provider")
	}
	return c.cfg.Provider, c.cfg.Model, latencyMS, nil
}

func (c *Client) chat(ctx context.Context, msgs []Message, validate func(string) (string, error)) (response string, retErr error) {
	if c.taskRuntime.TimeoutSec > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(c.taskRuntime.TimeoutSec)*time.Second)
		defer cancel()
	}
	ctx = c.prepareCallContext(ctx)
	attempts := 0
	callStart := time.Now()
	defer func() {
		cc := CallContextFrom(ctx)
		e := log.Info()
		if retErr != nil {
			e = log.Error()
		}
		e.Str("event", "llm_call_summary").Str("provider", c.cfg.Provider).Str("requested_model", c.cfg.Model).Str("task", cc.Task).Str("user_id", cc.UserID).Str("automation_run_id", cc.AutomationRunID).Str("job_id", cc.JobID).Int("attempts", attempts).Int("task_timeout_sec", c.taskRuntime.TimeoutSec).Int64("duration_ms", time.Since(callStart).Milliseconds()).Bool("success", retErr == nil).Msg("llm call finished")
	}()
	if validate == nil && reuseDefersValidation(CallContextFrom(ctx).Task) && c.reuse != nil && !CallContextFrom(ctx).BypassReuse {
		return "", errors.New("document generation requires ChatValidated")
	}
	br, fp, task, err := c.reuseBegin(ctx, msgs)
	if err != nil {
		return "", err
	}
	if br.CacheHit {
		if validate != nil {
			return validate(br.Response)
		}
		return br.Response, nil
	}
	call := CallContextFrom(ctx)
	if br.OperationID != "" {
		call.OperationID = br.OperationID
		ctx = WithCallContext(ctx, call)
	}
	completed := false
	if br.LeaseAcquired {
		defer func() {
			if !completed {
				cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
				defer cancel()
				if e := c.reuse.Store.MarkFailedUncertain(cleanupCtx, c.userID, task, fp, br.LeaseOwner); e != nil {
					retErr = errors.Join(retErr, e)
				}
			}
		}()
	}
	inChars := 0
	for _, m := range msgs {
		inChars += len(m.Content)
	}
	maxOut := c.cfg.MaxTokens
	if maxOut <= 0 {
		maxOut = 8192
	}
	if err := c.checkCostCeiling(inChars, maxOut); err != nil {
		return "", err
	}
	if err := c.checkQuota(ctx, inChars, c.cfg.MaxTokens); err != nil {
		return "", err
	}
	if br.LeaseAcquired {
		var stop func()
		ctx, stop = c.startReuseHeartbeat(ctx, task, fp, br.LeaseOwner)
		defer stop()
	}
	for attempt := 1; attempt <= 3; attempt++ {
		if cause := context.Cause(ctx); cause != nil {
			return "", cause
		}
		if attempt > 1 {
			select {
			case <-ctx.Done():
				return "", context.Cause(ctx)
			case <-time.After(2 * time.Second):
			}
		}
		call := CallContextFrom(ctx)
		call.Attempt = attempt
		call.AttemptID = uuid.NewString()
		attempts = attempt
		attemptCtx := WithCallContext(ctx, call)
		switch c.cfg.Provider {
		case "claude":
			response, err = c.claudeChat(attemptCtx, msgs)
		case "openai", "gemini":
			response, err = c.openaiChat(attemptCtx, msgs)
		case "ollama":
			response, err = c.ollamaChat(attemptCtx, msgs)
		default:
			return "", fmt.Errorf("unknown LLM provider %q", c.cfg.Provider)
		}
		if cause := context.Cause(ctx); cause != nil {
			return "", cause
		}
		if err == nil {
			if validate != nil {
				response, err = validate(response)
				if err != nil {
					return "", err
				}
			}
			if cause := context.Cause(ctx); cause != nil {
				return "", cause
			}
			if br.LeaseAcquired {
				if err := c.reuse.Store.Complete(ctx, c.userID, task, fp, br.LeaseOwner, response); err != nil {
					return "", err
				}
			}
			completed = true
			return response, nil
		}
		if errors.Is(err, ErrBillingPersistFailed) {
			return "", err
		}
		var nre *nonRetryableError
		if errors.As(err, &nre) {
			return "", nre.Unwrap()
		}
	}
	c.recordTerminalFailure(ctx, classifyChatError(err))
	return "", err
}

func classifyChatError(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, ErrBillingPersistFailed) {
		return "billing_persist_failed"
	}
	return "provider_error"
}

func (c *Client) recordTerminalFailure(ctx context.Context, errCode string) {
	if errCode == "" || c.billing.Ledger == nil {
		return
	}
	call := CallContextFrom(ctx)
	if call.OperationID == "" {
		return
	}
	bu := billingUsage{
		TokenUsage:  pricing.TokenUsage{},
		ActualModel: c.cfg.Model,
	}
	_ = c.recordUsage(ctx, bu, 0, false, errCode, true)
}

// logLLMResult emits a stable llm_request_result lifecycle event for all call paths.
// bu may be nil on failure (token fields are omitted). Call via deferred closure so
// retErr and buPtr are captured by reference and reflect the final return values.
func (c *Client) logLLMResult(ctx context.Context, start time.Time, err error, bu *billingUsage) {
	cc := CallContextFrom(ctx)
	ev := log.Info()
	if err != nil {
		ev = log.Error()
	}
	e := ev.
		Str("event", "llm_request_result").
		Str("schema_version", "1").
		Bool("success", err == nil).
		Str("provider", c.cfg.Provider).
		Str("requested_model", c.cfg.Model).
		Str("task", cc.Task).
		Str("user_id", cc.UserID).
		Str("automation_run_id", cc.AutomationRunID).
		Str("job_id", cc.JobID).
		Int("attempt", cc.Attempt).
		Str("operation_id", cc.OperationID).
		Int64("duration_ms", time.Since(start).Milliseconds())
	if err != nil {
		e = e.Str("failure_code", classifyLLMError(err))
	}
	if bu != nil {
		e = e.
			Str("actual_model", bu.ActualModel).
			Bool("actual_model_verified", bu.ActualModelVerified).
			Int64("input_tokens", bu.InputTokens).
			Int64("output_tokens", bu.OutputTokens)
	}
	e.Msg("llm result")
}

// classifyLLMError maps a raw LLM call error to a bounded failure_code value.
func classifyLLMError(err error) string {
	if errors.Is(err, context.Canceled) {
		return "cancelled"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "429") || strings.Contains(msg, "rate limit") {
		return "rate_limited"
	}
	if strings.Contains(msg, "401") || strings.Contains(msg, "403") {
		return "auth_failed"
	}
	if strings.Contains(msg, "502") || strings.Contains(msg, "503") {
		return "provider_unavailable"
	}
	return "provider_error"
}

// ── Claude (Anthropic Messages API) ───────────────────────────────────────

type claudeRequest struct {
	Model        string              `json:"model"`
	MaxTokens    int                 `json:"max_tokens"`
	System       any                 `json:"system,omitempty"`
	Messages     []claudeMessage     `json:"messages"`
	OutputConfig *claudeOutputConfig `json:"output_config,omitempty"`
}

type claudeOutputConfig struct {
	Effort string `json:"effort,omitempty"`
}

type claudeMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

type claudeTextBlock struct {
	Type         string              `json:"type"`
	Text         string              `json:"text"`
	CacheControl *claudeCacheControl `json:"cache_control,omitempty"`
}

type claudeCacheControl struct {
	Type string `json:"type"`
}

func claudeContentPayload(text string, cacheEphemeral bool) any {
	if text == "" {
		return ""
	}
	if !cacheEphemeral {
		return text
	}
	return []claudeTextBlock{{
		Type:         "text",
		Text:         text,
		CacheControl: &claudeCacheControl{Type: "ephemeral"},
	}}
}

type claudeUsage struct {
	InputTokens              int `json:"input_tokens"`
	OutputTokens             int `json:"output_tokens"`
	CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
	CacheReadInputTokens     int `json:"cache_read_input_tokens"`
	CacheCreation            *struct {
		Ephemeral5mInputTokens int `json:"ephemeral_5m_input_tokens"`
		Ephemeral1hInputTokens int `json:"ephemeral_1h_input_tokens"`
	} `json:"cache_creation,omitempty"`
}

type claudeResponse struct {
	Model   string `json:"model"`
	Content []struct {
		Text string `json:"text"`
	} `json:"content"`
	Usage claudeUsage `json:"usage"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

func claudeBillingUsage(reqModel string, cr claudeResponse) billingUsage {
	actual := cr.Model
	verified := actual != ""
	if actual == "" {
		actual = reqModel
	}
	cw5, cw1 := 0, 0
	if cr.Usage.CacheCreation != nil {
		cw5 = cr.Usage.CacheCreation.Ephemeral5mInputTokens
		cw1 = cr.Usage.CacheCreation.Ephemeral1hInputTokens
	}
	if cw5 == 0 && cw1 == 0 && cr.Usage.CacheCreationInputTokens > 0 {
		cw5 = cr.Usage.CacheCreationInputTokens
	}
	return billingUsage{
		TokenUsage: pricing.TokenUsage{
			InputTokens:        int64(cr.Usage.InputTokens),
			OutputTokens:       int64(cr.Usage.OutputTokens),
			CacheWrite5mTokens: int64(cw5),
			CacheWrite1hTokens: int64(cw1),
			CacheReadTokens:    int64(cr.Usage.CacheReadInputTokens),
		},
		ActualModel:         actual,
		ActualModelVerified: verified,
	}
}

type openaiUsage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
}

func (c *Client) claudeChat(ctx context.Context, msgs []Message) (_ string, retErr error) {
	start := time.Now()
	var buPtr *billingUsage
	defer func() { c.logLLMResult(ctx, start, retErr, buPtr) }()

	var system any
	var turns []claudeMessage
	for _, m := range msgs {
		if m.Role == "system" {
			system = claudeContentPayload(m.Content, m.CacheEphemeral)
			continue
		}
		turns = append(turns, claudeMessage{
			Role:    m.Role,
			Content: claudeContentPayload(m.Content, m.CacheEphemeral),
		})
	}

	maxTokens := c.cfg.MaxTokens
	if maxTokens <= 0 {
		maxTokens = 8192 // safe default for all current Claude models
	}
	body := claudeRequest{
		Model:     c.cfg.Model,
		MaxTokens: maxTokens,
		System:    system,
		Messages:  turns,
	}
	if c.taskRuntime.Effort != "" {
		body.OutputConfig = &claudeOutputConfig{Effort: c.taskRuntime.Effort}
	}

	baseURL := "https://api.anthropic.com"
	if c.cfg.UseProxy && c.cfg.ProxyURL != "" {
		baseURL = strings.TrimRight(c.cfg.ProxyURL, "/")
	}

	resp, err := c.post(ctx, baseURL+"/v1/messages", map[string]string{
		"x-api-key":         c.apiKey,
		"anthropic-version": "2023-06-01",
		"content-type":      contentTypeJSON,
	}, body)
	if err != nil {
		return "", err
	}
	var cr claudeResponse
	if err := json.Unmarshal(resp, &cr); err != nil {
		return "", fmt.Errorf("claude decode: %w", err)
	}
	if cr.Error != nil {
		return "", fmt.Errorf("claude error: %s", cr.Error.Message)
	}
	if len(cr.Content) == 0 {
		return "", fmt.Errorf("claude: empty response")
	}
	bu := claudeBillingUsage(c.cfg.Model, cr)
	if err := c.recordUsage(ctx, bu, time.Since(start).Milliseconds(), true, "", true); err != nil {
		return "", billingPersistErr(err)
	}
	buPtr = &bu
	return cr.Content[0].Text, nil
}

// ChatWithImage sends a single user message containing a PNG image and a text
// prompt to Claude and returns the assistant reply. Only supported for the
// Claude provider; all others return an error.
func (c *Client) ChatWithImage(ctx context.Context, imageBytes []byte, prompt string) (_ string, retErr error) {
	return c.chatWithImage(ctx, imageBytes, "", prompt)
}

// ChatWithImageSystem keeps trusted instructions separate from untrusted image
// and prompt data, preserving the configured provider and billing behavior.
func (c *Client) ChatWithImageSystem(ctx context.Context, imageBytes []byte, system, prompt string) (string, error) {
	return c.chatWithImage(ctx, imageBytes, system, prompt)
}

func (c *Client) chatWithImage(ctx context.Context, imageBytes []byte, system, prompt string) (_ string, retErr error) {
	start := time.Now()
	var buPtr *billingUsage
	defer func() { c.logLLMResult(ctx, start, retErr, buPtr) }()

	if c.taskRuntime.TimeoutSec > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(c.taskRuntime.TimeoutSec)*time.Second)
		defer cancel()
	}
	if c.cfg.Provider != "claude" {
		return "", fmt.Errorf("ChatWithImage: unsupported provider %q (claude only)", c.cfg.Provider)
	}
	if requestBudgetFrom(ctx) != nil {
		var err error
		ctx, err = withRequestImageBound(ctx, imageBytes)
		if err != nil {
			return "", err
		}
	}
	maxOut := c.cfg.MaxTokens
	if maxOut <= 0 {
		maxOut = 8192
	}
	if err := c.checkVisionCostCeiling(imageBytes, len(system)+len(prompt), maxOut); err != nil {
		return "", err
	}
	if err := c.checkQuota(ctx, len(imageBytes)+len(system)+len(prompt), c.cfg.MaxTokens); err != nil {
		return "", err
	}
	ctx = c.prepareCallContext(ctx)
	call := CallContextFrom(ctx)
	call.Attempt = 1
	call.AttemptID = uuid.NewString()
	ctx = WithCallContext(ctx, call)

	type imageSource struct {
		Type      string `json:"type"`
		MediaType string `json:"media_type"`
		Data      string `json:"data"`
	}
	type contentBlock struct {
		Type   string       `json:"type"`
		Source *imageSource `json:"source,omitempty"`
		Text   string       `json:"text,omitempty"`
	}
	type visionMessage struct {
		Role    string         `json:"role"`
		Content []contentBlock `json:"content"`
	}
	type visionRequest struct {
		Model        string              `json:"model"`
		MaxTokens    int                 `json:"max_tokens"`
		System       string              `json:"system,omitempty"`
		Messages     []visionMessage     `json:"messages"`
		OutputConfig *claudeOutputConfig `json:"output_config,omitempty"`
	}

	maxTokens := c.cfg.MaxTokens
	if maxTokens <= 0 {
		maxTokens = 8192
	}
	body := visionRequest{
		Model:     c.cfg.Model,
		MaxTokens: maxTokens,
		System:    system,
		Messages: []visionMessage{{
			Role: "user",
			Content: []contentBlock{
				{Type: "image", Source: &imageSource{
					Type:      "base64",
					MediaType: "image/png",
					Data:      base64.StdEncoding.EncodeToString(imageBytes),
				}},
				{Type: "text", Text: prompt},
			},
		}},
	}
	if c.taskRuntime.Effort != "" {
		body.OutputConfig = &claudeOutputConfig{Effort: c.taskRuntime.Effort}
	}

	baseURL := "https://api.anthropic.com"
	if c.cfg.UseProxy && c.cfg.ProxyURL != "" {
		baseURL = strings.TrimRight(c.cfg.ProxyURL, "/")
	}

	resp, err := c.post(ctx, baseURL+"/v1/messages", map[string]string{
		"x-api-key":         c.apiKey,
		"anthropic-version": "2023-06-01",
		"content-type":      contentTypeJSON,
	}, body)
	if err != nil {
		return "", err
	}
	var cr claudeResponse
	if err := json.Unmarshal(resp, &cr); err != nil {
		return "", fmt.Errorf("claude vision decode: %w", err)
	}
	if cr.Error != nil {
		return "", fmt.Errorf("claude vision error: %s", cr.Error.Message)
	}
	if len(cr.Content) == 0 {
		return "", fmt.Errorf("claude vision: empty response")
	}
	bu := claudeBillingUsage(c.cfg.Model, cr)
	if err := c.recordUsage(ctx, bu, time.Since(start).Milliseconds(), true, "", true); err != nil {
		return "", billingPersistErr(err)
	}
	buPtr = &bu
	return cr.Content[0].Text, nil
}

// ── OpenAI-compatible (OpenAI / Gemini via proxy) ─────────────────────────

type openaiRequest struct {
	Model     string          `json:"model"`
	Messages  []openaiMessage `json:"messages"`
	MaxTokens int             `json:"max_tokens,omitempty"`
}

type openaiMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type openaiResponse struct {
	Model   string `json:"model"`
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
	Usage openaiUsage `json:"usage"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

func (c *Client) openaiChat(ctx context.Context, msgs []Message) (_ string, retErr error) {
	start := time.Now()
	var buPtr *billingUsage
	defer func() { c.logLLMResult(ctx, start, retErr, buPtr) }()

	turns := make([]openaiMessage, 0, len(msgs))
	for _, m := range msgs {
		if m.Content == "" {
			continue
		}
		turns = append(turns, openaiMessage{Role: m.Role, Content: m.Content})
	}

	body := openaiRequest{Model: c.cfg.Model, Messages: turns, MaxTokens: c.cfg.MaxTokens}

	baseURL := "https://api.openai.com"
	if c.cfg.UseProxy && c.cfg.ProxyURL != "" {
		baseURL = strings.TrimRight(c.cfg.ProxyURL, "/")
	}

	resp, err := c.post(ctx, baseURL+"/v1/chat/completions", map[string]string{
		"Authorization": "Bearer " + c.apiKey,
		"Content-Type":  contentTypeJSON,
	}, body)
	if err != nil {
		return "", err
	}
	var or openaiResponse
	if err := json.Unmarshal(resp, &or); err != nil {
		return "", fmt.Errorf("openai decode: %w", err)
	}
	if or.Error != nil {
		return "", fmt.Errorf("openai error: %s", or.Error.Message)
	}
	if len(or.Choices) == 0 {
		return "", fmt.Errorf("openai: empty response")
	}
	actual := or.Model
	verified := actual != ""
	if actual == "" {
		actual = c.cfg.Model
	}
	bu := billingUsage{
		TokenUsage: pricing.TokenUsage{
			InputTokens:  int64(or.Usage.PromptTokens),
			OutputTokens: int64(or.Usage.CompletionTokens),
		},
		ActualModel:         actual,
		ActualModelVerified: verified,
	}
	if err := c.recordUsage(ctx, bu, time.Since(start).Milliseconds(), true, "", true); err != nil {
		return "", billingPersistErr(err)
	}
	buPtr = &bu
	return or.Choices[0].Message.Content, nil
}

// ── Ollama (local) ────────────────────────────────────────────────────────

type ollamaRequest struct {
	Model    string          `json:"model"`
	Messages []openaiMessage `json:"messages"`
	Stream   bool            `json:"stream"`
	Options  map[string]int  `json:"options,omitempty"`
}

type ollamaResponse struct {
	Message struct {
		Content string `json:"content"`
	} `json:"message"`
	PromptEvalCount int    `json:"prompt_eval_count"`
	EvalCount       int    `json:"eval_count"`
	Error           string `json:"error,omitempty"`
}

func (c *Client) ollamaChat(ctx context.Context, msgs []Message) (_ string, retErr error) {
	start := time.Now()
	var buPtr *billingUsage
	defer func() { c.logLLMResult(ctx, start, retErr, buPtr) }()

	ctx = c.prepareCallContext(ctx)
	turns := make([]openaiMessage, 0, len(msgs))
	for _, m := range msgs {
		if m.Content == "" {
			continue
		}
		turns = append(turns, openaiMessage{Role: m.Role, Content: m.Content})
	}

	baseURL := "http://localhost:11434"
	if c.cfg.UseProxy && c.cfg.ProxyURL != "" {
		baseURL = strings.TrimRight(c.cfg.ProxyURL, "/")
	}

	body := ollamaRequest{Model: c.cfg.Model, Messages: turns, Stream: false}
	if requestBudgetFrom(ctx) != nil {
		body.Options = map[string]int{"num_predict": c.effectiveOutputLimit()}
	}
	resp, err := c.post(ctx, baseURL+"/api/chat", map[string]string{
		"Content-Type": contentTypeJSON,
	}, body)
	if err != nil {
		return "", err
	}
	var or ollamaResponse
	if err := json.Unmarshal(resp, &or); err != nil {
		return "", fmt.Errorf("ollama decode: %w", err)
	}
	if or.Error != "" {
		return "", fmt.Errorf("ollama error: %s", or.Error)
	}
	bu := billingUsage{
		TokenUsage: pricing.TokenUsage{
			InputTokens:  int64(or.PromptEvalCount),
			OutputTokens: int64(or.EvalCount),
		},
		ActualModel:         c.cfg.Model,
		ActualModelVerified: true,
	}
	if err := c.recordUsage(ctx, bu, time.Since(start).Milliseconds(), true, "", true); err != nil {
		return "", billingPersistErr(err)
	}
	buPtr = &bu
	return or.Message.Content, nil
}

// ── shared HTTP helper ─────────────────────────────────────────────────────

func (c *Client) post(ctx context.Context, url string, headers map[string]string, body any) (_ []byte, retErr error) {
	ctx, setPhase, finish := c.traceHTTP(ctx)
	status := 0
	requestID := ""
	defer func() { finish(status, requestID, retErr) }()
	b, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("marshal request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if budget := requestBudgetFrom(ctx); budget != nil {
		call := CallContextFrom(ctx)
		inputBound := requestInputTokenBound(ctx, len(b))
		maxOut := c.effectiveOutputLimit()
		// Guarded readers enforce the configured policy and customer quota
		// against the same conservative input bound on every real retry.
		if err := c.checkCostCeilingTokens(inputBound, int64(maxOut)); err != nil {
			return nil, &nonRetryableError{err: err}
		}
		if c.guard != nil && c.userID != "" && c.cfg.Provider != "ollama" {
			if err := c.guard.BeforeLLM(ctx, c.userID, c.cfg.Model, int(inputBound), maxOut); err != nil {
				return nil, &nonRetryableError{err: err}
			}
		}
		if err := budget.BeforeRequest(ctx, RequestObservation{
			Provider: c.cfg.Provider, Model: c.cfg.Model, OperationID: call.OperationID,
			Attempt: call.Attempt, PayloadBytes: len(b), InputTokenUpperBound: inputBound, MaxOutputTokens: maxOut,
		}); err != nil {
			return nil, &nonRetryableError{err: err}
		}
	}
	resp, err := c.httpCli.Do(req)
	if err != nil {
		return nil, fmt.Errorf("llm http: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	status = resp.StatusCode
	requestID = resp.Header.Get("x-request-id")
	if requestID == "" {
		requestID = resp.Header.Get("request-id")
	}
	setPhase("reading_body")
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("llm read body: %w", err)
	}
	if resp.StatusCode >= 400 {
		e := fmt.Errorf("llm http %d: %s", resp.StatusCode, string(data))
		if resp.StatusCode != http.StatusTooManyRequests && resp.StatusCode < 500 {
			return nil, &nonRetryableError{e}
		}
		return nil, e
	}
	return data, nil
}
