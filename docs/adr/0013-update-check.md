---
status: accepted
---

# Update check: report a newer release, never install it

Users install sshctl from a release binary and do not learn when a newer one is out. The **Update check** asks GitHub for the latest release, `GET https://api.github.com/repos/jackykornet/sshctl/releases/latest` (no authentication; GitHub skips drafts and pre-releases), compares its tag with the running version as semver, and tells the user. It is sshctl's first network call that is not ssh, so it is kept small and visible: one request, a 5-second timeout, the default HTTP transport (so `HTTPS_PROXY` and the like are honoured) and `User-Agent: sshctl/<version>`. Nothing else is sent. The code is `internal/update`.

It runs in two places only:

- `sshctl version --check`, on demand. It prints the result, and a network or API error goes to stderr with exit code 1.
- The Workspace, in the background, at most once per 24 hours, never blocking the UI; a failure there is silent. The Workspace check can be turned off with `"workspace": { "updateCheck": false }` in `config.json` (on by default); `version --check` still works then.

No other command checks on its own, so scripts never touch the network unasked. Only a clean `vX.Y.Z` build checks: `dev` builds and Go pseudo-versions have nothing meaningful to compare. A successful check is cached in `state.json` as `updateCheck: {checkedAt, latest}`, per machine (ADR-0004); a failed one leaves the cache alone.

## Considered options

- **Self-update (download and replace the binary):** rejected. sshctl is often installed under `/usr/local/bin` with sudo, which a user-level process cannot write, and Windows locks a running `.exe`, so replacing it needs a helper process. Package managers and `install.sh` already know how to upgrade; sshctl only says that an upgrade exists and links the release.
- **Check on every command:** rejected. It would add latency and a network call to scripted use (`sshctl list --json`, completion) for no gain over the Workspace's daily check.

## Consequences

- sshctl now makes an HTTPS request, which firewalls and audits may notice; the ADR and the Guide say what it is and how to turn it off.
- GitHub's unauthenticated rate limit (60 requests an hour per IP) is far above a daily check; `version --check` reports the 403 like any other error.
- Tests never reach GitHub: `internal/update` and `version --check` are tested against an `httptest` server.
