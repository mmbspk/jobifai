package documents

import (
	"context"
	"fmt"
	"time"

	"github.com/rs/zerolog/log"
)

// checkUploadPDF verifies the bytes about to be uploaded. Any finding a
// destination would refuse (rejection severity) stops the upload with the
// reason. Warnings depend on the destination's parser, so they are logged and
// remain available through VerifyVersionPDF.
func (s *Service) checkUploadPDF(ctx context.Context, userID, versionID string, data []byte) (err error) {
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
		return err
	}
	lines, _, err := versionLinesForVersion(version, true)
	if err != nil {
		return err
	}
	report, cacheHit := s.verifyPDFWithCache(userID, data, lines, version)
	for _, i := range report.Issues {
		if i.Severity == PDFReject {
			return fmt.Errorf("document PDF failed verification (%s): %s", i.Code, i.Message)
		}
		log.Warn().Str("version_id", versionID).Str("code", i.Code).Msg("documents: PDF verification warning before upload")
	}
	return nil
}
