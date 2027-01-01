#!/usr/bin/env bash
# Build the release bundle for one tag into dist/ (or OUT_DIR), reproducibly
# (spec bot-agent docs/spec-release-workflow.md §4; built from PR #4):
#   deploybot-server-<tag>-linux-amd64   server binary (API, MCP and the embedded
#                                        console, docs/spec-console-embedded.md, and
#                                        the public demo, docs/spec-public-demo.md)
#   deploybot-server-<tag>-linux-arm64   the same for arm64
#   deploybot-relay-linux-amd64          the SSH relay's program (docs/relay.md); its
#                                        server's start script downloads this name
#   relay-setup.sh                       the script that sets up an organization's own
#                                        relay (docs/relay.md, "The setup script")
#   RELEASE.md                           the tag's CHANGELOG.md section
#   SHA256SUMS                           sums of the files above
# Usage: scripts/release-bundle.sh vX.Y.Z [OUT_DIR]
# Refuses a tag that is not the newest CHANGELOG.md entry or the console
# package.json version, and a dirty work tree. Needs go, git, node 22+ and pnpm
# on PATH.
set -euo pipefail

tag="${1:-}"
if [[ ! "$tag" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
  echo "usage: $0 vX.Y.Z" >&2
  exit 2
fi
version="${tag#v}"
root="$(cd "$(dirname "$0")/.." && pwd)"
cd "$root"

newest="$(sed -n 's/^## v\([0-9][0-9.]*\) — .*/\1/p' CHANGELOG.md | head -n1)"
if [[ "$newest" != "$version" ]]; then
  echo "tag $tag is not the newest CHANGELOG.md entry (v$newest)" >&2
  exit 1
fi
pkg="$(node -p 'require("./console/package.json").version')"
if [[ "$pkg" != "$version" ]]; then
  echo "tag $tag does not match console/package.json version $pkg" >&2
  exit 1
fi

if [[ -n "$(git status --porcelain --untracked-files=no)" ]]; then
  echo "work tree has uncommitted changes" >&2
  exit 1
fi
export SOURCE_DATE_EPOCH="${SOURCE_DATE_EPOCH:-$(git log -1 --format=%ct)}"
export LC_ALL=C TZ=UTC

dist="${2:-$root/dist}"
rm -rf "$dist"
mkdir -p "$dist"

# The console and the demo page go into the binary (scripts/build-console-embed.sh).
scripts/build-console-embed.sh
[[ -f api/internal/consoleui/dist/200.html ]] || { echo "the console build is not in api/internal/consoleui/dist" >&2; exit 1; }
[[ -f demo/webui/dist/200.html ]] || { echo "the demo page is not in demo/webui/dist" >&2; exit 1; }

servers=()
for arch in amd64 arm64; do
  server="deploybot-server-$tag-linux-$arch"
  CGO_ENABLED=0 GOOS=linux GOARCH="$arch" \
    go build -trimpath -buildvcs=false -ldflags='-s -w' -o "$dist/$server" ./cmd/deploybot-server
  servers+=("$server")
done
relay=deploybot-relay-linux-amd64
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
  go build -trimpath -buildvcs=false -ldflags='-s -w' -o "$dist/$relay" ./cmd/deploybot-relay
setup=relay-setup.sh
go run ./relay/scripts/setup "$tag" "$(sha256sum "$dist/$relay" | cut -d' ' -f1)" > "$dist/$setup"
bash -n "$dist/$setup"

# The tag's section: from its heading up to the next release heading.
awk -v head="## $tag — " '
  index($0, head) == 1 { on = 1; print; next }
  on && /^## v/ { exit }
  on { print }
' CHANGELOG.md > "$dist/RELEASE.md"

(cd "$dist" && sha256sum "${servers[@]}" "$relay" "$setup" RELEASE.md > SHA256SUMS)
ls -l "$dist"
