# 0003: Read the test log from GOCACHE instead of guessing inputs

**Decision:** the list of inputs comes from the test log the go command stores in `GOCACHE` under the test ID that `GODEBUG=gocachetest=1` prints. `whyreran` doesn't scan test code for `os.Open` calls.

**Why:** the test log is exactly what the go command hashes, including files opened by libraries, directories listed by `os.ReadDir`, and variables read by any code the test calls. Static scanning would miss those and invent others.

**Cost:** the entry format (`v1 <id> <output id> <size> <time>`) is internal to the go command. It was checked on Go 1.22.12 and 1.27.4, and after a change `whyreran` reports that it can't read the logs and exits 2. `GOCACHEPROG` setups can't be read.
