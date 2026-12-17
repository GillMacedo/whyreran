# Examples

- `invoices/`: a made-up module. `render` compares output with `testdata/invoice.golden`, `parse` reads every file in `testdata/cases/`, `stamp` calls code that reads `GITHUB_SHA`, `report` writes `testdata/out.csv` and reads it back, and `money` reads nothing.
- `records/before.json` and `records/after.json`: made by `scripts/example-records.sh` with Go 1.27.4 on linux/arm64, 2026-12-17. The script commits `invoices/` to a local git repository, adds a second commit that changes only `README.md`, and records `go test ./...` in a fresh `git clone` of each commit at `/tmp/whyreran-demo/work`, with one `GOCACHE` and `GITHUB_SHA` set to the commit.
- `records/fixed-before.json` and `records/fixed-after.json`: the same, with an empty `GOCACHE` at the start and every file and directory set to its last commit time after each clone.
- `records/go-internal-a.json` and `records/go-internal-b.json`: `go test ./...` of `github.com/rogpeppe/go-internal` at commit 38c169d, recorded in two fresh clones at `/tmp/real/work-go-internal` with one `GOCACHE`, Go 1.27.4 on linux/arm64, 2026-12-17. go-internal is BSD-3-Clause licensed; the records hold its file names and hashes, not its code.

Test data:

- `../plugin/scripts/testdata/`: real stdout and stderr of `go test` with `GODEBUG=gocachetest=1`, from `scripts/capture-testdata.sh`, with Go 1.27.4 and (files ending in `-go122`) Go 1.22.12: a cold run, a warm run, `-json`, `-count=1`, a build failure and a test failure.
- `../tests/testdata/bad/cut-record.json`: the first 3000 bytes of `records/before.json`. `build-failed.txt`: `../plugin/scripts/testdata/buildfail.stdout`, real `go test` output given where a record is expected.
