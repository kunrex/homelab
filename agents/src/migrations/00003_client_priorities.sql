-- +goose Up
CREATE TABLE client_priorities (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    priority BIGINT NOT NULL UNIQUE CHECK (priority >= 0),
    device_ref UUID NOT NULL REFERENCES devices(id) ON DELETE CASCADE
);
CREATE INDEX client_priorities_device_ref_idx ON client_priorities (device_ref);

INSERT INTO client_priorities (priority, device_ref)
SELECT row_number() OVER (ORDER BY created_at, id) - 1, id
FROM devices
WHERE kind = 'client'
ORDER BY created_at, id;

-- +goose Down
DROP TABLE client_priorities;
