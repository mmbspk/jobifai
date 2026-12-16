package handler

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/rs/zerolog/log"
	"github.com/user/jobifai/internal/applicationinput"
	"github.com/user/jobifai/internal/auth"
	"github.com/user/jobifai/internal/documents"
	"github.com/user/jobifai/internal/domain"
)

const msgQueryError = "query error"
const sqlVerifiedManualListing = `NOT (COALESCE(json_extract(CASE WHEN json_valid(document_refs_json) THEN document_refs_json ELSE '{}' END, '$.listing_review_required'),0)=1 AND COALESCE(json_extract(CASE WHEN json_valid(document_refs_json) THEN document_refs_json ELSE '{}' END, '$.hold_reason'),'')<>'Apply on the employer''s website.')`

// logParseTime parses an RFC3339 timestamp string, logging a warning on failure.
func logParseTime(s, field string) time.Time {
	t, err := parseTime(s)
	if err != nil {
		log.Warn().Str("field", field).Str("value", s).Msg("jobs: failed to parse timestamp")
	}
	return t
}

// JobHandlers groups job history handlers.
type JobHandlers struct{ svc *Services }

func NewJobHandlers(svc *Services) *JobHandlers { return &JobHandlers{svc: svc} }

func limitOffset(r *http.Request) (limit, offset int) {
	limit, offset = 50, 0
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 500 {
			limit = n
		}
	}
	if v := r.URL.Query().Get("offset"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			offset = n
		}
	}
	return
}

// GET /api/jobs/applied
func (h *JobHandlers) Applied(w http.ResponseWriter, r *http.Request) {
	userID := auth.UserIDFromCtx(r.Context())
	limit, offset := limitOffset(r)

	// LEFT JOIN artifact tables so we can report whether the stored artifact is
	// evicted — the frontend uses this to determine the "(rebuilt)" badge without
	// waiting for an actual download.
	selectClause := `SELECT ja.id, ja.platform, ja.company, ja.role, COALESCE(ja.location,''), ja.link,
	             COALESCE(ja.resume_path,''), COALESCE(ja.cover_letter_path,''),
	             COALESCE(ja.resume_content_version_id,''), COALESCE(ja.cover_letter_content_version_id,''),
	             COALESCE(ja.suitability_score,0), ja.applied_at,
	             CASE WHEN ra.evicted_at IS NOT NULL AND ra.evicted_at != '' THEN 1 ELSE 0 END,
	             CASE WHEN ca.evicted_at IS NOT NULL AND ca.evicted_at != '' THEN 1 ELSE 0 END,
             COALESCE(role_ref.role_id,''), COALESCE(role_ref.role_title,'') `
	fromWhere := `FROM jobs_applied ja
	      LEFT JOIN document_version_artifact_refs rvr ON rvr.content_version_id = ja.resume_content_version_id
	      LEFT JOIN document_render_artifacts ra ON ra.id = rvr.artifact_id
	      LEFT JOIN document_version_artifact_refs cvr ON cvr.content_version_id = ja.cover_letter_content_version_id
	      LEFT JOIN document_render_artifacts ca ON ca.id = cvr.artifact_id
	      LEFT JOIN application_target_roles role_ref ON role_ref.user_id = ja.user_id AND role_ref.job_id = ja.id
      WHERE ja.user_id = ?`
	args := []any{userID}
	filters, filterArgs := jobListFilters(r, "ja", "ja.applied_at", "ja.suitability_score")
	fromWhere += filters
	args = append(args, filterArgs...)
	if !h.writeJobListTotal(w, r, fromWhere, args) {
		return
	}
	q := selectClause + fromWhere + jobListOrder(r, "ja.applied_at", "ja.suitability_score", "ja.id") + " LIMIT ? OFFSET ?"
	args = append(args, limit, offset)

	rows, err := h.svc.DB.QueryContext(r.Context(), q, args...)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": err.Error()})
		return
	}
	defer func() { _ = rows.Close() }()

	out := make([]domain.AppliedJob, 0)
	for rows.Next() {
		var j domain.AppliedJob
		var appliedStr string
		var resumeEvicted, coverEvicted int
		if err := rows.Scan(&j.ID, &j.Platform, &j.Company, &j.Role, &j.Location,
			&j.Link, &j.ResumePath, &j.CoverLetterPath,
			&j.ResumeContentVersionID, &j.CoverLetterContentVersionID,
			&j.SuitabilityScore, &appliedStr, &resumeEvicted, &coverEvicted, &j.TargetRoleID, &j.TargetRoleTitle); err != nil {
			log.Error().Err(err).Msg("applied jobs: scan row")
			continue
		}
		j.AppliedAt = logParseTime(appliedStr, "applied_at")
		j.ResumeArtifactEvicted = resumeEvicted != 0
		j.CoverLetterArtifactEvicted = coverEvicted != 0
		out = append(out, j)
	}
	if err := rows.Err(); err != nil {
		log.Error().Err(err).Msg("applied jobs row iteration error")
		http.Error(w, msgQueryError, http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// GET /api/jobs/applied/{job_id}/pdf/{kind}
// Serves the submitted resume or cover letter for a specific application.
// The route lives outside the RequireAuth group (see router.go) and performs
// its own token check so that browser <a href="…?token=…"> links work.
// For versions backed by an artifact blob that was evicted by retention,
// the document service reconstructs the PDF on demand and the response
// carries X-Jobifai-Reconstructed: true.
func (h *JobHandlers) DownloadAppliedPDF(w http.ResponseWriter, r *http.Request) {
	// Auth: accept ?token= query param (browser link) or Authorization header.
	userID, ok := tokenAuth(w, r, h.svc.TokenManager)
	if !ok {
		return
	}

	jobID := chi.URLParam(r, "job_id")
	kind := chi.URLParam(r, "kind")
	if kind != "resume" && kind != "cover_letter" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"message": "kind must be resume or cover_letter"})
		return
	}

	var resumePath, coverPath, resumeVID, coverVID string
	err := h.svc.DB.QueryRowContext(r.Context(),
		`SELECT COALESCE(resume_path,''), COALESCE(cover_letter_path,''),
		        COALESCE(resume_content_version_id,''), COALESCE(cover_letter_content_version_id,'')
		 FROM jobs_applied WHERE id = ? AND user_id = ?`, jobID, userID,
	).Scan(&resumePath, &coverPath, &resumeVID, &coverVID)
	if errors.Is(err, sql.ErrNoRows) {
		notFound(w, "application not found")
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": err.Error()})
		return
	}

	var versionID, filePath string
	switch kind {
	case "resume":
		versionID, filePath = resumeVID, resumePath
	case "cover_letter":
		versionID, filePath = coverVID, coverPath
	}

	disp := "attachment"
	if r.URL.Query().Get("inline") == "1" {
		disp = "inline"
	}

	if h.svc.Documents == nil {
		notFound(w, "document service not available")
		return
	}

	// Legacy application: export file recorded but no content version stored.
	// Serve the file from disk if it still exists.
	if versionID == "" {
		if filePath == "" {
			notFound(w, "no document version recorded for this application")
			return
		}
		data, err := os.ReadFile(filePath)
		if err != nil {
			notFound(w, "export file not found")
			return
		}
		w.Header().Set("Content-Type", "application/pdf")
		w.Header().Set("Content-Disposition", disp+`; filename="`+documents.ApplicationUploadFilename(jobID, kind+".pdf")+`"`)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
		return
	}

	// Version recorded: check content kind to route to the correct service call.
	vd, vErr := h.svc.Documents.GetVersion(r.Context(), userID, versionID)
	if vErr != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"message": vErr.Error()})
		return
	}

	switch vd.ContentKind {
	case documents.ContentOriginalFileRef:
		data, filename, mediaType, oErr := h.svc.Documents.OriginalBytes(r.Context(), userID, versionID)
		if oErr != nil {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"message": oErr.Error()})
			return
		}
		if mediaType == "" {
			mediaType = "application/octet-stream"
		}
		w.Header().Set("Content-Type", mediaType)
		w.Header().Set("Content-Disposition", disp+`; filename="`+filename+`"`)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
	default:
		data, ctype, reconstructed, rErr := h.svc.Documents.PDFBytes(r.Context(), userID, versionID)
		if rErr != nil {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"message": rErr.Error()})
			return
		}
		w.Header().Set("Content-Type", ctype)
		if reconstructed {
			w.Header().Set("X-Jobifai-Reconstructed", "true")
		}
		w.Header().Set("Content-Disposition", disp+`; filename="`+documents.ApplicationUploadFilename(jobID, kind+".pdf")+`"`)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
	}
}

// GET /api/jobs/skipped
func (h *JobHandlers) Skipped(w http.ResponseWriter, r *http.Request) {
	userID := auth.UserIDFromCtx(r.Context())
	limit, offset := limitOffset(r)
	reason := r.URL.Query().Get("skip_reason")

	selectClause := `SELECT id,platform,company,role,COALESCE(location,''),link,skip_reason,
	             CASE WHEN suitability_score = 0 AND skip_reason NOT LIKE 'score 0 < %' THEN NULL ELSE suitability_score END,COALESCE(suitability_reasoning,''),halal_verdict,viewed_at,COALESCE(role_ref.role_id,''),COALESCE(role_ref.role_title,'')
	      `
	fromWhere := `FROM jobs_skipped
	      LEFT JOIN application_target_roles role_ref ON role_ref.user_id = jobs_skipped.user_id AND role_ref.job_id = jobs_skipped.id
	      WHERE jobs_skipped.user_id = ? AND ((skip_reason NOT LIKE 'easy apply:%' AND skip_reason NOT LIKE 'seek apply:%' AND skip_reason NOT LIKE 'quick apply:%') OR ` + sqlCandidateSkippedInput + `)`
	args := []any{userID}
	if reason != "" {
		fromWhere += " AND skip_reason LIKE ?"
		args = append(args, "%"+reason+"%")
	}
	const scoreExpr = "CASE WHEN jobs_skipped.suitability_score = 0 AND jobs_skipped.skip_reason NOT LIKE 'score 0 < %' THEN NULL ELSE jobs_skipped.suitability_score END"
	filters, filterArgs := jobListFilters(r, "jobs_skipped", "jobs_skipped.viewed_at", "("+scoreExpr+")")
	fromWhere += filters
	args = append(args, filterArgs...)
	if !h.writeJobListTotal(w, r, fromWhere, args) {
		return
	}
	q := selectClause + fromWhere + jobListOrder(r, "jobs_skipped.viewed_at", "("+scoreExpr+")", "jobs_skipped.id") + " LIMIT ? OFFSET ?"
	args = append(args, limit, offset)

	rows, err := h.svc.DB.QueryContext(r.Context(), q, args...)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": err.Error()})
		return
	}
	defer func() { _ = rows.Close() }()

	out := make([]domain.SkippedJob, 0)
	for rows.Next() {
		var j domain.SkippedJob
		var viewedStr string
		var halalRaw []byte
		if err := rows.Scan(&j.ID, &j.Platform, &j.Company, &j.Role, &j.Location,
			&j.Link, &j.SkipReason, &j.SuitabilityScore, &j.SuitabilityReasoning,
			&halalRaw, &viewedStr, &j.TargetRoleID, &j.TargetRoleTitle); err != nil {
			log.Error().Err(err).Msg("skipped jobs: scan row")
			continue
		}
		if len(halalRaw) > 0 {
			var v domain.HalalVerdict
			if json.Unmarshal(halalRaw, &v) == nil {
				j.HalalVerdict = &v
			}
		}
		j.ViewedAt = logParseTime(viewedStr, "viewed_at")
		out = append(out, j)
	}
	if err := rows.Err(); err != nil {
		log.Error().Err(err).Msg("skipped jobs row iteration error")
		http.Error(w, msgQueryError, http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// GET /api/jobs/cannot-apply
func (h *JobHandlers) CannotApply(w http.ResponseWriter, r *http.Request) {
	userID := auth.UserIDFromCtx(r.Context())
	limit, offset := limitOffset(r)

	selectClause := `SELECT id,platform,company,role,COALESCE(location,''),link,skip_reason,
	             CASE WHEN suitability_score = 0 AND skip_reason NOT LIKE 'score 0 < %' THEN NULL ELSE suitability_score END,COALESCE(suitability_reasoning,''),halal_verdict,viewed_at,COALESCE(role_ref.role_id,''),COALESCE(role_ref.role_title,'')
	      `
	fromWhere := `FROM jobs_skipped
	      LEFT JOIN application_target_roles role_ref ON role_ref.user_id = jobs_skipped.user_id AND role_ref.job_id = jobs_skipped.id
	      WHERE jobs_skipped.user_id = ? AND (skip_reason LIKE 'easy apply:%' OR skip_reason LIKE 'seek apply:%' OR skip_reason LIKE 'quick apply:%') AND ` + sqlNotHeldForInput
	args := []any{userID}
	const scoreExpr = "CASE WHEN jobs_skipped.suitability_score = 0 AND jobs_skipped.skip_reason NOT LIKE 'score 0 < %' THEN NULL ELSE jobs_skipped.suitability_score END"
	filters, filterArgs := jobListFilters(r, "jobs_skipped", "jobs_skipped.viewed_at", "("+scoreExpr+")")
	fromWhere += filters
	args = append(args, filterArgs...)
	if !h.writeJobListTotal(w, r, fromWhere, args) {
		return
	}
	q := selectClause + fromWhere + jobListOrder(r, "jobs_skipped.viewed_at", "("+scoreExpr+")", "jobs_skipped.id") + " LIMIT ? OFFSET ?"
	args = append(args, limit, offset)

	rows, err := h.svc.DB.QueryContext(r.Context(), q, args...)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": err.Error()})
		return
	}
	defer func() { _ = rows.Close() }()

	out := make([]domain.SkippedJob, 0)
	for rows.Next() {
		var j domain.SkippedJob
		var viewedStr string
		var halalRaw []byte
		if err := rows.Scan(&j.ID, &j.Platform, &j.Company, &j.Role, &j.Location,
			&j.Link, &j.SkipReason, &j.SuitabilityScore, &j.SuitabilityReasoning,
			&halalRaw, &viewedStr, &j.TargetRoleID, &j.TargetRoleTitle); err != nil {
			log.Error().Err(err).Msg("cannot-apply jobs: scan row")
			continue
		}
		if len(halalRaw) > 0 {
			var v domain.HalalVerdict
			if json.Unmarshal(halalRaw, &v) == nil {
				j.HalalVerdict = &v
			}
		}
		j.ViewedAt, _ = parseTime(viewedStr)
		out = append(out, j)
	}
	if err := rows.Err(); err != nil {
		log.Error().Err(err).Msg("cannot-apply jobs row iteration error")
		http.Error(w, msgQueryError, http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// POST /api/jobs/cannot-apply/{job_id}/mark-applied
func (h *JobHandlers) MarkAppliedFromCannotApply(w http.ResponseWriter, r *http.Request) {
	userID := auth.UserIDFromCtx(r.Context())
	jobID := chi.URLParam(r, "job_id")
	writeMarkedAppliedResponse(w, h.markAppliedAndReconcile(r.Context(), userID, jobID, true), "job not found in cannot-apply list")
}

var errMarkAppliedNotFound = errors.New("job not found")
var errMarkAppliedHistoryConflict = errors.New("application history conflicts with this user or platform")

type markedAppliedJob struct {
	company, role, location, platform, link                          string
	resumePath, coverPath, resumeVersion, coverVersion, documentRefs string
	score                                                            int
	halalVerdict                                                     *string
}

// Mark Applied is explicit operator confirmation. Applied history, matching
// uncertain attempts and removal from the selected review list commit together.
// It never authorizes another browser Submit or changes an active attempt.
func (h *JobHandlers) markAppliedAndReconcile(ctx context.Context, userID, jobID string, fromCannotApply bool) error {
	tx, err := h.svc.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck

	query := `SELECT company,role,COALESCE(location,''),platform,COALESCE(link,''),
	 COALESCE(suitability_score,0),halal_verdict,COALESCE(resume_path,''),COALESCE(cover_letter_path,''),
	 COALESCE(resume_content_version_id,''),COALESCE(cover_letter_content_version_id,''),COALESCE(document_refs_json,'')
	 FROM jobs_pending_review WHERE job_id=? AND user_id=?`
	if fromCannotApply {
		// A failed application can retain its prepared documents in top matches.
		// Read them only from the same candidate, platform and listing identity.
		// Missing legacy links remain compatible; two known conflicting links
		// cannot establish ownership of another listing's prepared documents.
		query = `SELECT s.company,s.role,COALESCE(s.location,''),s.platform,COALESCE(s.link,''),
		 COALESCE(s.suitability_score,0),COALESCE(s.halal_verdict,p.halal_verdict),
		 COALESCE(p.resume_path,''),COALESCE(p.cover_letter_path,''),COALESCE(p.resume_content_version_id,''),
		 COALESCE(p.cover_letter_content_version_id,''),COALESCE(p.document_refs_json,'')
		 FROM jobs_skipped s LEFT JOIN jobs_pending_review p
		 ON p.job_id=s.id AND p.user_id=s.user_id AND p.platform=s.platform
		 AND (COALESCE(p.link,'')='' OR COALESCE(s.link,'')='' OR p.link=s.link)
		 WHERE s.id=? AND s.user_id=? AND
		 (s.skip_reason LIKE 'easy apply:%' OR s.skip_reason LIKE 'seek apply:%' OR s.skip_reason LIKE 'quick apply:%')`
	}
	job := markedAppliedJob{}
	scan := func(row *sql.Row) error {
		return row.Scan(&job.company, &job.role, &job.location, &job.platform, &job.link, &job.score, &job.halalVerdict,
			&job.resumePath, &job.coverPath, &job.resumeVersion, &job.coverVersion, &job.documentRefs)
	}
	err = scan(tx.QueryRowContext(ctx, query, jobID, userID))
	if errors.Is(err, sql.ErrNoRows) {
		// A repeated confirmation remains idempotent after its review row is gone.
		err = scan(tx.QueryRowContext(ctx, `SELECT company,role,COALESCE(location,''),platform,link,
		 COALESCE(suitability_score,0),halal_verdict,COALESCE(resume_path,''),COALESCE(cover_letter_path,''),
		 COALESCE(resume_content_version_id,''),COALESCE(cover_letter_content_version_id,''),COALESCE(document_refs_json,'')
		 FROM jobs_applied WHERE id=? AND user_id=?`, jobID, userID))
	}
	if errors.Is(err, sql.ErrNoRows) {
		return errMarkAppliedNotFound
	}
	if err != nil {
		return err
	}

	if _, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO jobs_applied
	 (id,user_id,platform,company,role,location,link,resume_path,cover_letter_path,
	 resume_content_version_id,cover_letter_content_version_id,document_refs_json,suitability_score,halal_verdict,applied_at)
	 VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,datetime('now'))`, jobID, userID, job.platform, job.company, job.role, job.location, job.link,
		job.resumePath, job.coverPath, job.resumeVersion, job.coverVersion, job.documentRefs, job.score, job.halalVerdict); err != nil {
		return err
	}
	var appliedPlatform string
	err = tx.QueryRowContext(ctx, `SELECT platform FROM jobs_applied WHERE id=? AND user_id=?`, jobID, userID).Scan(&appliedPlatform)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && appliedPlatform != job.platform) {
		// Legacy history has a global ID key. An ignored insertion must not
		// turn another candidate/platform's row into confirmation authority.
		return errMarkAppliedHistoryConflict
	}
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE apply_attempts SET
	 outcome='submitted_confirmed',stage='confirmation',reason_code='operator_reconciled_confirmation',
	 reason_text='Application confirmed by the operator through Mark Applied.',finished_at=COALESCE(finished_at,datetime('now'))
	 WHERE user_id=? AND platform=? AND outcome='submission_unknown'
	 AND ((?<>'' AND job_id=?) OR (?<>'' AND url=?))`,
		userID, job.platform, jobID, jobID, job.link, job.link); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM jobs_pending_review WHERE job_id=? AND user_id=? AND platform=?`, jobID, userID, job.platform); err != nil {
		return err
	}
	// A cannot-apply diagnostic may coexist with its prepared top-match row.
	// Remove both review entries, retaining ordinary skipped-history records.
	if _, err = tx.ExecContext(ctx, `DELETE FROM jobs_skipped WHERE id=? AND user_id=? AND platform=?
	 AND (skip_reason LIKE 'easy apply:%' OR skip_reason LIKE 'seek apply:%' OR skip_reason LIKE 'quick apply:%')`, jobID, userID, job.platform); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if _, err := (&applicationinput.Store{DB: h.svc.DB}).ReconcileSubmitted(ctx, userID, job.platform, job.link); err != nil {
		log.Warn().Err(err).Str("job_id", jobID).Msg("jobs: could not reconcile submitted application input")
	}
	return nil
}

func writeMarkedAppliedResponse(w http.ResponseWriter, err error, notFoundMessage string) {
	if errors.Is(err, errMarkAppliedNotFound) {
		notFound(w, notFoundMessage)
	} else if errors.Is(err, errMarkAppliedHistoryConflict) {
		writeJSON(w, http.StatusConflict, map[string]string{"message": err.Error()})
	} else if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": err.Error()})
	} else {
		writeJSON(w, http.StatusOK, map[string]string{"status": "applied"})
	}
}

// POST /api/jobs/cannot-apply/{job_id}/requeue
func (h *JobHandlers) RequeueCannotApply(w http.ResponseWriter, r *http.Request) {
	// Legacy action follows the same evaluation-first retry path.
	h.RetryCannotApply(w, r)
}

const sqlCannotApplyFilter = `(skip_reason LIKE 'easy apply:%' OR skip_reason LIKE 'seek apply:%' OR skip_reason LIKE 'quick apply:%')`

// Applications waiting for, or released by, a required answer belong to the
// application input queue, not Cannot Apply. A job the candidate skipped is
// listed with skipped jobs.
const sqlNotHeldForInput = `NOT EXISTS (SELECT 1 FROM application_input_jobs held WHERE held.user_id=jobs_skipped.user_id AND held.job_id=jobs_skipped.id AND held.state IN ('waiting','deferred','answered','skipped'))`

const sqlCandidateSkippedInput = `EXISTS (SELECT 1 FROM application_input_jobs held WHERE held.user_id=jobs_skipped.user_id AND held.job_id=jobs_skipped.id AND held.state='skipped')`

var errCannotApplyNotFound = errors.New("not_found")
var errCannotApplyUnsafe = errors.New("submission status must be reconciled before retrying")

// POST /api/jobs/cannot-apply/{job_id}/retry
func (h *JobHandlers) RetryCannotApply(w http.ResponseWriter, r *http.Request) {
	userID := auth.UserIDFromCtx(r.Context())
	jobID := chi.URLParam(r, "job_id")
	if err := h.enqueueCannotApplyRetry(r.Context(), userID, jobID); err != nil {
		if errors.Is(err, errCannotApplyUnsafe) {
			writeJSON(w, http.StatusConflict, map[string]string{"message": err.Error()})
			return
		}
		if errors.Is(err, errCannotApplyNotFound) {
			notFound(w, "job not found in cannot-apply list")
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "queued_for_retry"})
}

// POST /api/jobs/cannot-apply/retry-all
func (h *JobHandlers) RetryAllCannotApply(w http.ResponseWriter, r *http.Request) {
	userID := auth.UserIDFromCtx(r.Context())
	platform := r.URL.Query().Get("platform")

	tx, err := h.svc.DB.BeginTx(r.Context(), nil)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": err.Error()})
		return
	}
	defer tx.Rollback() //nolint:errcheck

	q := `SELECT id FROM jobs_skipped WHERE user_id = ? AND ` + sqlCannotApplyFilter + ` AND ` + sqlNotHeldForInput
	args := []any{userID}
	if platform != "" {
		q += " AND platform = ?"
		args = append(args, platform)
	}
	rows, err := tx.QueryContext(r.Context(), q, args...)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": err.Error()})
		return
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err == nil {
			ids = append(ids, id)
		}
	}
	_ = rows.Close()

	queued, blocked := 0, 0
	for _, id := range ids {
		if err := h.enqueueCannotApplyRetryTx(r.Context(), tx, userID, id); err != nil {
			if errors.Is(err, errCannotApplyUnsafe) {
				blocked++
				continue
			}
			if errors.Is(err, errCannotApplyNotFound) {
				continue
			}
			writeJSON(w, http.StatusInternalServerError, map[string]string{"message": err.Error()})
			return
		}
		queued++
	}
	if err := tx.Commit(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"queued": queued, "blocked": blocked})
}

func (h *JobHandlers) enqueueCannotApplyRetry(ctx context.Context, userID, jobID string) error {
	tx, err := h.svc.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	if err := h.enqueueCannotApplyRetryTx(ctx, tx, userID, jobID); err != nil {
		return err
	}
	return tx.Commit()
}

func (h *JobHandlers) enqueueCannotApplyRetryTx(ctx context.Context, tx *sql.Tx, userID, jobID string) error {
	var company, role, platform, link, location string
	var failureCode, reason string
	err := tx.QueryRowContext(ctx,
		`SELECT company, role, platform, link, COALESCE(location,''),failure_code,skip_reason
		 FROM jobs_skipped
		 WHERE id = ? AND user_id = ? AND `+sqlCannotApplyFilter,
		jobID, userID).Scan(&company, &role, &platform, &link, &location, &failureCode, &reason)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return errCannotApplyNotFound
		}
		return err
	}
	if failureCode == "submission_unknown" || strings.Contains(strings.ToLower(reason), "submission status is unknown") || strings.Contains(strings.ToLower(reason), "could not be confirmed") {
		return errCannotApplyUnsafe
	}
	var unsafe int
	if err = tx.QueryRowContext(ctx, `SELECT
	 (SELECT COUNT(*) FROM apply_attempts WHERE user_id=? AND (job_id=? OR url=?) AND outcome IN ('submission_unknown','in_progress'))+
	 (SELECT COUNT(*) FROM jobs_applied WHERE user_id=? AND (id=? OR link=?))`, userID, jobID, link, userID, jobID, link).Scan(&unsafe); err != nil {
		return err
	}
	if unsafe > 0 {
		return errCannotApplyUnsafe
	}
	result, err := tx.ExecContext(ctx,
		`INSERT INTO jobs_approved_queue
		     (job_id, user_id, company, role, location, platform, link, resume_path, cover_letter_path, approved_at,needs_evaluation)
		 VALUES (?, ?, ?, ?, ?, ?, ?, '', '', datetime('now'),1)
		 ON CONFLICT(job_id) DO UPDATE SET needs_evaluation=1 WHERE jobs_approved_queue.user_id=excluded.user_id`,
		jobID, userID, company, role, location, platform, link)
	if err != nil {
		return err
	}
	if count, err := result.RowsAffected(); err != nil || count == 0 {
		return errCannotApplyUnsafe
	}
	if _, err = tx.ExecContext(ctx,
		`DELETE FROM jobs_skipped WHERE id = ? AND user_id = ?`, jobID, userID); err != nil {
		return err
	}
	return nil
}

// GET /api/jobs/top-matches
func (h *JobHandlers) TopMatches(w http.ResponseWriter, r *http.Request) {
	userID := auth.UserIDFromCtx(r.Context())
	limit, offset := limitOffset(r)

	threshold := 7
	var gs domain.GeneralSettings
	if err := h.svc.Config.Get(userID, "general_settings", &gs); err == nil && gs.JobSuitabilityScore > 0 {
		threshold = gs.JobSuitabilityScore
	}
	filter := `suitability_score >= ? AND ` + sqlVerifiedManualListing

	selectClause := `SELECT jobs_pending_review.job_id,company,role,COALESCE(location,''),platform,COALESCE(link,''),
	             COALESCE(resume_path,''),COALESCE(cover_letter_path,''),
	             suitability_score,COALESCE(suitability_reasoning,''),COALESCE(due_date,''),COALESCE(posted_date,''),
	             easy_apply,COALESCE(halal_verdict,''),created_at,COALESCE(document_refs_json,''),COALESCE(role_ref.role_id,''),COALESCE(role_ref.role_title,'')
	      `
	fromWhere := `FROM jobs_pending_review
	      LEFT JOIN application_target_roles role_ref ON role_ref.user_id = jobs_pending_review.user_id AND role_ref.job_id = jobs_pending_review.job_id
	      WHERE jobs_pending_review.user_id = ? AND (` + filter + `) AND easy_apply = 0
	      AND NOT EXISTS (SELECT 1 FROM jobs_skipped s WHERE s.user_id=jobs_pending_review.user_id AND s.id=jobs_pending_review.job_id)`
	args := []any{userID, threshold}
	filters, filterArgs := jobListFilters(r, "jobs_pending_review", "jobs_pending_review.created_at", "jobs_pending_review.suitability_score")
	fromWhere += filters
	args = append(args, filterArgs...)
	if !h.writeJobListTotal(w, r, fromWhere, args) {
		return
	}
	order := jobListOrder(r, "jobs_pending_review.created_at", "jobs_pending_review.suitability_score", "jobs_pending_review.job_id")
	if r.URL.Query().Get("sort") == "" {
		order = " ORDER BY jobs_pending_review.suitability_score DESC, jobs_pending_review.created_at DESC, jobs_pending_review.job_id DESC"
	}
	q := selectClause + fromWhere + order + " LIMIT ? OFFSET ?"
	args = append(args, limit, offset)

	rows, err := h.svc.DB.QueryContext(r.Context(), q, args...)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": err.Error()})
		return
	}
	defer func() { _ = rows.Close() }()

	out := make([]domain.PendingReview, 0)
	for rows.Next() {
		var p domain.PendingReview
		var createdStr string
		var halalJSON string
		if err := rows.Scan(
			&p.JobID, &p.Company, &p.Role, &p.Location, &p.Platform, &p.Link,
			&p.ResumePath, &p.CoverLetterPath,
			&p.SuitabilityScore, &p.SuitabilityReasoning, &p.DueDate, &p.PostedDate,
			&p.EasyApply, &halalJSON, &createdStr, &p.DocumentRefsJSON, &p.TargetRoleID, &p.TargetRoleTitle,
		); err != nil {
			log.Error().Err(err).Msg("top matches: scan row")
			continue
		}
		p.CreatedAt = logParseTime(createdStr, "created_at")
		if halalJSON != "" {
			var hv domain.HalalVerdict
			if json.Unmarshal([]byte(halalJSON), &hv) == nil {
				p.HalalVerdict = &hv
			}
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		log.Error().Err(err).Msg("top matches row iteration error")
		http.Error(w, msgQueryError, http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *JobHandlers) Stats(w http.ResponseWriter, r *http.Request) {
	userID := auth.UserIDFromCtx(r.Context())
	var stats domain.JobStats
	if err := h.svc.DB.QueryRowContext(r.Context(),
		"SELECT COUNT(*) FROM jobs_applied WHERE user_id = ?", userID).Scan(&stats.TotalApplied); err != nil {
		log.Error().Err(err).Msg("stats: total_applied query failed")
	}
	if err := h.svc.DB.QueryRowContext(r.Context(),
		"SELECT COUNT(*) FROM jobs_applied WHERE user_id = ? AND date(applied_at) = date('now')", userID).Scan(&stats.AppliedToday); err != nil {
		log.Error().Err(err).Msg("stats: applied_today query failed")
	}
	if err := h.svc.DB.QueryRowContext(r.Context(),
		"SELECT COUNT(*) FROM jobs_skipped WHERE user_id = ?", userID).Scan(&stats.TotalSkipped); err != nil {
		log.Error().Err(err).Msg("stats: total_skipped query failed")
	}
	if err := h.svc.DB.QueryRowContext(r.Context(),
		"SELECT COUNT(*) FROM jobs_skipped WHERE user_id = ? AND date(viewed_at) = date('now')", userID).Scan(&stats.SkippedToday); err != nil {
		log.Error().Err(err).Msg("stats: skipped_today query failed")
	}
	topThreshold := 7
	var gs domain.GeneralSettings
	if err := h.svc.Config.Get(userID, "general_settings", &gs); err == nil && gs.JobSuitabilityScore > 0 {
		topThreshold = gs.JobSuitabilityScore
	}
	if err := h.svc.DB.QueryRowContext(r.Context(),
		`SELECT COUNT(*) FROM jobs_pending_review WHERE user_id = ? AND suitability_score >= ? AND `+sqlVerifiedManualListing+` AND easy_apply = 0 AND NOT EXISTS (SELECT 1 FROM jobs_skipped s WHERE s.user_id=jobs_pending_review.user_id AND s.id=jobs_pending_review.job_id)`,
		userID, topThreshold).Scan(&stats.TopMatchesCount); err != nil {
		log.Error().Err(err).Msg("stats: top_matches_count query failed")
	}
	writeJSON(w, http.StatusOK, stats)
}

// GET /api/jobs/{job_id}
func (h *JobHandlers) GetJob(w http.ResponseWriter, r *http.Request) {
	userID := auth.UserIDFromCtx(r.Context())
	jobID := chi.URLParam(r, "job_id")

	var aj domain.AppliedJob
	var appliedStr string
	var ajHalal []byte
	err := h.svc.DB.QueryRowContext(r.Context(),
		`SELECT id,platform,company,role,COALESCE(location,''),link,
		        COALESCE(resume_path,''),COALESCE(cover_letter_path,''),
		        COALESCE(suitability_score,0),halal_verdict,applied_at
		 FROM jobs_applied WHERE id = ? AND user_id = ?`, jobID, userID,
	).Scan(&aj.ID, &aj.Platform, &aj.Company, &aj.Role, &aj.Location,
		&aj.Link, &aj.ResumePath, &aj.CoverLetterPath, &aj.SuitabilityScore, &ajHalal, &appliedStr)
	if err == nil {
		aj.AppliedAt = logParseTime(appliedStr, "applied_at")
		if len(ajHalal) > 0 {
			var v domain.HalalVerdict
			if json.Unmarshal(ajHalal, &v) == nil {
				aj.HalalVerdict = &v
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"id": jobID, "status": "applied", "applied_job": aj})
		return
	}

	var sj domain.SkippedJob
	var viewedStr string
	err = h.svc.DB.QueryRowContext(r.Context(),
		`SELECT id,platform,company,role,COALESCE(location,''),link,skip_reason,
		        CASE WHEN suitability_score = 0 AND skip_reason NOT LIKE 'score 0 < %' THEN NULL ELSE suitability_score END,COALESCE(suitability_reasoning,''),viewed_at
		 FROM jobs_skipped WHERE id = ? AND user_id = ?`, jobID, userID,
	).Scan(&sj.ID, &sj.Platform, &sj.Company, &sj.Role, &sj.Location,
		&sj.Link, &sj.SkipReason, &sj.SuitabilityScore, &sj.SuitabilityReasoning, &viewedStr)
	if err == nil {
		sj.ViewedAt = logParseTime(viewedStr, "viewed_at")
		writeJSON(w, http.StatusOK, map[string]any{"id": jobID, "status": "skipped", "skipped_job": sj})
		return
	}

	notFound(w, "job not found")
}

// DELETE /api/jobs/applied/{job_id}
func (h *JobHandlers) DeleteApplied(w http.ResponseWriter, r *http.Request) {
	userID := auth.UserIDFromCtx(r.Context())
	jobID := chi.URLParam(r, "job_id")
	res, err := h.svc.DB.ExecContext(r.Context(),
		`DELETE FROM jobs_applied WHERE id = ? AND user_id = ?`, jobID, userID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": err.Error()})
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		notFound(w, "job not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

// DELETE /api/jobs/skipped/{job_id}  (covers both Skipped and Cannot Apply)
func (h *JobHandlers) DeleteSkipped(w http.ResponseWriter, r *http.Request) {
	userID := auth.UserIDFromCtx(r.Context())
	jobID := chi.URLParam(r, "job_id")
	res, err := h.svc.DB.ExecContext(r.Context(),
		`DELETE FROM jobs_skipped WHERE id = ? AND user_id = ?`, jobID, userID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": err.Error()})
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		notFound(w, "job not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

// DELETE /api/jobs/pending-review/{job_id}  (covers Top Matches)
func (h *JobHandlers) DeletePendingReview(w http.ResponseWriter, r *http.Request) {
	userID := auth.UserIDFromCtx(r.Context())
	jobID := chi.URLParam(r, "job_id")

	tx, err := h.svc.DB.BeginTx(r.Context(), nil)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": err.Error()})
		return
	}
	defer tx.Rollback() //nolint:errcheck

	var company, role, location, platform, link, reasoning string
	var score int
	var halalVerdict *string
	err = tx.QueryRowContext(r.Context(),
		`SELECT company, role, COALESCE(location,''), platform, COALESCE(link,''),
		        suitability_score, COALESCE(suitability_reasoning,''), halal_verdict
		 FROM jobs_pending_review WHERE job_id = ? AND user_id = ?`, jobID, userID).
		Scan(&company, &role, &location, &platform, &link, &score, &reasoning, &halalVerdict)
	if err != nil {
		notFound(w, "job not found")
		return
	}

	if _, err = tx.ExecContext(r.Context(),
		`DELETE FROM jobs_pending_review WHERE job_id = ? AND user_id = ?`, jobID, userID); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": err.Error()})
		return
	}

	if _, err = tx.ExecContext(r.Context(),
		`INSERT OR IGNORE INTO jobs_skipped
		     (id, user_id, platform, company, role, location, link, skip_reason,
		      suitability_score, suitability_reasoning, halal_verdict, viewed_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, 'Manual skip', ?, ?, ?, datetime('now'))`,
		jobID, userID, platform, company, role, location, link, score, reasoning, halalVerdict); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": err.Error()})
		return
	}

	if err = tx.Commit(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

// POST /api/jobs/pending-review/{job_id}/mark-applied
func (h *JobHandlers) MarkApplied(w http.ResponseWriter, r *http.Request) {
	userID := auth.UserIDFromCtx(r.Context())
	jobID := chi.URLParam(r, "job_id")
	writeMarkedAppliedResponse(w, h.markAppliedAndReconcile(r.Context(), userID, jobID, false), "job not found in top matches")
}

// POST /api/jobs/pending-review/{job_id}/blacklist
func (h *JobHandlers) BlacklistCompany(w http.ResponseWriter, r *http.Request) {
	userID := auth.UserIDFromCtx(r.Context())
	jobID := chi.URLParam(r, "job_id")

	var company string
	err := h.svc.DB.QueryRowContext(r.Context(),
		`SELECT company FROM jobs_pending_review WHERE job_id = ? AND user_id = ?`,
		jobID, userID).Scan(&company)
	if err != nil {
		notFound(w, "job not found in top matches")
		return
	}

	var prefs domain.WorkPreferences
	_ = h.svc.Config.Get(userID, keyWorkPreferences, &prefs)

	already := false
	for _, c := range prefs.CompanyBlacklist {
		if strings.EqualFold(c, company) {
			already = true
			break
		}
	}
	if !already {
		prefs.CompanyBlacklist = append(prefs.CompanyBlacklist, company)
		if err := h.svc.Config.Set(userID, keyWorkPreferences, prefs); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"message": err.Error()})
			return
		}
	}

	_, _ = h.svc.DB.ExecContext(r.Context(),
		`DELETE FROM jobs_pending_review WHERE job_id = ? AND user_id = ?`, jobID, userID)
	writeJSON(w, http.StatusOK, map[string]string{"status": "blacklisted"})
}
