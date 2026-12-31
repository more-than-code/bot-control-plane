-- Single approved commands on the server that runs Deploybot itself (api-v1
-- v1.145, spec docs/spec-ssh-own-server.md, DD 3u5h). Applied only by
-- `deploybot-server api --migrate` (SET ROLE deploybot_owner). The matching
-- rollback is 0087_host_commands.down.sql. (No semicolon or apostrophe in
-- these comments: splitSQL does not skip comments.)
--
-- One row is one request and what became of it. id_hash is the SHA-256 of the
-- id in the link and also gives the code. key_hash is that of the key only the
-- asking agent holds. "expired" is computed.
--
-- content is sealed: the command, and once it ended its exit code, its output
-- and the names of the files it changed. After Delete it is the command alone.
-- It is NULL once all of it is forgotten.
--
-- A host has at most one command that the person has not decided about.

CREATE TABLE app.host_commands (
    id uuid PRIMARY KEY,
    id_hash bytea NOT NULL,
    org_id uuid NOT NULL,
    host_id uuid NOT NULL,
    user_id uuid,
    grant_id uuid,
    key_hash bytea NOT NULL,
    reason text NOT NULL,
    seconds integer NOT NULL,
    network boolean NOT NULL,
    content_nonce bytea,
    content_ciphertext bytea,
    content_key_version integer,
    state text NOT NULL DEFAULT 'pending',
    failure text NOT NULL DEFAULT '',
    passkey text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    answered_at timestamptz,
    started_at timestamptz,
    ended_at timestamptz,
    decided_at timestamptz,
    -- An unknown one that was stopped on purpose is ended on the relay as soon as
    -- that connects.
    stopped boolean NOT NULL DEFAULT false,
    CONSTRAINT host_commands_hash_uq UNIQUE (id_hash),
    CONSTRAINT host_commands_hash_len CHECK (octet_length(id_hash) = 32 AND octet_length(key_hash) = 32),
    CONSTRAINT host_commands_reason_len CHECK (char_length(reason) BETWEEN 1 AND 200),
    CONSTRAINT host_commands_seconds_chk CHECK (seconds BETWEEN 1 AND 900),
    CONSTRAINT host_commands_content_chk CHECK (
        (content_nonce IS NULL AND content_ciphertext IS NULL AND content_key_version IS NULL)
        OR (octet_length(content_nonce) = 12 AND octet_length(content_ciphertext) BETWEEN 16 AND 4194304 AND content_key_version >= 1)
    ),
    CONSTRAINT host_commands_state_chk CHECK (state IN ('pending', 'declined', 'withdrawn', 'running', 'held', 'unknown', 'sent', 'deleted', 'failed')),
    CONSTRAINT host_commands_answered_chk CHECK ((state = 'pending') = (answered_at IS NULL)),
    CONSTRAINT host_commands_failure_chk CHECK ((state = 'failed') = (failure <> '')),
    CONSTRAINT host_commands_ended_chk CHECK ((state IN ('held', 'unknown', 'sent', 'deleted', 'failed')) = (ended_at IS NOT NULL)),
    CONSTRAINT host_commands_decided_chk CHECK ((state IN ('sent', 'deleted')) = (decided_at IS NOT NULL)),
    CONSTRAINT host_commands_org_fk FOREIGN KEY (org_id) REFERENCES app.orgs (id) ON DELETE CASCADE,
    CONSTRAINT host_commands_host_fk FOREIGN KEY (host_id) REFERENCES app.hosts (id) ON DELETE CASCADE,
    CONSTRAINT host_commands_user_fk FOREIGN KEY (user_id) REFERENCES app.users (id) ON DELETE SET NULL,
    CONSTRAINT host_commands_grant_fk FOREIGN KEY (grant_id) REFERENCES app.oauth_grants (id) ON DELETE SET NULL
);
CREATE UNIQUE INDEX host_commands_undecided_idx ON app.host_commands (host_id) WHERE state IN ('running', 'held', 'unknown');
CREATE INDEX host_commands_host_idx ON app.host_commands (host_id, created_at DESC);
CREATE INDEX host_commands_grant_idx ON app.host_commands (grant_id) WHERE grant_id IS NOT NULL;
CREATE INDEX host_commands_content_idx ON app.host_commands (created_at) WHERE content_ciphertext IS NOT NULL;

REVOKE ALL ON TABLE app.host_commands FROM PUBLIC;
REVOKE ALL ON TABLE app.host_commands FROM deploybot_api;
GRANT SELECT, INSERT ON TABLE app.host_commands TO deploybot_api;
-- Who asked, why, for how long and with what network is written once.
GRANT UPDATE (content_nonce, content_ciphertext, content_key_version, state, failure, passkey, expires_at, answered_at, started_at, ended_at, decided_at, stopped) ON TABLE app.host_commands TO deploybot_api;
