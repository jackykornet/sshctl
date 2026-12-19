// Package catalogtest builds a real Connection catalog over a temporary
// ssh_config and sshctl config, so tests in other packages check the
// catalog's own rules instead of copying them. Only tests import it.
package catalogtest

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sshctl/sshctl/internal/catalog"
	"github.com/sshctl/sshctl/internal/config"
	"github.com/sshctl/sshctl/internal/openssh"
)

// Tree is a temporary sshctl config and ssh_config with a Catalog over them.
type Tree struct {
	Catalog *catalog.Catalog
	SSH     *openssh.Client
	// ConfigPath is config.json; state.json sits next to it.
	ConfigPath string
}

// NewTree returns a Tree whose user ssh_config Includes sshctl's hosts file
// and then holds hosts, the user's own Host blocks as ssh_config text. cfg is
// saved as config.json and state.json, so it declares the Spaces, Groups,
// colors, Networks, Experimental features, Selected identity and every other
// setting.
func NewTree(t testing.TB, hosts string, cfg config.Config) *Tree {
	t.Helper()
	return newTree(t, openssh.IncludeLine+"\n"+hosts, cfg)
}

// NewTreeWithoutInclude is NewTree with no Include of sshctl's hosts file,
// as before the user accepts the Include.
func NewTreeWithoutInclude(t testing.TB, hosts string, cfg config.Config) *Tree {
	t.Helper()
	return newTree(t, hosts, cfg)
}

func newTree(t testing.TB, userConfig string, cfg config.Config) *Tree {
	t.Helper()
	dir := t.TempDir()
	ssh := &openssh.Client{SSHConfig: filepath.Join(dir, "config"), SSHDir: dir}
	if err := os.WriteFile(ssh.SSHConfig, []byte(userConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	tr := &Tree{SSH: ssh, ConfigPath: filepath.Join(dir, "sshctl.json")}
	tr.Seed(t, &cfg)
	tr.Catalog = catalog.New(tr.ConfigPath, nil, ssh)
	return tr
}

// Seed saves cfg over the sshctl config.
func (tr *Tree) Seed(t testing.TB, cfg *config.Config) {
	t.Helper()
	if err := config.Save(tr.ConfigPath, cfg); err != nil {
		t.Fatal(err)
	}
}

// Config loads the sshctl config as it is on disk.
func (tr *Tree) Config(t testing.TB) *config.Config {
	t.Helper()
	c, err := config.Load(tr.ConfigPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// ManagedHosts returns the Host blocks in sshctl's hosts file by alias.
func (tr *Tree) ManagedHosts(t testing.TB) map[string]openssh.Host {
	t.Helper()
	hosts, err := tr.SSH.ManagedHosts()
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]openssh.Host{}
	for _, h := range hosts {
		out[h.Alias] = h
	}
	return out
}
