package documents

import (
	"bytes"
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"
)

// VersionUploadPayload is file bytes + metadata for platform upload.
type VersionUploadPayload struct {
	Data      []byte
	Filename  string
	MediaType string
}

// uploadFilename returns a version-scoped filename for platform uploads.
// Using a per-version name prevents the duplicate-filename guard from firing when the
// user already has a file with the same base name in the job-site library.
func uploadFilename(versionID, base, ext string) string {
	shortID := versionID
	if len(shortID) > 8 {
		shortID = shortID[:8]
	}
	if base == "" {
		base = "document"
	}
	return base + "_" + shortID + ext
}

// UploadPayloadForVersion returns bytes for upload (rendered PDF or original upload).
func (s *Service) UploadPayloadForVersion(ctx context.Context, userID, versionID string) (VersionUploadPayload, error) {
	_, _, p, err := s.Store.GetVersionRow(ctx, userID, versionID)
	if err != nil {
		return VersionUploadPayload{}, err
	}
	switch p.ContentKind {
	case ContentOriginalFileRef:
		raw, filename, mediaType, err := s.OriginalBytes(ctx, userID, versionID)
		if err != nil {
			return VersionUploadPayload{}, err
		}
		mediaType, err = s.verifyOriginal(ctx, userID, raw, filename, mediaType)
		if err != nil {
			return VersionUploadPayload{}, err
		}
		ext := filepath.Ext(filename)
		stem := strings.TrimSuffix(filepath.Base(filename), ext)
		return VersionUploadPayload{Data: raw, Filename: uploadFilename(versionID, stem, ext), MediaType: mediaType}, nil
	case ContentResumeJSON, ContentCoverText:
		pdf, _, _, err := s.PDFBytes(ctx, userID, versionID)
		if err != nil {
			return VersionUploadPayload{}, err
		}
		if err := s.checkUploadPDF(ctx, userID, versionID, pdf); err != nil {
			return VersionUploadPayload{}, err
		}
		base, ext := "resume", ".pdf"
		if p.ContentKind == ContentCoverText {
			base = "cover_letter"
		}
		return VersionUploadPayload{Data: pdf, Filename: uploadFilename(versionID, base, ext), MediaType: "application/pdf"}, nil
	default:
		return VersionUploadPayload{}, fmt.Errorf("unsupported content kind for upload")
	}
}

// Original attachments have no approved text to compare. Verify structure
// without converting, modifying or silently substituting a different version.
func (s *Service) verifyOriginal(ctx context.Context, owner string, raw []byte, name, media string) (string, error) {
	ext := strings.ToLower(filepath.Ext(name))
	want := map[string]string{".pdf": "application/pdf", ".doc": "application/msword",
		".docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document"}[ext]
	media = strings.ToLower(strings.TrimSpace(strings.SplitN(media, ";", 2)[0]))
	if want == "" || (media != "" && media != "application/octet-stream" && media != want) || len(raw) == 0 || len(raw) > MaxVerifiedPDFBytes {
		return "", fmt.Errorf("unsupported original attachment type or size")
	}
	switch ext {
	case ".pdf":
		start := time.Now()
		report := VerifyPDF(raw, nil, MaxVerifiedPDFBytes)
		s.meterServerWork(ctx, owner, "pdf_verification", start, !report.Rejected())
		if report.Rejected() {
			return "", fmt.Errorf("original PDF failed verification")
		}
	case ".docx":
		start := time.Now()
		lines, _, err := ReadDOCX(raw)
		ok := err == nil && len(lines) > 0
		s.meterServerWork(ctx, owner, "docx_verification", start, ok)
		if !ok {
			return "", fmt.Errorf("invalid original DOCX")
		}
	case ".doc":
		if !bytes.HasPrefix(raw, []byte{0xd0, 0xcf, 0x11, 0xe0, 0xa1, 0xb1, 0x1a, 0xe1}) || len(raw) < 512 {
			return "", fmt.Errorf("invalid original DOC container")
		}
	}
	return want, nil
}

// AllowedUploadMedia reports whether the platform accepts this MIME (basic PDF/DOC guard).
func AllowedUploadMedia(mediaType string, allowDocx bool) bool {
	mt := strings.ToLower(strings.TrimSpace(mediaType))
	switch {
	case mt == "application/pdf":
		return true
	case allowDocx && mt == "application/vnd.openxmlformats-officedocument.wordprocessingml.document":
		return true
	case mt == "application/msword":
		return allowDocx
	default:
		return false
	}
}
