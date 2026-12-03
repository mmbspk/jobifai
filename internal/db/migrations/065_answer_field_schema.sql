-- +goose Up
ALTER TABLE application_answer_encounters ADD COLUMN field_schema_json TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE application_answer_encounters DROP COLUMN field_schema_json;
