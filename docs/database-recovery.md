# Recover a database by hand

Use this when Deploybot itself cannot restore a backup: its own database is lost, or the backup is of Deploybot's own database. It needs only the storage and the organization's **recovery key** (`AGE-SECRET-KEY-…`), not Deploybot. Spec: `docs/spec-database-backup.md`.

The steps were tried on 2026-12-25 with a backup made by the published program, opened with a recovery key only and loaded into an empty Postgres 18 database: every row, grant and row-level security policy came back.

## What you need

- A clean machine you trust, with [`age`](https://github.com/FiloSottile/age) and the Postgres tools (`psql`, `pg_restore`) of the backup's major version or newer.
- The recovery key, in a file only you can read. Delete the file when you are done.
- Read access to the bucket, with a key of your own from the storage provider.

## 1. Find and open the files

Each backup is two files:

```
<organization id>/<project id>/<database>/<UTC time>-<run id>.dump.age
<organization id>/<project id>/<database>/<UTC time>-<run id>.manifest.age
```

If the ids are not known, open a few manifests: each lists its schemas and tables. Take the newest pair. A run that failed can leave one of the two files, so use only a time that has both. A file that was deleted is still in the bucket for as long as the bucket keeps deleted files.

```bash
umask 077
age -d -i recovery-key.txt <file>.manifest.age > manifest.json
age -d -i recovery-key.txt <file>.dump.age > backup.dump
sha256sum <file>.dump.age      # equals "dump"."sha256" in manifest.json
```

`manifest.json` has the time, the server version, the row count of each table (`null` when the table was too large to count in time), the extensions with `needed`, and the roles the backup names.

## 2. Prepare an empty database

As an administrator of the target server, create what the backup does not hold:

- each role in `roles` that the server lacks. `pg_database_owner` and other names starting with `pg_` are built in;
- an empty database, owned by the user that will own the tables;
- each extension with `"needed": true`, in the schema the manifest names;
- when `public` is among the schemas: `GRANT ALL ON SCHEMA public TO <that user>`.

Large objects and the schemas that are not in `schemas` were never in the backup.

## 3. Load it

A new database already has a `public` schema, so leave its creation out:

```bash
pg_restore -l backup.dump | grep -vE ' (SCHEMA - public|COMMENT - SCHEMA public) ' > list.txt
pg_restore --no-owner --single-transaction -L list.txt -h <host> -U <that user> -d <database> backup.dump
echo $?      # 0, or nothing was loaded
```

`--single-transaction` loads everything or nothing. An error about a missing role, extension or schema means step 2 is not complete: fix it and run the command again.

## 4. Check, then switch

Compare the count of each table with `manifest.json`, as a user that row-level security does not limit. Then point the service at the new database. Keep the old one until the service has run well.

Delete `backup.dump`, `manifest.json` and the key file: the first holds every row unencrypted.
