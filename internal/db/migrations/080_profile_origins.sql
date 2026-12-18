-- +goose Up
-- Empty import_id is the current saved map. Drafts hold only paths and hashes.
CREATE TABLE profile_origins (
 user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 import_id TEXT NOT NULL,
 origins_json TEXT NOT NULL,
 PRIMARY KEY(user_id,import_id)
);

-- +goose Down
DROP TABLE profile_origins;
