# Container images

api-v1 v1.50 items 5 and 9 (umbrella spec `docs/spec-deploybot-on-containers.md` §3.1). One server image, built from a release tag and deployed only by digest (the images for database backups, for copying volumes and for the public demo's sample app are separate: "Backup image", "Copy image" and "Demo app image" below). The console is built into the server binary (`docs/spec-console-embedded.md`); the Node console image `deploybot-console` is no longer built:

| Image | Dockerfile | Contents |
|-------|------------|----------|
| `ghcr.io/more-than-code/deploybot-server` | `build/docker/server.Dockerfile` | `deploybot-server` (static, `CGO_ENABLED=0 -trimpath -ldflags "-s -w"`, the release flags) on `gcr.io/distroless/static-debian12:nonroot`, with the static builds of the console and of the public demo's page embedded (a Node build stage runs `pnpm build` in `console/` and `demo/web/`, and the Go stage copies them into `api/internal/consoleui/dist` and `demo/webui/dist`, as `scripts/build-console-embed.sh` does for the bundle). Entrypoint `deploybot-server`, default command `api`; also `api --migrate`, `mcp`, `demo`, `health <url>`. **No baked HEALTHCHECK**: each entry sets its own (below). |

The base images (Node for the console stage, Go for the build stage, distroless for the result) are pinned by the digest of their multi-arch index, in an `ARG` at the top of the Dockerfile. pnpm comes through corepack, pinned by version and the npm registry's sha512 (`PNPM_SPEC`). Change a pin on purpose, in its own commit, and note it in the release.

## Catalog entries (host networking)

Each entry sets its own Docker healthcheck on its own port, so another process listening on a default port cannot make a broken container look healthy. Examples, with the containers on ports that differ from the systemd units during a cutover:

- **api** (`kind` service, `network` `"host"`, `command` `["api"]`, `ports` `[{"host":8190,"container":8190}]`, `BOT_API_LISTEN=127.0.0.1:8190` in its host env file):
  `"healthcheck": {"test": ["/usr/local/bin/deploybot-server", "health", "http://127.0.0.1:8190/health"]}`
- **mcp** (`command` `["mcp"]`, port 8191, `BOT_MCP_LISTEN=127.0.0.1:8191`):
  `"healthcheck": {"test": ["/usr/local/bin/deploybot-server", "health", "http://127.0.0.1:8191/health"]}`
- **migrate** (`kind` job, `command` `["api", "--migrate"]`): no healthcheck.
- **demo**: the public demo, on a bridge network instead (`demo/README.md`, `demo/entries/demo.json`).
- **console**: until the cutover (`docs/spec-console-embedded.md` §9 PR 9) the existing entry keeps running the last released `deploybot-console` image by digest; that image is also the way back after the cutover (§8, §12 A9). New releases build no console image.

`ports[].host` in host mode is only the loopback port the agent's own health wait probes (agent-protocol v1.21 item 3).

## Secrets

Configuration comes from the environment at run time: the same variables as the units. The secrets (`BOT_SECRETS_KEY`, `BOT_SEAL_KEY`, `BOT_KMS_SECRET_ACCESS_KEY`, `BOT_ASSISTANT_API_KEY`, `BOT_FILES_SECRET_ACCESS_KEY`, `BOT_API_MCP_CLIENT_SECRET`, `BOT_API_GITHUB_CLIENT_SECRET`, `BOT_API_GITHUB_SIGNIN_CLIENT_SECRET`, `BOT_MCP_CLIENT_SECRET`) can be env values or `*_FILE` paths to mounted 0600 files, never both (`api/README.md`, Deploybot on containers). The robot check's keys and the agent release webhook secret, the assistant's key and who the assistant may prepare changes for can also be saved in the console by the server's owner, sealed in the database (`api/README.md`, Keys saved in the console); every other key stays on the host.

- With a key in AWS the API's secrets can be locked in its env file (`api/README.md`, "Locked settings"); what follows is then true of the locked text only.
- Env values are visible to root on the host (`docker inspect`, `/proc/<pid>/environ`). Put them only in the host-owned env file (`runner.toml` `host_env_files`, root 0600, agent-protocol v1.21 item 4).
- Never put them in a catalog entry's `env` or in an env set: that would send them through Deploybot itself.
- Nothing secret is built into an image; `.dockerignore` keeps `.env`, `*.env`, `*.pem`, `*.key`, secret-named files (source files excepted) and task notes out of the build context.

## Build

From the repository root at the release tag, with a clean tree. The build context is the repository root.

```sh
git checkout vX.Y.Z
export SOURCE_DATE_EPOCH="$(git log -1 --format=%ct)"

# Podman
podman build --format docker --platform linux/amd64 \
  --source-date-epoch "$SOURCE_DATE_EPOCH" --rewrite-timestamp \
  -f build/docker/server.Dockerfile -t deploybot-server:vX.Y.Z .

# Docker with BuildKit (buildx 0.13 or later)
docker buildx build --platform linux/amd64 \
  --build-arg SOURCE_DATE_EPOCH \
  --output type=docker,rewrite-timestamp=true \
  -f build/docker/server.Dockerfile -t deploybot-server:vX.Y.Z .
```

`SOURCE_DATE_EPOCH` (the tag's commit time) sets the image creation time and, with the timestamp rewrite, the layer file times; in the console stage it also fixes SvelteKit's version name (`console/svelte.config.js`), so the embedded files match the bundle's. So the same tag, base digests and builder give the same image id. Check it the way the runbook checks the binaries: build twice (`--no-cache`) and compare `podman image inspect --format '{{.Id}}'`. The server binary inside is byte-for-byte the release binary for the same platform. Both build stages run on the builder's platform (the Go binary is cross-compiled; the console output is plain files).

Targets: `linux/amd64` for us1; `linux/arm64` builds the same way for the Pis.

## Publish and deploy

The release workflow (`.github/workflows/release.yml`) builds the server image for `linux/amd64` and `linux/arm64` twice from the release commit and compares them. Before pushing it checks them as the manual build did (`docs/spec-release-image-checks.md`): `scripts/check-images.sh` fails unless the image runs as a user other than root and the server binary in each platform's image is byte for byte the release binary (which embeds the console); then the smoke checks below run on the amd64 server image. It pushes it by tag, checks the pushed digest is the one it built, and writes the digest into the release notes. A manual push (the build above, then `podman push --digestfile`) is only a fallback, on Joe's yes. Catalog entries reference `ghcr.io/more-than-code/deploybot-server@sha256:…`, never a tag. The images are public, so hosts need no registry login.

## Backup image

`ghcr.io/more-than-code/deploybot-backup` (`build/docker/backup.Dockerfile`) is a separate image with a workflow of its own, `.github/workflows/backup-image.yml`. It holds one Go program (`cmd/deploybot-backup`, package `backup`) and the Postgres 17 and 18 programs from the official Debian images, pinned by digest, and runs as `postgres`, not root. What it does: `docs/spec-database-backup.md`; its mode `query`, which runs SQL: `docs/spec-sql-runs.md`.

The workflow runs when a change to the image's files is merged into `dev`. It builds the image, checks it with `scripts/check-backup-image.sh` (a real backup, restore test, restore and SQL run of a Postgres 17 and 18 within the memory a run gets), pushes it for `linux/amd64` and `linux/arm64` under the commit's hash and prints the digest. Nothing uses that image until its digest is committed to the server code, so that is a second pull request. A new Postgres minor version means new base digests in the Dockerfile, then the same two steps. An update of `age` or `pgx` in `go.mod` does not start the workflow: run it by hand after such a merge.

The package is public, so hosts pull it without a login.

Check a local build (needs Go) with `docker build -f build/docker/backup.Dockerfile -t backup:local . && scripts/check-backup-image.sh backup:local`.

## Copy image

`ghcr.io/more-than-code/deploybot-copy` (`build/docker/copy.Dockerfile`) copies a volume from one host to another (`docs/spec-volume-copy.md`). It holds one static Go program (`cmd/deploybot-copy`, package `volumecopy`) and the CA certificates, and nothing else. It runs as root, because a copy keeps every file's owner and mode, and gives up the rights it does not need when it starts (`volumecopy/rights.go`).

Its workflow, `.github/workflows/copy-image.yml`, runs when a change to the image's files is merged into `dev`. It builds the image, checks it with `scripts/check-copy-image.sh` (two containers copy a volume with 20,000 files, other owners and access lists, in both directions, within the memory a run gets), pushes it for `linux/amd64` and `linux/arm64` under the commit's hash and prints the digest. Nothing uses that image until its digest is committed to the server code. An update of `golang.org/x/crypto`, `golang.org/x/sys` or `github.com/coder/websocket` in `go.mod` does not start the workflow: run it by hand after such a merge. After its first push the package has to be made public once, so that hosts pull it without a login.

Check a local build (needs Go and root) with `docker build -f build/docker/copy.Dockerfile -t copy:local . && sudo scripts/check-copy-image.sh copy:local`.

## Demo app image

`ghcr.io/more-than-code/deploybot-demo-app` (`build/docker/demo-app.Dockerfile`) is the only thing a visitor of the public demo can deploy (`docs/spec-public-demo.md`, D1). It holds one static Go program and nothing else, runs as user 65532 and comes in three versions: `v1`, `v2` and `broken`, whose health check always fails.

Its workflow, `.github/workflows/demo-image.yml`, runs when a change to the image's files is merged into `dev`. It builds the three versions, checks each with `scripts/check-demo-image.sh`, pushes them for `linux/amd64` and `linux/arm64` as `v1`, `v2` and `broken` and under the commit's hash, and prints the three digests. They go into the demo's settings `DEMO_IMAGE_V1`, `DEMO_IMAGE_V2` and `DEMO_IMAGE_BROKEN`: nothing runs a tag. After its first push the package has to be made public once, so that the demo server pulls it without a login.

Check a local build with `docker build -f build/docker/demo-app.Dockerfile --build-arg VERSION=v1 -t demo:v1 . && scripts/check-demo-image.sh demo:v1 v1`.

## Smoke checks

```sh
podman run --rm deploybot-server:vX.Y.Z --help                    # usage, exit 0
podman run --rm deploybot-server:vX.Y.Z health http://127.0.0.1:1/ # exit 1 (nothing listening)
podman run --rm deploybot-server:vX.Y.Z health http://example.com/ # exit 2 (not loopback)
```
