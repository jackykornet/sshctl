# Repository Guidelines

## Project Structure & Module Organization

sshctl is one Go module (Go 1.25) with a single binary. Domain terms (Connection, Session, Tunnel, Network, Workspace, Orphaned connection, Selected identity) are defined in `GLOSSARY.md`; the Workspace's stack is fixed by `docs/adr/0001-workspace-tui-stack.md`.

The user docs are three pages: `README.md` (the pitch, Feature status, Quick start with `install.sh`, and Development), `docs/install.md` (prerequisites, install, check and uninstall per Linux distribution, macOS, Windows and from source, and the supported systems) and `docs/guide.md` (Commands, Shell completion, the Workspace, configuration and syncing with chezmoi). Document user-facing changes in the Guide.

Before adding a file, a command or a package, or moving code between them, read `docs/agents/architecture.md`, the file-by-file map, and update it with the change. The packages:

- `cmd/sshctl`: the CLI. Every command is one entry in the `commands` table (`commands.go`), which drives dispatch, `--help` and shell completion. `TestGuideListsTheCommands` checks the Commands block in `docs/guide.md` against it, so adding a command means one table entry and one Guide line.
- `internal/catalog`: the Connection catalog. Every save, delete, rename and regroup goes through it, so the rename, drop and write-order rules live only here; the CLI and the Workspace share it.
- `internal/config`: the versioned JSON config, split per ADR-0004 into `config.json` (synced by chezmoi) and `state.json` (this machine only).
- `internal/openssh`: everything that runs or reads OpenSSH.
- `internal/workspace`: the Workspace TUI (Bubble Tea v2).
- `internal/tunnel`, `internal/network`, `internal/update`, `internal/platform`, `internal/atomicfile`: the Tunnel (ADR-0012), the Network and its probe (ADR-0014), the Update check (ADR-0013), OS terminal windows and clipboard, and the one atomic file write.

## Build, Test, and Development Commands

Run from the repository root. CI (`.github/workflows/ci.yml`) runs these, so run them before committing:

- `gofmt -l .` must print nothing (CI checks this on Ubuntu).
- `go vet ./...` (CI runs it on Ubuntu, macOS and Windows).
- `go test -race ./...` (CI runs it on Ubuntu, macOS and Windows).
- `gitleaks git .` must find no leaks (CI's `secrets` job scans the whole history on every change, docs too). A false positive goes in `.gitleaksignore` by the fingerprint gitleaks prints.
- For a change to a shell script or workflow: `git ls-files '*.sh' | xargs shellcheck`, `actionlint`, and `bash install_test.sh`, which runs `install.sh` against a fake release (CI's `scripts` job). `git ls-files` lists only tracked files, so `git add -N` a new script first.

The dev container installs gitleaks, shellcheck and actionlint at the versions `ci.yml` pins; bump them there.

CI does not cross-vet, so also run `GOOS=windows go vet ./...` locally to catch Windows-only build errors before pushing.
CI skips its test and build jobs when a change touches nothing in the `code` filter of `ci.yml`'s `changes` job, and its `scripts` job when nothing in the `scripts` filter. Add a path there when a test or the build starts reading a new file.
- `go run ./cmd/sshctl` launches the CLI; in a terminal with no arguments it opens the Workspace.

Use Go 1.25 only, and set `GOTOOLCHAIN=local` if `go get` tries to upgrade. Newer Lip Gloss releases need Go 1.26, so dependency versions in `go.mod` stay pinned.

## Testing Guidelines

Tests use Go's `testing` package. Workspace tests go through these seams:

- **State** (`state_test.go`): ordering, open/active/ended, filter and Reload on the pure State, with no terminal.
- **Golden layouts** (`model_test.go`): `newTestModel`, `press` and `golden` render the whole Workspace to `testdata/*.golden`. After an intended layout change, regenerate with `go test ./internal/workspace -update` and review the golden diff before committing.
- **Real-process Sessions** (`session_test.go`): `newSessionModel(t, script{sh, cmd})` runs `sh` on POSIX and `cmd.exe` on Windows in place of `ssh` (the `argv` of its `realLaunch`), and `pump` feeds runner events until the screen matches. Give every new Session test a `cmd` variant; a test without one is skipped on Windows.
- **Emulator-only pane** (`selection_test.go`): `newPaneModel(t, out)` opens a Session whose runner is just an emulator showing `out`, with no process, so mouse selection and paste tests are deterministic on every platform; `paneModel` also takes `Options` and returns what the emulator sends to its program.
- **Real Launch** (`fixture_test.go`): `realLaunch` is `Options.Launch` in tests: the real Launch module (`internal/launch`) over a `testCatalog`'s catalog, so the refusals and the Networks probed are the module's own and come only from the stored config, probing with a `scriptedProber` (`up` gives each probe's answer in turn, the last repeated, all up when empty; `count` says how many ran), adapted to the seam as `cmd/sshctl`'s `workspaceLauncher` is but for the argv. It records every alias the module accepts in `calls` (alias, Launch) and gives it `argv`, by default the test binary with no tests, which exits at once on every platform. `newRecordingModel(t, entries, fail...)` returns a Workspace over it and `entriesCatalog(t, entries, cfg)`, and a `catalogRecorder` of those calls and of every alias its `testCatalog` recorded as opened; the aliases in `fail` fail with "no route to host". `openTab` and `reconnectTab` start a Session through it for tests of `sessions` itself. Use it for tests about which Sessions start, not what they print; the refusal and probe rules themselves are tested in `internal/launch`.
- **OpenSSH** (`internal/openssh`): tests write temporary ssh_config trees.
- **Connection catalog** (`internal/catalog`): tests use a temporary sshctl config and ssh_config tree (`catalogtest.NewTree`), as can any package's tests that need the real catalog. Workspace tests pass `Options.Catalog`, which every Workspace needs, a `testCatalog` (`fixture_test.go`): the real catalog over `newTestCatalog(t, hosts, cfg)`, which declares the Connections as Host blocks and the Spaces, Groups, colors and Networks as a stored `config.Config`, or over `entriesCatalog(t, entries, cfg)`, which declares them as `Entry` values (Managed ones in sshctl's hosts file), plus only injected failures (`loadErr`, `spaceErr`, `groupErr`, `saveErrs`, `setGroupErr`, `moveGroupErr`, a missing `include`) and records (loads, the aliases opened, `saves`, `includes`, `collapsed`); `newRecordingTestModel` records Launch calls over it. Assert on what it stores (`config`, `spec`) rather than on calls where you can.

A throwaway probe that needs a package's internals goes in `<name>_probe_test.go` in that package: `.gitignore` keeps it out of commits, so delete it when you are done.

Tests never start the real `ssh` and never reach the network. `Options.Launch` (every process the Workspace starts and the Network probe; `app.probe` in the CLI), `Options.Resolve` (the pane header's `ssh -G`), `Options.Latest` (the Update check) and `Options.Catalog` are the seams for replacing them and the config.

## Commit & Pull Request Guidelines

Use concise imperative commit subjects (for example, `Add SSH config parsing`). Pull requests should explain the change and rationale, list the validation commands and results, and link the issue. Include screenshots only when a change adds a visual interface.

Ticket branches start from `main` and open a pull request back into it. Work spanning several tickets gets a feature branch off `main` (as `connection-bootstrap` was for #36); its ticket branches start from it and merge back into it, and the feature branch then goes to `main` as one pull request. Before handing off, merge the base branch's current tip into the ticket branch and re-run the checks.

### Releases

A release is a milestone titled with its version tag (`v0.6.0`). Put each ticket the release needs in it. When the milestone has no open issues left (or is closed by hand) and CI has passed on `main`, `.github/workflows/milestone-release.yml` closes it, tags `main` with its title and runs `release.yml`, which builds the binaries and publishes the release with generated notes. Issues close when their fix reaches `main`, so the pull request that brings a feature branch to `main` must say `Closes #N` for every issue it finishes, the parent issue too. Never reuse a version: a milestone whose tag exists is not released again.

A patch release ships a bug fix ahead of the next planned milestone. Create a milestone for the next patch version (`v0.8.2` after `v0.8.1`) and put the issue in it before its pull request merges; the merge then releases it once CI passes. If the issue is already closed, add it to the milestone and leave the milestone open: the next passing CI run on `main` releases it, or `gh workflow run milestone-release.yml` does when CI has already passed. Closing the milestone by hand releases only if CI on `main` has passed at that moment. The release tags `main`'s tip, so it carries everything merged since the last tag.

The Milestone release fires on every CI run on `main` and acts only on a successful one. A CI job GitHub cancels (a runner that never came, as macOS runners sometimes do) blocks it like a failure: `gh run rerun <id> --failed` re-runs just that job, and the Milestone release fires again when CI passes.

`release.yml` is tested end to end only by a real tag. Push a pre-release tag (a tag with a suffix, such as `v0.11.0-rc.1`, which is published as a pre-release that `install.sh` skips), check the release, then delete the release and its tag; never reuse that tag.

## Security & Configuration

Do not commit credentials, private keys, or machine-specific configuration. Keep secrets in environment variables or an approved secret store, and document required configuration with safe example values.

## Agent skills

### Issue tracker

Issues and specs live in GitHub Issues for `jackykornet/sshctl`, managed with the `gh` CLI. See `docs/agents/issue-tracker.md`.

### Triage labels

The five default triage labels are used as-is (`needs-triage`, `needs-info`, `ready-for-agent`, `ready-for-human`, `wontfix`). See `docs/agents/triage-labels.md`.

### Domain docs

Single-context: `GLOSSARY.md` and `docs/adr/` at the repo root. See `docs/agents/domain.md`.
