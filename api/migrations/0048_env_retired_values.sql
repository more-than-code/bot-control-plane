-- Retired secret values (api-v1 v1.74, spec docs/spec-retired-secret-redaction.md,
-- DD 89hd): when a write replaces or removes a secret env value, the old
-- sealed material is kept here so the old value stays redacted while a
-- running container may still hold it. Applied only by
-- `bot-api-server --migrate` (SET ROLE deploybot_owner). The matching
-- rollback is 0048_env_retired_values.down.sql. --migrate does not apply
-- *.down.sql. (No semicolon or apostrophe in these comments: splitSQL does
-- not skip comments.)
--
-- A row keeps the original AAD (project, set, key), so it opens as the
-- value did. No foreign key to app.env_sets: a deleted set must outlive
-- its values here. Rows are pruned once no image entry of the project
-- still runs a copy from before retired_at.
--
-- A trigger on app.env_values does the retiring, so every write that
-- replaces or removes a secret value retires it in its own transaction:
-- a typed edit, Regenerate, a set replace or merge, a key or set delete,
-- a confirmed MCP change, a filled value request, a private set sync and
-- the cascade of a set delete. A placeholder (needs_value) and a plain
-- value are never retired. The trigger is deferred to commit and compares
-- with the final rows, so a write that keeps the ciphertext (reveal_pending,
-- or a set replace that deletes and inserts the same material) retires
-- nothing. A hard delete of the project retires nothing (its rows would go
-- with it).

CREATE TABLE app.env_retired_values (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    project_id uuid NOT NULL REFERENCES app.projects (id) ON DELETE CASCADE,
    set_name text NOT NULL,
    key text NOT NULL,
    nonce bytea NOT NULL,
    ciphertext bytea NOT NULL,
    key_version integer NOT NULL,
    generated boolean NOT NULL,
    retired_at timestamptz NOT NULL
);

CREATE INDEX env_retired_values_project ON app.env_retired_values (project_id, retired_at);

REVOKE ALL ON TABLE app.env_retired_values FROM deploybot_api;

GRANT SELECT, INSERT, DELETE ON TABLE app.env_retired_values TO deploybot_api;

CREATE FUNCTION app.env_values_retire()
RETURNS trigger
LANGUAGE plpgsql
SET search_path = pg_catalog, app
AS $fn$
BEGIN
    IF OLD.is_secret AND NOT OLD.needs_value AND OLD.ciphertext IS NOT NULL
       AND NOT EXISTS (
           SELECT 1 FROM app.env_values v
           WHERE v.project_id = OLD.project_id AND v.set_name = OLD.set_name
             AND v.key = OLD.key AND v.is_secret AND v.ciphertext = OLD.ciphertext)
       AND EXISTS (SELECT 1 FROM app.projects WHERE id = OLD.project_id) THEN
        INSERT INTO app.env_retired_values (project_id, set_name, key, nonce, ciphertext, key_version, generated, retired_at)
        VALUES (OLD.project_id, OLD.set_name, OLD.key, OLD.nonce, OLD.ciphertext, OLD.key_version, OLD.generated, clock_timestamp());
    END IF;
    RETURN NULL;
END
$fn$;

REVOKE ALL ON FUNCTION app.env_values_retire() FROM PUBLIC;

CREATE CONSTRAINT TRIGGER env_values_retire
AFTER UPDATE OR DELETE ON app.env_values
DEFERRABLE INITIALLY DEFERRED
FOR EACH ROW EXECUTE FUNCTION app.env_values_retire();
