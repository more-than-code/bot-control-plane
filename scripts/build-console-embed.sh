#!/usr/bin/env bash
# Build the console and put it into the API binary's embed folder
# (docs/spec-console-embedded.md §4.3): console/build/ is copied into
# api/internal/consoleui/dist/, beside the placeholder index.html that git
# keeps. Run it before `go build` for a binary that serves the console;
# without it the binary serves the placeholder page.
# Set SOURCE_DATE_EPOCH for a reproducible build (svelte.config.js).
# Usage: scripts/build-console-embed.sh
# Needs node 22+ and pnpm on PATH.
set -euo pipefail

root="$(cd "$(dirname "$0")/.." && pwd)"
dist="$root/api/internal/consoleui/dist"

(cd "$root/console" && CI=true pnpm install --frozen-lockfile && pnpm build)
[[ -f "$root/console/build/200.html" ]] || { echo "console/build/200.html is missing" >&2; exit 1; }

# Drop an earlier build; keep the files git tracks.
find "$dist" -mindepth 1 -maxdepth 1 ! -name .gitignore ! -name index.html -exec rm -rf {} +
cp -R "$root/console/build/." "$dist/"
