package handler

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/rs/zerolog/log"
	"github.com/user/jobifai/internal/applicationinput"
	"github.com/user/jobifai/internal/auth"
	"github.com/user/jobifai/internal/bot"
	"github.com/user/jobifai/internal/config"
	appdb "github.com/user/jobifai/internal/db"
	"github.com/user/jobifai/internal/documents"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/quota"
)

// BotHandlers groups bot lifecycle and review-gate handlers.
type BotHandlers struct {
	svc          *Services
	applyMu      sync.Mutex
	applyCancels map[string]context.CancelFunc
}

func NewBotHandlers(svc *Services) *BotHandlers {
	h := &BotHandlers{svc: svc, applyCancels: make(map[string]context.CancelFunc)}
	// Never replay an application whose server stopped before recording its result.
	if svc.DB != nil {
		_, err := svc.DB.Exec("UPDATE apply_url_tasks SET state='interrupted', error=?, finished_at=? WHERE state='running'",
			"The server restarted during AI Apply. Check the job site's application status before retrying.", time.Now().UTC().Format(time.RFC3339Nano))
		if err != nil {
			log.Error().Err(err).Msg("AI Apply recovery failed")
		}
	}
	return h
}

const msgBotNotInit = "bot not initialised"

// POST /api/bot/start
func (h *BotHandlers) Start(w http.ResponseWriter, r *http.Request) {
	if h.svc.Bot == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"message": msgBotNotInit})
		return
	}
	userID := auth.UserIDFromCtx(r.Context())
	var req struct {
		Platform domain.Platform `json:"platform"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Platform == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "platform is required"})
		return
	}
	if h.svc.Quota != nil {
		st, err := h.svc.Quota.Status(r.Context(), userID)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"message": err.Error()})
			return
		}
		if st.Blocked {
			writeJSON(w, http.StatusPaymentRequired, map[string]string{
				"code":    st.BlockCode,
				"message": "AI usage limit reached. Subscribe to continue",
			})
			return
		}
	}
	if err := h.svc.Bot.Start(r.Context(), userID, req.Platform); err != nil {
		conflict(w, err.Error())
		return
	}
	okMsg(w, "bot started")
}

// POST /api/bot/stop
func (h *BotHandlers) Stop(w http.ResponseWriter, r *http.Request) {
	if h.svc.Bot == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"message": msgBotNotInit})
		return
	}
	userID := auth.UserIDFromCtx(r.Context())
	status := h.svc.Bot.Status(userID)
	if status.State != domain.BotStateRunning && status.State != domain.BotStatePaused {
		notFound(w, "bot is not running")
		return
	}
	h.svc.Bot.Stop(userID)
	if h.svc.Quota != nil {
		h.svc.Quota.EndSubscriberSession(userID)
	}
	okMsg(w, "stop signal sent")
}

// POST /api/bot/pause
func (h *BotHandlers) Pause(w http.ResponseWriter, r *http.Request) {
	if h.svc.Bot == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"message": msgBotNotInit})
		return
	}
	userID := auth.UserIDFromCtx(r.Context())
	status := h.svc.Bot.Status(userID)
	if status.State != domain.BotStateRunning {
		notFound(w, "bot is not running")
		return
	}
	h.svc.Bot.Pause(userID)
	okMsg(w, "pause signal sent")
}

// POST /api/bot/resume
func (h *BotHandlers) Resume(w http.ResponseWriter, r *http.Request) {
	if h.svc.Bot == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"message": msgBotNotInit})
		return
	}
	userID := auth.UserIDFromCtx(r.Context())
	status := h.svc.Bot.Status(userID)
	if status.State != domain.BotStatePaused {
		notFound(w, "bot is not paused")
		return
	}
	h.svc.Bot.Resume(userID)
	okMsg(w, "resume signal sent")
}

// GET /api/bot/status
func (h *BotHandlers) Status(w http.ResponseWriter, r *http.Request) {
	userID := auth.UserIDFromCtx(r.Context())
	if h.svc.Bot == nil {
		s := domain.BotStatus{State: domain.BotStateIdle}
		gs := config.ResolveOperationalSettings(h.svc.Config, userID, false)
		s.DailyLimit = gs.HumanBehavior.DailyApplicationLimit
		writeJSON(w, http.StatusOK, s)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		domain.BotStatus
		DryRun bool `json:"dry_run,omitempty"`
	}{h.svc.Bot.Status(userID), h.dryRun()})
}

func (h *BotHandlers) requireDryRun(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !h.dryRun() {
			conflict(w, "Dry-run server required. Refresh the dashboard.")
			return
		}
		next(w, r)
	}
}
func (h *BotHandlers) dryRun() bool {
	d, ok := h.svc.Bot.(interface{ DryRun() bool })
	return ok && d.DryRun()
}

// GET /api/bot/run-logs
func (h *BotHandlers) RunLogs(w http.ResponseWriter, r *http.Request) {
	if h.svc.BotRunLogs == nil {
		writeJSON(w, http.StatusOK, domain.BotRunLogs{Lines: []domain.BotRunLog{}})
		return
	}
	userID := auth.UserIDFromCtx(r.Context())
	var result domain.BotRunLogs
	var err error
	if r.URL.Query().Get("all") == "true" {
		result, err = h.svc.BotRunLogs.AllRun(r.Context(), userID, r.URL.Query().Get("after_id"))
	} else {
		result, err = h.svc.BotRunLogs.LatestRun(r.Context(), userID)
	}
	if err != nil {
		log.Error().Err(err).Str("user_id", userID).Msg("run-logs: fetch")
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": "failed to fetch run logs"})
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// GET /api/bot/review/pending
func (h *BotHandlers) ReviewListPending(w http.ResponseWriter, r *http.Request) {
	userID := auth.UserIDFromCtx(r.Context())
	rows, err := h.svc.DB.QueryContext(r.Context(),
		`SELECT jobs_pending_review.job_id,company,role,COALESCE(location,''),platform,link,resume_path,cover_letter_path,
		        COALESCE(resume_content_version_id,''),COALESCE(cover_letter_content_version_id,''),COALESCE(document_refs_json,''),
		        suitability_score,easy_apply,COALESCE(halal_verdict,''),created_at,
        COALESCE(prepare_status,''),COALESCE(prepare_started_at,''),COALESCE(prepare_finished_at,''),COALESCE(role_ref.role_id,''),COALESCE(role_ref.role_title,'')
		 FROM jobs_pending_review LEFT JOIN application_target_roles role_ref ON role_ref.user_id = jobs_pending_review.user_id AND role_ref.job_id = jobs_pending_review.job_id WHERE jobs_pending_review.user_id = ? AND easy_apply = 1 AND NOT EXISTS (SELECT 1 FROM jobs_skipped s WHERE s.user_id=jobs_pending_review.user_id AND s.id=jobs_pending_review.job_id) ORDER BY created_at DESC`, userID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": err.Error()})
		return
	}
	defer func() { _ = rows.Close() }()

	var out []domain.PendingReview
	for rows.Next() {
		var p domain.PendingReview
		var createdStr, halalJSON, prepStatus, prepStartedStr, prepFinishedStr string
		if err := rows.Scan(&p.JobID, &p.Company, &p.Role, &p.Location, &p.Platform,
			&p.Link, &p.ResumePath, &p.CoverLetterPath, &p.ResumeContentVersionID, &p.CoverLetterContentVersionID, &p.DocumentRefsJSON,
			&p.SuitabilityScore, &p.EasyApply, &halalJSON, &createdStr,
			&prepStatus, &prepStartedStr, &prepFinishedStr, &p.TargetRoleID, &p.TargetRoleTitle); err != nil {
			log.Error().Err(err).Msg("review pending: scan row")
			continue
		}
		p.ResumePath = documents.JobApplicationRelRef(p.ResumePath)
		p.CoverLetterPath = documents.JobApplicationRelRef(p.CoverLetterPath)
		p.CreatedAt, _ = parseTime(createdStr)
		if halalJSON != "" {
			var hv domain.HalalVerdict
			if json.Unmarshal([]byte(halalJSON), &hv) == nil {
				p.HalalVerdict = &hv
			}
		}
		p.PrepareStatus = parsePrepareStatusCategory(prepStatus)
		if t, err2 := parseTime(prepStartedStr); err2 == nil && !t.IsZero() {
			p.PrepareStartedAt = &t
		}
		if t, err2 := parseTime(prepFinishedStr); err2 == nil && !t.IsZero() {
			p.PrepareFinishedAt = &t
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		log.Error().Err(err).Msg("review pending: row iteration error")
		http.Error(w, msgQueryError, http.StatusInternalServerError)
		return
	}
	if out == nil {
		out = []domain.PendingReview{}
	}
	writeJSON(w, http.StatusOK, out)
}

// POST /api/bot/review/{job_id}/prepare
func (h *BotHandlers) ReviewPrepareDocuments(w http.ResponseWriter, r *http.Request) {
	userID := auth.UserIDFromCtx(r.Context())
	jobID := chi.URLParam(r, "job_id")

	var rawID [4]byte
	_, _ = rand.Read(rawID[:])
	prepID := hex.EncodeToString(rawID[:])

	// In-process exclusivity: reject a second prepare for this user+job while one is still
	// running in THIS process. This closes the window the DB stale-reclaim alone leaves open —
	// a hung-but-alive run would otherwise be run concurrently once 10 minutes elapse.
	if !h.svc.Bot.TryBeginPrepare(userID, jobID, prepID) {
		writeJSON(w, http.StatusConflict, map[string]string{"message": "preparation already in progress"})
		return
	}
	released := false
	release := func() {
		if !released {
			released = true
			h.svc.Bot.EndPrepare(userID, jobID, prepID)
		}
	}

	res, claimErr := h.svc.DB.ExecContext(r.Context(),
		`UPDATE jobs_pending_review
		 SET prepare_status = 'running:' || ?, prepare_started_at = datetime('now'), prepare_finished_at = NULL
		 WHERE job_id = ? AND user_id = ?
		   AND (prepare_status = '' OR prepare_status = 'succeeded' OR prepare_status LIKE 'failed:%'
		        OR (prepare_status LIKE 'running:%' AND datetime(prepare_started_at, '+10 minutes') < datetime('now')))`,
		prepID, jobID, userID)
	if claimErr != nil {
		release()
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": claimErr.Error()})
		return
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		release()
		var exists int
		_ = h.svc.DB.QueryRowContext(r.Context(),
			`SELECT 1 FROM jobs_pending_review WHERE job_id=? AND user_id=? LIMIT 1`, jobID, userID,
		).Scan(&exists)
		if exists == 0 {
			writeJSON(w, http.StatusNotFound, map[string]string{"message": "job not found in pending review"})
		} else {
			writeJSON(w, http.StatusConflict, map[string]string{"message": "preparation already in progress"})
		}
		return
	}

	done := make(chan error, 1)
	go func() {
		defer release()
		bgCtx, bgCancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer bgCancel()

		prepErr := h.svc.Bot.PrepareReviewDocuments(bgCtx, userID, jobID, prepID)

		// A superseded run must not touch terminal state — the newer run owns the job now.
		if errors.Is(prepErr, bot.ErrPrepareSuperseded) {
			done <- prepErr
			return
		}

		finCtx, finCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer finCancel()
		if prepErr != nil {
			failMsg := prepErr.Error()
			if len(failMsg) > 500 {
				failMsg = failMsg[:500]
			}
			_, _ = h.svc.DB.ExecContext(finCtx,
				`UPDATE jobs_pending_review SET prepare_status = 'failed:' || ?, prepare_finished_at = datetime('now')
				 WHERE job_id = ? AND user_id = ? AND prepare_status = 'running:' || ?`,
				failMsg, jobID, userID, prepID)
		} else {
			_, _ = h.svc.DB.ExecContext(finCtx,
				`UPDATE jobs_pending_review SET prepare_status = 'succeeded', prepare_finished_at = datetime('now')
				 WHERE job_id = ? AND user_id = ? AND prepare_status = 'running:' || ?`,
				jobID, userID, prepID)
		}
		done <- prepErr
	}()

	select {
	case err := <-done:
		if errors.Is(err, bot.ErrPrepareSuperseded) {
			writeJSON(w, http.StatusConflict, map[string]string{"message": "preparation superseded by a newer run"})
			return
		}
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"message": err.Error()})
			return
		}
		okMsg(w, "documents prepared")
	case <-r.Context().Done():
		writeJSON(w, http.StatusAccepted, map[string]string{"message": "preparation running in background"})
	}
}

// POST /api/bot/review/{job_id}/approve
func (h *BotHandlers) ReviewApprove(w http.ResponseWriter, r *http.Request) {
	if h.dryRun() {
		conflict(w, "Approval is disabled during a dry run")
		return
	}
	userID := auth.UserIDFromCtx(r.Context())
	jobID := chi.URLParam(r, "job_id")

	var req bot.SubmitRequest
	req.JobID = jobID
	err := h.svc.DB.QueryRowContext(r.Context(),
		`SELECT company,role,COALESCE(location,''),platform,link,COALESCE(resume_path,''),COALESCE(cover_letter_path,''),
		        COALESCE(resume_content_version_id,''),COALESCE(cover_letter_content_version_id,''),COALESCE(document_refs_json,''),
		        COALESCE(suitability_reasoning,'')
		 FROM jobs_pending_review WHERE job_id = ? AND user_id = ?`, jobID, userID,
	).Scan(&req.Company, &req.Role, &req.Location, &req.Platform, &req.Link, &req.ResumePath, &req.CoverPath,
		&req.ResumeContentVersionID, &req.CoverContentVersionID, &req.DocumentRefsJSON, &req.SuitabilityReasoning)
	if err != nil {
		notFound(w, "no pending review for job_id "+jobID)
		return
	}
	pack := documents.ParseApplicationPackJSON(req.DocumentRefsJSON)
	if !pack.ReadyForSubmit() {
		msg := "prepare documents before approving this application"
		if pack.HoldReason != "" {
			msg = pack.HoldReason
		}
		writeJSON(w, http.StatusConflict, map[string]string{"message": msg})
		return
	}
	req.FrozenDocuments = true

	if err := h.svc.Bot.SubmitSync(r.Context(), userID, req); err != nil {
		if errors.Is(err, quota.ErrExceeded) {
			log.Warn().Str("user_id", userID).Str("job_id", jobID).Msg("review approve: quota exceeded")
			writeJSON(w, http.StatusPaymentRequired, map[string]string{"message": "insufficient credits. Top up your balance and try again"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": err.Error()})
		return
	}
	if _, err := appdb.ExecContextWithRetry(r.Context(), h.svc.DB,
		"DELETE FROM jobs_pending_review WHERE job_id = ? AND user_id = ?", jobID, userID); err != nil {
		log.Error().Err(err).Str("job_id", jobID).Msg("review approve: failed to delete pending review after submission")
	}
	okMsg(w, "application submitted")
}

// POST /api/bot/review/{job_id}/reject
func (h *BotHandlers) ReviewReject(w http.ResponseWriter, r *http.Request) {
	userID := auth.UserIDFromCtx(r.Context())
	jobID := chi.URLParam(r, "job_id")

	var company, role, platform, link, location string
	var score int
	err := h.svc.DB.QueryRowContext(r.Context(),
		`SELECT company,role,platform,link,COALESCE(location,''),COALESCE(suitability_score,0)
		 FROM jobs_pending_review WHERE job_id = ? AND user_id = ?`, jobID, userID,
	).Scan(&company, &role, &platform, &link, &location, &score)
	if err != nil {
		notFound(w, "no pending review for job_id "+jobID)
		return
	}

	if _, err := appdb.ExecContextWithRetry(r.Context(), h.svc.DB,
		`INSERT OR IGNORE INTO jobs_skipped
		 (id,user_id,platform,company,role,location,link,skip_reason,suitability_score,suitability_reasoning,viewed_at)
		 VALUES(?,?,?,?,?,?,?,'manual_reject',?,'',datetime('now'))`,
		jobID, userID, platform, company, role, location, link, score,
	); err != nil {
		log.Error().Err(err).Str("job_id", jobID).Msg("review reject: failed to insert skipped job")
	}
	if _, err := appdb.ExecContextWithRetry(r.Context(), h.svc.DB,
		"DELETE FROM jobs_pending_review WHERE job_id = ? AND user_id = ?", jobID, userID); err != nil {
		log.Error().Err(err).Str("job_id", jobID).Msg("review reject: failed to delete pending review")
	}

	log.Info().Str("user_id", userID).Str("job_id", jobID).Str("company", company).Str("role", role).Msg("review reject: job manually rejected and moved to Cannot Apply")
	okMsg(w, "rejected, job will not be reprocessed")
}

// POST /api/bot/apply-url
func (h *BotHandlers) ApplyURL(w http.ResponseWriter, r *http.Request) {
	if h.svc.Bot == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"message": msgBotNotInit})
		return
	}
	userID := auth.UserIDFromCtx(r.Context())
	var req struct {
		URL    string `json:"url"`
		Market string `json:"market"`
		Force  bool   `json:"force"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.URL == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "url is required"})
		return
	}
	log.Info().Str("user_id", userID).Str("url", req.URL).Msg("apply-url: starting AI Apply")
	// Bound total AI Apply time so the UI cannot sit on "Submitting…" forever
	// (browser hangs, LLM stalls, or form loops).
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Minute)
	defer cancel()
	// A synchronous request cannot hold an application open for an answer;
	// a required question is saved as a deferred request instead.
	res, err := h.svc.Bot.ApplyFromURL(applicationinput.WithoutLiveWait(ctx), userID, req.URL, req.Market, req.Force)
	if err != nil && res.InputRequestID != "" && ctx.Err() == nil {
		status, message := "input_deferred", "This application is waiting for your answer. Answer the question, then retry the application."
		if res.InputSkipped {
			status, message = "skipped", "You skipped this application."
		}
		writeJSON(w, http.StatusOK, map[string]any{"status": status, "message": message, "input_request_id": res.InputRequestID, "job_id": res.JobID, "company": res.Company, "role": res.Role})
		return
	}
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
			log.Info().Str("user_id", userID).Str("url", req.URL).Msg("apply-url: AI Apply cancelled")
			writeJSON(w, http.StatusOK, map[string]string{"message": "AI Apply cancelled"})
			return
		}
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			log.Warn().Str("user_id", userID).Str("url", req.URL).Msg("apply-url: AI Apply timed out after 4 minutes")
			writeJSON(w, http.StatusGatewayTimeout, map[string]string{
				"message": "AI Apply timed out after 4 minutes. Try again, or confirm the job has Easy Apply / Quick Apply",
			})
			return
		}
		if errors.Is(err, bot.ErrNotEasyApply) {
			log.Info().Str("user_id", userID).Str("url", req.URL).Str("company", res.Company).Str("role", res.Role).Msg("apply-url: not Easy Apply, added to Top Matches")
			writeJSON(w, http.StatusOK, map[string]any{
				"status":  "not_easy_apply",
				"message": "This job does not have Easy Apply / Quick Apply. It has been added to your Top Matches for manual application.",
				"company": res.Company,
				"role":    res.Role,
			})
			return
		}
		if errors.Is(err, bot.ErrAlreadyApplied) {
			log.Info().Str("user_id", userID).Str("url", req.URL).Str("company", res.Company).Str("role", res.Role).Msg("apply-url: already applied")
			writeJSON(w, http.StatusOK, map[string]any{
				"status":  "already_applied",
				"company": res.Company,
				"role":    res.Role,
			})
			return
		}
		if errors.Is(err, quota.ErrExceeded) {
			log.Warn().Str("user_id", userID).Str("url", req.URL).Msg("apply-url: quota exceeded")
			writeJSON(w, http.StatusPaymentRequired, map[string]string{"message": "insufficient credits. Top up your balance and try again"})
			return
		}
		log.Error().Err(err).Str("user_id", userID).Str("url", req.URL).Str("company", res.Company).Str("role", res.Role).Msg("apply-url: AI Apply failed")
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": err.Error()})
		return
	}
	if res.DryRun {
		writeJSON(w, http.StatusOK, map[string]any{"status": "dry_run", "message": "Final review reached. No application submitted.", "company": res.Company, "role": res.Role, "job_id": res.JobID})
		return
	}
	if res.PendingReview {
		writeJSON(w, http.StatusOK, map[string]any{"status": "pending_review", "message": "Waiting for your approval", "job_id": res.JobID, "role": res.Role, "company": res.Company})
		return
	}
	if res.ScoreWarning {
		log.Info().Str("user_id", userID).Str("url", req.URL).Str("job_id", res.JobID).Int("score", res.Score).Msg("apply-url: score below threshold, not applying")
		writeJSON(w, http.StatusOK, map[string]any{
			"status":    "score_warning",
			"score":     res.Score,
			"reasoning": res.ScoreReason,
			"job_id":    res.JobID,
			"company":   res.Company,
			"role":      res.Role,
		})
		return
	}
	log.Info().Str("user_id", userID).Str("url", req.URL).Str("job_id", res.JobID).Str("company", res.Company).Str("role", res.Role).Msg("apply-url: submitted ✓")
	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "applied",
		"message": "Application submitted",
		"company": res.Company,
		"role":    res.Role,
	})
}

// parsePrepareStatusCategory maps raw DB prepare_status to a UI-facing category.
func parsePrepareStatusCategory(raw string) string {
	switch {
	case raw == "succeeded":
		return "succeeded"
	case len(raw) > 8 && raw[:8] == "running:":
		return "running"
	case len(raw) > 7 && raw[:7] == "failed:":
		return "failed"
	default:
		return ""
	}
}
