# 0004: Store a short hash of environment values, never the values

**Decision:** for each variable a test reads, a record stores whether it was set and the first 8 bytes of SHA-256 over a fixed prefix, the name and the value.

**Why:** records are meant to be uploaded as CI artifacts, and tests can read tokens. Comparing hashes is enough to say a value changed.

**Cost:** a short or guessable value can be recovered by trying candidates, so records should be treated like logs. The README says so.
