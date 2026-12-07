package documents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
)

// CompleteInitialRender retries a failed first render from the immutable saved
// content/provenance. Successful or retention-evicted versions keep the normal
// PDFBytes path. This does not generate AI content or create another version.
func (s *Service) CompleteInitialRender(ctx context.Context, userID, versionID string) error {
	return s.withWork(ctx, userID, func() error {
		_, _, p, err := s.Store.GetVersionRow(ctx, userID, versionID)
		if err != nil {
			return err
		}
		if p.Reconstructible {
			return nil
		}
		if _, _, err := s.Store.ArtifactForVersion(ctx, userID, versionID); err == nil {
			return nil
		} else if !errors.Is(err, ErrNotFound) {
			return err
		}
		if p.CSSSnapshot == "" || p.RenderSnapshotJSON == "" {
			return fmt.Errorf("saved content is missing its rendering provenance")
		}
		snapshot, err := ParseRenderSnapshot(p.RenderSnapshotJSON)
		if err != nil {
			return err
		}
		if err := AssertSupportedRenderer(p.RendererVersion); err != nil {
			return err
		}
		if err := AssertSupportedRenderer(snapshot.RendererVersion); err != nil {
			return err
		}
		if s.Biller != nil {
			if err := s.Biller.BeforeRender(ctx, userID); err != nil {
				return err
			}
		}
		switch p.ContentKind {
		case ContentResumeJSON:
			var content ResumeContent
			if err := json.Unmarshal([]byte(p.ContentJSON), &content); err != nil {
				return err
			}
			_, err = s.resumeBillAndLink(ctx, userID, versionID, true, &content.Profile, p.StyleName, p.CSSSnapshot, RenderOptsFromSnapshot(snapshot))
		case ContentCoverText:
			var content CoverContent
			if err := json.Unmarshal([]byte(p.ContentJSON), &content); err != nil {
				return err
			}
			_, err = s.coverBillAndLink(ctx, userID, versionID, true, content.Body, p.StyleName, p.CSSSnapshot)
		default:
			return fmt.Errorf("this document cannot be rendered from saved content")
		}
		return err
	})
}
