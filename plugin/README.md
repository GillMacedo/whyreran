# whyreran plugin

This plugin adds the `explaining-go-test-cache-misses` skill to Claude Code. When Go tests run again instead of printing `(cached)`, often in CI after a fresh checkout, Claude runs the bundled `scripts/whyreran.go` with `go run`. It records `go test` runs with the go command's own test logs, compares two runs, and names the input that changed for each package: file content, modification times only, an environment variable, a file the test writes itself, a flag that turns caching off, a new test binary, or a cache that wasn't restored. It needs Go 1.22 or newer and runs the module's tests. See the repository README for examples and limits.

Install it with `claude plugin marketplace add GillMacedo/whyreran` and then `claude plugin install whyreran@whyreran-marketplace`.
