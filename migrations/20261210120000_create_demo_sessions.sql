-- +goose Up
ALTER TABLE users
    ADD COLUMN email text,
    ADD COLUMN password_hash text,
    ADD COLUMN is_demo boolean NOT NULL DEFAULT false;

CREATE SEQUENCE demo_user_number_seq;

CREATE TABLE demo_sessions (
    token_hash bytea PRIMARY KEY CHECK (octet_length(token_hash) = 32),
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    expires_at timestamptz NOT NULL
);

CREATE INDEX demo_sessions_user_id_idx ON demo_sessions (user_id);

-- +goose Down
DROP TABLE demo_sessions;
DROP SEQUENCE demo_user_number_seq;
ALTER TABLE users
    DROP COLUMN is_demo,
    DROP COLUMN password_hash,
    DROP COLUMN email;
