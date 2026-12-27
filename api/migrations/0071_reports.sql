-- Help and feedback (api-v1 v1.115, spec docs/spec-support-agent.md step 1,
-- DD 4sx0). Applied only by `bot-api-server --migrate` (SET ROLE
-- deploybot_owner). The matching rollback is 0071_reports.down.sql. --migrate
-- does not apply *.down.sql. (No semicolon or apostrophe in these comments:
-- splitSQL does not skip comments.)
--
-- reports: what a person sent about Deploybot itself, after redaction. The row
-- is the only link between a report and a person: Defect Drainer learns a role
-- and the code. report_id is a UUID as text, checked by Product Kit, made by
-- the browser or, for an agent, by the server. A deleted report keeps its row without its text, so that it still
-- counts for the daily limit and a late retry does not send it again.
--
-- feedback_connection: the one connection to Defect Drainer. state_hash to
-- attempt_expires_at are an unfinished attempt. The token and the verifier are
-- sealed with BOT_SEAL_KEY. The row is made here, so that there is always one
-- to lock.

CREATE TABLE app.reports (
    user_id uuid NOT NULL,
    report_id text NOT NULL,
    kind text NOT NULL,
    title text NOT NULL,
    details text NOT NULL,
    client text NOT NULL,
    route text NOT NULL,
    app_version text NOT NULL,
    source text NOT NULL,
    reference text NOT NULL,
    item_id text,
    created_at timestamptz NOT NULL,
    deleted_at timestamptz,
    CONSTRAINT reports_pk PRIMARY KEY (user_id, report_id),
    CONSTRAINT reports_item_key UNIQUE (user_id, item_id),
    CONSTRAINT reports_id_len CHECK (octet_length(report_id) BETWEEN 1 AND 64),
    CONSTRAINT reports_kind_chk CHECK (kind IN ('defect', 'requirement')),
    CONSTRAINT reports_client_chk CHECK (client IN ('web', 'ios', 'android', 'mcp')),
    CONSTRAINT reports_user_fk FOREIGN KEY (user_id) REFERENCES app.users (id) ON DELETE CASCADE
);

-- The limit of the whole server.
CREATE INDEX reports_created_idx ON app.reports (created_at);

-- The reports of one person, newest first.
CREATE INDEX reports_user_idx ON app.reports (user_id, created_at DESC, report_id DESC);

-- Find a report by its code. Not unique: Defect Drainer makes the codes.
CREATE INDEX reports_reference_idx ON app.reports (reference) WHERE reference <> '';

CREATE TABLE app.report_additions (
    user_id uuid NOT NULL,
    report_id text NOT NULL,
    addition_id text NOT NULL,
    note text NOT NULL,
    created_at timestamptz NOT NULL,
    CONSTRAINT report_additions_pk PRIMARY KEY (user_id, report_id, addition_id),
    CONSTRAINT report_additions_id_len CHECK (octet_length(addition_id) BETWEEN 1 AND 64),
    CONSTRAINT report_additions_report_fk FOREIGN KEY (user_id, report_id) REFERENCES app.reports (user_id, report_id) ON DELETE CASCADE
);

CREATE TABLE app.feedback_connection (
    name text PRIMARY KEY,
    state_hash bytea,
    attempt_client_id text,
    sealed_verifier text,
    attempt_expires_at timestamptz,
    id text,
    client_id text,
    sealed_token text,
    fields jsonb,
    connected_at timestamptz,
    ended boolean NOT NULL DEFAULT false,
    CONSTRAINT feedback_connection_name_chk CHECK (name = 'defect_drainer'),
    CONSTRAINT feedback_connection_state_len CHECK (octet_length(state_hash) = 32)
);

INSERT INTO app.feedback_connection (name) VALUES ('defect_drainer');

REVOKE ALL ON TABLE app.reports, app.report_additions, app.feedback_connection FROM deploybot_api;
GRANT SELECT, INSERT ON TABLE app.reports, app.report_additions TO deploybot_api;
GRANT UPDATE (title, details, route, app_version, deleted_at) ON TABLE app.reports TO deploybot_api;
GRANT UPDATE (note) ON TABLE app.report_additions TO deploybot_api;
GRANT SELECT ON TABLE app.feedback_connection TO deploybot_api;
GRANT UPDATE (state_hash, attempt_client_id, sealed_verifier, attempt_expires_at, id, client_id, sealed_token, fields, connected_at, ended) ON TABLE app.feedback_connection TO deploybot_api;
