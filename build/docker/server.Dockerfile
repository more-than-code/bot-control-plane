# Deploybot server image: ghcr.io/more-than-code/deploybot-server
# (api-v1 v1.50 item 5, spec docs/spec-deploybot-on-containers.md section 3.1).
# One static binary on distroless nonroot, with the console built in
# (docs/spec-console-embedded.md §4.5) and the public demo's page
# (docs/spec-public-demo.md). Modes: api, api --migrate, mcp, demo, health <url>. Build from the repository root; see docs/containers.md.
#
# Base images are pinned by digest (multi-arch index). Refresh the lines
# together, on purpose, and record the change in the release notes.
ARG NODE_IMAGE=docker.io/library/node:24-bookworm-slim@sha256:dc26ae92c9fb15cf6b1d63e20f0944b2efe0f115b20e00be48fb23fceb061c54
ARG GO_IMAGE=docker.io/library/golang:1.27.1-bookworm@sha256:8d48e12ec56735e9358640898b9d9b9fcca110612ed8a5567438c0a1baa24e66
ARG BASE_IMAGE=gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab

# The console build runs on the builder's platform; its output is plain files.
FROM --platform=$BUILDPLATFORM ${NODE_IMAGE} AS console
# pnpm through corepack, pinned by version and the npm registry's sha512.
ARG PNPM_SPEC=pnpm@12.5.1+sha512.e3f305bc784a2bc89f5ad3b6138889470fae8d2af5f36b61216ec91c2c3d64089775f9de38aac331044ea40f245cb0d5666392dfdf65824e1907ef6a2c62de5f
# Set by `--source-date-epoch` (podman) or `--build-arg SOURCE_DATE_EPOCH`
# (docker); it fixes SvelteKit's version name (svelte.config.js), so the
# embedded files, and the binary, match the release bundle's.
ARG SOURCE_DATE_EPOCH
ENV CI=true
ENV COREPACK_ENABLE_DOWNLOAD_PROMPT=0
RUN corepack enable pnpm && corepack install --global "${PNPM_SPEC}"
# The repository layout is kept: the console reads ../CHANGELOG.md at build time.
WORKDIR /src/console
COPY console/package.json console/pnpm-lock.yaml console/pnpm-workspace.yaml ./
RUN pnpm install --frozen-lockfile
COPY CHANGELOG.md /src/CHANGELOG.md
COPY console/ ./
RUN pnpm run build && test -f build/200.html
# The public demo's page, with the same pins.
WORKDIR /src/demo/web
COPY demo/web/package.json demo/web/pnpm-lock.yaml demo/web/pnpm-workspace.yaml ./
RUN pnpm install --frozen-lockfile
COPY demo/web/ ./
RUN pnpm run build && test -f build/200.html

# The Go build stage runs on the builder's platform and cross-compiles.
FROM --platform=$BUILDPLATFORM ${GO_IMAGE} AS build
ARG TARGETOS=linux
ARG TARGETARCH
ENV CGO_ENABLED=0 GOTOOLCHAIN=local GOFLAGS=-mod=readonly
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# Both pages go into their embed folders (scripts/build-console-embed.sh does
# the same for the release bundle); a local build there is replaced.
RUN find api/internal/consoleui/dist demo/webui/dist -mindepth 1 -maxdepth 1 ! -name .gitignore ! -name index.html -exec rm -rf {} +
COPY --from=console /src/console/build/ api/internal/consoleui/dist/
COPY --from=console /src/demo/web/build/ demo/webui/dist/
# The same flags as the release binaries (tasks/ops/release-runbook.md): the
# output depends only on the source and the toolchain.
RUN GOOS="${TARGETOS}" GOARCH="${TARGETARCH:-$(go env GOARCH)}" \
    go build -trimpath -buildvcs=false -ldflags "-s -w" -o /out/deploybot-server ./cmd/deploybot-server

FROM ${BASE_IMAGE}
COPY --from=build /out/deploybot-server /usr/local/bin/deploybot-server
USER nonroot:nonroot
# No baked HEALTHCHECK: each catalog entry (api, mcp) sets its own Docker
# healthcheck for its own port, so another process on a default port cannot
# mask a broken container (docs/containers.md).
ENTRYPOINT ["/usr/local/bin/deploybot-server"]
CMD ["api"]
