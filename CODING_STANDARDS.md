# Coding standards

The judgement calls a reviewer checks a change against. Mechanical rules are checks instead (`gofmt`, `go vet`, `shellcheck`, `actionlint`, gitleaks; see AGENTS.md), so they are not repeated here.

## Go

- Packages are focused and named short and lowercase. Names do not stutter: `ssh.Client`, not `ssh.SSHClient`.
- Tests are named after the behavior or the unit under test, such as `TestParseConfig`, and colocated with the code. Several input cases make a table-driven test.

## Docs

- Command output quoted in the docs, or described ("prints `OK`", "prints nothing"), matches what the command prints when run: the change's author ran it, on the platform the docs name. A command shown for a release or file uses one that exists, so a reader can run it as written.
