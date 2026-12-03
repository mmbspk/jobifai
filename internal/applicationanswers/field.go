package applicationanswers

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/user/jobifai/internal/domain"
)

func decodeReviewField(raw, originalContext string) (*domain.ApplicationAnswerField, error) {
	if raw == "" {
		return nil, nil
	}
	var field domain.ApplicationAnswerField
	if err := json.Unmarshal([]byte(raw), &field); err != nil {
		return nil, err
	}
	if field.Version == 0 {
		// Pre-migration reviews retain their immutable qualifiers in context_key.
		// The owned mapping supplies the control kind; prefer original choices and
		// limits over a subsequently refreshed mapping's conditions.
		field.Version = 1
		if originalContext != "" {
			var keys map[string]json.RawMessage
			_ = json.Unmarshal([]byte(originalContext), &keys)
			var original struct {
				Group, Help, InputType, Min, Max, Step, Pattern string
				Options, Values                                 []string
				Required                                        bool
				MaxChars                                        int
			}
			if err := json.Unmarshal([]byte(originalContext), &original); err == nil && keys["Options"] != nil {
				field.Options = original.Options
				field.OptionValues = original.Values
				field.Required = original.Required
				field.MaxChars = original.MaxChars
				field.MinValue = original.Min
				field.MaxValue = original.Max
				field.StepValue = original.Step
				field.Pattern = original.Pattern
				field.InputType = original.InputType
				field.Group = original.Group
				field.HelpText = original.Help
			}
		}
	}
	return &field, nil
}

func (s *Service) reviewFieldTx(ctx context.Context, tx *sql.Tx, userID, id string) (*domain.ApplicationAnswerField, error) {
	var raw, original string
	err := tx.QueryRowContext(ctx, `SELECT COALESCE(NULLIF(e.field_schema_json,''),m.field_conditions_json,''),r.context_key
 FROM application_answer_reviews r
 LEFT JOIN application_answer_encounters e ON e.id=(SELECT id FROM application_answer_encounters WHERE review_id=r.id AND user_id=r.user_id ORDER BY seq DESC LIMIT 1)
 LEFT JOIN form_field_mappings m ON m.id=e.mapping_id AND m.user_id=e.user_id AND m.schema_version=4
 WHERE r.id=? AND r.user_id=?`, id, userID).Scan(&raw, &original)
	if err != nil {
		return nil, err
	}
	return decodeReviewField(raw, original)
}
