-- +goose Up
ALTER TABLE application_answer_imports ADD COLUMN source TEXT NOT NULL DEFAULT 'cv' CHECK (source IN ('cv', 'linkedin'));

-- +goose Down
ALTER TABLE application_answer_imports DROP COLUMN source;
