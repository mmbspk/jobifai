-- +goose Up
ALTER TABLE user_documents ADD COLUMN job_title TEXT NOT NULL DEFAULT '';
ALTER TABLE user_documents ADD COLUMN company TEXT NOT NULL DEFAULT '';
ALTER TABLE user_documents ADD COLUMN job_id TEXT NOT NULL DEFAULT '';
ALTER TABLE user_documents ADD COLUMN job_url TEXT NOT NULL DEFAULT '';
CREATE INDEX idx_user_documents_page ON user_documents(user_id,updated_at DESC,id DESC) WHERE deleted_at IS NULL;
-- +goose Down
DROP INDEX idx_user_documents_page;
ALTER TABLE user_documents DROP COLUMN job_url;
ALTER TABLE user_documents DROP COLUMN job_id;
ALTER TABLE user_documents DROP COLUMN company;
ALTER TABLE user_documents DROP COLUMN job_title;
