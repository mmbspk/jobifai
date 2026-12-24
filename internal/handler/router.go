package handler

import (
	"database/sql"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/rs/zerolog/log"
	"github.com/user/jobifai/internal/auth"
)

// NewRouter constructs and returns the fully-wired chi router.
func NewRouter(svc *Services) *chi.Mux {
	// Auto-wire dynamic email sender so admin config changes take effect
	// immediately. Only skipped when a sender is explicitly provided (e.g. tests).
	if svc.EmailSender == nil && svc.Config != nil && svc.Secrets != nil {
		svc.EmailSender = NewDynamicEmailSender(svc.Config, svc.Secrets)
	}

	r := chi.NewRouter()

	r.Use(middleware.RequestID)
	r.Use(middleware.RealIP)
	r.Use(middleware.Logger)
	r.Use(middleware.Recoverer)
	r.Use(middleware.CleanPath)

	authH := NewAuthHandlers(svc)
	botH := NewBotHandlers(svc)
	jobs := NewJobHandlers(svc)
	resume := NewResumeHandlers(svc)
	documentsH := NewDocumentHandlers(svc)
	settings := NewSettingsHandlers(svc)
	settingsAI := NewSettingsAIHandlers(svc)
	ws := NewWSHandlers(svc)
	users := NewUserHandlers(svc, svc.Users, svc.TokenManager, svc.DB)
	usage := NewUsageHandlers(svc)
	answers := NewApplicationAnswerHandlers(svc)
	inputH := NewApplicationInputHandlers(svc)
	quotaH := NewQuotaHandlers(svc)
	billingH := NewBillingHandlers(svc)
	verifyH := NewVerificationHandlers(svc)
	pwResetH := NewPasswordResetHandlers(svc)
	emailChangeH := NewEmailChangeHandlers(svc)

	// ── Public: user accounts + OAuth ────────────────────────────────────
	r.Post("/api/billing/webhook", billingH.Webhook)
	r.Get("/api/public/plans", billingH.PublicPlans)
	r.Route("/auth", func(r chi.Router) {
		r.Post("/register", users.Register)
		r.Post("/login", users.Login)
		r.Post("/refresh", users.Refresh)
		r.Post("/logout", users.Logout)
		r.Get("/verify-email", verifyH.VerifyEmail)
		r.Post("/resend-verification", verifyH.ResendVerification)
		r.Post("/forgot-password", pwResetH.ForgotPassword)
		r.Post("/reset-password", pwResetH.ResetPassword)
		r.Get("/verify-email-change", emailChangeH.VerifyEmailChange)
		if svc.Google != nil {
			r.Get("/google", svc.Google.Redirect)
			r.Get("/google/callback", svc.Google.Callback)
		}
	})

	// ── WebSocket (public, auth is handled inside the handler) ──────────
	r.Get("/ws/logs", ws.Logs)

	// ── noVNC: websockify proxy (JWT validated inside) + static files ────
	vncH := NewVNCHandlers(svc)
	r.Get("/novnc/websockify", vncH.Websockify)
	vncEnabled := false
	if fi, err := os.Stat("/usr/share/novnc"); err == nil && fi.IsDir() {
		vncEnabled = true
		noVNCFS := http.StripPrefix("/novnc/", http.FileServer(http.Dir("/usr/share/novnc")))
		r.Get("/novnc/*", func(w http.ResponseWriter, r *http.Request) {
			noVNCFS.ServeHTTP(w, r)
		})
	}

	// ── System info (public) ─────────────────────────────────────────────
	r.Get("/api/system/info", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]bool{"vnc_enabled": vncEnabled})
	})

	// ── OpenAPI spec (public) ────────────────────────────────────────────
	r.Get("/api/openapi.yaml", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/yaml")
		http.ServeFile(w, r, "api/openapi.yaml")
	})

	// ── All /api/* routes require a valid JWT ────────────────────────────
	r.Group(func(r chi.Router) {
		if svc.TokenManager != nil {
			r.Use(auth.RequireAuthAndExistence(svc.TokenManager, svc.DB))
		}

		// ── Me ───────────────────────────────────────────────────────────
		r.Get("/api/me", users.Me)
		r.Put("/api/me", users.UpdateMe)
		r.Put("/api/me/password", users.ChangePassword)
		r.Post("/api/me/email", emailChangeH.RequestEmailChange)
		r.Delete("/api/me", emailChangeH.DeleteAccount)

		r.Get("/api/quota/status", quotaH.Status)
		r.Post("/api/billing/checkout", billingH.Checkout)
		r.Post("/api/billing/topup", billingH.TopUp)
		r.Post("/api/billing/portal", billingH.Portal)

		// ── Customer usage summary (any authenticated user) ──────────────
		r.Get("/api/usage/summary", usage.Summary)

		// ── Platform auth (browser + session) ───────────────────────────
		r.Route("/api/auth", func(r chi.Router) {
			r.Post("/launch-browser", authH.LaunchBrowser)
			r.Post("/save-session", authH.SaveSession)
			r.Get("/{platform}/browser-pending", authH.BrowserPending)
			r.Get("/{platform}/status", authH.PlatformStatus)
			r.Delete("/{platform}/session", authH.DeleteSession)
		})

		// ── Bot ──────────────────────────────────────────────────────────
		r.Route("/api/bot", func(r chi.Router) {
			r.Post("/start", botH.Start)
			r.Post("/dry-run/start", botH.requireDryRun(botH.Start))
			r.Post("/dry-run/apply-tasks", botH.requireDryRun(botH.StartApplyTask))
			r.Post("/stop", botH.Stop)
			r.Post("/pause", botH.Pause)
			r.Post("/resume", botH.Resume)
			r.Get("/status", botH.Status)
			r.Get("/run-logs", botH.RunLogs)
			r.Get("/review/pending", botH.ReviewListPending)
			r.Get("/review/{job_id}/documents", botH.ReviewGetDocuments)
			r.Put("/review/{job_id}/documents", botH.ReviewPutDocuments)
			r.Put("/review/{job_id}/target-role", botH.ReviewTargetRoleSet)
			r.Post("/review/{job_id}/prepare", botH.ReviewPrepareDocuments)
			r.Post("/review/{job_id}/approve", botH.ReviewApprove)
			r.Post("/review/{job_id}/reject", botH.ReviewReject)
			r.Post("/apply-url", botH.ApplyURL)
			r.Post("/apply-tasks", botH.StartApplyTask)
			r.Get("/apply-tasks/current", botH.CurrentApplyTask)
			r.Get("/apply-tasks/{task_id}", botH.GetApplyTask)
			r.Post("/apply-tasks/{task_id}/cancel", botH.CancelApplyTask)
		})

		// ── Jobs ─────────────────────────────────────────────────────────
		r.Route("/api/jobs", func(r chi.Router) {
			r.Get("/applied", jobs.Applied)
			r.Delete("/applied/{job_id}", jobs.DeleteApplied)
			r.Get("/skipped", jobs.Skipped)
			r.Delete("/skipped/{job_id}", jobs.DeleteSkipped)
			r.Get("/cannot-apply", jobs.CannotApply)
			r.Post("/cannot-apply/retry-all", jobs.RetryAllCannotApply)
			r.Post("/cannot-apply/{job_id}/requeue", jobs.RequeueCannotApply)
			r.Post("/cannot-apply/{job_id}/retry", jobs.RetryCannotApply)
			r.Post("/cannot-apply/{job_id}/mark-applied", jobs.MarkAppliedFromCannotApply)
			r.Get("/top-matches", jobs.TopMatches)
			r.Delete("/pending-review/{job_id}", jobs.DeletePendingReview)
			r.Post("/pending-review/{job_id}/mark-applied", jobs.MarkApplied)
			r.Post("/pending-review/{job_id}/blacklist", jobs.BlacklistCompany)
			r.Get("/stats", jobs.Stats)
			r.Get("/{job_id}", jobs.GetJob)
		})

		// ── Questions holding applications (AI Apply and Automation Bot) ─
		r.Route("/api/application-input", func(r chi.Router) {
			r.Get("/summary", inputH.Summary)
			r.Get("/requests", inputH.List)
			r.Post("/requests/{id}/answer", inputH.Answer)
			r.Post("/requests/{id}/later", inputH.Later)
			r.Post("/requests/{id}/skip", inputH.Skip)
			r.Post("/requests/{id}/retry", inputH.Retry)
		})

		// ── Versioned documents (defaults foundation; bot unchanged in PR1) ─
		r.Route("/api/documents", func(r chi.Router) {
			r.Get("/", documentsH.List)
			r.Get("/versions/{version_id}", documentsH.GetVersion)
			r.Post("/resume/from-profile", documentsH.CreateResumeFromProfile)
			r.Post("/resume/ai-improve", documentsH.AIImproveResume)
			r.Post("/cover-letter", documentsH.SaveCoverLetter)
			r.Post("/cover-letter/ai-generate", documentsH.AIGenerateCoverLetter)
			r.Post("/originals", documentsH.UploadOriginal)
			r.Put("/defaults", documentsH.SetDefault)
			r.Put("/preferred-style", documentsH.SetPreferredStyle)
			r.Delete("/{document_id}", documentsH.Delete)
			r.Get("/{document_id}", documentsH.GetDocument)
			r.Post("/{document_id}/resume-versions", documentsH.AppendResumeVersion)
			r.Post("/{document_id}/cover-versions", documentsH.AppendCoverVersion)
			r.Get("/versions/{version_id}/pdf", documentsH.DownloadPDF)
			r.Get("/versions/{version_id}/pdf/verify", documentsH.VerifyPDF)
			r.Get("/versions/{version_id}/readiness", documentsH.Readiness)
			r.Get("/versions/{version_id}/docx", documentsH.DownloadDOCX)
			r.Get("/versions/{version_id}/original", documentsH.DownloadOriginal)
		})

		// ── Resume generation ─────────────────────────────────────────
		r.Route("/api/resume", func(r chi.Router) {
			r.Post("/generate", resume.Generate)
			r.Post("/generate-tailored", resume.GenerateTailored)
			r.Post("/generate-role", resume.GenerateRole)
			r.Get("/role-generation-estimate", resume.RoleGenerationEstimate)
			r.Post("/generate-cover-letter", resume.GenerateCoverLetter)
			r.Post("/evaluate", resume.EvaluateJob)
			r.Post("/check-halal", resume.CheckHalal)
			r.Post("/answer-questions", resume.AnswerQuestions)
			r.Post("/suggest-salary", resume.SuggestSalary)
		})

		// ── Settings ─────────────────────────────────────────────────
		r.Route("/api/settings", func(r chi.Router) {
			r.Get("/application-answers", answers.Get)
			r.Get("/application-answers/training", answers.Training(false))
			r.Post("/application-answers/training", answers.Training(false))
			r.Patch("/application-answers", answers.Patch)
			r.Get("/application-answers/reviews", answers.List)
			r.Post("/application-answers/reviews/read", answers.Read)
			r.Get("/application-answers/reviews/{id}", answers.Detail)
			r.Post("/application-answers/reviews/{id}/confirm", answers.Confirm)
			r.Post("/application-answers/reviews/{id}/meaning", answers.AdoptMeaning)
			r.Post("/application-answers/reviews/{id}/dismiss", answers.Dismiss)
			r.Patch("/application-answers/confirmed/{id}", answers.UpdateMeaning)
			r.Get("/application-input", inputH.SettingsGet)
			r.Put("/application-input", inputH.SettingsSet)
			r.Get("/resume", settings.ResumeGet)
			r.Get("/resume/review", settings.ResumeReview)
			r.Put("/resume/review/{prompt_id}", settings.ResumeReviewRespond)
			r.Delete("/resume/review/{prompt_id}", settings.ResumeReviewWithdraw)
			r.Get("/form-mappings", settings.FormMappings)
			r.Post("/form-mappings/{id}/confirm", settings.ConfirmFormMapping)
			r.Delete("/form-mappings/{id}", settings.InvalidateFormMapping)
			r.Post("/resume", settings.ResumeSet)
			r.Post("/resume/upload", settings.ResumeUpload)
			r.Post("/resume/linkedin", settings.LinkedInImport)
			r.Get("/resume/download", settings.ResumeDownload)
			r.Get("/general", settings.GeneralGet)
			r.Post("/general", settings.GeneralSet)
			r.Get("/preferences", settings.PreferencesGet)
			r.Post("/preferences", settings.PreferencesSet)
			r.Put("/preferences/roles/{role_id}/documents", settings.RoleAttachmentSet)
			r.Post("/preferences/roles/{role_id}/upload", settings.RoleAttachmentUpload)
			r.Get("/secrets", settings.SecretsGet)
			r.Post("/secrets/credentials", settings.SecretsSetCredentials)
			r.Delete("/secrets/credentials", settings.SecretsDeleteCredentials)
			r.Get("/styles", settings.StylesList)
			r.Get("/markets", settings.MarketsList)
			r.Get("/locations/suggest", settings.LocationSuggest)
		})

		// ── Tester-only: personal AI provider ────────────────────────
		r.Group(func(r chi.Router) {
			if svc.Users != nil {
				r.Use(auth.RequireTester(svc.Users))
			}
			r.Post("/api/settings/secrets/api-key", settings.SecretsSetAPIKey)
			r.Delete("/api/settings/secrets/api-key", settings.SecretsDeleteAPIKey)
			r.Get("/api/settings/ai-provider", settingsAI.Get)
			r.Put("/api/settings/ai-provider", settingsAI.Update)
			r.Post("/api/settings/ai-provider/test", settingsAI.Test)
		})

		// ── E2E fixtures (test server only) ───────────────────────────────
		if os.Getenv("JOBIFAI_E2E") == "1" {
			e2eH := NewE2EFixtureHandlers(svc)
			r.Post("/api/e2e/seed-jobs", e2eH.SeedJobs)
			r.Post("/api/e2e/seed-answer-review", e2eH.SeedAnswerReview)
			r.Post("/api/e2e/clear-jobs", e2eH.ClearJobs)
			e2eResH := NewE2EResourceFixtureHandlers(svc)
			r.Post("/api/e2e/resource/run-browser-session", e2eResH.RunBrowserSession)
			r.Post("/api/e2e/resource/evict-document-artifact", e2eResH.EvictDocumentArtifact)
			r.Post("/api/e2e/resource/fail-next-render", e2eResH.FailNextRender)
			r.Post("/api/e2e/resource/record-render-once", e2eResH.RecordRenderOnce)
			r.Post("/api/e2e/resource/materialize-document", e2eResH.MaterializeDocument)
			r.Post("/api/e2e/resource/materialize-application-docs", e2eResH.MaterializeApplicationDocs)
		}

		// ── Admin-only ────────────────────────────────────────────────────
		adminH := NewAdminHandlers(svc)
		adminAIH := NewAdminAIProviderHandlers(svc)
		r.Group(func(r chi.Router) {
			if svc.Users != nil {
				r.Use(auth.RequireAdmin(svc.Users))
			}
			r.Get("/api/admin/system", adminH.SystemGet)
			r.Put("/api/admin/system", adminH.SystemSet)
			r.Patch("/api/admin/system", adminH.SystemPatch)
			r.Get("/api/admin/system/secrets", adminH.SystemSecretsGet)
			r.Post("/api/admin/system/secrets/api-key", adminH.SystemSetAPIKey)
			r.Delete("/api/admin/system/secrets/api-key", adminH.SystemDeleteAPIKey)
			r.Get("/api/admin/users", adminH.UsersList)
			r.Get("/api/admin/users/{user_id}", adminH.UserGet)
			r.Put("/api/admin/users/{user_id}", adminH.UserUpdate)
			r.Delete("/api/admin/users/{user_id}", adminH.UserDelete)
			r.Post("/api/admin/users/prune-e2e", adminH.PruneE2EUsers)
			if os.Getenv("JOBIFAI_E2E") == "1" {
				e2eResAdminH := NewE2EResourceFixtureHandlers(svc)
				r.Post("/api/e2e/resource/setup-metering", e2eResAdminH.SetupMetering)
				r.Post("/api/e2e/resource/reset-metering-config", e2eResAdminH.ResetMeteringConfig)
				r.Post("/api/e2e/resource/set-user-credits", e2eResAdminH.SetUserCredits)
				r.Post("/api/e2e/resource/seed-llm-event", e2eResAdminH.SeedLLMEvent)
			}
			r.Post("/api/admin/users/{user_id}/secrets/api-key", adminH.UserSetAPIKey)
			r.Delete("/api/admin/users/{user_id}/secrets/api-key", adminH.UserDeleteAPIKey)
			r.Get("/api/usage/session", usage.Session)
			r.Get("/api/usage/totals", usage.Totals)
			r.Get("/api/admin/quota/defaults", adminH.QuotaDefaultsGet)
			r.Put("/api/admin/quota/defaults", adminH.QuotaDefaultsSet)
			r.Get("/api/admin/resource-metering/defaults", adminH.ResourceMeteringDefaultsGet)
			r.Put("/api/admin/resource-metering/defaults", adminH.ResourceMeteringDefaultsSet)
			r.Get("/api/admin/retention/defaults", adminH.RetentionDefaultsGet)
			r.Put("/api/admin/retention/defaults", adminH.RetentionDefaultsSet)
			r.Get("/api/admin/retention/audit", adminH.RetentionAuditList)
			r.Get("/api/admin/retention/preview/{user_id}", adminH.RetentionPreviewUser)
			r.Post("/api/admin/retention/run/{user_id}", adminH.RetentionRunUser)
			r.Get("/api/admin/documents/artifact-metrics", adminH.DocumentsArtifactMetrics)
			r.Get("/api/admin/billing/summary", adminH.BillingSummary)
			r.Get("/api/admin/billing/users", adminH.BillingUsers)
			r.Get("/api/admin/billing/webhook-events", adminH.BillingWebhookEvents)
			r.Post("/api/admin/billing/users/{user_id}/reconcile", adminH.BillingReconcileUser)
			r.Get("/api/admin/overview", adminH.Overview)
			r.Get("/api/admin/health", adminH.Health)
			r.Get("/api/admin/llm-usage/events", adminH.LLMUsageEvents)
			r.Get("/api/admin/llm-usage/summary", adminH.LLMUsageSummary)
			r.Get("/api/admin/economics/overview", adminH.EconomicsOverview)
			r.Get("/api/admin/economics/tasks", adminH.EconomicsTasks)
			r.Get("/api/admin/economics/models", adminH.EconomicsModels)
			r.Get("/api/admin/economics/users", adminH.EconomicsUsers)
			r.Get("/api/admin/economics/application/{job_id}", adminH.EconomicsApplication)
			r.Get("/api/admin/answer-metrics", adminH.AnswerMetrics)
			r.Get("/api/admin/answer-training", answers.Training(true))
			r.Post("/api/admin/answer-training", answers.Training(true))
			r.Get("/api/admin/resource-usage/summary", adminH.ResourceUsageSummary)
			r.Get("/api/admin/resource-usage/events", adminH.ResourceUsageEvents)
			r.Get("/api/admin/operations/jobs/summary", adminH.OperationsJobsSummary)
			r.Get("/api/admin/operations/jobs/recent", adminH.OperationsJobsRecent)
			r.Get("/api/admin/operations/scoring/recent", adminH.OperationsScoringRecent)
			r.Get("/api/admin/operational-errors", adminH.OperationalErrors)
			r.Get("/api/admin/quota/summary", adminH.QuotaSummary)
			r.Get("/api/admin/models/catalog", adminH.ModelsCatalog)
			r.Post("/api/admin/models/catalog/refresh", adminH.ModelsCatalogRefresh)
			r.Get("/api/admin/models/policies", adminH.ModelsPolicies)
			r.Get("/api/admin/models/effective", adminH.ModelsEffective)
			r.Get("/api/admin/models/evals", adminH.ModelsEvalsList)
			r.Get("/api/admin/models/evals/{id}", adminH.ModelsEvalGet)
			r.Post("/api/admin/models/evals", adminH.ModelsEvalStart)
			r.Post("/api/admin/models/evals/{id}/cancel", adminH.ModelsEvalCancel)
			r.Get("/api/admin/models/recommendations", adminH.ModelsRecommendations)
			r.Get("/api/admin/models/recommendations/{id}", adminH.ModelsRecommendationGet)
			r.Get("/api/admin/models/policies/detail", adminH.ModelsPoliciesDetail)
			r.Get("/api/admin/models/policies/{task}/rollback-preview", adminH.ModelsRollbackPreview)
			r.Get("/api/admin/models/policy-audit", adminH.ModelsPolicyAudit)
			r.Get("/api/admin/models/evals/{id}/detail", adminH.ModelsEvalDetail)
			r.Post("/api/admin/models/policies/{task}/approve", adminH.ModelsPolicyApprove)
			r.Post("/api/admin/models/policies/{task}/rollback", adminH.ModelsPolicyRollback)
			// Application settings (canonical public URL)
			r.Get("/api/admin/app/settings", adminH.AppSettingsGet)
			r.Put("/api/admin/app/settings", adminH.AppSettingsSet)
			// Email configuration
			r.Get("/api/admin/email/settings", adminH.EmailSettingsGet)
			r.Put("/api/admin/email/settings", adminH.EmailSettingsSet)
			r.Delete("/api/admin/email/settings/smtp-pass", adminH.EmailDeleteSMTPPass)
			r.Post("/api/admin/email/test", adminH.EmailTest)
			// AI provider connection test
			r.Post("/api/admin/ai-provider/test", adminAIH.Test)
			// Apply engine mode switch (epic #127 / story #129)
			applyEngineH := NewAdminApplyEngineHandlers(svc)
			pageH := NewAdminJobPageHandlers(svc)
			r.Get("/api/admin/job-page-reading", pageH.Get)
			r.Put("/api/admin/job-page-reading", pageH.Set)
			r.Get("/api/admin/job-page-reading/recipes", pageH.Recipes)
			r.Post("/api/admin/job-page-reading/recipes/{id}/retire", pageH.Retire)
			r.Get("/api/admin/job-page-reading/audit", pageH.Audit)
			r.Get("/api/admin/job-page-reading/events", pageH.Events)
			r.Post("/api/admin/job-page-reading/canary", pageH.Canary)
			meaningH := NewAdminQuestionMeaningHandlers(svc)
			r.Get("/api/admin/question-meanings", meaningH.List)
			r.Get("/api/admin/question-meanings/events", meaningH.Events)
			r.Get("/api/admin/question-meanings/settings", meaningH.Settings)
			r.Put("/api/admin/question-meanings/settings", meaningH.SetSettings)
			r.Post("/api/admin/question-meanings/{signature}/retire", meaningH.Retire)
			r.Post("/api/admin/question-meanings/{signature}/reset", meaningH.Reset)
			r.Post("/api/admin/question-meanings/{signature}/approve", meaningH.Approve)
			r.Get("/api/admin/apply-engine", applyEngineH.Get)
			r.Put("/api/admin/apply-engine", applyEngineH.Set)
			r.Get("/api/admin/apply-engine/audit", applyEngineH.Audit)
		})
	})

	// ── Document download: accepts ?token= for browser link compatibility ──
	// Must be outside the RequireAuth group since browser navigations can only
	// send the JWT as a query parameter, not as an Authorization header.
	r.Get("/api/jobs/applied/{job_id}/pdf/{kind}", jobs.DownloadAppliedPDF)

	// ── Static file serving for generated PDFs ───────────────────────────
	// Accepts JWT as ?token= (query param) so browser <a> links work without
	// custom headers, or as the standard Authorization: Bearer header.
	// Ownership is verified against the authenticated user's job records to
	// prevent one user from accessing another user's resume/cover-letter PDFs.
	r.Get("/api/files/*", func(w http.ResponseWriter, r *http.Request) {
		var userID string
		if svc.TokenManager != nil {
			tokenStr := r.URL.Query().Get("token")
			if tokenStr == "" {
				tokenStr = strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			}
			claims, err := svc.TokenManager.Verify(tokenStr)
			if err != nil {
				http.Error(w, `{"message":"unauthorized"}`, http.StatusUnauthorized)
				return
			}
			userID = claims.UserID
		}
		p := chi.URLParam(r, "*")
		base, err := filepath.Abs("job_applications")
		if err != nil {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		target, err := filepath.Abs(filepath.Join(base, p))
		if err != nil || !strings.HasPrefix(target, base+string(filepath.Separator)) {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		// Verify the requesting user owns this file — prevents IDOR.
		if svc.DB != nil && userID != "" {
			relPath := filepath.Join("job_applications", filepath.ToSlash(p))
			suffixPattern := "%" + filepath.ToSlash(p)
			var exists int
			if err := svc.DB.QueryRowContext(r.Context(), `
				SELECT 1 FROM (
					SELECT 1 FROM jobs_applied
					WHERE user_id = ? AND (
						resume_path = ? OR cover_letter_path = ?
						OR resume_path LIKE ? OR cover_letter_path LIKE ?
					)
					UNION ALL
					SELECT 1 FROM jobs_pending_review
					WHERE user_id = ? AND (
						resume_path = ? OR cover_letter_path = ?
						OR resume_path LIKE ? OR cover_letter_path LIKE ?
					)
				) LIMIT 1`,
				userID, relPath, relPath, suffixPattern, suffixPattern,
				userID, relPath, relPath, suffixPattern, suffixPattern,
			).Scan(&exists); err != nil && !errors.Is(err, sql.ErrNoRows) {
				log.Warn().Err(err).Str("path", relPath).Str("user_id", userID).Msg("file ownership check: db error")
			}
			if exists == 0 {
				http.Error(w, "not found", http.StatusNotFound)
				return
			}
		}
		if strings.EqualFold(filepath.Ext(target), ".pdf") {
			w.Header().Set("Content-Type", "application/pdf")
			w.Header().Set("Content-Disposition", "inline")
		}
		http.ServeFile(w, r, target)
	})

	// ── SPA static files ──────────────────────────────────────────────
	if h := spaHandler(); h != nil {
		r.Get("/*", h)
	}

	return r
}

func spaHandler() http.HandlerFunc {
	webDist := os.Getenv("WEB_DIST")
	if webDist == "" {
		webDist = "web/dist"
	}
	fi, err := os.Stat(webDist)
	if err != nil || !fi.IsDir() {
		return nil
	}
	fs := http.FileServer(http.Dir(webDist))
	return func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if p != "/" && strings.HasSuffix(p, "/") {
			p = strings.TrimSuffix(p, "/")
		}
		if _, err := os.Stat(filepath.Join(webDist, p)); err == nil {
			fs.ServeHTTP(w, r)
			return
		}
		http.ServeFile(w, r, filepath.Join(webDist, "index.html"))
	}
}
