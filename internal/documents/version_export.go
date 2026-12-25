package documents

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/rs/zerolog/log"
)

// ServerWorkRecorder stores measured local processing with no rate and no charge.
type ServerWorkRecorder interface {
	RecordServerWork(ctx context.Context, userID, operationID, category string, duration time.Duration, success bool) error
}

func (s *Service) meterServerWork(ctx context.Context, userID, category string, started time.Time, ok bool) {
	if s.ServerWork == nil {
		return
	}
	op := category + ":" + uuid.NewString()
	if err := s.ServerWork.RecordServerWork(ctx, userID, op, category, time.Since(started), ok); err != nil {
		log.Warn().Err(err).Str("category", category).Msg("documents: server work metering failed")
	}
}

// MaxVerifiedPDFBytes bounds the PDF size accepted by verification.
const MaxVerifiedPDFBytes = 10 << 20

// versionLines returns the approved text of a resume or cover-letter version,
// in the order it is rendered, with any hyperlinks.
func (s *Service) versionLines(ctx context.Context, userID, versionID string, forPDF bool) ([]string, []DocxLink, error) {
	_, _, p, err := s.Store.GetVersionRow(ctx, userID, versionID)
	if err != nil {
		return nil, nil, err
	}
	return versionLinesForVersion(p, forPDF)
}

func versionLinesForVersion(p InsertVersionParams, forPDF bool) ([]string, []DocxLink, error) {
	var err error
	switch p.ContentKind {
	case ContentResumeJSON:
		var rc ResumeContent
		if err := json.Unmarshal([]byte(p.ContentJSON), &rc); err != nil {
			return nil, nil, err
		}
		var snap RenderSnapshot
		if p.RenderSnapshotJSON != "" {
			snap, err = ParseRenderSnapshot(p.RenderSnapshotJSON)
			if err != nil {
				return nil, nil, err
			}
		}
		if forPDF {
			tokens, err := resumePDFTokensInOrder(&rc.Profile, snap.SectionOrder)
			return tokens, nil, err
		}
		lines, err := resumeDOCXLinesInOrder(&rc.Profile, snap.SectionOrder)
		return lines, ResumeLinks(&rc.Profile), err
	case ContentCoverText:
		var cc CoverContent
		if err := json.Unmarshal([]byte(p.ContentJSON), &cc); err != nil {
			return nil, nil, err
		}
		var lines []string
		for _, l := range strings.Split(cc.Body, "\n") {
			if l = strings.TrimSpace(l); l != "" {
				lines = append(lines, l)
			}
		}
		return lines, nil, nil
	default:
		return nil, nil, fmt.Errorf("only resumes and cover letters can be exported as DOCX or verified")
	}
}

// DOCXBytes builds an editable DOCX from the same content that is rendered to
// PDF. It is local computation: no provider call, render or charge.
func (s *Service) DOCXBytes(ctx context.Context, userID, versionID string) (data []byte, err error) {
	started := time.Now()
	defer func() { s.meterServerWork(ctx, userID, "docx_export", started, err == nil) }()
	lines, links, err := s.versionLines(ctx, userID, versionID, false)
	if err != nil {
		return nil, err
	}
	return BuildDOCX(lines, links)
}

// VerifyVersionPDF checks the version's stored or reconstructed PDF against
// its approved text. It uses the existing artifact path, so it never creates a
// new billable render.
func (s *Service) VerifyVersionPDF(ctx context.Context, userID, versionID string) (_ PDFReport, err error) {
	started := time.Now()
	category := "pdf_verification"
	cacheHit := false
	defer func() {
		if cacheHit {
			category = "pdf_verification_cache_hit"
		}
		s.meterServerWork(ctx, userID, category, started, err == nil)
	}()
	_, _, version, err := s.Store.GetVersionRow(ctx, userID, versionID)
	if err != nil {
		return PDFReport{}, err
	}
	lines, _, err := versionLinesForVersion(version, true)
	if err != nil {
		return PDFReport{}, err
	}
	data, _, _, err := s.PDFBytes(ctx, userID, versionID)
	if err != nil {
		return PDFReport{}, err
	}
	report, cacheHit := s.verifyPDFWithCache(userID, data, lines, version)
	return report, nil
}
