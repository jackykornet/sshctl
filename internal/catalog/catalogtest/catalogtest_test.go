package catalogtest_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sshctl/sshctl/internal/catalog/catalogtest"
	"github.com/sshctl/sshctl/internal/config"
	"github.com/sshctl/sshctl/internal/network"
)

func TestNewTreeServesTheDeclaredHostsAndConfig(t *testing.T) {
	tr := catalogtest.NewTree(t, "Host web\n  HostName 10.0.0.1\nHost db\n", config.Config{
		Spaces:       []config.Space{{Name: "Default"}, {Name: "work"}},
		Groups:       []config.Group{{Name: "prod", Space: "work", Color: "red", Network: "office"}},
		Connections:  map[string]config.Connection{"web": {Alias: "web", Space: "work", Group: "prod"}},
		Networks:     []network.Network{{Name: "office", Probe: "dc01:389"}},
		Experimental: config.Experimental{Network: true},
		State:        config.State{SelectedIdentity: "~/.ssh/id_ed25519"},
	})
	snap, err := tr.Catalog.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if e, ok := snap.Entry("web"); !ok || e.Group != "prod" || e.Space != "work" || e.Orphaned {
		t.Errorf("web = %+v, %v; want a Connection in prod, Space work", e, ok)
	}
	if _, ok := snap.Entry("db"); !ok {
		t.Error("db is missing from the snapshot")
	}
	if len(snap.Groups) != 1 || snap.Groups[0].Color != "red" {
		t.Errorf("Groups = %+v, want prod in red", snap.Groups)
	}
	if snap.Identity != "~/.ssh/id_ed25519" || !snap.Experimental.Network {
		t.Errorf("Identity = %q, Experimental = %+v", snap.Identity, snap.Experimental)
	}
	if n, ok, err := tr.Catalog.NetworkFor("web"); err != nil || !ok || n.Name != "office" {
		t.Errorf("NetworkFor(web) = %+v, %v, %v; want office", n, ok, err)
	}
}

func TestNewTreeIncludesSshctlsHostsFile(t *testing.T) {
	tr := catalogtest.NewTree(t, "", config.Config{})
	snap, err := tr.Catalog.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if snap.Include != nil {
		t.Errorf("Include = %+v, want the Include already in ssh_config", snap.Include)
	}
}

// catalogtest is for tests: no program code may build it in.
func TestOnlyTestsImportCatalogtest(t *testing.T) {
	const path = `"github.com/sshctl/sshctl/internal/catalog/catalogtest"`
	root := filepath.Join("..", "..", "..")
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && p != root && strings.HasPrefix(d.Name(), ".") {
			return filepath.SkipDir // such as .git and .claude's worktrees
		}
		if d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if strings.Contains(string(b), path) {
			t.Errorf("%s imports catalogtest", p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
