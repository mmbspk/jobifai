// Package handler contains all HTTP handlers for the jobifai API.
package handler

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/rs/zerolog/log"
	"github.com/user/jobifai/internal/applicationinput"
	"github.com/user/jobifai/internal/auth"
	"github.com/user/jobifai/internal/bot"
	"github.com/user/jobifai/internal/documents"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/jobpage"
	"github.com/user/jobifai/internal/questions"
	"github.com/user/jobifai/internal/quota"
	"github.com/user/jobifai/internal/resume"
	"github.com/user/jobifai/internal/retention"
)

// ResumeExtractor is the interface the upload handler uses to parse resume files.
type ResumeExtractor interface {
	ExtractFromText(ctx context.Context, text string) (*domain.ResumeProfile, error)
}

// ResumeEvidenceExtractor returns validated upload suggestions beside the
// factual profile while using the same metered extraction call.
type ResumeEvidenceExtractor interface {
	ExtractWithEvidence(context.Context, string) (*domain.ResumeProfile, []domain.CVAnswerPrefill, error)
}

// JobEvaluator scores how well a candidate profile matches a job description.
type JobEvaluator interface {
	EvaluateJob(ctx context.Context, profile *domain.ResumeProfile, jobDesc string) (domain.JobScore, error)
}

// Services is the dependency bag threaded into each handler group.
type Services struct {
	// Serializes browser-session changes against direct-apply claims for each user.
	browserWork          sync.Map
	DB                   *sql.DB
	Config               ConfigStore
	Secrets              SecretsStore
	Extractor            ResumeExtractor
	Tailor               ResumeTailor
	Renderer             ResumeRenderer
	BrowserMgr           BrowserManager
	SessionStore         PlatformSessionStore
	Logs                 LogBroadcaster
	Bot                  BotController
	MarketDir            string // directory containing market_*.yaml files
	StylesDir            string // directory containing style_*.css files
	Users                *auth.UserStore
	TokenManager         *auth.TokenManager
	Google               GoogleOAuthHandler
	JobPages             *jobpage.SQLStore
	FetchVerifiedJobPage func(context.Context, string, string) (string, error)
	ReadJobPage          func(context.Context, string, string) (jobpage.Result, error)
	ApplicationAnswers   ApplicationAnswersService
	// ApplicationInput coordinates required answers for waiting applications
	// (AI Apply and the Automation Bot). Nil disables its endpoints.
	ApplicationInput ApplicationInputService
	// QuestionCatalog reviews and retires shared question meanings. Nil
	// disables the admin catalog endpoints.
	QuestionCatalog QuestionCatalogAdmin
	// LLMFactory builds a fresh Extractor+Tailor for the given user from the
	// current stored config/secrets. Called per-request so changes take effect
	// immediately without a server restart.
	LLMFactory func(userID string) (ResumeExtractor, ResumeTailor)
	// EvaluatorFactory builds a fresh JobEvaluator for the given user.
	// Returns nil if no API key is configured.
	EvaluatorFactory func(userID string) JobEvaluator
	// HalalCheckerFactory builds a fresh HalalChecker for the given user.
	// Returns nil if no API key is configured.
	HalalCheckerFactory func(userID string) JobHalalChecker
	// QuestionAnswererFactory builds a fresh QuestionAnswerer for the given user.
	// Returns nil if no API key is configured.
	QuestionAnswererFactory func(userID string) JobQuestionAnswerer
	// SalaryResearcherFactory builds a fresh salary researcher for the given user.
	SalaryResearcherFactory func(userID string) JobSalaryResearcher
	// UsageStore accumulates per-user LLM token usage for the lifetime of the process.
	UsageStore UsageStore
	// Quota enforces cost-based trial and subscription AI limits (nil disables enforcement wiring).
	Quota QuotaService
	// Resource meters non-AI resource consumption (browser automation, PDF rendering) against
	// the same shared credit balance. Nil disables resource metering endpoints.
	Resource ResourceService
	// StartedAt is set when the HTTP server boots (admin overview uptime).
	StartedAt time.Time
	// HTTPClient is used for outbound HTTP requests (e.g. location suggestions).
	// Falls back to http.DefaultClient if nil.
	HTTPClient *http.Client
	// FileToText extracts plain text from a file reader (e.g. PDF, DOCX).
	FileToText func(r io.Reader, filename string) (string, error)
	// FetchJobPage retrieves the text content of a job posting URL.
	FetchJobPage func(ctx context.Context, url string) (string, error)
	// FetchJobLocation returns the posted location of a job URL (best effort, may be empty).
	FetchJobLocation func(ctx context.Context, url string) (string, error)
	// MarketLoader loads market metadata from a YAML file path.
	// Returns the domain.ResumeMarket (Name, YAMLFile, HasCSS) or an error.
	MarketLoader func(path, yamlFile string) (*domain.ResumeMarket, error)
	// MarketPrefixLookup returns the raw prompt prefix for a named market and section.
	// section is "resume", "tailored", or "cover". Returns "" if not found.
	MarketPrefixLookup func(marketDir, name, section string) string
	// MarketCSSFileLookup returns the CSS file path for a named market, or "".
	MarketCSSFileLookup func(marketDir, name string) string
	// Documents manages versioned resumes, cover letters, and PDF artifacts (Epic #40 / #58).
	Documents *documents.Service
	// Retention evicts submitted-application PDFs beyond admin policy (#60).
	Retention *retention.Service
	// BotRunLogs persists and retrieves dashboard-visible log lines across refreshes.
	BotRunLogs BotRunLogger
	// LLMReuseMetrics exposes the LLM content cache-hit counter for the admin metrics endpoint.
	// Optional: when nil, the llm_cache_hits field in the snapshot is always zero.
	LLMReuseMetrics LLMReuseMetricsReader
	// EmailSender delivers transactional emails (verification, etc.).
	// When nil, email delivery is skipped silently (useful in tests / unconfigured).
	EmailSender EmailSender
	// AppBaseURL is the publicly reachable root of the app, used to construct
	// verification links in emails. E.g. "https://jobifai.com.au".
	// Read from APP_BASE_URL at process startup. Falls back to http://localhost:8081
	// when unset and logs a warning — set APP_BASE_URL in production.
	AppBaseURL string
	// LLMConnectionTester validates a provider+key combo by issuing a minimal live request.
	// Returns (provider, model, latencyMS, err). Used by admin AI Provider test and tester
	// personal provider test. Pass domain.SystemUserID for the system provider check.
	LLMConnectionTester func(ctx context.Context, userID string) (provider, model string, latencyMS int64, err error)
}

func (s *Services) lockBrowserWork(userID string) func() {
	v, _ := s.browserWork.LoadOrStore(userID, &sync.Mutex{})
	mu := v.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// GoogleOAuthHandler handles the Google OAuth2 redirect + callback.
type GoogleOAuthHandler interface {
	Redirect(w http.ResponseWriter, r *http.Request)
	Callback(w http.ResponseWriter, r *http.Request)
}

// BotController is the interface bot handlers use to start/stop/query the bot.
type BotController interface {
	Start(ctx context.Context, userID string, platform domain.Platform) error
	Stop(userID string)
	Pause(userID string)
	Resume(userID string)
	Status(userID string) domain.BotStatus
	SubmitNow(userID string, req bot.SubmitRequest)
	SubmitSync(ctx context.Context, userID string, req bot.SubmitRequest) error
	PrepareReviewDocuments(ctx context.Context, userID, jobID, prepID string) error
	// TryBeginPrepare claims in-process exclusivity for a user+job prepare; false means one is already running.
	TryBeginPrepare(userID, jobID, prepID string) bool
	// EndPrepare releases the in-process prepare claim made by TryBeginPrepare.
	EndPrepare(userID, jobID, prepID string)
	ApplyFromURL(ctx context.Context, userID, jobURL, market string, force bool) (bot.ApplyFromURLResult, error)
	// InvalidateSeekBrowser closes the cached persistent Seek browser for a user
	// so the next SubmitNow creates a fresh browser with the latest saved cookies.
	InvalidateSeekBrowser(userID string)
	// InvalidateLinkedInBrowser closes the cached persistent LinkedIn browser.
	InvalidateLinkedInBrowser(userID string)
}

// ResumeTailor rewrites a profile for a job and writes cover letters.
type ResumeTailor interface {
	TailorProfile(ctx context.Context, profile *domain.ResumeProfile, jobDesc string) (*domain.ResumeProfile, error)
	WriteCoverLetter(ctx context.Context, profile *domain.ResumeProfile, jobDesc, tone string) (string, error)
}

// JobHalalChecker evaluates whether a job is permissible under Islamic employment ethics.
type JobHalalChecker interface {
	CheckHalal(ctx context.Context, title, company, description string) (domain.HalalVerdict, error)
}

// JobQuestionAnswerer answers a list of application/interview questions using the candidate's profile.
type JobQuestionAnswerer interface {
	AnswerQuestions(ctx context.Context, profile *domain.ResumeProfile, jobContext string, questions []string) ([]domain.QuestionAnswer, error)
}

// JobSalaryResearcher suggests one appropriate salary range for a job.
type JobSalaryResearcher interface {
	SuggestSalary(ctx context.Context, jobContext, market, instructions string) (domain.SalarySuggestion, error)
}

// ResumeRenderer turns a profile into a PDF byte slice.
type ResumeRenderer interface {
	RenderResume(ctx context.Context, profile *domain.ResumeProfile, styleName, cssOverride string, opts *resume.RenderOptions) ([]byte, error)
	RenderCoverLetter(ctx context.Context, body string, styleName, cssOverride string) ([]byte, error)
}

// ConfigStore is the minimal interface handlers need for settings persistence.
type ConfigStore interface {
	Get(userID, key string, dst any) error
	Set(userID, key string, src any) error
}

// TransactionalConfigStore keeps settings and related records in one commit.
type TransactionalConfigStore interface {
	ConfigStore
	GetTx(context.Context, *sql.Tx, string, string, any) error
	SetTx(context.Context, *sql.Tx, string, string, any) error
}

// ApplicationAnswersService owns facts, source metadata and later review.
type ApplicationAnswersService interface {
	Get(context.Context, string) (domain.ApplicationAnswersView, error)
	Patch(context.Context, string, domain.ApplicationAnswersPatch) (domain.ApplicationAnswersView, error)
	ListReviews(context.Context, string, string, string, int) (domain.ApplicationAnswerReviewPage, error)
	GetReview(context.Context, string, string) (domain.ApplicationAnswerReview, error)
	Confirm(context.Context, string, string, domain.ApplicationAnswerConfirmation) (domain.ApplicationAnswersView, error)
	Dismiss(context.Context, string, string, int64) error
	MarkRead(context.Context, string) error
	SaveProfile(context.Context, string, *domain.ResumeProfile, string) error
	SaveProfileWithImport(context.Context, string, *domain.ResumeProfile, string, string) error
	CaptureImport(context.Context, string, *domain.ResumeProfile, []domain.CVAnswerPrefill, string) (string, error)
}

// ConfirmedAnswersReader is implemented by the answers service; handlers use it
// only to show already-confirmed statements as context.
type ConfirmedAnswersReader interface {
	LoadConfirmedAnswers(context.Context, string) ([]domain.ConfirmedApplicationAnswer, error)
}

// ApplicationInputService asks the candidate for required answers while an
// application waits, and resumes or releases it.
type ApplicationInputService interface {
	Summary(context.Context, string) (domain.ApplicationInputSummary, error)
	List(context.Context, string) ([]domain.ApplicationInputRequest, error)
	Answer(context.Context, string, string, applicationinput.AnswerRequest) (domain.ApplicationInputRequest, error)
	Later(context.Context, string, string, int64) (domain.ApplicationInputRequest, error)
	Skip(context.Context, string, string, int64) (domain.ApplicationInputRequest, error)
	Retry(context.Context, string, string, int64, applicationinput.RetryFunc) (int, error)
	LoadSettings(string) domain.ApplicationInputSettings
	SaveSettings(string, domain.ApplicationInputSettings) (domain.ApplicationInputSettings, error)
	// ReviewConfirmed resumes applications waiting on a review confirmed in Settings.
	ReviewConfirmed(context.Context, string, string)
	// ReleaseUser ends the user's live holds, keeping deferred requests.
	ReleaseUser(string)
}

// SecretsStore is the minimal interface handlers need for secret management.
type SecretsStore interface {
	Set(userID, key, value string) error
	Get(userID, key string) (string, error)
	Has(userID, key string) bool
	Delete(userID, key string) error
}

// BrowserManager manages visible browser windows for manual platform login.
type BrowserManager interface {
	Launch(userID, platform, profilePath string, useProfile bool, force bool) (string, error)
	PendingSession(userID, platform string) (sessionID string, ok bool)
	CaptureCookies(ctx context.Context, userID, sessionID string) ([]byte, error)
	CaptureCookiesWithCommit(ctx context.Context, userID, sessionID string, commit func([]byte) error) ([]byte, error)
}

// PlatformSessionStore persists and retrieves encrypted platform sessions.
type PlatformSessionStore interface {
	Save(userID, platform, loginMethod string, cookies []byte) error
	Status(userID, platform string) (*domain.PlatformSession, error)
	Delete(userID, platform string) error
}

// LogBroadcaster streams structured log lines to connected WebSocket clients.
type LogBroadcaster interface {
	io.Writer
	Register(conn *websocket.Conn, userID string)
	Unregister(conn *websocket.Conn)
}

// QuotaService enforces AI usage limits and exposes status for the UI.
type QuotaService interface {
	Status(ctx context.Context, userID string) (domain.QuotaStatus, error)
	InitTrial(ctx context.Context, userID string) error
	BeforeLLM(ctx context.Context, userID, model string, estInput, estOutput int) error
	RecordLLM(ctx context.Context, userID, model string, input, output int64) error
	BeginSubscriberSession(userID string)
	EndSubscriberSession(userID string)
	LoadDefaults() domain.QuotaDefaults
	EstimateLLMCredits(model string, estInput, estOutput int) int64
	SaveDefaults(d domain.QuotaDefaults) error
	SaveUserOverrides(userID string, o domain.QuotaUserOverrides) error
	UserOverrides(userID string) domain.QuotaUserOverrides
	SetEnforcement(userID string, enabled bool) error
	RowForUser(userID string) (domain.UserQuotaRow, error)
	RowByStripeCustomer(customerID string) (domain.UserQuotaRow, error)
	SetStripeCustomer(userID, customerID string) error
	ApplySubscriptionPeriod(userID, plan, customerID, subID string, start, end int64, allowanceCredits int64) error
	AddTopUpCredits(userID string, credits int64) error
	ApplyStripeSubscription(in quota.StripeSubscriptionUpdate) error
	RepairReconcileAllowance(userID, plan string) error
	GrantTopUpOnce(userID, eventID, checkoutSessionID string, credits int64) error
}

// BotRunLogger persists and retrieves bot run log lines.
type BotRunLogger interface {
	LatestRun(ctx context.Context, userID string) (domain.BotRunLogs, error)
	AllRun(ctx context.Context, userID, afterID string) (domain.BotRunLogs, error)
}

// ResourceService meters non-AI resource consumption against the shared credit balance.
type ResourceService interface {
	LoadDefaults() (domain.ResourceMeteringDefaults, error)
	SaveDefaults(d domain.ResourceMeteringDefaults) error
	EstimateRenderCredits() (int64, error)
	EstimateBrowserIncrementCredits() (int64, error)
	// BeforeRender preflight-checks one document_render unit. Returns nil when
	// metering is disabled. Returns quota.ErrExceeded on exhaustion.
	BeforeRender(ctx context.Context, userID string) error
	// RecordRender atomically commits one document_render billing event.
	// idempotencyKey must be "document-render:<versionID_or_operationID>".
	RecordRender(ctx context.Context, userID, idempotencyKey string) error
	// DefaultsPersisted returns true when an admin has explicitly saved resource-metering
	// configuration (i.e. the key exists in the config store).
	DefaultsPersisted() (bool, error)
	// Readiness computes the structured readiness verdict for health reporting.
	Readiness() (domain.ResourceMeteringReadiness, error)
}

// UsageStore provides per-user LLM token usage snapshots.
type UsageStore interface {
	Session(userID string) domain.SessionUsage
}

// LLMReuseMetricsReader exposes the LLM content cache-hit counter that is
// tracked inside llmreuse.Store.
type LLMReuseMetricsReader interface {
	LLMCacheHitCount() int64
}

// EmailSender is the interface handlers use to deliver transactional emails.
// The concrete implementation is internal/email.Sender — defined here as an
// interface so handlers never import the email package directly.
type EmailSender interface {
	SendVerification(ctx context.Context, toEmail, toName, verifyURL string) error
	SendVerificationReminder(ctx context.Context, toEmail, toName, verifyURL string) error
	SendPasswordReset(ctx context.Context, toEmail, toName, resetURL string) error
	SendEmailChangeVerification(ctx context.Context, toEmail, toName, verifyURL string) error
	SendEmailChangeOldNotification(ctx context.Context, toEmail, toName, newEmail string) error
	SendEmailChangeNewConfirmation(ctx context.Context, toEmail, toName string) error
	SendTestEmail(ctx context.Context, toEmail string) error
}

// ─── helpers ───────────────────────────────────────────────────────────────

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Error().Err(err).Msg("writeJSON encode failed")
	}
}

func okMsg(w http.ResponseWriter, msg string) {
	writeJSON(w, http.StatusOK, map[string]string{"message": msg})
}

func notFound(w http.ResponseWriter, msg string) {
	writeJSON(w, http.StatusNotFound, map[string]string{"message": msg})
}

func conflict(w http.ResponseWriter, msg string) {
	writeJSON(w, http.StatusConflict, map[string]string{"message": msg})
}

func unprocessable(w http.ResponseWriter, msg string) {
	writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"message": msg})
}

// tokenAuth authenticates a request by checking ?token= first, then the
// Authorization: Bearer header.  Returns the userID and true on success, or
// writes a 401 and returns "" and false.  Used by endpoints that must also
// be reachable as browser <a href="…?token=…"> download links.
func tokenAuth(w http.ResponseWriter, r *http.Request, tm *auth.TokenManager) (string, bool) {
	if tm == nil {
		return "anonymous", true
	}
	tok := r.URL.Query().Get("token")
	if tok == "" {
		tok = strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	}
	claims, err := tm.Verify(tok)
	if err != nil {
		http.Error(w, `{"message":"unauthorized"}`, http.StatusUnauthorized)
		return "", false
	}
	return claims.UserID, true
}

// wsOptions returns WebSocket accept options that validate the Origin header
// against the request host. Set WS_ALLOWED_ORIGINS (comma-separated) to
// override when the app runs behind a reverse proxy.
func wsOptions(r *http.Request) *websocket.AcceptOptions {
	if env := os.Getenv("WS_ALLOWED_ORIGINS"); env != "" {
		return &websocket.AcceptOptions{OriginPatterns: strings.Split(env, ",")}
	}
	return &websocket.AcceptOptions{OriginPatterns: []string{r.Host}}
}

// nullableString returns nil when s is empty, otherwise returns &s.
// Used to render optional string fields as JSON null rather than "".
func nullableString(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func parseTime(s string) (time.Time, error) {
	if s == "" {
		return time.Time{}, fmt.Errorf("empty timestamp")
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	// SQLite datetime('now') and DEFAULT columns use space-separated local time.
	if t, err := time.ParseInLocation("2006-01-02 15:04:05", s, time.Local); err == nil {
		return t, nil
	}
	return time.Time{}, fmt.Errorf("unrecognized timestamp %q", s)
}

// QuestionCatalogAdmin lists, approves, retires and resets shared question meanings.
// Entries hold question wording and interpretation only, never answers.
type QuestionCatalogAdmin interface {
	List(ctx context.Context, state string, limit int) ([]questions.Entry, error)
	Events(ctx context.Context, limit int) ([]questions.Event, error)
	Retire(ctx context.Context, signature, actor, reason string) error
	Reset(ctx context.Context, signature, actor string) error
	Approve(ctx context.Context, signature, actor string) error
}
