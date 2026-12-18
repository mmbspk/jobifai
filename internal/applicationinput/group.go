package applicationinput

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/user/jobifai/internal/answerkit"
	"github.com/user/jobifai/internal/domain"
	"github.com/user/jobifai/internal/questions"
)

// A group is a presentation hint. Each selected job still needs its own
// versioned answer transaction and retains its own waiter and retry state.
type GroupTarget struct {
	Key      string `json:"key"`
	JobID    string `json:"job_id"`
	Option   string `json:"option,omitempty"`
	Remember bool   `json:"remember,omitempty"`
}

func groupDigest(parts ...any) string {
	b, err := json.Marshal(parts)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

func answerGroup(user string, r domain.ApplicationInputRequest) *domain.ApplicationInputGroup {
	if user == "" || r.ReviewReason != domain.ApplicationAnswerMissingFactReason || r.Kind != domain.ApplicationInputMissingInformation || len(r.Jobs) != 1 || r.Jobs[0].JobID == "" {
		return nil
	}
	if r.State != domain.ApplicationInputWaiting && r.State != domain.ApplicationInputDeferred {
		return nil
	}
	g := groupControl(user, r.Country, r.Question, r.Field)
	if g != nil {
		g.CanRemember = r.EmployerScope != "" && strings.TrimSpace(r.Jobs[0].Employer) != ""
	}
	return g
}

// IndependentReview keeps new groupable controls on separate per-job
// reviews, even when their catalog key and employer are identical.
func IndependentReview(question string, f *domain.ApplicationAnswerField) bool {
	return groupControl("", "", question, f) != nil
}

func groupControl(user, country, question string, f *domain.ApplicationAnswerField) *domain.ApplicationInputGroup {
	if f == nil || f.Validate() != nil || f.Truncated || f.Group != "" || f.HelpText != "" || f.Pattern != "" {
		return nil
	}
	sem := questions.Describe(question, f.HelpText)
	if sem.Key() == "" {
		return nil
	}
	req := sem.Requirement
	shape := *f
	shape.Options, shape.OptionValues = nil, nil
	var keys []string
	switch f.Type {
	case "radio", "select":
		if len(f.Options) < 2 || len(f.Options) > 50 || len(f.OptionValues) > 0 && len(f.OptionValues) != len(f.Options) {
			return nil
		}
		switch req.Concept {
		case "notice", "travel", "relocation.willing":
		default:
			return nil
		}
		opts, ok := questions.DeriveOptionMeanings(req, f.Options)
		if !ok {
			return nil
		}
		for _, opt := range opts {
			if opt.Decline || opt.Meaning.Validate() != nil {
				return nil
			}
			if req.Concept == "notice" {
				if opt.Meaning.Kind != answerkit.Number || opt.Meaning.Unit == "" {
					return nil
				}
			} else if opt.Meaning.Kind != answerkit.Boolean {
				return nil
			}
			key := groupDigest(opt.Meaning)
			if key == "" || slices.Contains(keys, key) {
				return nil
			}
			keys = append(keys, key)
		}
		shape.Type = "choice"
	case "text", "textarea", "number", "date":
		if len(f.Options)+len(f.OptionValues) != 0 {
			return nil
		}
		switch req.Concept {
		case "notice", "working_hours":
			if f.Type == "date" || f.Type == "number" && req.Unit == "" {
				return nil
			}
		case "contact.city":
			if f.Type != "text" {
				return nil
			}
		case "start_date":
			if f.Type != "date" {
				return nil
			}
		default:
			return nil
		}
		if f.Type == "text" && f.InputType != "" && f.InputType != "text" {
			return nil
		}
	default:
		return nil
	}
	canonical := slices.Clone(keys)
	slices.Sort(canonical)
	return &domain.ApplicationInputGroup{Key: groupDigest("group-v1", user, sem.Key(), country, shape, canonical), Options: keys}
}

func groupedConfirmation(user string, r domain.ApplicationInputRequest, b AnswerRequest) (*domain.AnswerMeaningConfirmation, error) {
	g := answerGroup(user, r)
	target := b.Group
	if g == nil || target.Key != g.Key || target.JobID != r.Jobs[0].JobID {
		return nil, ErrConflict
	}
	if b.Reuse != nil || b.Selections != nil || b.PermissionDecisions != nil {
		return nil, ErrInvalidInput
	}
	value, err := r.Field.Canonicalize(b.Answer)
	if err != nil {
		return nil, err
	}
	if len(g.Options) > 0 {
		i := slices.Index(g.Options, target.Option)
		if i < 0 || value != r.Field.Options[i] {
			return nil, ErrConflict
		}
	} else if target.Option != "" {
		return nil, ErrInvalidInput
	}
	if !target.Remember {
		return nil, nil
	}
	if !g.CanRemember {
		return nil, ErrInvalidInput
	}
	return &domain.AnswerMeaningConfirmation{Scope: "employer", Meaning: domain.AnswerMeaning{Kind: "fact", Statement: "Question: " + r.Question + "\nConfirmed answer: " + value}}, nil
}

// ConfirmWithin runs this check before committing the review. Timeout alone
// leaves a deferred target answerable. A replaced or terminal link cannot win.
func checkGroupLink(ctx context.Context, tx *sql.Tx, user, id string, target *GroupTarget) (bool, error) {
	var count, selected, live int
	err := tx.QueryRowContext(ctx, `SELECT count(*),count(CASE WHEN job_id=? AND state IN ('waiting','deferred') THEN 1 END),count(CASE WHEN live=1 THEN 1 END) FROM application_input_jobs WHERE user_id=? AND request_id=? AND state NOT IN ('resumed','retried','submitted')`, target.JobID, user, id).Scan(&count, &selected, &live)
	if err != nil {
		return false, err
	}
	if count != 1 || selected != 1 {
		return false, ErrConflict
	}
	return live == 1, nil
}
