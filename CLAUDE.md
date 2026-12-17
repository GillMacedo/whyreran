# whyreran

Claude Code skill and Go CLI that explains why `go test` ran a package's tests again instead of printing `(cached)`, by recording runs with `GODEBUG=gocachetest=1` and the go command's own test logs from `GOCACHE`, and comparing two runs.

## Architecture
`plugin/scripts/whyreran.go` holds all the logic in one standard-library file, so `go run` needs no setup. `record` runs the user's command, `parseRun` reads package results (plain or `-json`) and the `testcache:` lines, `checkRun` refuses runs that can't be explained, `locatePackages` runs `go list` for each package's directory and root, `readCacheEntry` reads the test log stored under the test ID, and `parseTestLog` resolves it the way the go command does and records each input. `parseRecord` validates a record file. `explain` and `forecast` handle one record; `diff`, `diffPackage` and `compareInputs` compare two. `plugin/skills/explaining-go-test-cache-misses/SKILL.md` tells Claude when and how to run it. See `docs/architecture.md`.

## Commands
- `make test`: gofmt, vet, unit tests, and integration tests in `tests/`, which build the tool, record real `go test` runs of throwaway modules and standard library packages with their own `GOCACHE`, and run every `$ ` line in the README and check its output
- `make lint`: plugin and marketplace validation
- `make demo`: run the examples
- `scripts/example-records.sh`: regenerate `examples/records/` (needs git); `scripts/capture-testdata.sh`: regenerate parser test data

## Conventions
- Standard library only. The tool runs the user's command and `go env`/`go list`, reads `GOCACHE` and the files the tests read, and never uses the network or writes anything but the record.
- A record, run or output that can't be trusted exits 2 with "no record written", "nothing was explained" or "nothing was compared" and prints nothing on standard output. A package whose cause can't be found is reported as not explained and also exits 2. Never report "reused a cached result" or exit 0 for input that can't be trusted. Add every new kind of bad input to `TestRecordRefusesBadRuns`, `TestBadRecords` or `TestParseRecordRefusals`.
- Never store or print environment variable values. Records hold a short hash only.
- Files in `plugin/scripts/testdata/` and `examples/records/` are real output. `examples/README.md` says what made each one.
- README examples are generated from real output. If output changes, update the README, or `TestReadmeExamples` fails.
- Code must build and pass tests on Go 1.22. Tests must not assume the host OS or architecture; behavior that differs by Go version is checked against `go env GOVERSION`.

## Do and don't
- Do say which two runs were compared. A clean diff covers those runs only.
- Don't claim a time saving; the tool doesn't measure durations.

## Definition of done
`make test` and `make lint` pass, and `ROADMAP.md`, the README and docs are updated when relevant.
