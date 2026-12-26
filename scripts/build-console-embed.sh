#!/usr/bin/env bash
# Build the two web pages and put them into the server binary's embed folders
# (docs/spec-console-embedded.md §4.3, docs/spec-public-demo.md): console/build/
# is copied into api/internal/consoleui/dist/ and demo/web/build/ into
# demo/webui/dist/, beside the placeholder index.html that git keeps. Run it
# before `go build` for a binary that serves them; without it the binary serves
# the placeholder pages.
# Set SOURCE_DATE_EPOCH for a reproducible build (svelte.config.js).
# Usage: scripts/build-console-embed.sh
# Needs node 22+ and pnpm on PATH.
set -euo pipefail

root="$(cd "$(dirname "$0")/.." && pwd)"

# embed SOURCE DIST
embed() {
	local web="$root/$1" dist="$root/$2"
	(cd "$web" && CI=true pnpm install --frozen-lockfile && pnpm build)
	[[ -f "$web/build/200.html" ]] || { echo "$1/build/200.html is missing" >&2; exit 1; }
	# Drop an earlier build; keep the files git tracks.
	find "$dist" -mindepth 1 -maxdepth 1 ! -name .gitignore ! -name index.html -exec rm -rf {} +
	cp -R "$web/build/." "$dist/"
}
embed console api/internal/consoleui/dist
embed demo/web demo/webui/dist
