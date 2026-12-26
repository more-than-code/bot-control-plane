# Deploybot backup image: ghcr.io/more-than-code/deploybot-backup
# (docs/spec-database-backup.md, "How a backup runs"). One Go program and the
# Postgres 17 and 18 programs, server included (a restore test starts one).
# Runs as the unprivileged user postgres. Build from the repository root; the
# workflow .github/workflows/backup-image.yml publishes it.
#
# Base images are pinned by digest (multi-arch index). Both Postgres images are
# the Debian trixie builds, so they share their system libraries. Refresh the
# lines on purpose; a new Postgres minor version means a new image digest in
# the server code.
ARG GO_IMAGE=docker.io/library/golang:1.27.1-bookworm@sha256:8d48e12ec56735e9358640898b9d9b9fcca110612ed8a5567438c0a1baa24e66
ARG PG17_IMAGE=docker.io/library/postgres:17-trixie@sha256:00bac32e99d4924150fa2a55aa5ae7ef0cea493b04f9484af55219ca20152a57
ARG PG18_IMAGE=docker.io/library/postgres:18-trixie@sha256:5bf055c7e002b432aea71501b03b09c53097f68e4456a87529efb48637fae579

FROM --platform=$BUILDPLATFORM ${GO_IMAGE} AS build
ARG TARGETOS=linux
ARG TARGETARCH
ENV CGO_ENABLED=0 GOTOOLCHAIN=local GOFLAGS=-mod=readonly
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY backup/ backup/
COPY cmd/deploybot-backup/ cmd/deploybot-backup/
RUN GOOS="${TARGETOS}" GOARCH="${TARGETARCH:-$(go env GOARCH)}" \
    go build -trimpath -buildvcs=false -ldflags "-s -w" -o /out/deploybot-backup ./cmd/deploybot-backup

FROM ${PG17_IMAGE} AS pg17

FROM ${PG18_IMAGE} AS files
COPY --from=pg17 /usr/lib/postgresql/17/ /usr/lib/postgresql/17/
COPY --from=pg17 /usr/share/postgresql/17/ /usr/share/postgresql/17/
# The JIT compiler and its LLVM libraries are more than half of the size and
# are not needed here. ldd fails the build if a program misses a library.
RUN set -eu; \
    rm -rf /usr/lib/postgresql/*/lib/bitcode /usr/lib/postgresql/*/lib/llvmjit* \
      /usr/lib/llvm-* /usr/lib/*/libLLVM* /usr/lib/*/libz3* \
      /usr/share/doc /usr/share/man /usr/share/locale /usr/share/postgresql/*/man \
      /etc/ssl/private /etc/ssl/certs/* /var/lib/apt/lists /var/cache /var/log/* /docker-entrypoint-initdb.d \
      /usr/local/bin/docker-entrypoint.sh /usr/local/bin/docker-ensure-initdb.sh /usr/local/bin/gosu; \
    for v in 17 18; do for p in pg_dump pg_restore psql initdb pg_ctl postgres; do \
      if ldd "/usr/lib/postgresql/$v/bin/$p" | grep 'not found'; then exit 1; fi; \
      "/usr/lib/postgresql/$v/bin/$p" --version | grep -q " $v\\."; \
    done; done
# The Postgres image has no CA certificates; the uploads and sslmode=verify-full need them.
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /out/deploybot-backup /usr/local/bin/deploybot-backup

# From scratch, so the Postgres image's VOLUME is not inherited: each run would
# leave an anonymous volume behind.
FROM scratch
COPY --from=files / /
ENV PATH=/usr/local/bin:/usr/bin:/bin LANG=C.UTF-8
WORKDIR /tmp
USER postgres:postgres
ENTRYPOINT ["/usr/local/bin/deploybot-backup"]
