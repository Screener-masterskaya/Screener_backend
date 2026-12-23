-- +goose Up
CREATE TABLE agent_idempotency_keys (
    owner_user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    idempotency_key text NOT NULL CHECK (char_length(idempotency_key) BETWEEN 1 AND 255),
    request_fingerprint text NOT NULL CHECK (request_fingerprint <> ''),
    status text NOT NULL CHECK (status IN ('in_progress', 'completed')),
    response_status integer,
    response_body jsonb,
    created_at timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP,
    expires_at timestamptz NOT NULL,
    CONSTRAINT agent_idempotency_keys_response_state CHECK (
        (status = 'in_progress' AND response_status IS NULL AND response_body IS NULL)
            OR (status = 'completed' AND response_status IS NOT NULL AND response_body IS NOT NULL)
    ),
    PRIMARY KEY (owner_user_id, idempotency_key)
);

CREATE INDEX agent_idempotency_keys_expires_idx ON agent_idempotency_keys (expires_at);

-- +goose Down
DROP TABLE agent_idempotency_keys;
