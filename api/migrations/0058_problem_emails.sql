-- Emails about host problems (api-v1 v1.95, spec
-- docs/spec-host-problem-emails.md, DD onp3). Applied only by
-- `bot-api-server --migrate` (SET ROLE deploybot_owner). The matching
-- rollback is 0058_problem_emails.down.sql. --migrate does not apply
-- *.down.sql. (No semicolon or apostrophe in these comments: splitSQL does
-- not skip comments.)
--
-- users.problem_emails is the one switch a person has, on by default.
--
-- problem_emails remembers, per person and problem subject, the newest
-- problem an email was tried for. sent_at is null until the mail provider
-- accepted one. problem_id has no foreign key: the row outlives a pruned
-- problem, because it also limits how soon the same subject is mailed
-- again. Rows not tried for 30 days are deleted by the API.

ALTER TABLE app.users
    ADD COLUMN problem_emails boolean NOT NULL DEFAULT true;

CREATE TABLE app.problem_emails (
    user_id uuid NOT NULL,
    kind text NOT NULL,
    subject text NOT NULL,
    problem_id uuid NOT NULL,
    tries integer NOT NULL,
    tried_at timestamptz NOT NULL,
    sent_at timestamptz,
    PRIMARY KEY (user_id, kind, subject),
    CONSTRAINT problem_emails_user_fk FOREIGN KEY (user_id) REFERENCES app.users (id) ON DELETE CASCADE,
    CONSTRAINT problem_emails_subject_chk CHECK (char_length(subject) BETWEEN 1 AND 300),
    CONSTRAINT problem_emails_tries_chk CHECK (tries >= 1)
);

REVOKE ALL ON TABLE app.problem_emails FROM deploybot_api;
GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE app.problem_emails TO deploybot_api;
