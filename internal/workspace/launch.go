package workspace

import (
	"errors"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/sshctl/sshctl/internal/launch"
)

// Launcher is the Workspace's Launch seam (Options.Launch): it plans every
// Launch the Workspace makes, a new tab, a reconnect, a Group's tabs or a
// Tunnel start, so the refusals and the Network probe (ADR-0014) are the
// Launch module's, not the Workspace's. The sshctl binary adapts
// internal/launch to it; tests pass a fake.
type Launcher interface {
	// Plan plans l for aliases from the config alone: which are refused,
	// and the Networks Wait probes for the rest.
	Plan(aliases []string, l Launch) (LaunchPlan, error)
}

// Kind is the Launch module's kind for l: a Login for a shell, Tunnels for
// a tunnel, and an Action for each of sshctl's own Actions.
func (l Launch) Kind() launch.Kind {
	switch {
	case l == LaunchTunnel:
		return launch.Tunnels
	case l.Action() != "":
		return launch.Action
	}
	return launch.Login
}

// LaunchPlan is a planned Launch: the Networks still to probe, and Wait.
type LaunchPlan struct {
	// Networks are the names of the Networks Wait probes, for the status
	// line; none means Wait answers at once.
	Networks []string
	// Wait probes Networks, blocking for up to network.Timeout, and returns
	// each alias's argv or refusal in the order Plan was given them.
	Wait func() []LaunchResult
}

// LaunchResult is one alias's argv, or why it does not start: a
// *launch.Refusal, a *network.DownError, or another error.
type LaunchResult struct {
	Alias string
	Argv  []string
	Err   error
}

// plan plans l for aliases through Options.Launch and runs then with each
// alias's result once their Networks have answered. With no Network to
// probe then runs at once, so opening a Connection that needs no Network
// stays immediate. Otherwise the probe runs off the Bubble Tea loop and the
// status line says what it checks meanwhile. While a probe for key is in
// flight, another is not started: the status line says it is still
// checking, so pressing Enter twice opens one tab. With no Launch seam
// (layout tests) every alias starts with no process.
func (m *Model) plan(key checkKey, aliases []string, l Launch, then func(m *Model, rs []LaunchResult) tea.Cmd) tea.Cmd {
	if c, busy := m.checks[key]; busy {
		return m.setStatus(fmt.Sprintf("%s: still checking network %s…", aliases[0], c.networks), false)
	}
	if m.opts.Launch == nil {
		rs := make([]LaunchResult, len(aliases))
		for i, alias := range aliases {
			rs[i].Alias = alias
		}
		return then(m, rs)
	}
	p, err := m.opts.Launch.Plan(aliases, l)
	if err != nil {
		return m.setStatus(err.Error(), true)
	}
	if len(p.Networks) == 0 {
		return then(m, p.Wait())
	}
	m.checkSeq++
	c := check{id: m.checkSeq, networks: strings.Join(p.Networks, ", ")}
	m.checks[key] = c
	// The answer replaces the status; it needs no timeout of its own.
	m.setStatus(fmt.Sprintf("%s: checking network %s…", aliases[0], c.networks), false)
	statusID := m.statusID
	return func() tea.Msg {
		return networkCheckedMsg{key: key, id: c.id, results: p.Wait(), then: then, statusID: statusID}
	}
}

// orRefuse returns then for a one-alias Launch, run with its argv only when
// it was not refused: a refusal goes to the status line instead.
func orRefuse(then func(m *Model, argv []string) tea.Cmd) func(m *Model, rs []LaunchResult) tea.Cmd {
	return func(m *Model, rs []LaunchResult) tea.Cmd {
		if err := rs[0].Err; err != nil {
			return m.setStatus(err.Error(), true)
		}
		return then(m, rs[0].Argv)
	}
}

// tunnelHint is added to a Tunnel start the Launch module refused because
// the Connection is gone or has no Tunnels left: its tunnel, if listed,
// stays as it is.
func tunnelHint(err error) string {
	if errors.Is(err, launch.ErrNotAConnection) || errors.Is(err, launch.ErrNoTunnels) {
		return err.Error() + "; x stops its tunnel"
	}
	return err.Error()
}
