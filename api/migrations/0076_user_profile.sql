-- The name and picture a person chose (api-v1 v1.123, spec
-- docs/spec-profile-page.md, DD 2429). Applied only by
-- `bot-api-server --migrate` (SET ROLE deploybot_owner). The matching rollback
-- is 0076_user_profile.down.sql. --migrate does not apply *.down.sql. (No
-- semicolon or apostrophe in these comments: splitSQL does not skip comments.)
--
-- The two times are null until the person edits. After that a sign-in with
-- Google or GitHub leaves the edited one alone. A picture has at most one row
-- per account. version is the start of its SHA-256 and part of its address.
-- deploybot_api already has the grants it needs on app.users (0051).

ALTER TABLE app.users
    ADD COLUMN name_edited_at timestamptz,
    ADD COLUMN avatar_edited_at timestamptz;

CREATE TABLE app.user_avatars (
    user_id uuid PRIMARY KEY,
    content_type text NOT NULL,
    image bytea NOT NULL,
    version text NOT NULL,
    updated_at timestamptz NOT NULL,
    CONSTRAINT user_avatars_user_fk FOREIGN KEY (user_id) REFERENCES app.users (id) ON DELETE CASCADE,
    CONSTRAINT user_avatars_type_chk CHECK (content_type IN ('image/png', 'image/jpeg', 'image/webp')),
    CONSTRAINT user_avatars_image_len CHECK (octet_length(image) BETWEEN 1 AND 262144),
    CONSTRAINT user_avatars_version_chk CHECK (version ~ '^[0-9a-f]{16}$')
);

REVOKE ALL ON TABLE app.user_avatars FROM deploybot_api;
GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE app.user_avatars TO deploybot_api;
