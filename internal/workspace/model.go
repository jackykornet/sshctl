package workspace

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/sshctl/sshctl/internal/catalog"
	"github.com/sshctl/sshctl/internal/network"
	"github.com/sshctl/sshctl/internal/openssh"
)

const (
	defaultPrefixKey  = "ctrl+b"
	defaultListWidth  = 28
	defaultScrollback = 10000
	// autoHideWidth is the total width below which the connection list hides itself.
	autoHideWidth = 60
	statusTimeout = 4 * time.Second
	// spaceNoteTimeout is how long the Space note stays without a key press.
	spaceNoteTimeout = 3 * time.Second
	wheelLines       = 3
)

// Options configures a Workspace.
type Options struct {
	// Catalog loads and saves Connections and the Workspace's saved state.
	// It is required.
	Catalog Catalog
	// Launch plans every Launch: a new tab or reconnect (ssh or one of
	// sshctl's own Actions), a Group's tabs and a Tunnel start. It refuses
	// what cannot start and probes the Networks (ADR-0014) the rest need;
	// the Workspace waits for it off the Bubble Tea loop. It is asked each
	// time, so a Launch uses the config, such as the Selected identity, as
	// it is then. When nil, Sessions and tunnels get no process (used by
	// layout tests: no ssh runs and no probe reaches the network).
	Launch          Launcher
	PrefixKey       string
	ListWidth       int
	ScrollbackLines int
	// Notice is shown on the status line at startup, such as what loading
	// the config migrated.
	Notice string
	// ReadClipboard reads the system clipboard for a right-click paste. When
	// it is nil or returns no text, the Workspace asks the host terminal for
	// the clipboard with OSC 52 instead.
	ReadClipboard func() (string, error)
	// Resolve returns the user, host and port ssh uses for alias, for the
	// pane's header. It runs once per Connection, off the Bubble Tea loop,
	// when the Connection first becomes active. When nil, or when it fails,
	// the header shows the alias alone (used by tests: no ssh runs).
	Resolve func(alias string) (openssh.Endpoint, error)
	// CommandNames are sshctl's built-in commands. An alias equal to one
	// is reached only with sshctl -c <alias> (ADR-0011), so the add/edit
	// form warns about it.
	CommandNames []string
	// Version is sshctl's build version, shown in the help screen's header
	// and at the right of the status bar when it has room. Empty shows none.
	Version string
	// Latest asks for the latest sshctl release's tag: the Update check
	// (ADR-0013). The Workspace runs it off the Bubble Tea loop at startup
	// when Version is a release and no check has succeeded within
	// update.Interval. When nil (workspace.updateCheck is false), there is
	// no check and no update is shown. Tests never reach the network.
	Latest func() (string, error)
}

type focus int

const (
	focusList focus = iota
	focusPane
)

type clearStatusMsg struct{ id int }

// hideSpaceNoteMsg hides the Space note shown with the same id.
type hideSpaceNoteMsg struct{ id int }

// Model is the Workspace's Bubble Tea model.
type Model struct {
	opts Options
	st   *State
	// checks are the Network probes in flight, by what waits for them;
	// checkSeq numbers them.
	checks   map[checkKey]check
	checkSeq int
	ev       *events
	sessions *sessions
	// tunnels are the Connections' Tunnels running in the background, from
	// every Space; they are not Sessions.
	tunnels *tunnels
	// tunnelCursor is the row of the Tunnels section the list cursor is
	// on, or -1 while it is on the connection list.
	tunnelCursor int
	w, h         int
	focus        focus
	prefix       bool // armed in any mode but modal; a modal keeps its own
	// mode is list, filter, scroll, drag, select or modal; it changes only
	// through setMode.
	mode     mode
	hideList bool
	// lastClick is the last left click in a Session pane, for double-clicks.
	lastClick paneClick
	// rightPaste is the right-click paste waiting for the clipboard, if any.
	rightPaste *pendingPaste
	pastes     int // right-click pastes started, for their ids
	status     string
	statusErr  bool
	statusID   int
	// spaceNote shows every Space's number and name under the Space bar
	// until the next key, or the hideSpaceNoteMsg carrying spaceNoteID.
	spaceNote   bool
	spaceNoteID int
	// endpoints caches each Connection's resolved endpoint for the pane's
	// header, by alias, from the moment it is asked for.
	endpoints map[string]endpoint
	// latestTag is the latest release's tag as the Update check knows it, or
	// "" when it does not.
	latestTag string
}

// An endpoint is a Connection's user@host[:port] for the pane's header.
type endpoint struct {
	// done says Resolve has answered; text is empty when it failed.
	done bool
	text string
}

// endpointMsg carries Resolve's answer for alias.
type endpointMsg struct {
	alias string
	text  string
}

// New loads the first Snapshot and builds the Workspace model.
func New(opts Options) (*Model, error) {
	if opts.PrefixKey == "" {
		opts.PrefixKey = defaultPrefixKey
	}
	if opts.ListWidth <= 0 {
		opts.ListWidth = defaultListWidth
	}
	if opts.ScrollbackLines <= 0 {
		opts.ScrollbackLines = defaultScrollback
	}
	if opts.Catalog == nil {
		return nil, errors.New("workspace: no Connection catalog")
	}
	snap, err := opts.Catalog.Snapshot()
	if err != nil {
		return nil, err
	}
	st := NewState(snap)
	m := &Model{opts: opts, st: st, endpoints: map[string]endpoint{}, checks: map[checkKey]check{}, ev: newEvents()}
	m.sessions = &sessions{
		st:         st,
		ev:         m.ev,
		scrollback: opts.ScrollbackLines,
		size:       m.paneSize,
		runners:    map[*Session]*runner{},
	}
	m.tunnels = &tunnels{ev: m.ev}
	m.tunnelCursor = -1
	if opts.Notice != "" {
		m.status = opts.Notice
	}
	if snap.Include != nil {
		m.offerInclude(snap.Include)
	}
	m.startUpdateCheck()
	return m, nil
}

// Run starts the Workspace and blocks until it quits. Every Session still
// running when it quits is ended.
func Run(opts Options) error {
	m, err := New(opts)
	if err != nil {
		return err
	}
	defer m.closeAll()
	_, err = tea.NewProgram(m).Run()
	return err
}

// closeAll ends every Session's process and stops every tunnel.
func (m *Model) closeAll() {
	m.sessions.closeAll()
	m.tunnels.stopAll()
}

func (m *Model) Init() tea.Cmd { return m.ev.listen() }

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	// Before msg acts on a scroll position, account for output that arrived.
	m.keepViews()
	cmd := m.update(msg)
	m.syncSize()
	m.resolveActive()
	return m, cmd
}

func (m *Model) update(msg tea.Msg) tea.Cmd {
	if cmd, ok := m.clipboardRead(msg); ok {
		return cmd
	}
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
	case clearStatusMsg:
		if msg.id == m.statusID {
			m.status = ""
		}
	case hideSpaceNoteMsg:
		if msg.id == m.spaceNoteID {
			m.spaceNote = false
		}
	case redrawMsg:
		m.takeActivity()
		return m.ev.listen()
	case sessionEndedMsg:
		m.takeActivity() // its last output may not have been redrawn yet
		if m.sessions.ended(msg) && msg.sess.Action() != "" && msg.code == 0 {
			// An Action may have rewritten the Connection's Host block.
			return tea.Batch(m.reload("", msg.sess.Action()+" finished; connection list refreshed"), m.ev.listen())
		}
		return m.ev.listen()
	case tunnelExitedMsg:
		if r := m.tunnels.exited(msg); r != nil {
			return tea.Batch(m.setStatus(r.alias+" tunnel failed: "+r.err, true), m.ev.listen())
		}
		return m.ev.listen()
	case networkCheckedMsg:
		return m.networkChecked(msg)
	case endpointMsg:
		m.endpoints[msg.alias] = endpoint{done: true, text: msg.text}
		return m.ev.listen()
	case autoScrollMsg:
		return m.autoScroll(msg)
	case updateCheckedMsg:
		m.updateChecked(msg)
		return m.ev.listen()
	case clipboardMsg:
		return tea.Batch(tea.SetClipboard(msg.text), m.ev.listen())
	case tea.PasteMsg:
		m.paste(msg.Content)
	case tea.KeyPressMsg:
		return m.key(msg)
	case tea.MouseMsg:
		return m.mouse(msg)
	}
	return nil
}

// takeActivity marks the Sessions that wrote output since the last call, and
// clears the selection when its Session's output changed the text under it.
func (m *Model) takeActivity() {
	if sel := m.mode.sel; sel != nil {
		if r := m.sessions.runner(sel.sess); r != nil && r.activity.Load() && !sel.holds(r.term) {
			m.clearSelection()
		}
	}
	m.sessions.takeActivity()
}

// keepViews keeps every scrolled-back view on the history lines it shows as
// output arrives (see runner.keepView). A selection is on line numbers, so
// it moves with them.
func (m *Model) keepViews() { m.sessions.keepViews() }

// currentRunner returns the process behind the Active connection's current tab.
func (m *Model) currentRunner() (*Session, *runner) {
	c := m.st.Active()
	if c == nil {
		return nil, nil
	}
	s := c.CurrentSession()
	return s, m.sessions.runner(s)
}

func (m *Model) liveRunner() *runner {
	s, r := m.currentRunner()
	if s == nil || s.Ended {
		return nil
	}
	return r
}

// paste sends pasted text to the modal, else the filter being typed, else
// the live Session when the terminal has focus.
func (m *Model) paste(text string) {
	switch r := m.liveRunner(); {
	case m.mode.modal != nil:
		m.mode.modal.paste(text)
	case m.filtering():
		f := &m.base().filter
		f.paste(text)
		m.st.SetFilter(f.String())
	case r != nil && m.focus == focusPane:
		r.term.Paste(text)
	}
}

// key routes a key press: to the modal when one is open, then through the
// bindings for the context the Workspace is in (see bindings).
func (m *Model) key(msg tea.KeyPressMsg) tea.Cmd {
	m.spaceNote = false
	m.clearSelection()
	if md := m.mode.modal; md != nil {
		return md.key(m, msg)
	}
	if m.prefix {
		m.prefix = false
		return m.prefixCommand(msg)
	}
	if msg.String() == m.opts.PrefixKey {
		m.prefix = true
		return nil
	}
	if m.filtering() {
		m.filterKey(msg)
		return nil
	}
	if m.focus == focusPane {
		return m.paneKey(msg)
	}
	return m.listKey(msg)
}

// paneKey handles a key while the terminal pane has focus: scroll mode keys,
// the ended-Session actions, or forwarding to the live Session. A key scroll
// mode does not bind returns to the bottom and is then handled as outside it,
// so typing while scrolled back reaches the Session.
func (m *Model) paneKey(msg tea.KeyPressMsg) tea.Cmd {
	s, r := m.currentRunner()
	if s == nil {
		return nil
	}
	if m.scrolling() && r != nil {
		if bk, ok := findKey(m.scrollKeys(), msg.String()); ok {
			bk.run(m, msg)
			return nil
		}
		r.scroll = 0
		m.stopScroll()
	}
	if s.Ended {
		cmd, _ := m.runBinding(inEnded, msg)
		return cmd
	}
	if r != nil {
		r.scroll = 0
		r.term.SendKey(msg)
	}
	return nil
}

// scrollKeys are scroll mode's keys, which act on the current tab's runner.
// They are only keys a shell does not type, so every other key goes on to
// the pane (ADR-0007).
func (m *Model) scrollKeys() []boundKey {
	_, h := m.paneSize()
	by := func(n func(r *runner) int) action {
		return func(m *Model, _ tea.KeyPressMsg) tea.Cmd {
			if _, r := m.currentRunner(); r != nil {
				m.scrollBy(r, n(r))
			}
			return nil
		}
	}
	lines := func(n int) action { return by(func(*runner) int { return n }) }
	top := by(func(r *runner) int { return r.term.ScrollbackLen() })
	exit := func(m *Model, _ tea.KeyPressMsg) tea.Cmd {
		if _, r := m.currentRunner(); r != nil {
			r.scroll = 0
		}
		m.stopScroll()
		return nil
	}
	return []boundKey{
		on("up", lines(1)).as("scroll"),
		on("down", lines(-1)).as("scroll"),
		on("pgup", lines(h)).as("page"),
		on("pgdown", lines(-h)).as("page"),
		on("home", top).as("top"),
		on("end", exit).as("bottom"), on("esc", exit),
	}
}

// scrollHints is scroll mode's hint line.
func (m *Model) scrollHints() hintLine {
	return hintsFor(m.scrollKeys(), "up", "down", "pgup", "pgdown", "home", "end")
}

func (m *Model) scrollBy(r *runner, n int) {
	r.keepView() // count from the history as it is now
	r.scroll = max(0, min(r.scroll+n, r.term.ScrollbackLen()))
	switch {
	case r.scroll == 0:
		m.stopScroll()
	case !m.filtering(): // the wheel does not end typing the filter
		m.setBase(mode{kind: modeScroll})
	}
}

// startFilter starts typing the filter, resuming the current one with the
// cursor at its end.
func (m *Model) startFilter() {
	m.setBase(mode{kind: modeFilter, filter: newLine(m.st.Filter())})
}

func (m *Model) filterKey(msg tea.KeyPressMsg) {
	switch f := &m.base().filter; msg.String() {
	case "esc":
		m.setBase(mode{kind: modeList})
		m.st.SetFilter("")
	case "enter":
		m.setBase(mode{kind: modeList})
	default:
		if f.key(msg) {
			m.st.SetFilter(f.String())
		}
	}
}

func (m *Model) prefixCommand(msg tea.KeyPressMsg) tea.Cmd {
	if cmd, ok := m.runBinding(inPrefix, msg); ok {
		return cmd
	}
	p := keyHint(m.opts.PrefixKey)
	return m.setStatus(fmt.Sprintf("unknown command %s %s · %s", p, msg.String(), m.hint(inPrefix, "?")), true)
}

func (m *Model) selectTab(delta int) {
	m.st.SelectTab(delta)
	m.stopScroll()
}

func (m *Model) enter() tea.Cmd {
	if r, ok := m.st.CursorRow(); ok && r.Header() {
		return m.setCollapsed(r.Group, !m.st.Collapsed(r.Group))
	}
	c := m.st.Cursor()
	if c == nil {
		return nil
	}
	return m.openOrSwitch(c)
}

// openOrSwitch opens c, or makes it active when it is open, after making
// its Space the active Space (showSpaceOf).
func (m *Model) openOrSwitch(c *Connection) tea.Cmd {
	saved := m.showSpaceOf(c)
	if c.Open() {
		m.st.Activate(c.Alias)
		m.focus = focusPane
		return saved
	}
	return tea.Batch(saved, m.open(c.Alias, LaunchShell))
}

// showSpaceOf makes c's Space the active Space when the filter or the
// History picker found c in another Space, so whatever acts on c acts in
// its own Space: opening it, a new tab or Action, its Group, the form. The
// cursor stays on c.
func (m *Model) showSpaceOf(c *Connection) tea.Cmd {
	if c.Space == m.st.Space() {
		return nil
	}
	cmd := m.showSpace(c.Space)
	m.st.SetCursor(c.Alias)
	return cmd
}

// open starts a new Session (tab) for alias running what l says, once the
// Launch module accepts it and its Network answers (plan), and shows any
// error on the status line.
func (m *Model) open(alias string, l Launch) tea.Cmd {
	return m.plan(checkKey{kind: checkTab, alias: alias, launch: l}, []string{alias}, l, orRefuse(func(m *Model, argv []string) tea.Cmd {
		if err := m.openSession(alias, l, argv); err != nil {
			return m.setStatus(err.Error(), true)
		}
		if c := m.st.Get(alias); c != nil && c.Space != m.st.Space() {
			return m.setStatus(fmt.Sprintf("%s: tab opened in space %s", alias, m.st.SpaceName(c.Space)), false)
		}
		return nil
	}))
}

// openSession starts a new Session (tab) for alias running argv. When the
// Session cannot start, the Connection is left as it was and the error is a
// *startError. A History error is returned with the Session left running.
func (m *Model) openSession(alias string, l Launch, argv []string) error {
	c := m.st.Get(alias)
	first := c != nil && !c.Open()
	// A tab whose Network answered after the user switched Space opens
	// in its own Space and leaves focus and scrolling here alone.
	here := c == nil || c.Space == m.st.Space()
	if _, err := m.sessions.open(alias, l, argv); err != nil {
		if m.st.Active() == nil {
			m.focus = focusList
		}
		return err
	}
	if here {
		m.focus = focusPane
		m.stopScroll()
	}
	if first {
		if err := m.opts.Catalog.RecordOpen(alias); err != nil {
			return fmt.Errorf("history: %w", err)
		}
	}
	return nil
}

// startError is a Session that could not start for alias.
type startError struct {
	alias string
	err   error
}

func (e *startError) Error() string { return e.alias + ": " + e.err.Error() }
func (e *startError) Unwrap() error { return e.err }

// openGroup opens a Session for every Connection State.GroupToOpen returns
// for the cursor Connection's group and makes the first one active. The
// status reports every member that failed to start.
func (m *Model) openGroup() tea.Cmd {
	row, ok := m.st.CursorRow()
	group := row.Group
	if !ok || group == "" {
		return m.setStatus("no group to open", false)
	}
	members := m.st.GroupToOpen(group)
	if len(members) == 0 {
		return m.setStatus("nothing to open in group "+group, false)
	}
	// A Group's Connections all need the Group's Network, so one probe
	// answers for every one of them.
	space := m.st.Space()
	key := checkKey{kind: checkGroup, alias: catalog.CollapsedKey(space, group)}
	aliases := make([]string, len(members))
	for i, c := range members {
		aliases[i] = c.Alias
	}
	return m.plan(key, aliases, LaunchShell, func(m *Model, rs []LaunchResult) tea.Cmd {
		for _, r := range rs {
			var down *network.DownError
			if errors.As(r.Err, &down) {
				return m.setStatus(r.Err.Error(), true)
			}
		}
		if m.st.Space() != space {
			return m.setStatus("group "+group+" not opened: the Space changed while its network was checked", true)
		}
		// Members opened while the probe ran are not opened again.
		members := m.st.GroupToOpen(group)
		if len(members) == 0 {
			return m.setStatus("nothing to open in group "+group, false)
		}
		return m.openMembers(group, members, rs)
	})
}

// openMembers opens a Session for each of group's members that rs, the
// Launch's results, has an argv for, as openGroup says; a refused member
// fails as one that could not start.
func (m *Model) openMembers(group string, members []*Connection, rs []LaunchResult) tea.Cmd {
	var opened []string
	var failed []*startError
	var other error // e.g. a History error; the Session still opened
	for _, member := range members {
		i := slices.IndexFunc(rs, func(r LaunchResult) bool { return r.Alias == member.Alias })
		if i < 0 {
			continue // joined the Group while its Network was checked
		}
		err := rs[i].Err
		if err != nil {
			err = &startError{member.Alias, err}
		} else {
			err = m.openSession(member.Alias, LaunchShell, rs[i].Argv)
		}
		var se *startError
		switch {
		case errors.As(err, &se):
			failed = append(failed, se)
		case err != nil:
			opened = append(opened, member.Alias)
			other = err
		default:
			opened = append(opened, member.Alias)
		}
	}
	if len(opened) > 0 {
		m.st.Activate(opened[0])
	}
	if len(failed) == 0 {
		if other != nil {
			return m.setStatus(other.Error(), true)
		}
		return m.setStatus(fmt.Sprintf("opened %s in group %s", plural(len(opened), "connection"), group), false)
	}
	aliases, reason := failedAliases(failed)
	if len(opened) == 0 {
		return m.setStatus(fmt.Sprintf("could not open %s in group %s%s", aliases, group, reason), true)
	}
	return m.setStatus(fmt.Sprintf("opened %s in group %s; could not open %s%s", plural(len(opened), "connection"), group, aliases, reason), true)
}

// failedAliases lists the aliases that failed to start. When they all failed
// for the same reason, reason is ": <error>"; otherwise each alias carries
// its own error in parentheses and reason is empty.
func failedAliases(failed []*startError) (aliases, reason string) {
	same := true
	for _, f := range failed {
		same = same && f.err.Error() == failed[0].err.Error()
	}
	parts := make([]string, len(failed))
	for i, f := range failed {
		parts[i] = f.alias
		if !same {
			parts[i] += " (" + f.err.Error() + ")"
		}
	}
	if same {
		reason = ": " + failed[0].err.Error()
	}
	return strings.Join(parts, ", "), reason
}

// plural is n of noun, as "1 tunnel" or "2 tunnels".
func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// reconnect starts a new process in the current tab after its Session
// ended, once the Launch module accepts it and its Network answers (plan).
func (m *Model) reconnect() tea.Cmd {
	c := m.st.Active()
	if c == nil || !c.CurrentSession().Ended {
		return nil
	}
	sess := c.CurrentSession()
	return m.plan(checkKey{kind: checkTab, alias: c.Alias, sess: sess}, []string{c.Alias}, sess.Launch, orRefuse(func(m *Model, argv []string) tea.Cmd {
		if m.st.connectionOf(sess) == nil {
			return nil // the tab was closed while its Network was checked
		}
		if err := m.sessions.reconnect(sess, argv); err != nil {
			return m.setStatus(err.Error(), true)
		}
		m.stopScroll()
		return nil
	}))
}

func (m *Model) closeTab() tea.Cmd {
	c := m.st.Active()
	if c == nil {
		return nil
	}
	sess := c.CurrentSession()
	doClose := func(m *Model) tea.Cmd {
		m.sessions.closeCurrent()
		m.stopScroll()
		if m.st.Active() == nil {
			m.focus = focusList
		}
		return nil
	}
	if sess.Ended {
		return doClose(m)
	}
	m.ask(fmt.Sprintf("Close %s %d?", c.Alias, sess.N), doClose)
	return nil
}

// quit quits, first asking while Sessions are live or tunnels run.
// Confirming stops every tunnel before the Workspace exits.
func (m *Model) quit() tea.Cmd {
	n, k := m.st.LiveSessions(), m.tunnels.count()
	sessions, tunnels := plural(n, "live session"), plural(k, "tunnel")
	var question string
	switch {
	case n == 0 && k == 0:
		return tea.Quit
	case k == 0:
		question = fmt.Sprintf("%s will be closed. Quit?", sessions)
	case n == 0:
		question = fmt.Sprintf("%s running, quit anyway?", tunnels)
	default:
		question = fmt.Sprintf("%s and %s running, quit anyway?", sessions, tunnels)
	}
	m.ask(question, func(m *Model) tea.Cmd {
		m.tunnels.stopAll()
		return tea.Quit
	})
	return nil
}

// reload reloads the connection list from disk, puts the cursor on alias
// when it is set, and shows status.
func (m *Model) reload(alias, status string) tea.Cmd {
	snap, err := m.opts.Catalog.Snapshot()
	if err != nil {
		return m.setStatus("reload: "+err.Error(), true)
	}
	m.st.Apply(snap)
	clear(m.endpoints) // ssh_config may have changed
	if alias != "" {
		m.st.SetCursor(alias)
	}
	return m.setStatus(status, false)
}

// switchSpace makes the Space with Space number n the active Space; see
// showSpace. A free number switches nothing.
func (m *Model) switchSpace(n int) tea.Cmd {
	ref, ok := m.st.SpaceRef(n)
	if !ok {
		return m.setStatus(fmt.Sprintf("no Space %d", n), true)
	}
	return m.showSpace(ref)
}

// showSpace makes the Space ref ("" for the default Space) the active Space
// and saves it. The list gets focus unless that Space has an Active
// connection. Sessions in every Space keep running.
func (m *Model) showSpace(ref string) tea.Cmd {
	m.st.SetSpace(ref)
	m.stopScroll()
	if m.st.Active() == nil {
		m.focus = focusList
	}
	if err := m.opts.Catalog.SetActiveSpace(ref); err != nil {
		return m.setStatus("save active space: "+err.Error(), true)
	}
	return nil
}

// showSpaceNote shows every Space's number and name under the Space bar,
// or on the status line while the list is hidden, until the next key or
// spaceNoteTimeout.
func (m *Model) showSpaceNote() tea.Cmd {
	m.spaceNote = true
	m.spaceNoteID++
	id := m.spaceNoteID
	return tea.Tick(spaceNoteTimeout, func(time.Time) tea.Msg { return hideSpaceNoteMsg{id} })
}

// setCollapsed collapses or expands group and saves the collapsed groups.
func (m *Model) setCollapsed(group string, collapsed bool) tea.Cmd {
	if m.st.Collapsed(group) == collapsed {
		return nil
	}
	m.st.SetCollapsed(group, collapsed)
	if err := m.opts.Catalog.SetCollapsed(m.st.CollapsedGroups()); err != nil {
		return m.setStatus("save collapsed groups: "+err.Error(), true)
	}
	return nil
}

// shiftGroup moves the Group whose header is under the cursor delta places
// up or down. It does nothing on a Connection row, on the ungrouped header,
// or when the Group is already first or last.
func (m *Model) shiftGroup(delta int) tea.Cmd {
	r, ok := m.st.CursorRow()
	if !ok || !r.Header() {
		return nil
	}
	pos := m.st.GroupPosition(r.Group)
	if pos == 0 {
		return nil
	}
	to := pos + delta
	if to < 1 || to > len(m.st.groups) {
		return nil
	}
	return m.moveGroup(r.Group, to)
}

// moveGroup saves group at position (counting from 1) and reloads the list
// in the new order.
func (m *Model) moveGroup(group string, position int) tea.Cmd {
	if err := m.opts.Catalog.MoveGroup(m.st.Space(), group, position); err != nil {
		return m.setStatus("move group "+group+": "+err.Error(), true)
	}
	return m.reload("", fmt.Sprintf("moved group %s to position %d", group, position))
}

// moveTarget is the Connection a move or an Action applies to: the Active connection
// while the terminal has focus, otherwise the one under the cursor.
func (m *Model) moveTarget() *Connection {
	if m.focus == focusPane {
		if c := m.st.Active(); c != nil {
			return c
		}
	}
	return m.st.Cursor()
}

func (m *Model) startMove() tea.Cmd {
	c := m.moveTarget()
	if c == nil {
		return m.setStatus("no connection to move", false)
	}
	m.openModal(&moveInput{alias: c.Alias, group: newLine(c.Group)})
	return nil
}

// moveTo saves alias's new group and moves it there in the list. group is a
// Group number (0 ungroups) or a name; an unknown name asks to create the
// Group first. A Connection moved into a collapsed group leaves the cursor
// on that group's header.
func (m *Model) moveTo(alias, group string) tea.Cmd {
	typed := strings.TrimSpace(group)
	group, err := m.st.ResolveGroup(typed)
	if errors.Is(err, catalog.ErrUnknownGroup) {
		group, err = typed, nil // asked to create below
	}
	if err != nil {
		return m.setStatus(err.Error(), true)
	}
	c := m.st.Get(alias)
	if c == nil || c.Group == group {
		return nil
	}
	if group != "" && !m.st.HasGroup(group) {
		m.askCreateGroup(m.st.Space(), group, func(m *Model) tea.Cmd {
			if cmd := m.reload("", ""); m.statusErr {
				return cmd
			}
			return m.moveTo(alias, group)
		})
		return nil
	}
	from := c.Group
	if err := m.opts.Catalog.SetGroup(alias, group); err != nil {
		return m.setStatus("move "+alias+": "+err.Error(), true)
	}
	m.st.SetGroup(alias, group)
	if group == "" {
		return m.setStatus(fmt.Sprintf("removed %s from group %s", alias, from), false)
	}
	return m.setStatus(fmt.Sprintf("moved %s to group %s", alias, group), false)
}

func (m *Model) setStatus(s string, isErr bool) tea.Cmd {
	m.statusID++
	m.status, m.statusErr = s, isErr
	id := m.statusID
	return tea.Tick(statusTimeout, func(time.Time) tea.Msg { return clearStatusMsg{id} })
}

func keyHint(k string) string {
	if rest, ok := strings.CutPrefix(k, "ctrl+"); ok && len(rest) == 1 {
		return "^" + strings.ToUpper(rest)
	}
	return k
}

// resolveActive starts resolving the Active connection's endpoint for the
// pane's header, the first time it is active. Resolve runs off the Bubble
// Tea loop and answers with an endpointMsg.
func (m *Model) resolveActive() {
	c := m.st.Active()
	if c == nil {
		return
	}
	if _, ok := m.endpoints[c.Alias]; ok {
		return
	}
	if m.opts.Resolve == nil {
		m.endpoints[c.Alias] = endpoint{done: true}
		return
	}
	m.endpoints[c.Alias] = endpoint{}
	alias, resolve, ch := c.Alias, m.opts.Resolve, m.ev.ch
	go func() {
		e, err := resolve(alias)
		text := ""
		if err == nil {
			text = endpointText(e)
		}
		ch <- endpointMsg{alias: alias, text: text}
	}()
}

// endpointText is e as user@host, with :port when it is not 22.
func endpointText(e openssh.Endpoint) string {
	if e.HostName == "" {
		return ""
	}
	t := e.HostName
	if e.User != "" {
		t = e.User + "@" + t
	}
	if e.Port != "" && e.Port != "22" {
		t += ":" + e.Port
	}
	return t
}
