-- Copies of a volume between two hosts (api-v1 v1.141, spec
-- docs/spec-volume-copy.md, DD tus7). Applied only by
-- `bot-api-server --migrate` (SET ROLE deploybot_owner). The matching rollback
-- is 0085_volume_copies.down.sql. (No semicolon or apostrophe in these
-- comments: splitSQL does not skip comments.)
--
-- volume_copy_requests: what an agent asks for and the person approves, as
-- database_requests. id_hash is the SHA-256 of the id in the link.
--
-- volume_copies: one approved copy. old_side and new_side say how far the
-- container on each host is: its public key, state, reason and counts, never
-- a file name. The tokens are stored as SHA-256. signing_key is the public
-- half of the key made for this copy only, and certificate the one that it
-- signed. No private key is in either table. target is what the copy did to
-- the new volume. A copy is open until the route, both containers and the
-- marker are confirmed gone and the services it stopped are settled.
--
-- image_deploys.volumes: the volumes of the container that a deploy or
-- rollback starts, so that a copy knows who uses one. NULL is a row from
-- before this migration.

CREATE TABLE app.volume_copy_requests (
    id_hash bytea PRIMARY KEY,
    user_id uuid NOT NULL,
    project_id uuid NOT NULL,
    entry text NOT NULL,
    volume text NOT NULL,
    to_volume text NOT NULL,
    from_host_id uuid NOT NULL,
    to_host_id uuid NOT NULL,
    mode text NOT NULL,
    reason text NOT NULL DEFAULT '',
    state text NOT NULL DEFAULT 'pending',
    created_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    done_at timestamptz,
    CONSTRAINT volume_copy_requests_user_fk FOREIGN KEY (user_id) REFERENCES app.users (id) ON DELETE CASCADE,
    CONSTRAINT volume_copy_requests_project_fk FOREIGN KEY (project_id) REFERENCES app.projects (id) ON DELETE CASCADE,
    CONSTRAINT volume_copy_requests_from_fk FOREIGN KEY (from_host_id) REFERENCES app.hosts (id) ON DELETE CASCADE,
    CONSTRAINT volume_copy_requests_to_fk FOREIGN KEY (to_host_id) REFERENCES app.hosts (id) ON DELETE CASCADE,
    CONSTRAINT volume_copy_requests_hosts_chk CHECK (from_host_id <> to_host_id),
    CONSTRAINT volume_copy_requests_mode_chk CHECK (mode IN ('rehearsal', 'final')),
    CONSTRAINT volume_copy_requests_state_chk CHECK (state IN ('pending', 'approved', 'declined'))
);
CREATE INDEX volume_copy_requests_user_idx ON app.volume_copy_requests (user_id, state);
CREATE INDEX volume_copy_requests_expiry_idx ON app.volume_copy_requests (expires_at);

CREATE TABLE app.volume_copies (
    id uuid PRIMARY KEY,
    project_id uuid NOT NULL,
    entry text NOT NULL,
    volume text NOT NULL,
    to_volume text NOT NULL,
    mode text NOT NULL,
    from_host_id uuid NOT NULL,
    to_host_id uuid NOT NULL,
    created_at timestamptz NOT NULL,
    requested_by uuid,
    via text NOT NULL,
    held jsonb NOT NULL DEFAULT '[]',
    state text NOT NULL,
    step text NOT NULL,
    wait text NOT NULL DEFAULT '',
    reason text NOT NULL DEFAULT '',
    started_at timestamptz,
    deadline_at timestamptz,
    finished_at timestamptz,
    limit_sec integer NOT NULL DEFAULT 0,
    old_side jsonb NOT NULL,
    old_token_hash bytea,
    old_task_id uuid,
    new_side jsonb NOT NULL,
    new_token_hash bytea,
    new_task_id uuid,
    signing_key text NOT NULL DEFAULT '',
    certificate text NOT NULL DEFAULT '',
    listens text NOT NULL DEFAULT '',
    hostname text NOT NULL DEFAULT '',
    path text NOT NULL DEFAULT '',
    port integer NOT NULL DEFAULT 0,
    route text NOT NULL DEFAULT '',
    target text NOT NULL DEFAULT '',
    open boolean NOT NULL DEFAULT true,
    CONSTRAINT volume_copies_project_fk FOREIGN KEY (project_id) REFERENCES app.projects (id) ON DELETE CASCADE,
    CONSTRAINT volume_copies_from_fk FOREIGN KEY (from_host_id) REFERENCES app.hosts (id) ON DELETE CASCADE,
    CONSTRAINT volume_copies_to_fk FOREIGN KEY (to_host_id) REFERENCES app.hosts (id) ON DELETE CASCADE,
    CONSTRAINT volume_copies_user_fk FOREIGN KEY (requested_by) REFERENCES app.users (id) ON DELETE SET NULL,
    CONSTRAINT volume_copies_hosts_chk CHECK (from_host_id <> to_host_id),
    CONSTRAINT volume_copies_mode_chk CHECK (mode IN ('rehearsal', 'final')),
    CONSTRAINT volume_copies_state_chk CHECK (state IN ('queued', 'running', 'succeeded', 'failed')),
    CONSTRAINT volume_copies_step_chk CHECK (step IN ('check', 'stop', 'copy')),
    CONSTRAINT volume_copies_listens_chk CHECK (listens IN ('', 'old', 'new')),
    CONSTRAINT volume_copies_route_chk CHECK (route IN ('', 'on', 'off', 'gone')),
    CONSTRAINT volume_copies_target_chk CHECK (target IN ('', 'filling', 'clean', 'foreign', 'lost')),
    CONSTRAINT volume_copies_finished_chk CHECK ((state IN ('queued', 'running')) = (finished_at IS NULL)),
    CONSTRAINT volume_copies_reason_chk CHECK ((state = 'failed') = (reason <> '')),
    CONSTRAINT volume_copies_open_chk CHECK (open OR finished_at IS NOT NULL)
);
CREATE UNIQUE INDEX volume_copies_old_token_idx ON app.volume_copies (old_token_hash);
CREATE UNIQUE INDEX volume_copies_new_token_idx ON app.volume_copies (new_token_hash);
CREATE UNIQUE INDEX volume_copies_old_task_idx ON app.volume_copies (old_task_id);
CREATE UNIQUE INDEX volume_copies_new_task_idx ON app.volume_copies (new_task_id);
CREATE INDEX volume_copies_project_idx ON app.volume_copies (project_id, created_at DESC);
CREATE INDEX volume_copies_open_idx ON app.volume_copies (created_at) WHERE open;

ALTER TABLE app.image_deploys ADD COLUMN volumes text[];
GRANT UPDATE (volumes) ON TABLE app.image_deploys TO deploybot_api;

REVOKE ALL ON TABLE app.volume_copy_requests FROM PUBLIC;
REVOKE ALL ON TABLE app.volume_copy_requests FROM deploybot_api;
GRANT SELECT, INSERT, DELETE ON TABLE app.volume_copy_requests TO deploybot_api;
GRANT UPDATE (state, expires_at, done_at) ON TABLE app.volume_copy_requests TO deploybot_api;

REVOKE ALL ON TABLE app.volume_copies FROM PUBLIC;
REVOKE ALL ON TABLE app.volume_copies FROM deploybot_api;
GRANT SELECT, INSERT, DELETE ON TABLE app.volume_copies TO deploybot_api;
GRANT UPDATE (held, state, step, wait, reason, started_at, deadline_at, finished_at, limit_sec, old_side, old_token_hash, old_task_id,
    new_side, new_token_hash, new_task_id, signing_key, certificate, listens, hostname, path, port, route, target, open)
    ON TABLE app.volume_copies TO deploybot_api;
