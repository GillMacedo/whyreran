#!/bin/sh
# Regenerates the records in examples/records from real go test runs.
#
# It simulates two CI runs: each run starts from a fresh git clone at the
# same path, with the same GOCACHE (as if restored), and the second run is
# for a commit that changes only README.md. The "fixed" pair does the same
# but sets each file's modification time to its last commit time first.
set -eu

repo=$(cd "$(dirname "$0")/.." && pwd)
demo=${WHYRERAN_DEMO:-/tmp/whyreran-demo}
bin="$demo/whyreran"

rm -rf "$demo"
mkdir -p "$demo"
go build -o "$bin" "$repo/plugin/scripts"
export GOCACHE="$demo/gocache"
export GOFLAGS=-mod=mod
unset GITHUB_SHA GODEBUG || true

# The "remote": the example module with two commits.
mkdir "$demo/origin"
cp -R "$repo/examples/invoices/." "$demo/origin/"
rm -f "$demo/origin/report/testdata/out.csv"
cd "$demo/origin"
git init -q
git add -A
GIT_AUTHOR_DATE='2026-12-01T09:00:00Z' GIT_COMMITTER_DATE='2026-12-01T09:00:00Z' \
	git -c user.name=demo -c user.email=demo@example.com commit -q -m 'invoices'
first=$(git rev-parse HEAD)
echo '# invoices' > README.md
git add README.md
GIT_AUTHOR_DATE='2026-12-02T09:00:00Z' GIT_COMMITTER_DATE='2026-12-02T09:00:00Z' \
	git -c user.name=demo -c user.email=demo@example.com commit -q -m 'readme'
second=$(git rev-parse HEAD)

# restore_times sets every file and directory to its last commit time.
restore_times() {
	git ls-files | while read -r f; do
		t=$(git log -1 --format=%cd --date=format:%Y%m%d%H%M.%S -- "$f")
		touch -t "$t" "$f"
	done
	find . -type d -not -path './.git*' | while read -r d; do
		t=$(git log -1 --format=%cd --date=format:%Y%m%d%H%M.%S -- "$d")
		[ -n "$t" ] && touch -t "$t" "$d"
	done
}

# ci_run CLONE_AT RECORD [restore]
ci_run() {
	rm -rf "$demo/work"
	git clone -q "$demo/origin" "$demo/work"
	cd "$demo/work"
	git checkout -q "$1"
	if [ "${3:-}" = restore ]; then restore_times; fi
	# CI spends a few seconds on setup before the tests start.
	sleep 3
	GITHUB_SHA=$1 "$bin" record -o "$2" -- go test ./...
	cd "$demo"
}

out="$repo/examples/records"
mkdir -p "$out"
ci_run "$first" "$out/before.json"
ci_run "$second" "$out/after.json"

rm -rf "$GOCACHE"
ci_run "$first" "$out/fixed-before.json" restore
ci_run "$second" "$out/fixed-after.json" restore
