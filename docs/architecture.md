# Architecture

`whyreran` is one standard-library Go file, `plugin/scripts/whyreran.go`, plus a skill that tells Claude when and how to run it.

## How the go command caches test results

For each package, `go test` computes a test ID from the test binary (first from the link inputs, then, after linking, from the binary itself) and the cacheable test flags. Under the test ID, `GOCACHE` holds the test log of the last run: lines `getenv NAME`, `open PATH`, `stat PATH` and `chdir PATH` written by the `testing` package. The go command hashes the current value of every variable and the size, mode and modification time of every path in that log that is inside the module root (for a directory it opens, also each entry's), plus `GODEBUG` since Go 1.23, into an input ID. The stored result lives under the test ID and input ID together. A file modified less than 2 seconds before the check makes the result uncacheable. With `GODEBUG=gocachetest=1`, it prints each lookup, its outcome, and each stored result.

## Flow

1. **Record.** `record` runs the user's command with `gocachetest=1` added to `GODEBUG`. Standard output passes through and is kept; standard error passes through without the `testcache:` lines and is kept whole.
2. **Parse.** `parseRun` reads package results from plain or `-json` output (`ok`, `(cached)`, `FAIL`, `[build failed]`, `[setup failed]`, `[no test files]`) and the `testcache:` lines: lookups with their test IDs, input IDs and outcomes (input list not found, test output not found, file too new, expired), stored results, and flags that turned caching off.
3. **Check.** `checkRun` refuses a run with a build failure, a failing package, a non-zero exit, a package that was looked up but has no result line (cut output), no tested package, or results without any `testcache:` line (`GODEBUG` didn't reach the go command). Nothing is written.
4. **Read inputs.** `go list` gives each package's directory and root. `readCacheEntry` reads the `v1` entry for the stored or found test ID and its output file, checking size and the `# test log` header. `parseTestLog` resolves paths against the package directory and `chdir` lines, as the go command does, counts paths outside the root (which the go command ignores), and records each input's stat, content hash and directory entries, and a short hash of each variable.
5. **Explain.** `ranReason` turns one package's lookup outcomes into a reason. `forecast` lists what a fresh clone changes: paths in the module (checked by time) and variables that CI systems set per run.
6. **Compare.** `diffPackage` uses B's lookups first. A file too new, expired output, or caching off is reported directly. "Test output not found" after an input ID means the inputs changed: `compareInputs` matches inputs by operation and module-relative path and sorts changes into content, modification time only, environment, and other. "Input list not found" means a new test ID, unless A stored a result under the same ID, in which case B's cache didn't have it.

## Why the checks are strict

A tool like this could say "reused a cached result" or "nothing changed" for the wrong reason: a package that failed to build has no result to cache, a failing test is never cached, a cut-off output hides packages, and a record cut during upload could parse as an older, shorter one. See `docs/decisions/0002-refuse-untrusted-input.md`.
