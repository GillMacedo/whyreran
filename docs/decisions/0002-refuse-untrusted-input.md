# 0002: Refuse anything that could produce a false all clear

**Decision:** `record` writes nothing and exits 2 for a run with a build failure, a failing test, a non-zero exit, cut-off output, no package results, or no `testcache:` lines. `explain` and `diff` exit 2 with nothing on standard output for a record that is empty, cut off, not a record, incomplete, from a failed run, of another version, the same run twice, in the wrong order, or without a package in common. A package whose cause can't be found is printed as not explained and the exit code is 2.

**Why:** earlier tools in this family passed their own tests and still reported a failed build or an unreadable report as all clear. Here, a failed build prints no `ok` line for that package, so a diff would simply not mention it, which reads as "nothing ran again". A record cut during upload must not look like a run with fewer packages.

**Cost:** a run with one failing package can't be recorded; the user has to fix it or leave it out.

**Alternatives:** recording failing runs and skipping their failing packages. The report would look complete while missing those packages.
