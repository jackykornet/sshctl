package catalog

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/sshctl/sshctl/internal/config"
	"github.com/sshctl/sshctl/internal/network"
)

// Network is a Network record (ADR-0014): its name and its probe.
type Network = network.Network

var (
	// ErrUnknownNetwork is returned for a Network name with no record.
	ErrUnknownNetwork = errors.New("no such network")
	// ErrNetworkExists is returned for a Network name already taken.
	ErrNetworkExists = errors.New("network already exists")
	// ErrNetworkInUse is returned by RemoveNetwork while a Space or Group
	// still names the Network.
	ErrNetworkInUse = errors.New("network is in use")
)

// Network returns the Network the Space ref's Group group ("" for the
// default Space; group "" for an ungrouped Connection) needs, resolved
// Group → Space → none, and false for none. It does not look at whether the
// Experimental feature is on; NetworkFor does.
func (s Snapshot) Network(ref, group string) (Network, bool) {
	return config.NetworkFor(s.Spaces, s.Groups, s.Networks, ref, group)
}

// NetworkUsers lists the Spaces and Groups that name the Network name, as
// "space web" or "group db (space web)".
func (s Snapshot) NetworkUsers(name string) []string {
	return config.NetworkUsers(s.Spaces, s.Groups, name)
}

// Networks returns every Network record, in the order they were added.
func (c *Catalog) Networks() ([]Network, error) {
	cfg, err := config.Load(c.configPath, c.legacy)
	if err != nil {
		return nil, err
	}
	return cfg.Networks, nil
}

// NetworkFor returns the Network ssh to alias needs: its Group's, else its
// Space's (see Snapshot.Network). It reports false when none applies,
// whenever the Experimental feature network is off, so nothing is checked,
// and for a name that is no Connection (neither in ssh_config nor in
// sshctl's metadata), as sshctl -c reaches: it belongs to no Space. An
// alias without metadata needs ssh_config's aliases; when they cannot be
// read, it reports none rather than refuse to connect.
func (c *Catalog) NetworkFor(alias string) (Network, bool, error) {
	cfg, err := config.Load(c.configPath, c.legacy)
	if err != nil || !cfg.Experimental.On(config.FeatureNetwork) {
		return Network{}, false, err
	}
	m, known := cfg.Connections[alias]
	if !known {
		// ssh_config that cannot be read checks nothing, so ssh runs and
		// reports it, as before Networks.
		aliases, err := c.ssh.Aliases()
		if err != nil || !slices.Contains(aliases, alias) {
			return Network{}, false, nil
		}
	}
	n, ok := config.NetworkFor(cfg.Spaces, cfg.Groups, cfg.Networks, m.Space, m.Group)
	return n, ok, nil
}

// AddNetwork saves a new Network. It refuses a name network.CheckName
// refuses, a probe network.ParseProbe refuses, and a name already taken.
func (c *Catalog) AddNetwork(name, probe string) error {
	if err := network.CheckName(name); err != nil {
		return err
	}
	probe, err := network.ParseProbe(probe)
	if err != nil {
		return err
	}
	return c.update(func(cfg *config.Config) error {
		if cfg.NetworkIndex(name) >= 0 {
			return fmt.Errorf("%w: %s", ErrNetworkExists, name)
		}
		cfg.Networks = append(cfg.Networks, Network{Name: name, Probe: probe})
		return nil
	})
}

// EditNetwork changes the probe of the Network name.
func (c *Catalog) EditNetwork(name, probe string) error {
	probe, err := network.ParseProbe(probe)
	if err != nil {
		return err
	}
	return c.update(func(cfg *config.Config) error {
		i := cfg.NetworkIndex(name)
		if i < 0 {
			return fmt.Errorf("%w: %s", ErrUnknownNetwork, name)
		}
		cfg.Networks[i].Probe = probe
		return nil
	})
}

// RenameNetwork renames the Network old to name, and every Space and Group
// that names it with it. It refuses, with ErrNetworkInUse, a name that a
// Space or Group names already although no Network has it.
func (c *Catalog) RenameNetwork(old, name string) error {
	if err := network.CheckName(name); err != nil {
		return err
	}
	return c.update(func(cfg *config.Config) error {
		i := cfg.NetworkIndex(old)
		switch {
		case i < 0:
			return fmt.Errorf("%w: %s", ErrUnknownNetwork, old)
		case old == name:
			return nil
		case cfg.NetworkIndex(name) >= 0:
			return fmt.Errorf("%w: %s", ErrNetworkExists, name)
		}
		// A Space or Group that names name with no record would start
		// needing the renamed Network without anyone choosing it.
		if users := config.NetworkUsers(cfg.Spaces, cfg.Groups, name); len(users) > 0 {
			return fmt.Errorf("%w: %s, which has no record, is still named by %s; choose another for them first", ErrNetworkInUse, name, strings.Join(users, ", "))
		}
		cfg.Networks[i].Name = name
		for j := range cfg.Spaces {
			if cfg.Spaces[j].Network == old {
				cfg.Spaces[j].Network = name
			}
		}
		for j := range cfg.Groups {
			if cfg.Groups[j].Network == old {
				cfg.Groups[j].Network = name
			}
		}
		return nil
	})
}

// RemoveNetwork deletes the Network name. It refuses, with ErrNetworkInUse,
// while a Space or Group still names it.
func (c *Catalog) RemoveNetwork(name string) error {
	return c.update(func(cfg *config.Config) error {
		i := cfg.NetworkIndex(name)
		if i < 0 {
			return fmt.Errorf("%w: %s", ErrUnknownNetwork, name)
		}
		if users := config.NetworkUsers(cfg.Spaces, cfg.Groups, name); len(users) > 0 {
			return fmt.Errorf("%w by %s; choose another for them first", ErrNetworkInUse, strings.Join(users, ", "))
		}
		cfg.Networks = append(cfg.Networks[:i], cfg.Networks[i+1:]...)
		return nil
	})
}

// SetGroupNetwork saves the Network the Space space's Group group needs: a
// Network's name, network.None for none, or "" to inherit its Space's. It
// refuses a name with no record with ErrUnknownNetwork, and a Group with no
// record with ErrUnknownGroup.
func (c *Catalog) SetGroupNetwork(space, group, choice string) error {
	return c.update(func(cfg *config.Config) error {
		if err := knownNetwork(cfg, choice); err != nil {
			return err
		}
		ref, err := spaceRef(cfg, space)
		if err != nil {
			return err
		}
		if err := knownGroup(cfg, ref, group); err != nil {
			return err
		}
		cfg.Groups[cfg.GroupIndex(ref, group)].Network = choice
		return nil
	})
}

// SetSpaceNetwork saves the Network the Space space's Connections need
// unless their Group chooses: a Network's name, or "" (or network.None) for
// none. It refuses a name with no record with ErrUnknownNetwork.
func (c *Catalog) SetSpaceNetwork(space, choice string) error {
	if choice == network.None {
		choice = ""
	}
	return c.update(func(cfg *config.Config) error {
		if err := knownNetwork(cfg, choice); err != nil {
			return err
		}
		ref, err := spaceRef(cfg, space)
		if err != nil {
			return err
		}
		cfg.Spaces[cfg.SpaceIndex(ref)].Network = choice
		return nil
	})
}

// knownNetwork refuses a choice that names a Network with no record; ""
// and network.None name none.
func knownNetwork(cfg *config.Config, choice string) error {
	if choice == "" || choice == network.None || cfg.NetworkIndex(choice) >= 0 {
		return nil
	}
	return fmt.Errorf("%w: %s; add it with: sshctl network add %s %s", ErrUnknownNetwork, choice, choice, network.ProbeSyntax)
}
