package documents

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// MaxVerifiedPDFBytes bounds the PDF size accepted by verification.
const MaxVerifiedPDFBytes = 10 << 20

// versionLines returns the approved text of a resume or cover-letter version,
// in the order it is rendered, with any hyperlinks.
func (s *Service) versionLines(ctx context.Context, userID, versionID string) ([]string, []DocxLink, error) {
	_, _, p, err := s.Store.GetVersionRow(ctx, userID, versionID)
	if err != nil {
		return nil, nil, err
	}
	switch p.ContentKind {
	case ContentResumeJSON:
		var rc ResumeContent
		if err := json.Unmarshal([]byte(p.ContentJSON), &rc); err != nil {
			return nil, nil, err
		}
		return ResumeLines(&rc.Profile), ResumeLinks(&rc.Profile), nil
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
func (s *Service) DOCXBytes(ctx context.Context, userID, versionID string) ([]byte, error) {
	lines, links, err := s.versionLines(ctx, userID, versionID)
	if err != nil {
		return nil, err
	}
	return BuildDOCX(lines, links)
}

// VerifyVersionPDF checks the version's stored or reconstructed PDF against
// its approved text. It uses the existing artifact path, so it never creates a
// new billable render.
func (s *Service) VerifyVersionPDF(ctx context.Context, userID, versionID string) (PDFReport, error) {
	lines, _, err := s.versionLines(ctx, userID, versionID)
	if err != nil {
		return PDFReport{}, err
	}
	data, _, _, err := s.PDFBytes(ctx, userID, versionID)
	if err != nil {
		return PDFReport{}, err
	}
	return VerifyPDF(data, lines, MaxVerifiedPDFBytes), nil
}
