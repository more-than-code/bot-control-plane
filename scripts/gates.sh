#!/usr/bin/env bash
# The change gates' commands. The path map (.github/path-gates.json, `commands`)
# calls this once per check before a merge into dev, and CI
# (.github/workflows/checks.yml) calls it on a release pull request with the
# checks the map leaves. How to run the ones a branch needs: AGENTS.md "Merging
# into dev".
#
#   scripts/gates.sh                   every check: go, db, console, charts
#   scripts/gates.sh go console        only those checks (CI passes what the path map leaves)
#
# Run as a non-root user. The db and charts checks need DEPLOYBOT_TEST_DATABASE_URL and
# DEPLOYBOT_TEST_API_DATABASE_URL (scripts/cloud-setup.sh sets up the database).
set -euo pipefail
cd "$(dirname "$0")/.."

checks=("$@")
[ ${#checks[@]} -gt 0 ] || checks=(go db console charts)
has() {
	local c
	for c in "${checks[@]}"; do [ "$c" = "$1" ] && return 0; done
	return 1
}
for c in "${checks[@]}"; do
	case "$c" in go | db | console | charts) ;; *) echo "gates: unknown check $c" >&2; exit 2 ;; esac
done
[ "$(id -u)" -ne 0 ] || { echo "gates: run as a non-root user" >&2; exit 1; }

if has go || has db; then
	echo "== gofmt -l ."
	out=$(gofmt -l .)
	[ -z "$out" ] || { echo "$out"; exit 1; }
	echo "== go build ./... ; go vet ./..."
	go build ./...
	go vet ./...
	go vet -tags chartpath ./api/internal/chartpath/
fi

if has db; then
	[ -n "${DEPLOYBOT_TEST_DATABASE_URL:-}" ] && [ -n "${DEPLOYBOT_TEST_API_DATABASE_URL:-}" ] ||
		{ echo "gates: db needs DEPLOYBOT_TEST_DATABASE_URL and DEPLOYBOT_TEST_API_DATABASE_URL" >&2; exit 1; }
	echo "== BOT_TEST_PERF=1 go test -count=1 ./... (test database, 0 skipped)"
	log=$(mktemp)
	trap 'rm -f "$log"' EXIT
	BOT_TEST_PERF=1 go test -count=1 -json ./... >"$log" ||
		{
			# The output of each failed test and package, nothing else.
			jq -rs '[.[] | select(.Action == "fail") | {p: .Package, t: (.Test // "")}] as $f
				| .[] | select(.Action == "output") | select(. as $e | $f | any(.p == $e.Package and .t == ($e.Test // "")))
				| .Output' "$log" | tail -200
			exit 1
		}
	skips=$(grep -c '"Action":"skip","Package":"[^"]*","Test"' "$log" || true)
	echo "skipped tests: $skips"
	[ "$skips" = 0 ] || { grep '"Action":"skip","Package":"[^"]*","Test"' "$log"; exit 1; }
	echo "== go test -count=2 ./api/internal/db/"
	go test -count=2 ./api/internal/db/
elif has go; then
	echo "== go test -count=1 ./..."
	go test -count=1 ./...
fi

if has go; then
	echo "== node --test scripts/path-map.test.mjs (the path map against the code)"
	node --test scripts/path-map.test.mjs
	echo "== node --test approve/tests/site.test.mjs (the approval page)"
	node --test approve/tests/site.test.mjs
fi

if has console; then
	for web in console demo/web; do
		echo "== $web: pnpm install --frozen-lockfile && pnpm check && pnpm test"
		(cd "$web" && pnpm install --frozen-lockfile && pnpm check && pnpm test)
	done
fi
if has charts; then
	echo "== the way from a host's readings to its charts (test database, console)"
	(cd console && pnpm install --frozen-lockfile)
	go test -count=1 -tags chartpath ./api/internal/chartpath/
fi
echo "gates passed: ${checks[*]}"
