---
status: accepted
---

# Networks are probed by sshctl before it starts ssh

Some customers' hosts can only be reached on that customer's network: at their office, or over their VPN. When the user is on neither, `ssh` hangs until it times out, and nothing says why (#147). Customers can use the same address ranges behind different VPNs, so the target's address does not tell which network the user is on.

A **Network** is a named record in `config.json` with a **probe**, a `host:port` that answers only on that network, such as `dc01.acme.local:389`. A Space or a Group chooses the Network its Connections need. Before sshctl starts `ssh`, it opens a TCP connection to the probe within 2 seconds, and refuses at once when it does not answer: `web01 needs network acme: dc01.acme.local:389 does not answer`.

- **sshctl checks, not ssh_config.** sshctl probes in Go before it runs `ssh`. It writes no `Match exec` block: ADR-0002 keeps hooks such as `ProxyCommand` out of the Host blocks sshctl writes, and a check script would need setting up on every machine. The Guide still shows the hand-written `Match exec` version for plain `ssh`.
- **Check only.** sshctl never starts or stops a VPN. There is no prompt and no way to skip the check; plain `ssh` is the way around it.
- **A TCP probe**, not a check command or a network interface. It works the same on every OS and in WSL2, where the Windows VPN adapter cannot be seen, needs no root, and syncs with no setup per machine. A host name that resolves only through the customer's DNS keeps overlapping address ranges apart.
- **Chosen on a Space or a Group**, resolved Group → Space → none through the Connection catalog, as Indicator colors are (ADR-0009). A Group chooses a Network, none, or inherit (the default); a Space a Network or none. A Connection has no Network of its own: one that needs another goes in its own Group.
- **Records are managed in the CLI only** (`sshctl network`). The CLI (`space network`, `group network`) and the Workspace (`N`, and `N` in the Space picker) choose a Network with the same fields (ADR-0008); `N` follows the key rule of ADR-0007.
- **Every way sshctl starts ssh is checked:** connect, Workspace tabs (new tabs, Actions, reconnects, prefix `g`), Tunnels in the CLI and the Workspace, `group connect`, Bootstrap and Provision. The Workspace probes off the Bubble Tea loop, so a probe never freezes it; a Connection that needs no Network opens at once. `group connect` probes each Network once, opens the Connections whose Network answered, lists those it skipped, and exits 1 if it skipped any.
- **It ships as an Experimental feature** (`sshctl experimental enable network`). While it is off, nothing is probed.

## Considered options

- **`Match exec` blocks written into `~/.ssh/sshctl_config`:** plain `ssh` would be checked too, but ADR-0002 keeps such hooks out of sshctl's Host blocks, and the check script would have to exist on every machine.
- **A check command per machine, in `state.json`:** more flexible, but nothing syncs, and each machine needs its own setup.
- **Looking for a network interface by name:** fails on macOS (VPN interfaces are numbered `utunN`) and in WSL2.
- **A Network on a single Connection:** a field in the form and on `add`/`edit` for a case a Group already covers.
- **Starting the VPN:** needs root and a terminal for `sudo`; left for later.

## Consequences

- The config format becomes Version 8. An older sshctl refuses a Version 8 file rather than save it without the Networks.
- A Space or Group that names a Network with no record, as from a hand edit, keeps the name, checks nothing, and Load reports it.
- Opening a tab of a Connection that needs a Network waits for the probe, up to 2 seconds when it does not answer.
