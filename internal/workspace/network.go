package workspace

import (
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/sshctl/sshctl/internal/catalog"
	"github.com/sshctl/sshctl/internal/network"
)

// NetworkCheck is the probe of the Network (ADR-0014) a Connection needs.
type NetworkCheck struct {
	// Name is the Network's name, for the status line while it is probed.
	Name string
	// Probe blocks for up to network.Timeout. It returns nil when the
	// Network answers, and otherwise the error to show, such as "web01
	// needs network acme: dc01.acme.local:389 does not answer".
	Probe func() error
}

// checkKind is what waits for a Network's probe.
type checkKind int

const (
	checkTab    checkKind = iota // a new tab or a reconnect
	checkTunnel                  // a tunnel start
	checkGroup                   // prefix g: a Group's tabs
)

// checkKey names a probe in flight: what waits for it, and the alias it
// is for (for checkGroup, the Group's catalog.CollapsedKey). A tab's key
// also holds its Launch, and a reconnect's its Session, so a different
// request for the same Connection gets a probe of its own.
type checkKey struct {
	kind   checkKind
	alias  string
	launch Launch
	sess   *Session
}

// networkCheckedMsg is a Network's probe answering: err is nil when it
// answered. then carries on with what waited for the answer.
type networkCheckedMsg struct {
	key checkKey
	// id is the probe's, so an answer to a cancelled probe is dropped.
	id   int
	err  error
	then func(m *Model, err error) tea.Cmd
	// statusID is the status that said what was checked; the answer
	// clears it if nothing replaced it since.
	statusID int
}

// whenReachable runs then once the Network alias needs has answered, with
// the probe's error, or nil. With no Network to check (Options.Network is
// nil or reports none, or the Connection is Orphaned, which then reports
// itself) then runs at once, so opening a Connection that needs no Network
// stays immediate; so does every open while the Experimental feature is off
// as of the last Snapshot. Otherwise the probe runs off the Bubble Tea loop
// and the status line says what it checks meanwhile. While a probe for key
// is in flight, another is not started: the status line says it is still
// checking, so pressing Enter twice opens one tab.
func (m *Model) whenReachable(key checkKey, alias string, then func(m *Model, err error) tea.Cmd) tea.Cmd {
	// The feature as of the last Snapshot, so with it off no key press
	// reads the config from disk.
	if m.opts.Network == nil || !m.st.Snapshot().Experimental.On(catalog.FeatureNetwork) {
		return then(m, nil)
	}
	if c := m.st.Get(alias); c != nil && c.Orphaned {
		return then(m, nil)
	}
	check, ok := m.opts.Network(alias)
	if !ok {
		return then(m, nil)
	}
	if _, busy := m.checks[key]; busy {
		return m.setStatus(fmt.Sprintf("%s: still checking network %s…", alias, check.Name), false)
	}
	m.checkSeq++
	id := m.checkSeq
	m.checks[key] = id
	// The answer replaces the status; it needs no timeout of its own.
	m.setStatus(fmt.Sprintf("%s: checking network %s…", alias, check.Name), false)
	statusID := m.statusID
	return func() tea.Msg {
		return networkCheckedMsg{key: key, id: id, err: check.Probe(), then: then, statusID: statusID}
	}
}

// networkChecked clears the status that said what was checked, and carries
// on with what waited for the answer, unless the probe was cancelled.
func (m *Model) networkChecked(msg networkCheckedMsg) tea.Cmd {
	if m.checks[msg.key] != msg.id {
		return nil
	}
	delete(m.checks, msg.key)
	if m.statusID == msg.statusID {
		m.status = ""
	}
	return msg.then(m, msg.err)
}

// cancelCheck drops the probe in flight for key, if there is one, so its
// answer does nothing, and reports whether there was one.
func (m *Model) cancelCheck(key checkKey) bool {
	if _, ok := m.checks[key]; !ok {
		return false
	}
	delete(m.checks, key)
	return true
}

// orRefuse returns then, run only when the probe answered: a probe's error
// goes to the status line instead.
func orRefuse(then func(m *Model) tea.Cmd) func(m *Model, err error) tea.Cmd {
	return func(m *Model, err error) tea.Cmd {
		if err != nil {
			return m.setStatus(err.Error(), true)
		}
		return then(m)
	}
}

// networkKey opens the Network prompt for what C would color (colorTarget):
// a Group, or a Space for an ungrouped Connection. It refuses while the
// Experimental feature is off, and while there is no Network to choose.
func networkKey(m *Model, _ tea.KeyPressMsg) tea.Cmd {
	if err := m.st.Snapshot().Experimental.Check(catalog.FeatureNetwork); err != nil {
		return m.setStatus(err.Error(), true)
	}
	space, group := m.colorTarget()
	name := group
	if group == "" {
		name = m.st.SpaceName(space)
	}
	return m.openNetworkInput(&networkInput{space: space, group: group, name: name})
}

// openNetworkInput fills in's choices and cursor from the Networks the last
// Snapshot had, and opens it, or says how to add a Network when there is
// none.
func (m *Model) openNetworkInput(in *networkInput) tea.Cmd {
	own := m.st.OwnNetwork(in.space, in.group)
	if in.group == "" && own == network.None {
		own = ""
	}
	// With no Network to choose, a Group set to none can still go back to
	// inherit; anything else has nothing to choose.
	if len(m.st.Snapshot().Networks) == 0 && own == "" {
		msg := "no networks; add one with: sshctl network add <name> " + network.ProbeSyntax
		if in.back != nil {
			in.back.say(msg, true)
			return nil
		}
		return m.setStatus(msg, true)
	}
	if in.group != "" {
		in.choices = []string{"", network.None}
	} else {
		in.choices = []string{""}
	}
	for _, n := range m.st.Snapshot().Networks {
		in.choices = append(in.choices, n.Name)
	}
	// A name with no record, as from a hand edit, is offered as it is, so
	// the prompt starts on it and Enter keeps it.
	if !slices.Contains(in.choices, own) {
		in.missing = own
		in.choices = append(in.choices, own)
	}
	in.cursor = max(0, slices.Index(in.choices, own))
	m.openModal(in)
	return nil
}

// networkInput is the status-line prompt that sets the Network a Group, or
// a Space when group is "", needs: for a Group inherit (its Space's), none
// or a Network; for a Space none or a Network. ←/→ choose from the one it
// has, Enter sets it. Asked from the Space picker, back is the picker, which
// Enter and Esc return to.
type networkInput struct {
	prefixGate
	space, group string
	// name is the Group's or Space's name, for the prompt.
	name string
	// choices are what can be chosen, as the catalog stores them: "" is
	// inherit for a Group and none for a Space.
	choices []string
	// missing is the Network the Group or Space names that has no record,
	// or "": it is among choices, shown as missing.
	missing string
	cursor  int
	back    *spacePicker
}

func (in *networkInput) key(m *Model, msg tea.KeyPressMsg) tea.Cmd {
	if cmd, ok := in.intercept(m, msg); ok {
		return cmd
	}
	if bk, ok := findKey(in.keys(), msg.String()); ok {
		return bk.run(m, msg)
	}
	return nil
}

func (in *networkInput) keys() []boundKey {
	move := func(delta int) action {
		return func(*Model, tea.KeyPressMsg) tea.Cmd {
			in.cursor = (in.cursor + delta + len(in.choices)) % len(in.choices)
			return nil
		}
	}
	var back modal
	if in.back != nil {
		back = in.back
	}
	return append([]boundKey{
		on("left", move(-1)).as("choose"), on("right", move(1)).as("choose"),
		on("h", move(-1)), on("l", move(1)),
	}, promptKeys("set", func(m *Model) tea.Cmd { return m.saveNetwork(in) }, back)...)
}

func (in *networkInput) hints() []hintLine {
	if in.swallowed {
		return []hintLine{hintsFor(in.keys(), "esc")}
	}
	return []hintLine{hintsFor(in.keys(), "left", "right", "enter", "esc")}
}

func (in *networkInput) paste(string) {}

// label is how the prompt names a choice.
func (in *networkInput) label(choice string) string {
	switch {
	case choice == "" && in.group != "":
		return network.Inherit
	case choice == "":
		return network.None
	case choice == in.missing:
		return choice + " (missing)"
	}
	return choice
}

// status is the prompt, such as "group web network: inherit none acme",
// the cursor's choice in reverse video.
func (in *networkInput) status() (string, bool) {
	kind := "group "
	if in.group == "" {
		kind = "space "
	}
	choices := make([]string, len(in.choices))
	for i, c := range in.choices {
		style := lipgloss.NewStyle()
		if i == in.cursor {
			style = style.Reverse(true)
		}
		choices[i] = style.Render(in.label(c))
	}
	return kind + in.name + " network: " + strings.Join(choices, " ") + "  " + in.hints()[0].String(), true
}

// saveNetwork saves the choice under in's cursor, then closes the prompt,
// or returns to the picker it was asked from.
func (m *Model) saveNetwork(in *networkInput) tea.Cmd {
	choice := in.choices[in.cursor]
	if choice != "" && choice == in.missing {
		// Keeping a missing Network changes nothing; the catalog would
		// refuse to save it.
		m.showModal(nil)
		if in.back != nil {
			m.showModal(in.back)
		}
		return nil
	}
	var err error
	what := "group " + in.group
	if in.group == "" {
		what = "space " + in.name
		err = m.opts.Catalog.SetSpaceNetwork(in.name, choice)
	} else {
		err = m.opts.Catalog.SetGroupNetwork(in.space, in.group, choice)
	}
	if in.back != nil {
		m.showModal(in.back)
	} else {
		m.showModal(nil)
	}
	if err != nil {
		if in.back != nil {
			in.back.say("network "+what+": "+err.Error(), true)
			return nil
		}
		return m.setStatus("network "+what+": "+err.Error(), true)
	}
	status := what + " network " + in.label(choice)
	if in.back != nil {
		cmd := m.reload("", "")
		in.back.say(status, false)
		return cmd
	}
	return m.reload("", status)
}
