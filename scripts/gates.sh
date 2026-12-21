#!/usr/bin/env bash
# The change gates, the same commands CI (.github/workflows/checks.yml) runs on
# a release pull request. Authors run `--changed` before opening a pull request
# into dev, and the review thread runs it on the PR branch with the latest
# origin/dev merged in, before it merges (AGENTS.md "Merging into dev").
#
#   scripts/gates.sh --changed [base]  the checks the path map selects for the
#                                      changes since base (default origin/dev)
#   scripts/gates.sh                   every check: go, db, console
#   scripts/gates.sh go console        only those checks (CI passes what the path map leaves)
#
# Run as a non-root user. The db check needs DEPLOYBOT_TEST_DATABASE_URL and
# DEPLOYBOT_TEST_API_DATABASE_URL (scripts/cloud-setup.sh sets up the database).
set -euo pipefail
cd "$(dirname "$0")/.."

if [ "${1:-}" = --changed ]; then
	# Only the checks the path map selects for this branch's changes since the
	# merge base with base (default origin/dev), as CI does on a release PR.
	base=${2:-origin/dev}
	if out=$(go run ./scripts/pathgates "$base"); then
		echo "$out"
		read -r -a checks <<<"$(sed -n 's/^run: *//p' <<<"$out")"
		if [ ${#checks[@]} -eq 0 ]; then
			echo "gates: the path map selects no checks for these changes"
			exit 0
		fi
	else
		echo "gates: pathgates failed, running every check"
		checks=()
	fi
else
	checks=("$@")
fi
[ ${#checks[@]} -gt 0 ] || checks=(go db console)
has() {
	local c
	for c in "${checks[@]}"; do [ "$c" = "$1" ] && return 0; done
	return 1
}
for c in "${checks[@]}"; do
	case "$c" in go | db | console) ;; *) echo "gates: unknown check $c" >&2; exit 2 ;; esac
done
[ "$(id -u)" -ne 0 ] || { echo "gates: run as a non-root user" >&2; exit 1; }

if has go || has db; then
	echo "== gofmt -l ."
	out=$(gofmt -l .)
	[ -z "$out" ] || { echo "$out"; exit 1; }
	echo "== go build ./... ; go vet ./..."
	go build ./...
	go vet ./...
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

if has console; then
	echo "== console: pnpm install --frozen-lockfile && pnpm check && pnpm test"
	(cd console && pnpm install --frozen-lockfile && pnpm check && pnpm test)
fi
echo "gates passed: ${checks[*]}"
