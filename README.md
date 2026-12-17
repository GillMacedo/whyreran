# whyreran: find out why go test ran your tests again instead of printing (cached)

[![CI](https://github.com/GillMacedo/whyreran/actions/workflows/ci.yml/badge.svg)](https://github.com/GillMacedo/whyreran/actions/workflows/ci.yml) [![MIT license](https://img.shields.io/badge/license-MIT-blue)](LICENSE)

**A Claude Code skill and Go CLI for Go teams whose CI restores `GOCACHE` and still runs every test package instead of printing `(cached)`. It records a `go test` run, reads the list of files and environment variables each package's tests used from the go command's own test log, and compares two runs. It names the input that changed for each package: a file whose content changed, a file or directory with only a new modification time (what a fresh `git clone` or `actions/checkout` does), an environment variable such as `GITHUB_SHA`, a file the test writes itself, `-count=1`, a new test binary, or a cache that wasn't restored.**

The go command caches a passing test result under a key made from the test binary, its flags, and every file and environment variable the tests read. For files the tests open, it uses the size and modification time and doesn't read the content ([golang/go#58571](https://github.com/golang/go/issues/58571)). A fresh clone gives every file a new time, so a package whose tests read `testdata/` runs again on every CI run even when nothing changed. `GODEBUG=gocachetest=1` prints the cache lookups as hashes, without saying which input changed ([golang/go#35301](https://github.com/golang/go/issues/35301)). `whyreran` records what those hashes were made from and lines two runs up.

## What you can ask Claude

- "Why does `go test ./...` in GitHub Actions never show `(cached)`, even though we cache GOCACHE?"
- "Here are two whyreran records from CI. Which packages ran again, and why?"
- "Which of our test packages will run again after a fresh checkout?"
- "Would restoring file modification times from git make our tests cache in CI?"
- "Why does this one package never cache, even locally?"

## Install

As a Claude Code plugin:

    claude plugin marketplace add GillMacedo/whyreran
    claude plugin install whyreran@whyreran-marketplace

Or as a CLI with Go 1.22 or newer. It has no dependencies:

    go run github.com/GillMacedo/whyreran/plugin/scripts@v0.1.0 record -o a.json -- go test ./...

## How to use it

1. Record two runs that should reuse each other's results, with the `go test` command you already run. Your command's output passes through unchanged. In CI, record and upload the file in every run, for example in GitHub Actions:

        - run: go run github.com/GillMacedo/whyreran/plugin/scripts@v0.1.0 record -o whyreran.json -- go test ./...
        - uses: actions/upload-artifact@v4
          with:
            name: whyreran
            path: whyreran.json

2. Download the records of two runs, the earlier one first, and compare them:

        whyreran diff earlier.json later.json

3. Or look at one record to see which packages will run again after a fresh clone:

        whyreran explain whyreran.json

The GitHub Actions steps above weren't run in GitHub Actions; the same commands were run locally, as described under "Tested on".

## Example

`examples/invoices` is a small made-up module. `render` compares output with a golden file in `testdata/`, `parse` reads every file in `testdata/cases/`, `stamp` reads `GITHUB_SHA`, `report` writes `testdata/out.csv` and reads it back, and `money` reads nothing. `scripts/example-records.sh` turned it into a git repository with two commits, the second changing only `README.md`, and simulated two CI runs: each one a fresh `git clone` at the same path, with the same `GOCACHE` and `GITHUB_SHA` set to the commit, recorded with `whyreran record -- go test ./...`. Only `money` printed `(cached)` in the second run:

    $ go run ./plugin/scripts diff examples/records/before.json examples/records/after.json
    whyreran: A is examples/records/before.json: go test ./..., go1.27.4 linux/arm64, 2026-12-17 12:49:43 UTC
              B is examples/records/after.json: go test ./..., go1.27.4 linux/arm64, 2026-12-17 12:49:50 UTC
    5 packages with tests in B: 1 reused a cached result, 4 ran again

    example.com/invoices/parse ran again: only modification times changed
      parse/testdata/cases/: same entries and content, new modification time on the directory and 2 entries
      parse/testdata/cases/one-decimal.txt: modified 2026-12-17 12:49:40.669 UTC, then 2026-12-17 12:49:47.355 UTC
      parse/testdata/cases/whole.txt: modified 2026-12-17 12:49:40.669 UTC, then 2026-12-17 12:49:47.355 UTC
      Same content, new modification time. A fresh clone or a tool that rewrites files does this. Set the times from git or from content before go test, or the result is never reused.

    example.com/invoices/render ran again: only modification times changed
      render/testdata/invoice.golden: modified 2026-12-17 12:49:40.669 UTC, then 2026-12-17 12:49:47.355 UTC
      Same content, new modification time. A fresh clone or a tool that rewrites files does this. Set the times from git or from content before go test, or the result is never reused.

    example.com/invoices/report ran again: A stored no result for it
      In A, report/testdata/out.csv was modified less than 2 seconds before the go command checked it, so the result wasn't stored. The file was written during the run, probably by the test itself. Write it under t.TempDir() instead.

    example.com/invoices/stamp ran again: environment changed
      GITHUB_SHA: value changed (values aren't recorded)

    Reused a cached result in B: example.com/invoices/money

### Before the second run

`explain` on the first record already predicts which packages a fresh clone will run again:

    $ go run ./plugin/scripts explain examples/records/before.json | sed -n '/^After a fresh clone/,$p'
    After a fresh clone at the same path, with GOCACHE restored, 4 packages will run again or store no result:

    example.com/invoices/parse runs again: it checks files by modification time
      Checked by size and modification time only (2 files, 1 directory): parse/testdata/cases/one-decimal.txt, parse/testdata/cases/whole.txt, parse/testdata/cases/
      A fresh clone gives every file a new modification time, so this result isn't reused unless the times are restored.
      For a directory, the go command also checks the time and size of every entry in it.

    example.com/invoices/render runs again: it checks files by modification time
      Checked by size and modification time only (1 file): render/testdata/invoice.golden
      A fresh clone gives every file a new modification time, so this result isn't reused unless the times are restored.

    example.com/invoices/report stores no result: a file it reads is too new
      report/testdata/out.csv was modified less than 2 seconds before the go command checked it, so the result wasn't stored. The file was written during the run, probably by the test itself. Write it under t.TempDir() instead.

    example.com/invoices/stamp runs again: it reads environment variables CI sets per run
      Reads GITHUB_SHA, which CI systems set to a new value on every run.

    1 package read no file or environment variable that a fresh clone changes. Their results can be reused if the test binary and flags stay the same: example.com/invoices/money

### After restoring modification times

The same two runs, with one change: after each clone, the script sets every file and directory to the time of its last commit (`restore_times` in `scripts/example-records.sh`). `render` and `parse` now reuse their results. `stamp` and `report` still run, for their own reasons:

    $ go run ./plugin/scripts diff examples/records/fixed-before.json examples/records/fixed-after.json
    whyreran: A is examples/records/fixed-before.json: go test ./..., go1.27.4 linux/arm64, 2026-12-17 12:49:53 UTC
              B is examples/records/fixed-after.json: go test ./..., go1.27.4 linux/arm64, 2026-12-17 12:50:00 UTC
    5 packages with tests in B: 3 reused a cached result, 2 ran again

    example.com/invoices/report ran again: A stored no result for it
      In A, report/testdata/out.csv was modified less than 2 seconds before the go command checked it, so the result wasn't stored. The file was written during the run, probably by the test itself. Write it under t.TempDir() instead.

    example.com/invoices/stamp ran again: environment changed
      GITHUB_SHA: value changed (values aren't recorded)

    Reused a cached result in B: example.com/invoices/money, example.com/invoices/parse, example.com/invoices/render

### A real project

[rogpeppe/go-internal](https://github.com/rogpeppe/go-internal) (commit 38c169d) recorded the same way, from two fresh clones of the same commit with one `GOCACHE`: 11 of its 17 test packages ran again only because the clone gave their `testdata` files new times. With commit times restored, all 17 printed `(cached)` in the second run.

    $ go run ./plugin/scripts diff examples/records/go-internal-a.json examples/records/go-internal-b.json | grep -E 'in B:|ran again:'
    17 packages with tests in B: 6 reused a cached result, 11 ran again
    github.com/rogpeppe/go-internal/cmd/testscript ran again: only modification times changed
    github.com/rogpeppe/go-internal/cmd/txtar-addmod ran again: only modification times changed
    github.com/rogpeppe/go-internal/cmd/txtar-c ran again: only modification times changed
    github.com/rogpeppe/go-internal/cmd/txtar-x ran again: only modification times changed
    github.com/rogpeppe/go-internal/diff ran again: only modification times changed
    github.com/rogpeppe/go-internal/goproxytest ran again: only modification times changed
    github.com/rogpeppe/go-internal/gotooltest ran again: only modification times changed
    github.com/rogpeppe/go-internal/imports ran again: only modification times changed
    github.com/rogpeppe/go-internal/internal/misspell ran again: only modification times changed
    github.com/rogpeppe/go-internal/testscript ran again: only modification times changed
    github.com/rogpeppe/go-internal/testscript/plugin ran again: only modification times changed
    Reused a cached result in B: github.com/rogpeppe/go-internal/cache, github.com/rogpeppe/go-internal/fmtsort, github.com/rogpeppe/go-internal/lockedfile, github.com/rogpeppe/go-internal/lockedfile/internal/filelock, github.com/rogpeppe/go-internal/par, github.com/rogpeppe/go-internal/txtar

### Input it won't trust

A record that is cut off, empty, not a record, or made from a run that failed is refused with exit code 2, and nothing is explained or compared:

    $ go run ./plugin/scripts explain tests/testdata/bad/cut-record.json 2>&1 | head -n 1
    whyreran: nothing was explained: tests/testdata/bad/cut-record.json is cut off: the JSON ends early

    $ go run ./plugin/scripts explain tests/testdata/bad/build-failed.txt 2>&1 | head -n 1
    whyreran: nothing was explained: tests/testdata/bad/build-failed.txt is go test output. Make a record with: whyreran record -o FILE -- go test ./...

    $ go run ./plugin/scripts diff examples/records/after.json examples/records/before.json 2>&1 | head -n 1
    whyreran: nothing was compared: examples/records/before.json started before examples/records/after.json. Give the earlier run first

`record` itself writes nothing and exits 2 when the run can't be explained: a package failed to build, a test failed (the go command never caches a failing result), the command exited non-zero, the output has no package results or is cut off, or the go command printed no `testcache` lines because something cleared `GODEBUG`.

## Usage

    whyreran record [-o FILE] -- go test [flags] [packages]
    whyreran explain [-fail] [-max N] FILE
    whyreran diff [-fail] [-max N] A B

- `record` runs the command with `GODEBUG=gocachetest=1` added to your `GODEBUG`, passes its output through (without the `testcache` lines), and writes the record (default `whyreran.json`). Use one `go test` command with package arguments; `go -C DIR test` works.
- `explain` shows why each package ran, and which packages will run again after a fresh clone at the same path with `GOCACHE` restored.
- `diff` compares an earlier record `A` with a later record `B` and explains each package that ran in `B`.
- `-fail`: `explain` exits 1 when a package won't survive a fresh clone or stored no result; `diff` exits 1 when any package in `B` ran instead of reusing a result.
- `-max N`: most files or variables to list per package (default 5, 0 for all).

Exit codes: 0 done, 1 with `-fail` when there are findings, 2 when a record, the command or its output can't be trusted, or when a package can't be explained. `go run` turns every non-zero exit code into 1, so build the tool with `go build` if you need to tell them apart.

## What it reports

| In `diff` | Meaning |
|---|---|
| only modification times changed | Files or directories the tests read have the same size and content but new times. A fresh clone, or a tool that rewrites files. |
| files it reads changed | Content, size, a file added or removed in a directory the tests list, or a file that appeared or disappeared. Expected after a change to `testdata`. |
| environment changed | A variable the tests read has another value, or was set or unset. Values are never stored. |
| GODEBUG changed | Since Go 1.23, the go command includes `GODEBUG` in every test result's inputs. |
| the test binary or its flags changed | Source code, a dependency, a build setting, the module path without `-trimpath`, or the `go test` flags. [whyrebuilt](https://github.com/GillMacedo/whyrebuilt) names which build input changed. |
| B's GOCACHE didn't have A's result | Same binary and flags, and A stored a result, but B's cache didn't have it: not restored, restored from another run, or trimmed. |
| A stored no result for it | A file it read was less than 2 seconds old when the go command checked it (often a file the test writes itself), or caching was off in A. |
| caching was off | A test flag the go command doesn't cache, such as `-count=1`, `-shuffle` or `-bench`, or `go test` without package arguments. |

`explain` lists, per package, the files and directories in the module that the go command checks by time, the environment variables it reads (marking ones CI systems set per run, such as `GITHUB_SHA` and `CI_JOB_ID`), and files that were too new for the result to be stored.

## How it works

1. `record` runs your command with `GODEBUG=gocachetest=1`. The go command then prints one line per cache lookup and per stored result: the test ID (from the test binary and its cacheable flags), the input ID (from the files and variables), and why a lookup failed.
2. The go command keeps the list of what each package's tests read (`getenv`, `open`, `stat` and `chdir` lines) as an entry in `GOCACHE` under the test ID. `record` reads that entry, resolves paths the way the go command does, skips files outside the module (the go command doesn't check them), and stores each input's size, mode, modification time and content hash, a directory's entries, and a short hash of each variable's value.
3. `diff` matches packages by import path and inputs by path relative to the module, and sorts each change into content, modification time only, or environment, using the go command's own reason for each lookup.

## Limits

- **Record both runs with whyreran.** On Go 1.23 and later, `GODEBUG` is part of every test result's inputs, so results stored by a recorded run and by a plain `go test` run don't match each other.
- **GOCACHEPROG** isn't supported: the test logs live in the cache program, where `whyreran` can't read them, so packages are reported as "can't be checked".
- **The GOCACHE entry format is internal to the go command.** It was checked on Go 1.22.12 and 1.27.4. If it changes, `whyreran` says it can't read the test logs and exits 2; it doesn't report a clean result.
- **Values are read right after the run.** A file changed between the end of run A and run B's lookup is compared at those times. If the go command saw a change the records don't show, the package is reported as not explained and the exit code is 2.
- **One `go test` command per record.** A script that runs `go test` several times may report a package more than once; a failure anywhere refuses the record.
- **CI variables:** the list of variables marked "set per run" is a fixed list for GitHub Actions, GitLab CI, Buildkite, CircleCI and Jenkins. Other variables are listed without a judgment.
- **Not tested** on Windows or macOS hosts, in GitHub Actions itself, in a live Claude Code session, with `go.work` workspaces, or through `go run ...@v0.1.0`, which needs the published repo.

## FAQ

**Why does go test never show (cached) in GitHub Actions?** The common reasons: `GOCACHE` isn't restored (`actions/setup-go` and `actions/cache` restore it only when their cache key matches), tests read files whose modification times change with every checkout, tests read variables like `GITHUB_SHA`, the job uses `-count=1`, or the checkout path differs without `-trimpath`. `whyreran diff` tells you which one, per package.

**Does Go's test cache look at file content?** For source code and the test binary, yes. For files the tests open or stat at run time, it uses size and modification time, and for a directory it lists, the time and size of every entry. A file modified less than 2 seconds before the check makes the result uncacheable.

**How do I keep test results cached in CI?** Restore `GOCACHE`, check out to the same path (or use `-trimpath`), set file and directory times from git before `go test` (tools such as `git-restore-mtime` do this, and `scripts/example-records.sh` has a short shell version), keep per-run variables out of tests, write temporary files under `t.TempDir()`, and don't pass `-count=1` if you want caching.

**Is it safe to set every file to the same old time?** No. A file edited to the same size would keep its old time, and the go command would reuse a stale result. Use each file's last commit time, and only on clean checkouts.

**Does the record contain my environment variables?** Only their names and a 16-hex-digit SHA-256 prefix of name and value, so two records can be compared. A short or guessable value can be found from that hash, so treat records like logs if your tests read secrets. Records also contain file paths and names from the module.

**Does it change my files?** No. It runs your command and reads `GOCACHE` and the files the tests read. Your tests may write files, as they would under `go test`.

**How is this different from whyrebuilt?** [whyrebuilt](https://github.com/GillMacedo/whyrebuilt) explains build cache misses: why packages and test binaries compiled again. `whyreran` explains test result cache misses: why a test binary ran again instead of printing `(cached)`. When `whyreran` says the test binary changed, `whyrebuilt` says why.

## Tested on

- **The example module** in `examples/invoices`, recorded from fresh `git clone`s with `scripts/example-records.sh`, with and without restored commit times.
- **Real projects**, cloned on 2026-12-17 and recorded from two fresh clones at the same path with one `GOCACHE`: `rogpeppe/go-internal` (38c169d): 11 of 17 packages ran again, all with "only modification times changed", and all 17 were cached after restoring commit times. `google/go-cmp` (d48f6b5): `cmp` ran again because of `cmp/testdata/diffs`, and the other 4 packages were cached. `explain` on the first go-internal record listed the same 11 packages. Standard library packages `container/list` and `unicode/utf8` are cached and quiet in the integration tests.
- **Modules built in the tests**, each recorded twice with real `go test` runs: new modification times on files and on a directory, same-size content change, a changed, set and unset variable (and the value is checked to be absent from the records), an empty `GOCACHE`, a changed test file, a changed `-run` flag, a test that writes its own input, `-count=1`, `-json`, a changed `GODEBUG`, `go -C`, and healthy modules with restored times that stay quiet with `-fail`.
- **Bad input**, each with and without `-fail`, on `explain` and on each side of `diff` with the other side real, all exit 2 with nothing on standard output: empty and blank files, random bytes, gzip data, real `go test` output of passing and failed runs, other JSON, two records in one file, records cut at every byte, records marked incomplete, with a failed run, or with unknown versions, a missing file, the same record twice, records in the wrong order, and records with no package in common. `record` refuses a build failure, a test build failure, a failing test, a panic, a run with no packages, `go test` without package arguments, `go vet`, a non-go command, garbage output, empty output, output cut with `head`, cut `-json` output, a wiped environment, a missing command, and a non-zero exit after passing output. Parser tests use real output of Go 1.27.4 and 1.22.12, plain and `-json`, cut at every line.
- **Go versions**: all tests pass on Go 1.27.4 and Go 1.22.12, both linux/arm64.

## Contributing

Contributions are welcome, from people and from people working with AI agents. See [CONTRIBUTING.md](CONTRIBUTING.md). Good first issues are [listed here](https://github.com/GillMacedo/whyreran/issues?q=is%3Aissue+is%3Aopen+label%3A%22good+first+issue%22).

### How pull requests work

1. **Open a PR.** Fork the repo, work on a branch, and keep it to one change. Write a title that says what changes for users, because it becomes the changelog line: `feat:` goes under Added and `fix:` under Fixed.
2. **Automatic check.** Code changes need tests, and `make test` must pass. Changes over 30 lines need a linked open issue (`Closes #<number>`), and a PR can have at most 800 changed lines. If something is missing, a comment tells you what to fix.
3. **Review.** Claude reviews each PR automatically. Code PRs also get a security review and are tested in a sandbox. The review then merges the PR or asks for changes, and a small problem may become a follow-up issue instead. A PR with no new commit 14 days after a change request is closed, and you can reopen it. PRs that change CI, agent settings, npm or Python dependencies, vendored code or build files can't be merged this way, and a comment says so. The same goes for anything the security review doesn't clear.
4. **Release.** A merge that changes what users install becomes a new version within about two hours, with a GitHub Release and, if the project has one, its npm package. Docs and CI changes wait for the next release.

## AI disclosure

This project was largely generated with Claude Code and reviewed by its maintainer.

## About me

I'm Giulliano Macedo, and I build developer tools at GoTech Solutions. Follow along or get in touch:

- GitHub: [GillMacedo](https://github.com/GillMacedo)
- LinkedIn: [giulliano](https://www.linkedin.com/in/giulliano/)
- X: [@giumacedo](https://x.com/giumacedo)

If `whyreran` saved you some prompts, a star helps others find it.

---

Built by [Giulliano Macedo](https://github.com/GillMacedo), GoTech Solutions · [LinkedIn](https://www.linkedin.com/in/giulliano/) · [X](https://x.com/giumacedo)
