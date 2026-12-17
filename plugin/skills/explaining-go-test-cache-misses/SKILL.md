---
name: explaining-go-test-cache-misses
description: Explains why go test ran a Go package's tests again instead of printing "(cached)", by recording go test runs with GODEBUG=gocachetest=1 and reading the go command's own list of files and environment variables each package's tests used. Names the input that changed between two runs (a file whose content changed, a file or testdata directory with only a new modification time after a fresh git clone or actions/checkout, an environment variable such as GITHUB_SHA, a file the test writes itself, -count=1, a new test binary, or a GOCACHE that wasn't restored), and predicts from one run which packages will run again after a fresh clone. Use when the user asks why Go tests never show (cached) in CI or GitHub Actions even with the Go cache restored, why one package never caches, or whether restoring file modification times would help.
---

# Explaining Go test cache misses

`go test ./...` reuses a passing package result only if the test binary, its cacheable flags, and every file and environment variable the tests read are unchanged. For files the tests open or stat inside the module, the go command compares only size and modification time, so a fresh clone makes those packages run again. The bundled tool records a run with the go command's own test logs and compares two runs. It needs Go and runs the user's own `go test` command; it never changes the project's files.

## Record

From the module directory, with the command the user already runs:

    go run "${CLAUDE_PLUGIN_ROOT}/scripts/whyreran.go" record -o a.json -- go test ./...

- The command's output passes through. The tool adds `gocachetest=1` to `GODEBUG` for that command.
- One `go test` command with package arguments per record. `go -C DIR test ...` works.
- A failing test, a build failure, a cut-off output or a non-zero exit means no record (exit 2). Failing results are never cached, so fix or leave out failing packages first.
- To find out why CI doesn't cache, record in every CI run and upload the file as an artifact. Suggest steps like these, and say they haven't been tested in GitHub Actions by this project:

      - run: go run github.com/GillMacedo/whyreran/plugin/scripts@v0.1.0 record -o whyreran.json -- go test ./...
      - uses: actions/upload-artifact@v4
        with:
          name: whyreran
          path: whyreran.json

- Both runs must be recorded with whyreran. On Go 1.23 and later, GODEBUG is part of the inputs, so a recorded run and a plain run don't share results.
- To test a theory locally: record, change one thing (clone again at the same path, set file times, change a variable), record again.

## Explain or compare

    go run "${CLAUDE_PLUGIN_ROOT}/scripts/whyreran.go" explain a.json
    go run "${CLAUDE_PLUGIN_ROOT}/scripts/whyreran.go" diff a.json b.json

`explain` says why each package ran in that run, and which packages will run again after a fresh clone at the same path with GOCACHE restored. `diff` takes the earlier run first and explains each package that ran in the later one. `-max 0` lists every file. `-fail` exits 1 on findings, for CI.

Exit code 2 means a record or run can't be trusted, or a package couldn't be explained. Say why, from the message, and don't guess a result. Common causes: a record cut off during upload, raw `go test` output instead of a record, records given in the wrong order, failing tests, and GOCACHEPROG (its test logs can't be read).

## Read the result and suggest fixes

1. **Only modification times changed.** Same content, new time: a fresh clone or a step that rewrites files. Fix: set each file's and directory's time to its last commit time after checkout and before `go test` (git-restore-mtime does this; `scripts/example-records.sh` in the whyreran repo has a short shell version). Never set all files to one fixed time: an edited file of the same size would then reuse a stale result.
2. **Files it reads changed.** Expected when testdata changed. If it changes every run, look for a generator or an earlier step that writes the file.
3. **Environment changed.** A variable such as `GITHUB_SHA`, `CI_JOB_ID` or `BUILD_NUMBER` read by the tests or by code they call. Fix: don't read it during tests (pass the value in from `main` instead), or unset it for the `go test` step. `t.Setenv` doesn't help: the go command hashes the value from its own environment.
4. **A stored no result / file too new.** A file read by the test was less than 2 seconds old at the check, usually because the test writes it. Fix: write it under `t.TempDir()`.
5. **Caching was off.** `-count=1`, `-shuffle`, `-bench`, or `go test` without package arguments. Only suggest dropping the flag if the user wants caching.
6. **The test binary or its flags changed.** Code, dependency, flags, or a checkout path that differs without `-trimpath`. If the code didn't change, the whyrebuilt tool explains build cache differences.
7. **B's GOCACHE didn't have A's result.** The cache wasn't restored or came from another run: check the cache key and that the restore path is `go env GOCACHE`.

## Report

1. Say how many packages reused a result and how many ran again, and group the packages by cause.
2. For each cause, name the files or variables and give the one change to make. Show the CI or test edit if the file is in the repo.
3. Say what wasn't checked: packages that weren't in both runs, packages reported as not explained, and that only these two runs were compared.

## Don't

- Don't claim a time saving. The tool doesn't measure test duration.
- Don't call the cache healthy because one pair of runs reused every result: other runs can differ.
- Don't print environment variable values; the records don't hold them.
- Don't edit CI files, set file times or delete caches without asking.
