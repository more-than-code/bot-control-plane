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

### Deploybot's own database

Its backup holds the schema `app` only, so the steps above are not enough. The API also needs the schema `metrics`, and `migrate` does not make it afterwards, because `app` already says that every migration has run. Do it in this order:

1. Use the server image of the version that made the backup.
2. Make the database `deploybot`, run `api/migrations/roles.sql.example` in it, then run that image with `api --migrate` and `BOT_API_ORG_MAPPING_FILE=none`. Both schemas now exist, empty. Then make the roles that `roles` in `manifest.json` lists and the new server lacks, such as the login that makes the backups, without any right.
3. In one transaction, drop `app`, load the backup as `deploybot_owner`, and put back the foreign keys from `metrics` to `app` that went with the old schema. To make the schema, that role needs `CREATE` on the database: grant it before the load and revoke it after.

`scripts/practice-restore.sh` does exactly this. The history of measurements starts again from nothing.

A server whose secrets are locked with a key in AWS (`BOT_KMS_KEY`) also needs that key, and the login to it, on the server where you load the backup: allow the new server's address in the key's policy first. Its saved secrets are in the backup, each locked with the AWS key and with your recovery key. A backup from before the change to AWS also needs the old `BOT_SECRETS_KEY` and `BOT_SEAL_KEY`: Server settings says until when to keep your copy of them.

When the key in AWS is gone too, the recovery key alone is enough: `deploybot-server relock` moves every saved secret to another key, and `deploybot-server check-secrets` says whether the recovery key opens them all (`api/README.md`, "Commands about the keys"). Secrets of the settings file that are locked open the same way.

## 4. Check, then switch

Compare the count of each table with `manifest.json`, as a user that row-level security does not limit. Then point the service at the new database. Keep the old one until the service has run well.

Delete `backup.dump`, `manifest.json` and the key file: the first holds every row unencrypted.

## Practice it on an empty server

`scripts/practice-restore.sh`, run as root on an empty Debian 13 server, installs what is needed, loads a backup of made-up data, compares every table's row count, opens every saved secret with the recovery key alone and starts the API on it. With the word `real` it asks for the two links and the recovery key of a real backup and shows none of them. The API runs without any network, so it sends no email and reaches no host. At the end, also after an error, the databases, the files and the container are deleted; the programs stay. A run with a real backup also turns the swap off, reads and loads the backup without the database superuser, and deletes its log. After a run that was cut off, for example by a restart, the word `clean` deletes what is left; the database does not start by itself. Use `real` only on a server that no agent and nobody else can reach.
