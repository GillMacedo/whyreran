#!/bin/sh
# Captures real go test output with GODEBUG=gocachetest=1 into
# plugin/scripts/testdata, for the parser tests.
# Usage: scripts/capture-testdata.sh [go binary] [suffix]
set -eu

repo=$(cd "$(dirname "$0")/.." && pwd)
gobin=${1:-go}
suffix=${2:-}
out="$repo/plugin/scripts/testdata"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir -p "$out"
export GOCACHE="$tmp/gocache" GOFLAGS=-mod=mod GOTOOLCHAIN=local
unset GODEBUG || true

m="$tmp/m"
mkdir -p "$m/ok/testdata" "$m/failing" "$m/broken" "$m/writes/testdata"
printf 'module example.com/m\n\ngo 1.22\n' > "$m/go.mod"
cat > "$m/ok/ok_test.go" <<'GO'
package ok

import (
	"os"
	"testing"
)

func TestOK(t *testing.T) {
	if _, err := os.ReadFile("testdata/in.txt"); err != nil {
		t.Fatal(err)
	}
	_ = os.Getenv("WHYRERAN_DEMO_VALUE")
}
GO
echo hello > "$m/ok/testdata/in.txt"
printf 'package failing\n\nimport "testing"\n\nfunc TestFail(t *testing.T) { t.Fatal("broken on purpose") }\n' > "$m/failing/f_test.go"
printf 'package broken\n\nfunc X() int { return "s" }\n' > "$m/broken/b.go"
printf 'package broken\n\nimport "testing"\n\nfunc TestB(t *testing.T) {}\n' > "$m/broken/b_test.go"
cat > "$m/writes/w_test.go" <<'GO'
package writes

import (
	"os"
	"testing"
)

func TestWrite(t *testing.T) {
	if err := os.WriteFile("testdata/out.txt", []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := os.ReadFile("testdata/out.txt"); err != nil {
		t.Fatal(err)
	}
}
GO
touch -t 202601010000 "$m/ok/testdata/in.txt" "$m/ok/testdata"

cap() {
	name=$1
	shift
	(cd "$m" && GODEBUG=gocachetest=1 "$gobin" test "$@" >"$out/$name$suffix.stdout" 2>"$out/$name$suffix.stderr") || true
	sed -i "s|$tmp|/tmp/capture|g" "$out/$name$suffix.stdout" "$out/$name$suffix.stderr"
}

cap cold ./ok ./writes
cap warm ./ok ./writes
cap json -json ./ok
cap count1 -count=1 ./ok
cap buildfail ./ok ./broken
cap testfail ./ok ./failing
