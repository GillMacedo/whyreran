# Changelog

All notable changes are documented here, in [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) format. This project uses [Semantic Versioning](https://semver.org/).

## [Unreleased]

## [0.1.0] - 2026-12-17
### Added
- `record` runs a `go test` command with `GODEBUG=gocachetest=1`, reads each package's test log from `GOCACHE`, and stores the size, modification time and content hash of each file and directory the tests read inside the module, and a short hash of each environment variable
- `diff` compares two records and names why each package ran again: content changed, only modification times changed, environment changed, `GODEBUG` changed, the test binary or flags changed, the cache didn't have the earlier result, the earlier run stored no result, or caching was off
- `explain` shows why packages ran in one record and which ones will run again after a fresh clone with `GOCACHE` restored
- Refuses failed builds, failing tests, non-zero exits, cut-off or empty output, output without `testcache` lines, and records that are cut off, empty, not records, in the wrong order or from unrelated runs, with exit code 2
- `-fail` and `-max` options
- Claude Code plugin with the `explaining-go-test-cache-misses` skill
