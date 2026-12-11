-- +goose Up
ALTER TABLE host_enrollments RENAME TO devices;
ALTER TABLE devices
    ADD COLUMN kind TEXT NOT NULL DEFAULT 'host' CHECK (kind IN ('host', 'client')),
    ADD COLUMN capabilities INTEGER NOT NULL DEFAULT 0 CHECK (capabilities >= 0 AND (capabilities & 7) = capabilities),
    ADD CONSTRAINT devices_host_capabilities CHECK (kind = 'client' OR capabilities = 0);

-- +goose Down
-- Refuse rollback rather than silently deleting clients or converting them to hosts.
LOCK TABLE devices IN ACCESS EXCLUSIVE MODE;
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM devices WHERE kind = 'client') THEN
        RAISE EXCEPTION 'cannot roll back devices migration while client enrollments exist';
    END IF;
END;
$$;
-- +goose StatementEnd
ALTER TABLE devices DROP CONSTRAINT devices_host_capabilities, DROP COLUMN capabilities, DROP COLUMN kind;
ALTER TABLE devices RENAME TO host_enrollments;
