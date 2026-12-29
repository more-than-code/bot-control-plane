# Deploybot copy image: ghcr.io/more-than-code/deploybot-copy
# (docs/spec-volume-copy.md). From scratch: one static program and the CA
# certificates, no shell. Build from the repository root; the workflow
# .github/workflows/copy-image.yml publishes it.
#
# The base image is pinned by digest, the same as in server.Dockerfile.
ARG GO_IMAGE=docker.io/library/golang:1.27.1-bookworm@sha256:8d48e12ec56735e9358640898b9d9b9fcca110612ed8a5567438c0a1baa24e66

FROM --platform=$BUILDPLATFORM ${GO_IMAGE} AS build
ARG TARGETOS=linux
ARG TARGETARCH
ENV CGO_ENABLED=0 GOTOOLCHAIN=local GOFLAGS=-mod=readonly
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY volumecopy/ volumecopy/
COPY cmd/deploybot-copy/ cmd/deploybot-copy/
RUN GOOS="${TARGETOS}" GOARCH="${TARGETARCH:-$(go env GOARCH)}" \
    go build -trimpath -buildvcs=false -ldflags "-s -w" -o /out/deploybot-copy ./cmd/deploybot-copy

FROM scratch
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /out/deploybot-copy /deploybot-copy
# root, because a copy keeps every file's owner and mode. The program gives up
# the rights it does not need when it starts (volumecopy/rights.go).
USER 0:0
EXPOSE 21900
ENTRYPOINT ["/deploybot-copy"]
