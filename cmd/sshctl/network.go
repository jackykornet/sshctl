package main

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/sshctl/sshctl/internal/catalog"
	"github.com/sshctl/sshctl/internal/launch"
	"github.com/sshctl/sshctl/internal/network"
)

// The network commands manage Networks (ADR-0014). connect checks a
// Connection's Network through the Launch module (launcher); checkNetwork is
// the check tunnel, group connect, Bootstrap and Provision still make first.

// prober is how a's checks probe a Network: a.probe, or network.Probe.
func (a *app) prober() network.Prober {
	if a.probe != nil {
		return a.probe
	}
	return network.Probe
}

// launcher is the Launch module over a's catalog and prober.
func (a *app) launcher() *launch.Launcher { return launch.New(a.catalog(), a.prober()) }

// checkNetwork returns a *network.DownError when the Network alias needs
// does not answer, and nil when it does or none applies (always, while the
// Experimental feature network is off).
func (a *app) checkNetwork(alias string) error {
	n, ok, err := a.catalog().NetworkFor(alias)
	if err != nil || !ok {
		return err
	}
	return network.Check(context.Background(), a.prober(), alias, n)
}

// networkAdd saves a Network: args are its name and probe.
func (a *app) networkAdd(in input) error {
	if len(in.args) != 2 {
		return errUsage
	}
	return a.catalog().AddNetwork(in.args[0], in.args[1])
}

// networkEdit changes a Network's probe.
func (a *app) networkEdit(in input) error {
	if len(in.args) != 2 {
		return errUsage
	}
	return a.catalog().EditNetwork(in.args[0], in.args[1])
}

// networkRename renames a Network, and every Space and Group that needs it
// follows.
func (a *app) networkRename(in input) error {
	if len(in.args) != 2 {
		return errUsage
	}
	return a.catalog().RenameNetwork(in.args[0], in.args[1])
}

// networkRemove deletes a Network no Space or Group needs.
func (a *app) networkRemove(in input) error {
	if len(in.args) != 1 {
		return errUsage
	}
	return a.catalog().RemoveNetwork(in.args[0])
}

// networkJSON is a Network in network list --json: its name, probe, and the
// Spaces and Groups that need it, as "space web" or "group db (space web)".
type networkJSON struct {
	Name  string   `json:"name"`
	Probe string   `json:"probe"`
	Users []string `json:"usedBy"`
}

// networkList prints each Network's name and probe, and what needs it.
func (a *app) networkList(in input) error {
	if len(in.args) != 0 {
		return errUsage
	}
	snap, err := a.catalog().Snapshot()
	if err != nil {
		return err
	}
	if in.flag("json") {
		out := []networkJSON{}
		for _, n := range snap.Networks {
			out = append(out, networkJSON{Name: n.Name, Probe: n.Probe, Users: append([]string{}, snap.NetworkUsers(n.Name)...)})
		}
		return a.writeJSON(out)
	}
	for _, n := range snap.Networks {
		line := fmt.Sprintf("%-20s %s", n.Name, n.Probe)
		if users := snap.NetworkUsers(n.Name); len(users) > 0 {
			line += "  used by " + andList(users)
		}
		fmt.Fprintln(a.out, line)
	}
	if len(snap.Networks) == 0 {
		fmt.Fprintf(a.out, "No networks; add one with: sshctl network add <name> %s\n", network.ProbeSyntax)
	}
	return nil
}

// errNetworkDown is returned by network check when a Network is down, after
// it printed which.
var errNetworkDown = errors.New("a network is down")

// networkCheck probes one Network, or every one at once, and prints "up" or
// "down" for each, with why ("no such host", "connection refused", "timed
// out"), so a mistyped probe can be told from a refused or silent one. It
// fails when any is down.
func (a *app) networkCheck(in input) error {
	if len(in.args) > 1 {
		return errUsage
	}
	networks, err := a.catalog().Networks()
	if err != nil {
		return err
	}
	if len(in.args) == 1 {
		i := -1
		for j, n := range networks {
			if n.Name == in.args[0] {
				i = j
			}
		}
		if i < 0 {
			return fmt.Errorf("%w: %s", catalog.ErrUnknownNetwork, in.args[0])
		}
		networks = networks[i : i+1]
	}
	if len(networks) == 0 {
		fmt.Fprintf(a.out, "No networks; add one with: sshctl network add <name> %s\n", network.ProbeSyntax)
		return nil
	}
	errs := probeAll(a.prober(), networks)
	down := false
	for i, n := range networks {
		state := "up"
		if errs[i] != nil {
			state, down = "down: "+n.Probe+" does not answer ("+network.Reason(errs[i])+")", true
		}
		fmt.Fprintf(a.out, "%-20s %s\n", n.Name, state)
	}
	if down {
		return errNetworkDown
	}
	return nil
}

// probeAll probes every Network at once, and returns each one's error in
// the same order.
func probeAll(probe network.Prober, networks []network.Network) []error {
	errs := make([]error, len(networks))
	var wg sync.WaitGroup
	for i, n := range networks {
		wg.Go(func() { errs[i] = network.Check(context.Background(), probe, "", n) })
	}
	wg.Wait()
	return errs
}

// groupNetwork sets the Network the Group args[0] needs: a Network's name,
// none, or inherit (its Space's).
func (a *app) groupNetwork(space spaceOption, in input) error {
	if len(in.args) != 2 {
		return errUsage
	}
	choice := in.args[1]
	if choice == network.Inherit {
		choice = ""
	}
	return a.withGroup(space, in.args[0], func(ref, name string) error {
		return a.catalog().SetGroupNetwork(ref, name, choice)
	})
}

// spaceNetwork sets the Network the Space args[0] needs: a Network's name,
// or none.
func (a *app) spaceNetwork(in input) error {
	if len(in.args) != 2 {
		return errUsage
	}
	if in.args[1] == network.Inherit {
		return errors.New("a space has nothing to inherit a network from; use a network's name or none")
	}
	space, err := a.spaceName(in.args[0])
	if err != nil {
		return err
	}
	return a.catalog().SetSpaceNetwork(space, in.args[1])
}

// networkTag is how a list shows the Network a Space or Group names:
// "  network acme", "  network none", or "" when it names none (a Group
// that inherits).
func networkTag(name string) string {
	if name == "" {
		return ""
	}
	return "  network " + name
}
