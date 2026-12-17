# Security

Report vulnerabilities through [GitHub's private vulnerability reporting](https://github.com/GillMacedo/whyreran/security/advisories/new), not in a public issue.

`whyreran record` runs the command you give it, the same as running it yourself, so only run it on code you trust. It reads `GOCACHE` and the files your tests read, and writes only the record. Records hold file paths and names and short hashes of environment variable values, never the values. A wrong explanation is a normal bug. A case where a record leaks a value, or the tool reads or runs something you didn't ask for, is a security issue, so report that privately. It doesn't use the network itself; your tests might.
