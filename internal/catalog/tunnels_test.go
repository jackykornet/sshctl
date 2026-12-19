package catalog_test

import (
	"errors"
	"slices"
	"testing"

	. "github.com/sshctl/sshctl/internal/catalog"
	"github.com/sshctl/sshctl/internal/catalog/catalogtest"
	"github.com/sshctl/sshctl/internal/config"
	"github.com/sshctl/sshctl/internal/tunnel"
)

var (
	panel = Tunnel{Name: "panel", LocalPort: 8083, RemoteHost: "localhost", RemotePort: 8083}
	db    = Tunnel{LocalPort: 5433, RemoteHost: "10.0.0.5", RemotePort: 5432}
)

func tunnels(t *testing.T, tr *catalogtest.Tree, alias string) []Tunnel {
	t.Helper()
	got, err := tr.Catalog.Tunnels(alias)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestAddTunnelListsThemInOrderAndInTheSnapshot(t *testing.T) {
	tr := catalogtest.NewTreeWithoutInclude(t, "Host web\n  HostName 10.0.0.1\n", config.Config{})
	for _, tun := range []Tunnel{panel, db} {
		if err := tr.Catalog.AddTunnel("web", tun); err != nil {
			t.Fatal(err)
		}
	}
	if got := tunnels(t, tr, "web"); !slices.Equal(got, []Tunnel{panel, db}) {
		t.Errorf("Tunnels = %+v", got)
	}
	snap, err := tr.Catalog.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if e, _ := snap.Entry("web"); !slices.Equal(e.Tunnels, []Tunnel{panel, db}) {
		t.Errorf("snapshot web = %+v, want its Tunnels", e)
	}
}

func TestAddTunnelRefusesDuplicatesAndUnknownConnections(t *testing.T) {
	tr := catalogtest.NewTreeWithoutInclude(t, "Host web\n", config.Config{})
	if err := tr.Catalog.AddTunnel("web", panel); err != nil {
		t.Fatal(err)
	}
	samePort := db
	samePort.LocalPort = panel.LocalPort
	if err := tr.Catalog.AddTunnel("web", samePort); !errors.Is(err, tunnel.ErrDuplicate) {
		t.Errorf("same local port: err = %v, want tunnel.ErrDuplicate", err)
	}
	if err := tr.Catalog.AddTunnel("nope", db); !errors.Is(err, ErrUnknownConnection) {
		t.Errorf("unknown alias: err = %v, want ErrUnknownConnection", err)
	}
	if got := tunnels(t, tr, "web"); !slices.Equal(got, []Tunnel{panel}) {
		t.Errorf("Tunnels = %+v, want only panel", got)
	}
}

func TestRemoveTunnelByNameOrPortAndDropsEmptyMetadata(t *testing.T) {
	tr := catalogtest.NewTreeWithoutInclude(t, "Host web\n", config.Config{})
	for _, tun := range []Tunnel{panel, db} {
		if err := tr.Catalog.AddTunnel("web", tun); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := tr.Catalog.RemoveTunnel("web", "panel"); err != nil || got != panel {
		t.Fatalf("RemoveTunnel(panel) = %+v, %v", got, err)
	}
	if _, err := tr.Catalog.RemoveTunnel("web", "panel"); !errors.Is(err, tunnel.ErrNoTunnel) {
		t.Errorf("removing again: err = %v, want tunnel.ErrNoTunnel", err)
	}
	if got, err := tr.Catalog.RemoveTunnel("web", "5433"); err != nil || got != db {
		t.Fatalf("RemoveTunnel(5433) = %+v, %v", got, err)
	}
	if _, ok := tr.Config(t).Connections["web"]; ok {
		t.Error("web has no metadata left and should have no record")
	}
}

func TestRenameCarriesTunnelsAndAnOrphanKeepsThem(t *testing.T) {
	tr := catalogtest.NewTree(t, "", config.Config{})
	if err := tr.Catalog.Save("", Spec{Alias: "api", Managed: true, Host: Host{HostName: "h"}}); err != nil {
		t.Fatal(err)
	}
	if err := tr.Catalog.AddTunnel("api", panel); err != nil {
		t.Fatal(err)
	}
	if err := tr.Catalog.Save("api", Spec{Alias: "api2", Description: "API", Managed: true, Host: Host{HostName: "h"}, Tunnels: []Tunnel{panel}}); err != nil {
		t.Fatal(err)
	}
	if got := tunnels(t, tr, "api2"); !slices.Equal(got, []Tunnel{panel}) {
		t.Errorf("api2 Tunnels = %+v, want panel carried over", got)
	}
	if _, err := tr.Catalog.Tunnels("api"); !errors.Is(err, ErrUnknownConnection) {
		t.Errorf("api after the rename: err = %v, want ErrUnknownConnection", err)
	}
	// Losing its Host block leaves an Orphaned connection with its Tunnels.
	if err := tr.SSH.DeleteHost("api2"); err != nil {
		t.Fatal(err)
	}
	snap, err := tr.Catalog.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if e, ok := snap.Entry("api2"); !ok || !e.Orphaned || !slices.Equal(e.Tunnels, []Tunnel{panel}) {
		t.Errorf("api2 = %+v, %v; want an Orphaned connection with its Tunnel", e, ok)
	}
}

func TestTunnelsRefusesAnUnknownConnection(t *testing.T) {
	tr := catalogtest.NewTreeWithoutInclude(t, "Host web\n", config.Config{})
	if got, err := tr.Catalog.Tunnels("web"); err != nil || len(got) != 0 {
		t.Errorf("Tunnels(web) = %v, %v; want none", got, err)
	}
	if _, err := tr.Catalog.Tunnels("nope"); !errors.Is(err, ErrUnknownConnection) {
		t.Errorf("Tunnels(nope) err = %v, want ErrUnknownConnection", err)
	}
}

// Delete removes Tunnels with the rest of the metadata, also for a
// Connection whose only metadata is Tunnels.
func TestDeleteDeletesTunnels(t *testing.T) {
	tr := catalogtest.NewTreeWithoutInclude(t, "Host web\n", config.Config{})
	if err := tr.Catalog.AddTunnel("web", panel); err != nil {
		t.Fatal(err)
	}
	if err := tr.Catalog.Delete("web"); err != nil {
		t.Fatalf("Delete(web) with only a Tunnel: %v", err)
	}
	if m, ok := tr.Config(t).Connections["web"]; ok {
		t.Errorf("web = %+v, want no metadata", m)
	}
}

func TestRemoveTunnelRefusesAnUnknownConnection(t *testing.T) {
	tr := catalogtest.NewTreeWithoutInclude(t, "Host web\n", config.Config{})
	if _, err := tr.Catalog.RemoveTunnel("nope", "panel"); !errors.Is(err, ErrUnknownConnection) {
		t.Errorf("RemoveTunnel(nope) err = %v, want ErrUnknownConnection", err)
	}
}

// Save replaces the Connection's Tunnels with the Spec's, in the same write
// as the rest of its metadata.
func TestSaveReplacesTunnels(t *testing.T) {
	tr := catalogtest.NewTree(t, "Host mine\n", config.Config{})
	if err := tr.Catalog.AddTunnel("mine", panel); err != nil {
		t.Fatal(err)
	}
	if err := tr.Catalog.Save("mine", Spec{Alias: "mine", Description: "laptop", Tunnels: []Tunnel{db}}); err != nil {
		t.Fatal(err)
	}
	if got := tunnels(t, tr, "mine"); !slices.Equal(got, []Tunnel{db}) {
		t.Errorf("Tunnels = %+v, want only db", got)
	}
	if err := tr.Catalog.Save("mine", Spec{Alias: "mine", Description: "laptop"}); err != nil {
		t.Fatal(err)
	}
	if got := tunnels(t, tr, "mine"); len(got) != 0 {
		t.Errorf("Tunnels = %+v, want none", got)
	}
}

func TestSaveRefusesBadTunnelsAndChangesNothing(t *testing.T) {
	tr := catalogtest.NewTree(t, "", config.Config{})
	dup := panel
	dup.Name = "other"
	err := tr.Catalog.Save("", Spec{Alias: "api", Managed: true, Host: Host{HostName: "h"}, Tunnels: []Tunnel{panel, dup}})
	if !errors.Is(err, tunnel.ErrDuplicate) {
		t.Fatalf("err = %v, want tunnel.ErrDuplicate", err)
	}
	if len(tr.ManagedHosts(t)) != 0 {
		t.Error("no Host block should be written")
	}
	if _, ok := tr.Config(t).Connections["api"]; ok {
		t.Error("no metadata should be saved")
	}
}
