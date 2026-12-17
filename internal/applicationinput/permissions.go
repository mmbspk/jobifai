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
	rows, err := q.QueryContext(ctx, `SELECT original_json,meaning_json,scope_json FROM confirmed_application_answers WHERE user_id=? AND status='active' AND review_id<>?`, user, r.ReviewID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	decisions := make([]string, len(indices))
	today := time.Now().UTC().Format(time.DateOnly)
	for rows.Next() {
		var original, meaning, scope []byte
		if err := rows.Scan(&original, &meaning, &scope); err != nil {
			return nil, err
		}
		var o domain.ConfirmedAnswerOriginal
		var m domain.AnswerMeaning
		var s domain.AnswerReuseScope
		if json.Unmarshal(original, &o) != nil || json.Unmarshal(meaning, &m) != nil || json.Unmarshal(scope, &s) != nil {
			continue
		}
		if s.Level != "employer" || s.Employer != r.EmployerScope || s.Employer != o.Employer || s.Country != r.Country || s.Country != o.Country || s.JobID != "" || len(s.ExactJobs) > 0 || s.Platform != "" {
			continue
		}
		if m.Kind != "verification_consent" || m.Conditions != "" || len(m.Methods) != 1 || m.Statement != "Question: "+o.Question+"\nConfirmed answer: "+o.Answer {
			continue
		}
		if m.ValidUntil != "" {
			if _, err := time.Parse(time.DateOnly, m.ValidUntil); err != nil || m.ValidUntil < today {
				continue
			}
		}
		method := verificationShortcut(domain.ApplicationInputRequest{Kind: r.Kind, Question: o.Question, Field: o.Field})
		i, ok := indices[method]
		if !ok || method != m.Methods[0] || m.Decision == "" || map[string]string{"Yes": "allow", "No": "decline"}[o.Answer] != m.Decision {
			continue
		}
		// A saved refusal always blocks a positive preselection.
		if decisions[i] != "decline" {
			decisions[i] = m.Decision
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
