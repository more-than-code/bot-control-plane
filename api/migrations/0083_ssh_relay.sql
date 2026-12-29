-- Host sessions through an SSH relay (api-v1 v1.135, spec
-- docs/spec-ssh-relay.md, DD w45f). Applied only by
-- `bot-api-server --migrate` (SET ROLE deploybot_owner). The matching rollback
-- is 0083_ssh_relay.down.sql. (No semicolon or apostrophe in these comments:
-- splitSQL does not skip comments.)
--
-- relays: the one relay of an organization. The four Google fields say which
-- server may connect as it. ca_key is the public half of the key that signs
-- the certificates, for the blocks the console prints.
--
-- relay_hosts: the hosts that were set up for it. off_at refuses every
-- session on the host until the owner turns it on again in a new setup.
--
-- host_sessions: one request and the session it became. id_hash is the
-- SHA-256 of the id in the link and also gives the code. key_hash is that of
-- the key only the asking agent holds. "expired" is computed. An
-- organization has at most one session that is opening or open.
--
-- host_session_commands: what was run, masked, with the start and the end of
-- both outputs. changed_at lets a reader ask for what is new only. The text and the outputs are emptied after 90 days.

CREATE TABLE app.relays (
    id uuid PRIMARY KEY,
    org_id uuid NOT NULL,
    google_project text NOT NULL,
    server_id text NOT NULL,
    service_account text NOT NULL,
    key_version text NOT NULL,
    ca_key text NOT NULL,
    address text NOT NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    last_seen_at timestamptz,
    CONSTRAINT relays_org_uq UNIQUE (org_id),
    CONSTRAINT relays_server_uq UNIQUE (server_id),
    CONSTRAINT relays_text_chk CHECK (google_project <> '' AND server_id <> '' AND service_account <> '' AND key_version <> '' AND ca_key <> '' AND address <> ''),
    CONSTRAINT relays_org_fk FOREIGN KEY (org_id) REFERENCES app.orgs (id) ON DELETE CASCADE
);

CREATE TABLE app.relay_hosts (
    host_id uuid PRIMARY KEY,
    relay_id uuid NOT NULL,
    address text NOT NULL,
    port integer NOT NULL,
    host_key text NOT NULL,
    last_login_at timestamptz,
    off_at timestamptz,
    off_by uuid,
    CONSTRAINT relay_hosts_text_chk CHECK (address <> '' AND host_key <> '' AND port BETWEEN 1 AND 65535),
    CONSTRAINT relay_hosts_host_fk FOREIGN KEY (host_id) REFERENCES app.hosts (id) ON DELETE CASCADE,
    CONSTRAINT relay_hosts_relay_fk FOREIGN KEY (relay_id) REFERENCES app.relays (id) ON DELETE CASCADE,
    CONSTRAINT relay_hosts_off_by_fk FOREIGN KEY (off_by) REFERENCES app.users (id) ON DELETE SET NULL
);
CREATE INDEX relay_hosts_relay_idx ON app.relay_hosts (relay_id);

CREATE TABLE app.host_sessions (
    id uuid PRIMARY KEY,
    id_hash bytea NOT NULL,
    org_id uuid NOT NULL,
    host_id uuid NOT NULL,
    user_id uuid,
    via text NOT NULL,
    grant_id uuid,
    key_hash bytea NOT NULL,
    reason text NOT NULL,
    minutes integer NOT NULL,
    state text NOT NULL DEFAULT 'pending',
    failure text NOT NULL DEFAULT '',
    passkey text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    answered_at timestamptz,
    opened_at timestamptz,
    ends_at timestamptz,
    ended_at timestamptz,
    ended_by uuid,
    end_reason text NOT NULL DEFAULT '',
    CONSTRAINT host_sessions_hash_uq UNIQUE (id_hash),
    CONSTRAINT host_sessions_hash_len CHECK (octet_length(id_hash) = 32 AND octet_length(key_hash) = 32),
    CONSTRAINT host_sessions_via_chk CHECK (via IN ('console', 'mcp')),
    CONSTRAINT host_sessions_reason_len CHECK (char_length(reason) BETWEEN 1 AND 200),
    CONSTRAINT host_sessions_minutes_chk CHECK (minutes BETWEEN 15 AND 120),
    CONSTRAINT host_sessions_state_chk CHECK (state IN ('pending', 'opening', 'open', 'ended', 'declined', 'failed')),
    CONSTRAINT host_sessions_answered_chk CHECK ((state = 'pending') = (answered_at IS NULL)),
    CONSTRAINT host_sessions_failure_chk CHECK ((state = 'failed') = (failure <> '')),
    CONSTRAINT host_sessions_open_chk CHECK (state <> 'open' OR (opened_at IS NOT NULL AND ends_at IS NOT NULL)),
    CONSTRAINT host_sessions_ended_chk CHECK ((state = 'ended') = (ended_at IS NOT NULL) AND (state = 'ended') = (end_reason <> '')),
    CONSTRAINT host_sessions_org_fk FOREIGN KEY (org_id) REFERENCES app.orgs (id) ON DELETE CASCADE,
    CONSTRAINT host_sessions_host_fk FOREIGN KEY (host_id) REFERENCES app.hosts (id) ON DELETE CASCADE,
    CONSTRAINT host_sessions_user_fk FOREIGN KEY (user_id) REFERENCES app.users (id) ON DELETE SET NULL,
    CONSTRAINT host_sessions_grant_fk FOREIGN KEY (grant_id) REFERENCES app.oauth_grants (id) ON DELETE SET NULL,
    CONSTRAINT host_sessions_ended_by_fk FOREIGN KEY (ended_by) REFERENCES app.users (id) ON DELETE SET NULL
);
CREATE UNIQUE INDEX host_sessions_active_idx ON app.host_sessions (org_id) WHERE state IN ('opening', 'open');
CREATE INDEX host_sessions_host_idx ON app.host_sessions (host_id, created_at DESC);
CREATE INDEX host_sessions_grant_idx ON app.host_sessions (grant_id) WHERE grant_id IS NOT NULL;

CREATE TABLE app.host_session_commands (
    session_id uuid NOT NULL,
    number integer NOT NULL,
    command text NOT NULL,
    seconds integer NOT NULL,
    state text NOT NULL DEFAULT 'running',
    exit_code integer,
    stdout text NOT NULL DEFAULT '',
    stdout_tail text NOT NULL DEFAULT '',
    stdout_cut bigint NOT NULL DEFAULT 0,
    stderr text NOT NULL DEFAULT '',
    stderr_tail text NOT NULL DEFAULT '',
    stderr_cut bigint NOT NULL DEFAULT 0,
    started_at timestamptz NOT NULL,
    changed_at timestamptz NOT NULL,
    finished_at timestamptz,
    PRIMARY KEY (session_id, number),
    CONSTRAINT host_session_commands_state_chk CHECK (state IN ('running', 'done', 'timeout', 'stopped', 'unknown')),
    CONSTRAINT host_session_commands_finished_chk CHECK ((state = 'running') = (finished_at IS NULL)),
    CONSTRAINT host_session_commands_exit_chk CHECK ((state = 'done') = (exit_code IS NOT NULL)),
    CONSTRAINT host_session_commands_session_fk FOREIGN KEY (session_id) REFERENCES app.host_sessions (id) ON DELETE CASCADE
);
CREATE UNIQUE INDEX host_session_commands_running_idx ON app.host_session_commands (session_id) WHERE state = 'running';
CREATE INDEX host_session_commands_started_idx ON app.host_session_commands (started_at) WHERE command <> '';

REVOKE ALL ON TABLE app.relays, app.relay_hosts, app.host_sessions, app.host_session_commands FROM PUBLIC;
REVOKE ALL ON TABLE app.relays, app.relay_hosts, app.host_sessions, app.host_session_commands FROM deploybot_api;
GRANT SELECT, INSERT, DELETE ON TABLE app.relays, app.relay_hosts TO deploybot_api;
GRANT SELECT, INSERT ON TABLE app.host_sessions, app.host_session_commands TO deploybot_api;
GRANT UPDATE (google_project, server_id, service_account, key_version, ca_key, address, updated_at, last_seen_at) ON TABLE app.relays TO deploybot_api;
GRANT UPDATE (address, port, host_key, last_login_at, off_at, off_by) ON TABLE app.relay_hosts TO deploybot_api;
-- Who asked, for what host and how long is written once.
GRANT UPDATE (state, failure, passkey, expires_at, answered_at, opened_at, ends_at, ended_at, ended_by, end_reason) ON TABLE app.host_sessions TO deploybot_api;
GRANT UPDATE (command, state, exit_code, stdout, stdout_tail, stdout_cut, stderr, stderr_tail, stderr_cut, changed_at, finished_at) ON TABLE app.host_session_commands TO deploybot_api;
