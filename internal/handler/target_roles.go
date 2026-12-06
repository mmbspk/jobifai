package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/user/jobifai/internal/auth"
	"github.com/user/jobifai/internal/config"
	"github.com/user/jobifai/internal/documents"
	"github.com/user/jobifai/internal/domain"
)

type roleAttachmentStore interface {
	SetRoleAttachment(context.Context, string, string, string, string, *string) error
}

func writeTargetRoleError(w http.ResponseWriter, err error) bool {
	status := 0
	switch {
	case errors.Is(err, config.ErrTargetRoleConflict):
		status = http.StatusConflict
	case errors.Is(err, config.ErrTargetRoleLimit), errors.Is(err, config.ErrTargetRoleInvalid):
		status = http.StatusUnprocessableEntity
	case errors.Is(err, domain.ErrNotFound):
		status = http.StatusNotFound
	}
	if status == 0 {
		return false
	}
	writeJSON(w, status, map[string]string{"message": err.Error()})
	return true
}

type roleAttachmentRequest struct {
	Kind              string  `json:"kind"`
	VersionID         string  `json:"content_version_id"`
	ExpectedVersionID *string `json:"expected_version_id"`
}

func (h *SettingsHandlers) RoleAttachmentSet(w http.ResponseWriter, r *http.Request) {
	store, ok := h.svc.Config.(roleAttachmentStore)
	if !ok {
		writeJSON(w, 503, map[string]string{"message": "role documents unavailable"})
		return
	}
	var req roleAttachmentRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeJSON(w, 400, map[string]string{"message": "invalid JSON"})
		return
	}
	if err := store.SetRoleAttachment(r.Context(), auth.UserIDFromCtx(r.Context()), chi.URLParam(r, "role_id"), req.Kind, strings.TrimSpace(req.VersionID), req.ExpectedVersionID); err != nil {
		if !writeTargetRoleError(w, err) {
			writeJSON(w, 500, map[string]string{"message": "could not attach document"})
		}
		return
	}
	okMsg(w, "role document saved")
}
func (h *SettingsHandlers) RoleAttachmentUpload(w http.ResponseWriter, r *http.Request) {
	store, ok := h.svc.Config.(roleAttachmentStore)
	if !ok || h.svc.Documents == nil {
		writeJSON(w, 503, map[string]string{"message": "role documents unavailable"})
		return
	}
	userID, roleID := auth.UserIDFromCtx(r.Context()), chi.URLParam(r, "role_id")
	var prefs domain.WorkPreferences
	if err := config.GetContext(r.Context(), h.svc.Config, userID, keyWorkPreferences, &prefs); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			notFound(w, "target role not found")
			return
		}
		writeJSON(w, 500, map[string]string{"message": "could not read roles"})
		return
	}
	prefs.NormalizeTargetRoles()
	found := false
	for _, role := range prefs.TargetRoles {
		if role.ID == roleID {
			found = true
		}
	}
	if !found {
		notFound(w, "target role not found")
		return
	}
	const maxFileSize = 16 << 20
	r.Body = http.MaxBytesReader(w, r.Body, maxFileSize+(1<<20))
	if err := r.ParseMultipartForm(maxFileSize); err != nil {
		writeJSON(w, 400, map[string]string{"message": "upload a file up to 16 MB"})
		return
	}
	defer func() { _ = r.MultipartForm.RemoveAll() }()
	kind := r.FormValue("kind")
	if kind != documents.KindResume && kind != documents.KindCoverLetter {
		writeJSON(w, 400, map[string]string{"message": "choose resume or cover letter"})
		return
	}
	f, fh, err := r.FormFile("file")
	if err != nil {
		writeJSON(w, 400, map[string]string{"message": "file required"})
		return
	}
	defer func() { _ = f.Close() }()
	raw, err := io.ReadAll(io.LimitReader(f, maxFileSize+1))
	if err != nil || len(raw) == 0 || len(raw) > maxFileSize {
		writeJSON(w, 400, map[string]string{"message": "upload a non-empty file up to 16 MB"})
		return
	}
	ext := strings.ToLower(filepath.Ext(fh.Filename))
	media := ""
	switch ext {
	case ".pdf":
		if bytes.HasPrefix(bytes.TrimSpace(raw), []byte("%PDF-")) {
			media = "application/pdf"
		}
	case ".docx":
		if bytes.HasPrefix(raw, []byte("PK")) {
			media = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
		}
	case ".txt":
		if !bytes.ContainsRune(raw, 0) {
			media = "text/plain"
		}
	}
	if media == "" {
		writeJSON(w, 400, map[string]string{"message": "use a PDF, DOCX or text file with matching file content"})
		return
	}
	if kind == documents.KindCoverLetter {
		text := string(raw)
		if ext != ".txt" {
			if h.svc.FileToText == nil {
				writeJSON(w, 503, map[string]string{"message": "cover letter validation unavailable"})
				return
			}
			text, err = h.svc.FileToText(bytes.NewReader(raw), fh.Filename)
			if err != nil {
				writeJSON(w, 422, map[string]string{"message": "could not read cover letter text; upload a readable PDF, DOCX or text file"})
				return
			}
		}
		if err := domain.ValidateReusableCover(text); err != nil {
			writeJSON(w, 422, map[string]string{"message": err.Error()})
			return
		}
	}
	if guard := h.svc.Documents.WorkGuard; guard != nil {
		if err := guard.BeginWork(r.Context(), userID); err != nil {
			writeJSON(w, 503, map[string]string{"message": "document storage busy"})
			return
		}
		defer guard.EndWork(userID)
	}
	version, err := h.svc.Documents.StoreOriginalUploadForKind(r.Context(), userID, filepath.Base(fh.Filename), media, kind, bytes.NewReader(raw))
	if err != nil {
		writeJSON(w, 500, map[string]string{"message": "could not store document"})
		return
	}
	var expected *string
	if values, ok := r.MultipartForm.Value["expected_version_id"]; ok && len(values) > 0 {
		expected = &values[0]
	}
	if err := store.SetRoleAttachment(r.Context(), userID, roleID, kind, version, expected); err != nil {
		status := http.StatusConflict
		writeJSON(w, status, map[string]string{"message": "Uploaded to Documents, but not attached: " + err.Error(), "content_version_id": version})
		return
	}
	writeDocumentVersionCreated(w, version, nil)
}
