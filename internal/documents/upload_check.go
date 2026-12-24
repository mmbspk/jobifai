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
	defer func() { s.meterServerWork(ctx, userID, "pdf_verification", started, err == nil) }()
	lines, _, err := s.versionLines(ctx, userID, versionID, true)
	if err != nil {
		return err
	}
	for _, i := range VerifyPDF(data, lines, MaxVerifiedPDFBytes).Issues {
		if i.Severity == PDFReject {
			return fmt.Errorf("document PDF failed verification (%s): %s", i.Code, i.Message)
		}
		log.Warn().Str("version_id", versionID).Str("code", i.Code).Msg("documents: PDF verification warning before upload")
	}
	return nil
}
