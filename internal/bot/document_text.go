package bot

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/go-rod/rod"
	"github.com/user/jobifai/internal/documents"
	"github.com/user/jobifai/internal/domain"
)

var errDocumentTextUnsupported = errors.New("approved cover has no structured text representation")

func coverLetterTextField(field SnapField) bool {
	if !writtenResponseField(field) {
		return false
	}
	label := strings.TrimSpace(strings.ToLower(field.Label))
	for _, suffix := range []string{"(optional)", "(required)"} {
		label = strings.TrimSpace(strings.TrimSuffix(label, suffix))
	}
	return strings.TrimSpace(strings.TrimRight(label, "*:")) == "cover letter"
}

// LinkedIn text letters use the same selected/generated document as uploads.
// SEEK's upload/editor switch retains its existing scoped upload adapter.
func (b *Bot) applicationDocumentTextResolver(lazy *lazyDocGen) func(context.Context, SnapField) (FieldResolution, bool, error) {
	return func(ctx context.Context, field SnapField) (FieldResolution, bool, error) {
		if b.cfg.Platform != domain.PlatformLinkedIn || b.cfg.Documents == nil || !coverLetterTextField(field) {
			return FieldResolution{}, false, nil
		}
		if lazy == nil {
			return FieldResolution{}, true, fmt.Errorf("%w: cover text has no application context", errAdaptiveDocumentReview)
		}
		ctx, cancel := context.WithTimeout(ctx, DefaultStepExecBounds().MaxStepDuration)
		defer cancel()
		if err := checkRecoveryBrowserGuard(ctx); err != nil {
			return FieldResolution{}, true, err
		}
		if err := b.ensureAnswerFactsCurrent(lazy); err != nil {
			return FieldResolution{}, true, err
		}
		lazy.applyCaps(documents.FormDocumentCapabilities{Detected: true, CoverRequired: field.Required, CoverOptional: !field.Required})
		previousContext := lazy.ctx
		lazy.ctx = ctx
		defer func() { lazy.ctx = previousContext }()
		_, cover := lazy.get()
		if lazy.policyBlocked() {
			return FieldResolution{}, true, fmt.Errorf("%w: %s", errAdaptiveDocumentReview, lazy.holdReason)
		}
		skip := FieldResolution{Ref: field.Ref, Source: SourceDocument, Action: ActionSkip}
		// A visible employer rejection makes an optional control effectively required.
		optional := !field.Required && field.ValidationErr == ""
		if cover == "" && optional {
			return skip, true, nil
		}
		body, err := b.applicationCoverBody(ctx, lazy, lazy.coverVersionID)
		if err != nil {
			if optional && errors.Is(err, errDocumentTextUnsupported) {
				b.log.Warn().Msg("documents: optional cover text omitted; selected document has no text representation")
				return skip, true, nil
			}
			return FieldResolution{}, true, err
		}
		if field.MaxChars > 0 && utf8.RuneCountInString(body) > field.MaxChars {
			if optional {
				b.log.Warn().Int("max_chars", field.MaxChars).Msg("documents: optional cover text omitted; approved wording exceeds the control limit")
				return skip, true, nil
			}
			return FieldResolution{}, true, fmt.Errorf("%w: approved cover text exceeds the control limit", errAdaptiveDocumentReview)
		}
		if field.ValidationErr != "" && field.rejectedValue != "" && strings.TrimSpace(body) == strings.TrimSpace(field.rejectedValue) {
			return FieldResolution{}, true, fmt.Errorf("%w: employer rejected this cover wording; do not replay it", errAdaptiveDocumentReview)
		}
		return FieldResolution{Ref: field.Ref, Source: SourceDocument, Action: ActionFill, Value: body, documentVersionID: lazy.coverVersionID}, true, nil
	}
}

func (b *Bot) applicationCoverBody(ctx context.Context, lazy *lazyDocGen, versionID string) (string, error) {
	if lazy == nil || b.cfg.Documents == nil || versionID == "" || versionID != lazy.coverVersionID {
		return "", fmt.Errorf("%w: approved cover version is unavailable or changed", errAdaptiveDocumentReview)
	}
	ref := lazy.pack.Cover
	if ref.ContentVersionID != "" && ref.ContentVersionID != versionID {
		return "", fmt.Errorf("%w: cover text does not match the application pack", errAdaptiveDocumentReview)
	}
	detail, err := b.cfg.Documents.GetVersion(ctx, b.cfg.UserID, versionID)
	if err != nil {
		return "", fmt.Errorf("%w: read approved cover: %w", errAdaptiveDocumentReview, err)
	}
	kind, _, err := b.cfg.Documents.Store.GetDocument(ctx, b.cfg.UserID, detail.DocumentID)
	if err != nil || kind != documents.KindCoverLetter {
		return "", fmt.Errorf("%w: cover document identity is unavailable or has another kind", errAdaptiveDocumentReview)
	}
	if detail.ContentKind != documents.ContentCoverText {
		return "", errDocumentTextUnsupported
	}
	var content documents.CoverContent
	if err := json.Unmarshal([]byte(detail.ContentJSON), &content); err != nil {
		return "", fmt.Errorf("%w: decode approved cover: %w", errAdaptiveDocumentReview, err)
	}
	if strings.TrimSpace(content.Body) == "" {
		return "", fmt.Errorf("%w: approved cover text is empty", errAdaptiveDocumentReview)
	}
	return content.Body, nil
}

func (b *Bot) fillApplicationDocumentText(ctx context.Context, page *rod.Page, lazy *lazyDocGen, field SnapField, resolution FieldResolution) FieldFillResult {
	if !coverLetterTextField(field) || resolution.Source != SourceDocument || resolution.Action != ActionFill {
		return FieldFillResult{Err: fmt.Errorf("%w: document text target changed", errAdaptiveDocumentReview)}
	}
	if err := checkRecoveryBrowserGuard(ctx); err != nil {
		return FieldFillResult{Err: err}
	}
	if err := b.ensureAnswerFactsCurrent(lazy); err != nil {
		return FieldFillResult{Err: err}
	}
	body, err := b.applicationCoverBody(ctx, lazy, resolution.documentVersionID)
	if err != nil {
		return FieldFillResult{Err: err}
	}
	if body != resolution.Value {
		return FieldFillResult{Err: fmt.Errorf("%w: approved cover wording changed", errAdaptiveDocumentReview)}
	}
	result := fillAdaptiveControl(ctx, page, field, body, b.currentProfile())
	if result.Filled && result.Err == nil {
		lazy.textCoverVersionID = resolution.documentVersionID
		lazy.textCoverDigest = sha256.Sum256([]byte(body))
	}
	return result
}

func (b *Bot) verifyApplicationDocumentText(ctx context.Context, lazy *lazyDocGen) error {
	if lazy == nil || lazy.textCoverVersionID == "" {
		return nil
	}
	body, err := b.applicationCoverBody(ctx, lazy, lazy.textCoverVersionID)
	if err != nil {
		return err
	}
	if sha256.Sum256([]byte(body)) != lazy.textCoverDigest {
		return fmt.Errorf("%w: filled cover text no longer matches the approved version", errAdaptiveDocumentReview)
	}
	return nil
}
