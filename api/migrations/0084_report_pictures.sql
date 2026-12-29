-- Sent pictures in My reports (api-v1 v1.136, spec
-- docs/spec-report-picture-copies.md, DD wyqd). Applied only by
-- `bot-api-server --migrate` (SET ROLE deploybot_owner). The matching rollback
-- is 0084_report_pictures.down.sql. (No semicolon or apostrophe in these
-- comments: splitSQL does not skip comments.)
--
-- report_pictures: the small copies of the pictures a person sent with a
-- report or, with addition_id, with something they added to it. id is also the
-- whole name of the file in the bucket, so a name there says nothing about a
-- person. size is that of the sealed file. file_key opens the file and is
-- itself sealed with BOT_SEAL_KEY, so without its row a file opens for nobody.
--
-- files_to_delete: the files whose row is gone, until storage has deleted
-- them. The trigger fills it, also when an account is deleted. since is when
-- a file may be deleted: later than now for one that may still be arriving.

CREATE TABLE app.report_pictures (
    id uuid PRIMARY KEY,
    user_id uuid NOT NULL,
    report_id text NOT NULL,
    addition_id text,
    position integer NOT NULL,
    size integer NOT NULL,
    file_key text NOT NULL,
    created_at timestamptz NOT NULL,
    CONSTRAINT report_pictures_place_uq UNIQUE NULLS NOT DISTINCT (user_id, report_id, addition_id, position),
    CONSTRAINT report_pictures_position_chk CHECK (position >= 0),
    CONSTRAINT report_pictures_size_chk CHECK (size > 0),
    CONSTRAINT report_pictures_key_chk CHECK (file_key <> ''),
    CONSTRAINT report_pictures_report_fk FOREIGN KEY (user_id, report_id) REFERENCES app.reports (user_id, report_id) ON DELETE CASCADE,
    CONSTRAINT report_pictures_addition_fk FOREIGN KEY (user_id, report_id, addition_id) REFERENCES app.report_additions (user_id, report_id, addition_id) ON DELETE CASCADE
);

CREATE TABLE app.files_to_delete (
    id uuid PRIMARY KEY,
    since timestamptz NOT NULL
);

CREATE FUNCTION app.report_picture_deleted()
RETURNS trigger
LANGUAGE plpgsql
SET search_path = pg_catalog, app
AS $fn$
BEGIN
    INSERT INTO app.files_to_delete (id, since) VALUES (OLD.id, now()) ON CONFLICT DO NOTHING;
    RETURN NULL;
END
$fn$;
REVOKE ALL ON FUNCTION app.report_picture_deleted() FROM PUBLIC;

CREATE TRIGGER report_pictures_deleted
    AFTER DELETE ON app.report_pictures
    FOR EACH ROW
    EXECUTE FUNCTION app.report_picture_deleted();

REVOKE ALL ON TABLE app.report_pictures, app.files_to_delete FROM PUBLIC;
REVOKE ALL ON TABLE app.report_pictures, app.files_to_delete FROM deploybot_api;
GRANT SELECT, INSERT, DELETE ON TABLE app.report_pictures, app.files_to_delete TO deploybot_api;
