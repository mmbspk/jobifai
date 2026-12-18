package applicationinput

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/user/jobifai/internal/domain"
)

// Only independent affirmative options can use individual saved decisions.
// The result is a preview, never permission to submit without confirmation.
func permissionPreview(ctx context.Context, q queryer, user string, r domain.ApplicationInputRequest) ([]string, error) {
	f := r.Field
	if r.Kind != domain.ApplicationInputPermission || f == nil || f.Type != "checkbox" || f.Version != 1 || f.Truncated || f.HelpText != "" || f.Group != "" || len(f.Options) < 2 || r.EmployerScope == "" {
		return nil, nil
	}
	switch strings.ToLower(strings.TrimSpace(r.Question)) {
	case "which verification methods do you authorize?", "which verification methods do you authorise?", "which verification methods do you consent to?":
	default:
		return nil, nil
	}
	indices := map[string]int{}
	for i, label := range f.Options {
		method := map[string]string{"background check": "background_check", "reference check": "reference_check", "government-issued id check": "identity_document", "biometric verification": "facial_biometrics", "facial verification": "facial_biometrics"}[strings.ToLower(strings.TrimSpace(label))]
		if _, dup := indices[method]; dup || method == "" {
			return nil, nil
		}
		indices[method] = i
	}
	rows, err := q.QueryContext(ctx, `SELECT id,revision,original_json,meaning_json,scope_json FROM confirmed_application_answers WHERE user_id=? AND status='active' AND review_id<>?`, user, r.ReviewID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	decisions := make([]string, len(indices))
	var records []domain.ConfirmedApplicationAnswer
	for rows.Next() {
		var original, meaning, scope []byte
		a := domain.ConfirmedApplicationAnswer{Status: "active"}
		if err := rows.Scan(&a.ID, &a.Revision, &original, &meaning, &scope); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(original, &a.Original); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(meaning, &a.Meaning); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(scope, &a.Scope); err != nil {
			return nil, err
		}
		// Existing single-method employer shortcuts may still be previewed.
		// This local copy never grants runtime authority or changes stored scope.
		if a.Meaning.PolicyVersion == 0 && a.Scope.Level == "employer" && a.Meaning.Kind == "verification_consent" {
			a.Meaning.PolicyVersion = domain.PermissionVersion
		}
		records = append(records, a)
	}
	now := time.Now()
	for method, i := range indices {
		d := domain.ResolvePermission(domain.PermissionTarget{Method: method, Employer: r.EmployerScope, Country: r.Country}, records, now)
		if d.Decision != "ask" {
			decisions[i] = d.Decision
		}
	}
	return decisions, rows.Err()
}

func validateSelections(ctx context.Context, q queryer, user string, r domain.ApplicationInputRequest, b AnswerRequest) error {
	preview, err := permissionPreview(ctx, q, user, r)
	if err != nil {
		return err
	}
	if b.PermissionDecisions != nil && !slices.Equal(preview, b.PermissionDecisions) {
		return ErrConflict
	}
	if preview == nil && b.Selections == nil {
		return nil
	}
	labels, err := r.Field.SelectionLabels(b.Answer)
	if err != nil || b.Selections != nil && !slices.Equal(labels, b.Selections) {
		return ErrInvalidInput
	}
	for i, d := range preview {
		selected := slices.Contains(labels, r.Field.Options[i])
		if d == "decline" && selected || b.PermissionDecisions != nil && d == "allow" && !selected {
			return ErrConflict
		}
	}
	return nil
}
