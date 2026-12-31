# Deploybot's keys leave its server (api-v1 v1.144, migration 0086)

Rev 2, 2026-12-30, with the changes from the independent security review. **Approved by Joe on 2026-12-30**, with the recommended decisions below. Defect Drainer `DEF-20261230-keep-deploybot-s-secrets-key-and-seal-ke-o0oc` (requirement, P2). Tier 3: how every saved secret is protected, a migration, new settings, how the server starts. It replaces the plan of PR #37, which loaded the key into memory at the start. bot-control-plane only; hosts need no new agent. The second half of the same wish, SSH into Deploybot's own server, is `docs/spec-ssh-own-server.md` and builds on this one.

Decided by Joe, 2026-12-30:

- "I have to keep the two keys, like the secret key and the seal key, out of the server, out of the host. So an agent can not see the plain secrets stored in DB or elsewhere."
- "So we don't need two keys … one key for both is enough." It is a new key in AWS KMS in Sydney, apart from the release key.
- "Either KMS key and my recover key can open the small key."

## In short

1. Each saved secret gets **a small key of its own**. The secret is encrypted with it.
2. The small key is stored next to the secret, **locked twice**: once by the KMS key, once to the public half of Joe's recovery key. Either one opens it.
3. The KMS key never leaves AWS. To open a secret, the server sends the locked small key to AWS and gets the small key back. AWS writes each time in a log that Deploybot can't change.
4. The other passwords in the server's settings file are locked the same way.
5. Afterwards the server's disk, its settings file, the database and every backup hold nothing that opens a secret, with one exception: a login to AWS that works only from this server's address and that Joe can switch off.
6. **What this does not hide:** the passwords of the apps that run on this server. An app needs them in plain form to run, and Docker keeps them on the disk (see "What stays readable").

```mermaid
flowchart LR
  S[Secret] -->|encrypted with| K[Small key, one per secret]
  K -->|locked by| A[KMS key, in AWS only]
  K -->|locked to| R[Public half of the recovery key]
  A -->|opens, and logs it| D[Deploybot server]
  R -->|private half, with Joe| E[Emergency: AWS is lost]
```

## What this protects, and what it does not

| Someone has | What they get once this is built |
|---|---|
| A copy of the database or a backup | Nothing |
| The database and the server's settings file | Nothing, away from the server. The AWS login in the file is refused from any other address; on this server's address it works for any program that has it |
| Read access to files on the server | Locked text, the AWS login, and the env values of the apps that run here |
| **Root on the running server** | **They can still ask AWS to open secrets, one by one, until Joe disables the key.** Each one is in AWS's log, and an unusual number sends Joe an email. What was opened before that stays known, and afterwards every secret is replaced |
| AWS is gone, or Joe loses the account | Joe's recovery key opens everything |

The fourth row is the limit of every design in which the server works without a person: Deploybot must open a secret to deploy an app. That is why commands on this server need Joe's passkey one by one (`docs/spec-ssh-own-server.md`).

## One symmetric key, or a key pair

Joe's idea: a KMS key pair, whose public half encrypts on the server and whose private half decrypts in KMS. Both ways need small keys, because the largest KMS key pair (RSA 4096) encrypts at most 446 bytes and a secret file is longer. So the question is only what locks the small key.

| | One symmetric KMS key (recommended) | A KMS key pair |
|---|---|---|
| Can the server open a secret without AWS | No | No |
| Saving a secret while AWS does not answer | Not possible | **Possible**: the better side of this way |
| The record in AWS's log | Names the kind of secret and its project | Says only that something was opened: KMS takes no context with a key pair |
| Use of a lock on another record | AWS refuses it, and so does Deploybot | Only Deploybot refuses it |
| A lock made by someone who can write to the database | Not possible without AWS | Possible, since the public half is no secret |
| Price of a request | $0.03 for 10,000, the first 20,000 a month free | No free requests; AWS lists $0.15 for 10,000 in its example of another key pair |
| Requests a second | Thousands | 1,000 |

**Recommended: the symmetric key.** The log that says which project's secret was opened is worth more than saving during an outage, since a deploy needs AWS anyway. Joe's idea is used where it is the right tool: the second lock is exactly that, a public half on the server and the private half somewhere else, with Joe.

## What it costs

Read on 2026-12-30 from the vendors' price pages. AWS's page gives no separate price for Sydney; check it on the create form.

| Service | Key, a month | 10,000 requests |
|---|---|---|
| **AWS KMS, symmetric** | $1.00 | $0.03, first 20,000 free |
| Google Cloud KMS, software key | $0.06 | $0.03 |
| Google Cloud KMS, hardware key | $1.00 | $0.03 |
| Azure Key Vault | not compared: its page gave no readable prices | |

100 secrets that are all in use all the time make at most about 860,000 requests a month with the five-minute memory below, about $2.50. Real use is far below that, so expect **about $1 a month**. Google's software key would save about 94 cents, and would need a Google login stored on an AWS server. AWS stays the choice.

## How a secret is stored

`key_version` 2 marks the new form. The ciphertext column holds:

```
format | length, KMS's lock | length, recovery lock | encrypted secret
```

The nonce stays in its own column, or in front where a table keeps both in one.

- **Small key:** 32 random bytes from the server's own generator, new at every save, never used for a second secret. The secret is encrypted with AES-256-GCM and the same binding text as today (`seal.EnvAAD` and the others), so a value copied to another row does not open. The binding text also takes in the format and both locks: if either lock is changed or swapped, the secret fails to open the next time it is used, not only in an emergency. So locking a secret again always means a new small key, a new nonce and a new encryption. The `ref` below is made from the binding text without the locks.
- **KMS's lock:** `Encrypt` with the encryption context `app=deploybot`, `kind` (such as `env`, `file`, `registry`), `owner` (the project's, organization's or host's id) and `ref` (SHA-256 of the binding text). AWS logs the context as it is, so it holds ids and never a name or a value.
- **Recovery lock:** `age`, to the public half of the recovery key. Deploybot already uses `age` for backups.
- **Stored text:** a format byte, a mark of the KMS key (the first 8 bytes of the SHA-256 of its name), a mark of the recovery key (the same of its public half), then each lock with its length, then the encrypted secret. The marks are not secret. They let a plain database query count the values that are not yet on the keys in use, without a call to AWS. All of it is in the binding text.
- A secret grows by about half a kilobyte.

**Memory.** Masking opens an app's secrets each time its log is read. So the server keeps an opened small key in memory for 5 minutes (`BOT_KMS_CACHE_MINUTES`, 0 to 60, 0 keeps none), never on disk and never the KMS key. An entry is found by the lock and its context together, so a lock moved to another record is not opened from memory. The `api` entry must have a memory limit, because the host then keeps its memory out of the swap file; the change-over checks it. This is the one difference from "each secret is opened in AWS each time". Without it each page of a log would wait for one call per secret. AWS's log then shows the first opening in each five minutes.

**Errors.** Three cases stay apart, for the person and in the server's log: AWS does not answer (`unavailable`, try again), AWS refuses (key disabled or login revoked, `unavailable`, tell the server's owner), and a value that does not open (as today). Nothing falls back to showing a log without masking. Calls run at most 8 at a time, with a 5-second limit and two retries; these three are technical guards and stay in code.

### Everything the two keys do today

| Today, with the secrets key | After |
|---|---|
| Env values, also replaced ones that are still masked; secret files; registry logins and refresh tokens; host files; storage keys and each database's backup key; SQL results; values saved on Server settings | The new form |
| The keyed hash of an app's env, which tells the agent if a deploy changes anything | Its derived hash key is stored as one more locked value and opened when it is needed. The hashes stay the same, so no app is deployed again because of this. The secrets key can't be computed from it |

| Today, with the seal key | After |
|---|---|
| The key of each report picture | The new form |
| The connection to Defect Drainer | The new form, through Product Kit, whose `oauth/connect` takes a product's own lock since `server/v0.85.0`. What the kit binds the token to is inside the locked value, next to the token, so the recovery key opens it without the kit's settings. A connection in the old form opens only while `BOT_FEEDBACK_URL` is set; without it the row stays and counts as old |
| The ids of report drafts | A random key of its own, stored as a locked value. Drafts that are open at that moment are asked for again |

## Settings

All on the host, listed on Server settings (secret ones only as set or not set) and in `api/README.md`:

| Setting | Meaning |
|---|---|
| `BOT_KMS_KEY` | The key's full name (ARN). Its region gives the address the server calls. Not set: everything works as today with `BOT_SECRETS_KEY` and `BOT_SEAL_KEY`, which stay supported for people who run their own Deploybot without AWS |
| `BOT_KMS_ACCESS_KEY_ID`, `BOT_KMS_SECRET_ACCESS_KEY` (or `_FILE`) | The login to AWS |
| `BOT_RECOVERY_RECIPIENT` | The public half of the recovery key, `age1…`. Required with `BOT_KMS_KEY`. A new one counts only after the server's owner confirmed it (below) |
| `BOT_KMS_CACHE_MINUTES` | See above, 5 |

**A recovery key counts only after the owner confirmed it.** Server settings show the fingerprint of the key in use and of a new one in the host's file. The owner compares it with the one on paper and confirms with a passkey. The confirmed key is kept as a locked value, so a change in the database alone does nothing. The fingerprint is the first 32 hex digits of the SHA-256 of the `age1…` text, in groups of four. Until a new one is confirmed, the API goes on with the one before; when there is none yet, it writes nothing in the new form, and a server without the old keys refuses to save a secret and says why. The owner gets an email when one is confirmed, and at each start while the key in the file is not the one in use, so also when somebody puts an older confirmed key back in the database. In that state no saved value is converted. When values in the new form exist and no key is confirmed any more, the server saves nothing until the owner confirms one, also with the old keys in the file.

At the start the server locks and opens a test value. A wrong setting stops the start with the setting's name. When AWS does not answer, the start is tried again.

**Locked settings.** A secret setting of the API may hold `locked:v1:…` instead of its plain value: the same form, bound to the setting's name. The API opens it at the start. This covers the database login, the sign-in secrets, the mail key, the assistant's key and the rest of the list in `config/settings.go`. One command, `deploybot-server lock-settings <file>`, run by the person as root, locks every plain secret of the API's file, and of the migration's when it is named too, in place and prints only names. It refuses while the recovery key in the file is not the confirmed one, and is run again after a new one was confirmed. With `--remove-old-keys` it also takes out the two old keys, and refuses while a saved value is still on them. Then neither the file nor `docker inspect` shows a usable value. Opened settings stay in the API's memory while it runs, as today.

**What stays readable on the server for root:**

- **the env values and secret files of every app that runs on this server**, those of Defect Drainer and Skill Forge too once they move here. Docker keeps them in plain form on the disk and shows them in `docker inspect`. The same is true on every host. So Joe's wish holds for everything saved in Deploybot, but an agent with root on a server still sees the passwords of the apps that run there;
- the AWS login;
- the login of the host agent on this server;
- the MCP server's own secret, which can do nothing without a signed-in person's token; the demo's own login and assistant key; the private keys of the web certificates.

Only the AWS login opens secrets saved in Deploybot, and only from this server's address.

## In AWS

One script, reviewed before use, makes everything and reads it back. Joe runs it in AWS CloudShell; no agent does.

- **The key:** symmetric, Sydney, one region, AWS changes its inner material every year by itself. The delay before a deletion is 30 days, the longest.
- **Its policy** has three statements, and none that hands the key to the account's other permissions:
  1. The server's login may `Encrypt` and `Decrypt`, only with `app=deploybot` in the context and only from the server's fixed address, and `DescribeKey`.
  2. Joe's own login, by name, may manage the key. It can't encrypt or decrypt; Joe has the recovery key for that. The script asks which login that is. If it is the account's root user, the statement also needs the condition `aws:PrincipalArn`, because that name alone would mean the whole account.
  3. An explicit refusal for everyone except Joe's login of `PutKeyPolicy`, `CreateGrant`, `DisableKey` and `ScheduleKeyDeletion`, and for everyone except the server's login of `Encrypt`, `Decrypt`, `ReEncrypt*` and `GenerateDataKey*`.

  The script reads the policy back, compares it, and tries it with the agents' login: each call must be refused. If Joe's login were ever deleted, only AWS's support could give the key a manager again, so the script says which login it names.
- **The server's login:** a user that may use this key and nothing else in the account.
- **The login that agents use in AWS** is refused, by name, on: the key; the log and its bucket; the alerts and their mail topic; the bucket with Deploybot's backups; and all of Lightsail, so the server, its address, its firewall and its snapshots. **The change-over starts only after a call on each of these was refused,** or after that login was switched off and shown to have no key and no session.
- **The record:** a CloudTrail trail in a bucket of its own, kept for a year (a value at the top of the script) under object lock, so that nobody can delete or change it earlier. The script checks that log files really arrive there.
- **Emails to Joe,** made from the log with CloudWatch filters, because AWS's event rules leave out openings unless they are set up in a special way. AWS writes the log with some minutes of delay. An email comes when:
  - the key is disabled, scheduled for deletion or gets another policy or a grant, or the log is stopped or changed;
  - AWS refuses a call on the key;
  - there are more openings in an hour than a number at the top of the script, set from the first week's normal use;
  - a call comes from another program than the API, by the name it gives. A name can be copied, so this is only a hint.

  The log can't always tell a wrong opening from a normal one, since the server itself opens many secrets to mask its logs.
- **The login's way to the server:** the script locks it to a one-time key that the server made. Joe carries only locked text from one page to the other.

**Why not the server's built-in identity** (the metadata address of a cloud server), which needs no stored login: every program on the server could ask for it, other containers included. The login in the API's file is only for the API. Changing it once a year is one run of the script.

## Changing over

1. **Release A** can read both forms and writes the old one while `BOT_KMS_KEY` is not set. Migration 0086 comes with it.
2. Joe makes a new recovery key, away from the server, and runs the AWS script and one block on the server. The API starts again, Joe confirms the recovery key in the console, and from then on the API writes the new form. Backups are locked to the new key too. The one before is kept until the last backup made with it is deleted.
3. **The API converts what is there by itself,** in small groups: open with the old key, lock the new way, open again and compare, then replace the row only if it has not changed since. It can stop and go on at any time. Server settings show "Still on the old keys: N".
4. When N is 0, Joe takes `BOT_SECRETS_KEY` and `BOT_SEAL_KEY` out of the file with a second block, which refuses to do so while N is not 0. The same block locks the other settings, checks the memory limit of the `api` entry and makes the server's swap file new.
5. **New passwords.** After step 4 Joe replaces the ones in the settings file: the database logins, the Google and GitHub sign-in secrets, the mail key, the assistant's key and the MCP secret. The important app secrets follow at the next occasion. The session prepares a list with a link for each.
6. A new backup is made that day, and a practice restore opens every secret in it **with the recovery key alone**. Practices run on another, empty server that is deleted afterwards, never on the live one.
7. **The locked copy of the old two keys stays needed** until the last backup made before step 4 is deleted. With today's settings that is 14 days in Deploybot and 7 more in the bucket, so 21 days after step 4; Server settings work the date out from the backups that exist, or say that it can't be told, when the address of a backed-up database does not open. The bucket's days are added by hand. Then Joe deletes the copy.

What else must be done before the change-over is in deploybot-internal, `security/keys-and-own-server.md`.

**Migration 0086:** `key_version` for `app.server_settings` and for SQL results; checks that fit the longer text (`app.env_values` and registry logins take at most 4,112 bytes today, and a file's encrypted text must be exactly 16 bytes longer than the file); the rights the API needs to replace a row, also in tables that it only adds to today (replaced env values, host files, storage and database keys); and a change to the trigger that keeps replaced env values: a conversion is not a new value, so the trigger skips it when the conversion says so inside its own transaction. Without that, each converted value would leave a copy under the old key.

**The server's own rows.** The confirmed recovery key, the two keys that were derived from the old ones (env hash, report drafts) and the time of the conversion's end are locked rows in `app.server_settings` with names that start with `internal.`; the page neither lists nor saves them.

**Way back.** Up to the owner's confirmation in step 2: deploy the older server. After step 2, release A is the oldest version that can read the data; the migration's way down refuses while a row has the new form. To leave AWS on purpose, `relock` (below) does it.

## When something is lost

| Lost | What to do |
|---|---|
| The server | New server, a backup, the settings file from its locked copy, a new address in the key's policy. `docs/database-recovery.md` and `docs/move-server.md` get these steps |
| The AWS login leaked | Run the script's step that makes a new one and deletes the old. No secret is encrypted again |
| Someone had root on the server | **Disable the key in AWS.** Deploys and logs stop within minutes: AWS needs a moment, and opened small keys stay up to five minutes in memory. To stop at once, stop the API too. Running apps go on. Then **replace every secret**, those of the apps on this server included |
| The AWS account or the key | Make a key elsewhere, then `deploybot-server relock` on the server: it asks for the recovery key without showing it, opens each secret with it, encrypts it again with a new small key under the new KMS key, and forgets the recovery key. The locked settings of the file are done too. Without `BOT_KMS_KEY` in the file it goes back to the two old keys, and the settings become plain text. This is the only time the recovery key is typed on the live server. Make a new one afterwards |
| The recovery key | While AWS works, nothing is lost. Make a new one and confirm it in the console; the API then encrypts every secret again with the new lock |
| Both the KMS key and the recovery key | Every saved secret is gone. This is the one case without a way back |

The recovery key is the one that already opens the backups. It belongs in the password manager and on paper, never on a server, apart from `relock`.

## API (v1.144)

- The answers of `POST /v1/server-settings/read`, `save` and `clear` (the server's owner) get `keys`: `{"service": "off"|"ready"|"unreachable"|"refused", "old": N, "total": N, "old_keys_needed_until": time or null, "old_keys_unknown": true or false, "recovery": {"fingerprint": text or null, "new_fingerprint": text or null}}`.
- `POST /v1/server-settings/challenge` `{"purpose": "recovery-key"}` prepares the passkey prompt, which counts for that one key, and `POST /v1/server-settings/recovery-key` `{"credential", "fingerprint"}` confirms it and answers with the list. The server's owner only, in the console; refused when the fingerprint is not the one in the host's file.
- `unavailable` gets three new messages (AWS does not answer; AWS refuses; no recovery key is confirmed yet). No new code, no other route changes.
- No tool and no agent session can lock, convert or change any of it.

## Decisions (Joe, 2026-12-30: as recommended)

| # | Question | Recommendation |
|---|---|---|
| K1 | What locks the small keys in AWS | **One symmetric KMS key**, not a key pair. The recovery lock uses your key pair idea |
| K2 | Keep opened small keys in memory | **Yes, 5 minutes.** Without it logs get slow; the KMS key itself never comes to the server |
| K3 | Lock the other passwords in the settings file too | **Yes**, in the same change-over. You said "or elsewhere", and SSH into this server depends on it |
| K4 | Which recovery key | **One for backups and secrets**, so there is one thing to keep safe, but a new one, made at the change-over |
| K5 | If AWS does not answer | Deploys and logs that need a secret wait; apps go on running. **No second copy of a key on the server** for that case |
| K6 | The passwords of running apps stay readable for root on their server | **Accept it.** An app can't run without them. The protection there is who gets root, which is the second spec |
| K7 | Replace the passwords at the change-over | **Yes**, the settings file's right after the change-over, the apps' step by step |

## Build order

1. Product Kit: `oauth/connect` takes a product's own lock.
2. The new form, the call to KMS and the settings (no new dependency: the repository already signs AWS requests for the backups; tested against AWS's published examples).
3. Conversion, `keys` on Server settings and migration 0086, then `lock-settings` and `relock` in a pull request of their own. No recovery key is confirmed on a live server before both are released, because `relock` is the way back.
4. The AWS script and the two server blocks; they live in deploybot-internal.
5. The practice restore opens every secret with the recovery key.

Each part gets its own security review before it merges, the script and blocks before Joe runs them. Docs in the same pull requests: `api/README.md`, `api/docs/design.md`, `docs/containers.md`, `docs/database-recovery.md`, `docs/move-server.md`, `docs/contract-status.md`, `CHANGELOG.md`.

## Acceptance

1. With `BOT_KMS_KEY` set and no old key, every use in the two tables above works, each with a test against a stand-in for KMS that checks the context.
2. A lock moved to another row, another kind or another project is refused by KMS's check and, with that check left out, by Deploybot's.
3. A value saved the new way opens with the recovery key and no AWS, and with AWS and no recovery key.
4. Conversion: stopped in the middle and started again, it ends at 0; a value changed during it keeps the change; no copy under the old key is left, also not among the replaced values; every env hash is the same before and after.
5. AWS silent, refusing and slow: the right message each time, no log line shown without masking, no endless wait. With the key disabled, nothing opens after the memory's time.
6. No key, small key, secret, AWS login or recovery key appears in a log, an error, a page or a support answer.
7. After `lock-settings`, neither the settings file nor `docker inspect` of the API's container holds a plain secret of the list; the API starts; a locked value moved to another setting's name is refused.
8. On the real account, before the change-over: a call from another address, without the context, or with the agents' login is refused, and the refusal reaches Joe by email; so does a burst of openings above the set number. The agents' login is refused on everything listed under "In AWS".
9. A practice restore of a real backup, on a server of its own, opens every secret with the recovery key alone.
10. Without `BOT_KMS_KEY`, everything works as in the release before.
11. A changed byte in either lock makes the next normal opening fail. A lock moved to another record is refused also while its small key is in memory.
12. A new recovery key in the host's file changes nothing until the owner confirmed it with a passkey; an agent session, another person and a wrong fingerprint are refused; both emails arrive.
