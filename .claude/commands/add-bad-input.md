Add a test for this input that whyreran must refuse: $ARGUMENTS

1. Make the input from a real command run, not by hand. A command whose output `record` must refuse goes in `TestRecordRefusesBadRuns` in `tests/integration_test.go`. A broken record file goes in `TestBadRecords` (run against a real module, on each side of `diff`) or `TestParseRecordRefusals` in `plugin/scripts/whyreran_test.go`.
2. Run `make test`. It must exit 2 with nothing on standard output, with and without `-fail`. If it doesn't, fix the tool, and describe the input in `examples/README.md` if you added a file.
