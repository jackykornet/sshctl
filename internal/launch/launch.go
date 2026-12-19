// Package launch is the Launch module: every Launch, from the command line
// or the Workspace, is planned here first (ADR-0014). Plan reads the config
// and refuses what cannot be Launched; Wait probes the Networks the rest
// need.
package launch

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"

	"github.com/sshctl/sshctl/internal/catalog"
	"github.com/sshctl/sshctl/internal/network"
	"github.com/sshctl/sshctl/internal/openssh"
)

// Kind is which of the three kinds of Launch a Launch is.
type Kind int

const (
	// Login is an ssh session, interactive or running a remote command.
	Login Kind = iota
	// Tunnels is a Launch of a Connection's Tunnels (ADR-0012); a
	// Connection with none is refused with ErrNoTunnels.
	Tunnels
	// Action is an sshctl action on a Connection, such as Bootstrap or
	// Provision, which builds its own ssh commands from the Target.
	Action
)

func (k Kind) String() string {
	switch k {
	case Login:
		return "login"
	case Tunnels:
		return "tunnels"
	case Action:
		return "action"
	}
	return fmt.Sprintf("Kind(%d)", int(k))
}

// The refusals, which a *Refusal wraps; a Network that does not answer is
// refused with a *network.DownError. Callers test for them with errors.Is
// only to add their own hint.
var (
	// ErrOrphaned refuses an Orphaned connection.
	ErrOrphaned = errors.New("missing from ssh_config")
	// ErrNotAConnection refuses an alias that is no Connection, for every
	// kind but a Login.
	ErrNotAConnection = errors.New("not a Connection")
	// ErrNoTunnels refuses a Tunnels Launch of a Connection with no Tunnels.
	ErrNoTunnels = errors.New("no tunnels")
)

// Refusal is why Plan refuses alias: Err is ErrOrphaned, ErrNotAConnection
// or ErrNoTunnels.
type Refusal struct {
	Alias string
	Err   error
}

func (r *Refusal) Error() string {
	switch r.Err {
	case ErrOrphaned:
		return r.Alias + " is missing from ssh_config"
	case ErrNotAConnection:
		return r.Alias + " is not a Connection"
	case ErrNoTunnels:
		return r.Alias + " has no tunnels"
	}
	return fmt.Sprintf("%s: %v", r.Alias, r.Err)
}

func (r *Refusal) Unwrap() error { return r.Err }

// Launcher plans and checks Launches over a catalog.
type Launcher struct {
	catalog *catalog.Catalog
	probe   network.Prober
}

// New returns a Launcher over c that probes Networks with probe.
func New(c *catalog.Catalog, probe network.Prober) *Launcher {
	return &Launcher{catalog: c, probe: probe}
}

// Target is an alias a Launch is for, once Plan has accepted it.
type Target struct {
	Alias string
	// Identity is the Selected identity ssh uses, "" when OpenSSH chooses
	// keys.
	Identity string
	// Entry is the Connection as Plan read it, the zero Entry for a Login
	// of an alias that is no Connection.
	Entry catalog.Entry
}

// LoginArgs returns the ssh command line that logs in to t, running
// remote on the host when given.
func (t Target) LoginArgs(remote ...string) []string {
	return append(openssh.ConnectArgs(t.Alias, t.Identity), remote...)
}

// TunnelArgs returns the ssh -N command line that runs t's Tunnels; batch
// adds BatchMode, for a Launch with no terminal to prompt in.
func (t Target) TunnelArgs(batch bool) []string {
	return openssh.TunnelArgs(t.Alias, t.Identity, t.Entry.Tunnels, batch)
}

// Result is one alias's Target, or why its Launch is refused: a *Refusal
// or a *network.DownError. Target.Alias is set either way.
type Result struct {
	Target Target
	Err    error
}

// Plan is a Launch planned from the config: each alias's Result so far,
// and the Networks Wait still has to probe.
type Plan struct {
	// Networks are the distinct Networks the targets need, in the order
	// they were first needed; none while the Experimental feature network
	// is off.
	Networks []network.Network
	results  []Result
	// needs is, by index into results, the Network each target needs.
	needs map[int]string
	probe network.Prober
}

// Plan plans a Launch of kind for aliases, in order, from the config alone:
// it refuses an Orphaned connection, a Connection with no Tunnels for a
// Tunnels Launch, and an alias that is no Connection unless kind is Login,
// which takes it with the global Selected identity and no Network, as ssh
// would.
func (l *Launcher) Plan(aliases []string, kind Kind) (*Plan, error) {
	snap, err := l.catalog.Snapshot()
	if err != nil {
		return nil, err
	}
	p := &Plan{needs: map[int]string{}, probe: l.probe}
	for i, alias := range aliases {
		r := Result{Target: Target{Alias: alias, Identity: snap.Identity}}
		p.results = append(p.results, r)
		e, ok := snap.Entry(alias)
		switch {
		case !ok && kind != Login:
			p.results[i].Err = &Refusal{Alias: alias, Err: ErrNotAConnection}
			continue
		case !ok:
			continue
		case e.Orphaned:
			p.results[i].Err = &Refusal{Alias: alias, Err: ErrOrphaned}
			continue
		case kind == Tunnels && len(e.Tunnels) == 0:
			p.results[i].Err = &Refusal{Alias: alias, Err: ErrNoTunnels}
			continue
		}
		p.results[i].Target.Identity = snap.SpaceIdentity(e.Space)
		p.results[i].Target.Entry = e
		n, ok, err := l.catalog.NetworkFor(alias)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		p.needs[i] = n.Name
		if !slices.ContainsFunc(p.Networks, func(m network.Network) bool { return m.Name == n.Name }) {
			p.Networks = append(p.Networks, n)
		}
	}
	return p, nil
}

// Wait probes each of p's Networks once, all at once, each within
// network.Timeout or until ctx ends, and returns each alias's Result in the
// order Plan was given them: a target whose Network does not answer is
// refused with a *network.DownError.
func (p *Plan) Wait(ctx context.Context) []Result {
	down := make([]error, len(p.Networks))
	var wg sync.WaitGroup
	for i, n := range p.Networks {
		wg.Go(func() {
			// Bounded here, not only in network.Probe, so any Prober is.
			ctx, cancel := context.WithTimeout(ctx, network.Timeout)
			defer cancel()
			down[i] = network.Check(ctx, p.probe, "", n)
		})
	}
	wg.Wait()
	out := slices.Clone(p.results)
	for i, name := range p.needs {
		j := slices.IndexFunc(p.Networks, func(n network.Network) bool { return n.Name == name })
		var d *network.DownError
		if errors.As(down[j], &d) {
			out[i].Err = &network.DownError{Alias: out[i].Target.Alias, Network: d.Network, Err: d.Err}
		}
	}
	return out
}
