-- +goose Up
CREATE TABLE role_document_generation_requests (
 user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 request_key TEXT NOT NULL,
 input_hash TEXT NOT NULL,
 version_id TEXT NOT NULL DEFAULT '',
 lease_owner TEXT NOT NULL DEFAULT '',
 lease_until INTEGER NOT NULL DEFAULT 0,
 PRIMARY KEY (user_id, request_key)
);
-- +goose Down
DROP TABLE role_document_generation_requests;
