# sshctl

sshctl manages metadata about OpenSSH host aliases and gives a workspace for opening and switching between live SSH sessions, while OpenSSH itself does all SSH work.

## Connections and sessions

**Connection**:
One non-wildcard Host alias from the user's ssh_config, optionally carrying sshctl's own description, group and Tunnels. sshctl's metadata never defines how to reach the host; only a Host block does. Renaming a Connection carries its metadata and History to the new alias. A Connection with no description, group, Space or Tunnel has no sshctl metadata.
_Avoid_: Server, host, profile

**Managed connection**:
A Connection whose Host block is in sshctl's own file, `~/.ssh/sshctl_config`, which the user's ssh_config Includes. The Workspace can add, edit, rename and delete it. Every other Connection's Host block belongs to the user, and sshctl only edits its description and group.
_Avoid_: sshctl host, owned connection

**Orphaned connection**:
A Connection whose sshctl metadata (description, group, Tunnels) remains after its Host alias has disappeared from ssh_config. It cannot be opened. The CLI and the Workspace show it as `(missing)`, and their messages say it is missing from ssh_config.
_Avoid_: Stale, missing, saved-only connection

**Session**:
One run for a Connection, shown as one tab: usually an `ssh` login, or an sshctl action run for that Connection, such as Bootstrap or Provision. A Session is either **live** (still running) or **ended** (it has finished but the tab has not been closed). A Connection has zero or more Sessions.
A running Tunnel is not a Session: it has no tab and does not make its Connection an Open connection.
A Session's **name** is what its tab shows after the tab number: a name typed for it, else its action's name, else `ssh`. It lasts as long as the Session's tab and is never saved.
_Avoid_: Tab (the tab is only its view), window, terminal

**Tunnel**:
A saved local forward on a Connection: an optional name, a local port, and a host and port as the server sees them, where the host defaults to `localhost`. A Connection can have several, written `[name=]localport[:host:remoteport]`, and a name may not be only digits so it never looks like a port. Tunnels are sshctl metadata (ADR-0012): they move with the Connection when it is renamed, an Orphaned connection keeps them, and running them never changes the Host block or History.
_Avoid_: Port forward, forward

**Open connection**:
A Connection that has at least one Session, live or ended. It stops being open when its last tab is closed.
_Avoid_: Connected, active (see Active connection)

**Active connection**:
The single Connection currently selected in the workspace, whose Sessions are shown as tabs.
_Avoid_: Current, focused, selected connection

**Group**:
A named, ordered set of Connections that exists from when the user creates it until they delete it, even with no members. It keeps its place in the connection list and its dotfiles repo for Provision (or that Provision is ruled out). A Connection is in at most one group; one with none is **ungrouped**, and deleting a group leaves its Connections ungrouped.
_Avoid_: Folder, tag, category

**Group number**:
A Group's current position in its Space's connection list, counting from 1, shown in its header; 0 stands for ungrouped. It changes when Groups are reordered or deleted, which is why a group name may not be only digits.
_Avoid_: Group ID, index

**Space**:
A named set of Groups and Connections kept apart from the rest, such as one per customer or project. Every Connection and every Group belongs to exactly one Space; a Group name is unique only within its Space. A Space is sshctl metadata only: aliases stay one namespace across all Spaces and every Host block stays where it was (ADR-0005). The **default Space** holds every Connection not put elsewhere; it can be renamed but not deleted, and a Space that still holds anything cannot be deleted. The Workspace shows one Space at a time, the **active Space**, while other Spaces' Sessions keep running; only its filter searches every Space, and acting on a match from another Space makes that Space active. A Space can set its own dotfiles repo (between its Groups' and the global one) and its own Selected identity.
_Avoid_: Workspace, project, tenant, customer

**Space number**:
A number from 1 to 9 that a Space keeps until the user changes it (ADR-0010); the Workspace switches to Spaces by their number. A new Space takes the lowest free number unless the user picks one, so there are at most nine Spaces. Deleting a Space leaves its number free, and moving a Space to a taken number swaps the two. Only a Space beyond the ninth in an older config has none. A Space name may not be only digits, nor contain `/`.
_Avoid_: Space ID, index

**Indicator color**:
A color a Group or Space can carry to warn the user, such as red for production, drawn around the Active connection's pane. A Group's own color wins over its Space's.
_Avoid_: Tag, label, theme

**Network**:
A named network that some Connections can only be reached on, such as a customer's office or VPN, with a **probe**: a `host:port` that answers only on that network. A Space or a Group chooses the Network its Connections need (a Group's choice wins, and a Group can say none or inherit its Space's); a Connection has none of its own. Before sshctl starts ssh to a Connection that needs one, it probes the Network and refuses at once when the probe does not answer (ADR-0014). sshctl only checks; it never starts or stops a VPN.
_Avoid_: VPN (a Network may be an office too), check host, profile

**Launch**:
sshctl starting ssh for one or more Connections: a login, a Connection's Tunnels, or an action such as Bootstrap or Provision. Every Launch, from the command line or the Workspace, is refused for an Orphaned connection, and when the Network a Connection needs does not answer (ADR-0014). A Launch of several Connections probes each Network they need once.
_Avoid_: Start, run, connect (a command, one kind of Launch)

**History**:
The 20 most recently opened Connections across all Spaces, most recent first. A Connection is opened when a Workspace Session for it starts or when sshctl connects to it from the command line.
_Avoid_: Recents, log

## Setting up a host

**Bootstrap**:
Making a Connection reachable with the user's own key: installing the Selected identity's public key on the host, proving that the key alone logs in, and then pointing a Managed connection's Host block at that key. With no Selected identity, it first generates a key and makes it the Selected identity. It never changes the host's SSH server settings and never includes Provision.
_Avoid_: Setup, onboard, copy-id

**Provision**:
Applying the user's dotfiles to a Connection's host, which in turn installs the tools the dotfiles ask for, without root and only inside the remote user's home. It happens only when the user chooses it for that Connection.
_Avoid_: Setup, personalize, deploy

**Harden**:
Changing a host's SSH server settings, such as turning off password login, so that the change undoes itself if the user would be locked out. It needs root and is never part of Bootstrap or Provision.
_Avoid_: Lock down, secure

**Experimental feature**:
A feature that is not fully tested yet, and that the user must turn on (`sshctl experimental enable`) before using it; until then, sshctl refuses it and says how to turn it on. Bootstrap, Provision and Networks are Experimental features. Whether each is on is a synced setting, so it holds on every machine.
_Avoid_: Beta, feature flag, preview

## Workspace

**Workspace**:
The full-screen view shown by running `sshctl` without arguments: the Space bar, the connection list of the active Space, the tabbed session pane and the status bar.
_Avoid_: UI, dashboard, window

## Releases

**Update check**:
Asking GitHub whether a newer sshctl release exists than the one running, and telling the user; sshctl never installs it. Only a release build (`vX.Y.Z`) has one. `sshctl version --check` runs it on demand.
_Avoid_: Auto-update, self-update (sshctl never upgrades itself; the user upgrades it the way they installed it)

## Identity

**Selected identity**:
The one private key sshctl passes to every `ssh` it starts, or none, in which case OpenSSH chooses keys itself. A Space may select its own, which then applies to its Connections instead of the global one.
_Avoid_: Default key, current key
