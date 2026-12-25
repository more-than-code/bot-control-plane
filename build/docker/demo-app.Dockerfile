# The public demo's sample app: ghcr.io/more-than-code/deploybot-demo-app
# (docs/spec-public-demo.md, D1), one image per version: v1, v2 and broken.
# From scratch: one static program, no shell, no certificates, not root.
# Build from the repository root with --build-arg VERSION=v1; the workflow
# .github/workflows/demo-image.yml publishes it.
#
# The base image is pinned by digest, the same as in server.Dockerfile.
ARG GO_IMAGE=docker.io/library/golang:1.27.1-bookworm@sha256:8d48e12ec56735e9358640898b9d9b9fcca110612ed8a5567438c0a1baa24e66

FROM --platform=$BUILDPLATFORM ${GO_IMAGE} AS build
ARG TARGETOS=linux
ARG TARGETARCH
ARG VERSION
ENV CGO_ENABLED=0 GOTOOLCHAIN=local GOFLAGS=-mod=readonly
WORKDIR /src
# Standard library only, so no module is downloaded.
COPY go.mod go.sum ./
COPY demo/app/ demo/app/
COPY cmd/deploybot-demo-app/ cmd/deploybot-demo-app/
RUN case "$VERSION" in v1|v2|broken) ;; *) echo "VERSION must be v1, v2 or broken" >&2; exit 1 ;; esac; \
    GOOS="${TARGETOS}" GOARCH="${TARGETARCH:-$(go env GOARCH)}" \
    go build -trimpath -buildvcs=false -ldflags "-s -w -X main.version=${VERSION}" -o /out/deploybot-demo-app ./cmd/deploybot-demo-app

FROM scratch
COPY --from=build /out/deploybot-demo-app /deploybot-demo-app
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/deploybot-demo-app"]
