-- +goose Up
CREATE TABLE IF NOT EXISTS host_enrollments (
    id UUID PRIMARY KEY,
    name TEXT NOT NULL,
    credential_hash BYTEA NOT NULL UNIQUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE host_enrollments;
