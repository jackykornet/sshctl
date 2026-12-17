package config

import (
	"fmt"

	"github.com/sshctl/sshctl/internal/network"
)

// NetworkIndex returns the position in Networks of the Network name, or -1.
func (c *Config) NetworkIndex(name string) int { return networkIndex(c.Networks, name) }

func networkIndex(networks []network.Network, name string) int {
	for i, n := range networks {
		if n.Name == name {
			return i
		}
	}
	return -1
}

// noteUnknownNetworks adds a notice for every Group or Space that names a
// Network with no record, as from a hand edit. The name is kept, so saving
// does not drop it, and counts as none.
func (c *Config) noteUnknownNetworks() {
	note := func(kind, name, n string) {
		if n != "" && n != network.None && networkIndex(c.Networks, n) < 0 {
			c.Notices = append(c.Notices, fmt.Sprintf("%s %q needs network %q, which does not exist, so none is checked; add it with: sshctl network add %s %s", kind, name, n, n, network.ProbeSyntax))
		}
	}
	for _, s := range c.Spaces {
		note("space", s.Name, s.Network)
	}
	for _, g := range c.Groups {
		note("group", g.Name, g.Network)
	}
}

// NetworkFor returns the Network (ADR-0014) that space's Group group ("" for
// an ungrouped Connection) needs, resolved Group → Space → none: the Group's
// own choice unless it inherits (""), else its Space's. It reports false for
// none, network.None and a name with no record.
// It reads only spaces, groups and networks, so a Snapshot of them resolves
// the same.
func NetworkFor(spaces []Space, groups []Group, networks []network.Network, space, group string) (network.Network, bool) {
	name := ""
	if i := groupIndex(groups, space, group); group != "" && i >= 0 {
		name = groups[i].Network
	}
	if name == "" {
		if i := spaceIndex(spaces, space); i >= 0 {
			name = spaces[i].Network
		}
	}
	if i := networkIndex(networks, name); name != "" && name != network.None && i >= 0 {
		return networks[i], true
	}
	return network.Network{}, false
}

// NetworkUsers lists the Spaces and Groups that name the Network name, as
// "space web" or "group db (space web)", in config order. It reads only
// spaces and groups, so a Snapshot of them lists the same.
func NetworkUsers(spaces []Space, groups []Group, name string) []string {
	var users []string
	for _, s := range spaces {
		if s.Network == name {
			users = append(users, "space "+s.Name)
		}
	}
	for _, g := range groups {
		if g.Network == name {
			space := g.Space
			if i := spaceIndex(spaces, g.Space); i >= 0 {
				space = spaces[i].Name
			}
			users = append(users, fmt.Sprintf("group %s (space %s)", g.Name, space))
		}
	}
	return users
}
