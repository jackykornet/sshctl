package catalog_test

import (
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	. "github.com/sshctl/sshctl/internal/catalog"
	"github.com/sshctl/sshctl/internal/catalog/catalogtest"
	"github.com/sshctl/sshctl/internal/config"
	"github.com/sshctl/sshctl/internal/network"
)

func TestNetworkResolvesGroupThenSpaceThenNone(t *testing.T) {
	for _, tc := range []struct {
		name         string
		space, group string
		grouped      bool
		want         string // "" for none
	}{
		{"group wins", "acme", "globex", true, "globex"},
		{"a group that inherits uses the space", "acme", "", true, "acme"},
		{"a group that says none wins", "acme", "none", true, ""},
		{"ungrouped uses the space", "acme", "globex", false, "acme"},
		{"nothing set is none", "", "", true, ""},
		{"a name with no record counts as none", "", "gone", true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := config.New()
			cfg.Networks = []network.Network{{Name: "acme", Probe: "dc01.acme.local:389"}, {Name: "globex", Probe: "10.0.0.1:22"}}
			cfg.Spaces = append(cfg.Spaces, config.Space{Name: "work", Number: 2, Network: tc.space})
			cfg.Groups = []config.Group{{Name: "prod", Space: "work", Network: tc.group}}
			group := ""
			if tc.grouped {
				group = "prod"
			}
			cfg.Connections["web"] = config.Connection{Alias: "web", Space: "work", Group: group}
			tr := catalogtest.NewTree(t, "Host web\n", *cfg)
			snap, err := tr.Catalog.Snapshot()
			if err != nil {
				t.Fatal(err)
			}
			n, ok := snap.Network("work", group)
			if got := n.Name; got != tc.want || ok != (tc.want != "") {
				t.Errorf("Network = %q, %v, want %q", got, ok, tc.want)
			}
		})
	}
}

// TestNetworkForNeedsTheFeature: with the Experimental feature off, no
// Connection needs a Network, so nothing is checked.
func TestNetworkForNeedsTheFeature(t *testing.T) {
	cfg := config.New()
	cfg.Networks = []network.Network{{Name: "acme", Probe: "dc01.acme.local:389"}}
	cfg.Spaces[0].Network = "acme"
	tr := catalogtest.NewTree(t, "Host web\n", *cfg)
	if _, ok, err := tr.Catalog.NetworkFor("web"); err != nil || ok {
		t.Fatalf("NetworkFor(feature off) = %v, %v, want none", ok, err)
	}
	if err := tr.Catalog.SetFeature(FeatureNetwork, true); err != nil {
		t.Fatal(err)
	}
	// web is in ssh_config with no sshctl metadata: the default Space's.
	n, ok, err := tr.Catalog.NetworkFor("web")
	if err != nil || !ok || n.Name != "acme" {
		t.Fatalf("NetworkFor(feature on) = %v, %v, %v, want acme", n, ok, err)
	}
	// github.com is no Connection, as sshctl -c reaches: no Space, no
	// Network.
	if n, ok, err := tr.Catalog.NetworkFor("github.com"); err != nil || ok {
		t.Errorf("NetworkFor(no Connection) = %v, %v, %v, want none", n, ok, err)
	}
}

func TestAddEditRenameRemoveNetwork(t *testing.T) {
	tr := catalogtest.NewTree(t, "", config.Config{})
	cat := tr.Catalog
	if err := cat.AddNetwork("acme", "dc01.acme.local:389"); err != nil {
		t.Fatal(err)
	}
	if err := cat.AddNetwork("acme", "other:22"); !errors.Is(err, ErrNetworkExists) {
		t.Errorf("AddNetwork(taken) = %v, want ErrNetworkExists", err)
	}
	if err := cat.AddNetwork("none", "other:22"); !errors.Is(err, network.ErrName) {
		t.Errorf("AddNetwork(none) = %v, want network.ErrName", err)
	}
	if err := cat.AddNetwork("globex", "nohost"); !errors.Is(err, network.ErrProbe) {
		t.Errorf("AddNetwork(bad probe) = %v, want network.ErrProbe", err)
	}
	if err := cat.EditNetwork("acme", "10.20.0.5:22"); err != nil {
		t.Fatal(err)
	}
	if err := cat.EditNetwork("gone", "10.20.0.5:22"); !errors.Is(err, ErrUnknownNetwork) {
		t.Errorf("EditNetwork(gone) = %v, want ErrUnknownNetwork", err)
	}
	if err := cat.AddGroup("", "prod"); err != nil {
		t.Fatal(err)
	}
	if err := cat.SetGroupNetwork("", "prod", "acme"); err != nil {
		t.Fatal(err)
	}
	if err := cat.SetSpaceNetwork("", "acme"); err != nil {
		t.Fatal(err)
	}
	if err := cat.RenameNetwork("acme", "acme-vpn"); err != nil {
		t.Fatal(err)
	}
	cfg := tr.Config(t)
	if want := []network.Network{{Name: "acme-vpn", Probe: "10.20.0.5:22"}}; !slices.Equal(cfg.Networks, want) {
		t.Errorf("Networks = %v, want %v", cfg.Networks, want)
	}
	if g, s := cfg.Groups[0].Network, cfg.Spaces[0].Network; g != "acme-vpn" || s != "acme-vpn" {
		t.Errorf("after rename, group and space name %q and %q, want acme-vpn", g, s)
	}
	err := cat.RemoveNetwork("acme-vpn")
	if !errors.Is(err, ErrNetworkInUse) || !strings.Contains(err.Error(), "group prod") || !strings.Contains(err.Error(), "space default") {
		t.Errorf("RemoveNetwork(in use) = %v, want ErrNetworkInUse naming both users", err)
	}
	if err := cat.SetGroupNetwork("", "prod", network.None); err != nil {
		t.Fatal(err)
	}
	if err := cat.SetSpaceNetwork("", network.None); err != nil {
		t.Fatal(err)
	}
	if err := cat.RemoveNetwork("acme-vpn"); err != nil {
		t.Fatal(err)
	}
	cfg = tr.Config(t)
	if len(cfg.Networks) != 0 || cfg.Spaces[0].Network != "" || cfg.Groups[0].Network != network.None {
		t.Errorf("after remove: networks %v, space %q, group %q", cfg.Networks, cfg.Spaces[0].Network, cfg.Groups[0].Network)
	}
}

func TestSetNetworkRefusesAnUnknownOne(t *testing.T) {
	tr := catalogtest.NewTree(t, "", config.Config{})
	if err := tr.Catalog.AddGroup("", "prod"); err != nil {
		t.Fatal(err)
	}
	if err := tr.Catalog.SetGroupNetwork("", "prod", "gone"); !errors.Is(err, ErrUnknownNetwork) {
		t.Errorf("SetGroupNetwork(gone) = %v, want ErrUnknownNetwork", err)
	}
	if err := tr.Catalog.SetSpaceNetwork("", "gone"); !errors.Is(err, ErrUnknownNetwork) {
		t.Errorf("SetSpaceNetwork(gone) = %v, want ErrUnknownNetwork", err)
	}
}

func TestUnknownNetworkIsANotice(t *testing.T) {
	cfg := config.New()
	cfg.Spaces[0].Network = "gone"
	tr := catalogtest.NewTree(t, "", *cfg)
	got := tr.Config(t)
	if len(got.Notices) != 1 || !strings.Contains(got.Notices[0], `needs network "gone"`) {
		t.Errorf("Notices = %q, want one about network gone", got.Notices)
	}
	if got.Spaces[0].Network != "gone" {
		t.Errorf("Load dropped the unknown network: %q", got.Spaces[0].Network)
	}
}

// TestNetworkForIgnoresAnUnreadableSSHConfig: an alias without metadata
// needs ssh_config's aliases; when they cannot be read, it needs no
// Network, so ssh runs and reports the problem itself.
func TestNetworkForIgnoresAnUnreadableSSHConfig(t *testing.T) {
	cfg := config.New()
	cfg.Networks = []network.Network{{Name: "acme", Probe: "dc01.acme.local:389"}}
	cfg.Spaces[0].Network = "acme"
	cfg.Experimental.Network = true
	tr := catalogtest.NewTree(t, "Host web\n", *cfg)
	if err := os.Remove(tr.SSH.SSHConfig); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(tr.SSH.SSHConfig, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := tr.SSH.Aliases(); err == nil {
		t.Skip("a directory as ssh_config reads without error here")
	}
	if n, ok, err := tr.Catalog.NetworkFor("web"); err != nil || ok {
		t.Errorf("NetworkFor = %v, %v, %v, want none and no error", n, ok, err)
	}
}

// TestRenameRefusesANameAGroupNamesWithNoRecord: renaming onto a name a
// Group names with no record would make it need a Network nobody chose
// for it.
func TestRenameRefusesANameAGroupNamesWithNoRecord(t *testing.T) {
	cfg := config.New()
	cfg.Networks = []network.Network{{Name: "acme", Probe: "dc01.acme.local:389"}}
	cfg.Groups = []config.Group{{Name: "db", Network: "globex"}}
	tr := catalogtest.NewTree(t, "", *cfg)
	err := tr.Catalog.RenameNetwork("acme", "globex")
	if !errors.Is(err, ErrNetworkInUse) || !strings.Contains(err.Error(), "group db") {
		t.Errorf("RenameNetwork onto a missing name = %v, want ErrNetworkInUse naming group db", err)
	}
	if got := tr.Config(t).Networks[0].Name; got != "acme" {
		t.Errorf("network renamed to %q, want it left as acme", got)
	}
}
