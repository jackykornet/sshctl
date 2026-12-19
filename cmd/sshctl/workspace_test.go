package main

import (
	"errors"
	"os"
	"slices"
	"testing"

	"github.com/sshctl/sshctl/internal/config"
	"github.com/sshctl/sshctl/internal/launch"
	"github.com/sshctl/sshctl/internal/tunnel"
	"github.com/sshctl/sshctl/internal/workspace"
)

// workspaceLaunch plans l for alias through the Workspace's Launch seam and
// waits, as the Workspace does: the argv, or the refusal.
func workspaceLaunch(t *testing.T, a *app, alias string, l workspace.Launch) ([]string, error) {
	t.Helper()
	p, err := a.workspaceOptions().Launch.Plan([]string{alias}, l)
	if err != nil {
		t.Fatal(err)
	}
	r := p.Wait()[0]
	return r.Argv, r.Err
}

// workspaceTree is an app with web, whose Tunnel is panel, and db, which
// has none, and the Selected identity /k/id.
func workspaceTree(t *testing.T) *app {
	t.Helper()
	cfg := config.New()
	cfg.SelectedIdentity = "/k/id"
	cfg.SetTunnels("web", []tunnel.Tunnel{{Name: "panel", LocalPort: 8083, RemoteHost: "localhost", RemotePort: 8083}})
	a, _ := cliTree(t, "Host web\nHost db\n", cfg, "")
	return a
}

func TestWorkspaceLaunchRunsSshWithTheSelectedIdentity(t *testing.T) {
	got, err := workspaceLaunch(t, workspaceTree(t), "web", workspace.LaunchShell)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"ssh", "-i", "/k/id", "web"}; !slices.Equal(got, want) {
		t.Errorf("Launch(web, shell) = %v, want %v", got, want)
	}
}

func TestWorkspaceLaunchRunsActionAsSshctlItself(t *testing.T) {
	a := workspaceTree(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for action, name := range map[workspace.Launch]string{workspace.ActionBootstrap: "bootstrap", workspace.ActionProvision: "provision"} {
		got, err := workspaceLaunch(t, a, "web", action)
		if err != nil {
			t.Fatal(err)
		}
		if want := []string{self, name, "--", "web"}; !slices.Equal(got, want) {
			t.Errorf("Launch(web, %s) = %v, want %v", name, got, want)
		}
	}
	if _, err := workspaceLaunch(t, a, "gone", workspace.ActionBootstrap); !errors.Is(err, launch.ErrNotAConnection) {
		t.Errorf("Launch(gone, bootstrap) = %v, want it refused", err)
	}
}

func TestWorkspaceLaunchRunsTheConnectionsTunnelsInBatchMode(t *testing.T) {
	a := workspaceTree(t)
	got, err := workspaceLaunch(t, a, "web", workspace.LaunchTunnel)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"ssh", "-N", "-o", "ExitOnForwardFailure=yes", "-o", "ServerAliveInterval=30", "-o", "ServerAliveCountMax=3",
		"-o", "BatchMode=yes", "-i", "/k/id", "-L", "8083:localhost:8083", "web"}
	if !slices.Equal(got, want) {
		t.Errorf("Launch(web, tunnel) = %v, want %v", got, want)
	}
	if _, err := workspaceLaunch(t, a, "db", workspace.LaunchTunnel); !errors.Is(err, launch.ErrNoTunnels) {
		t.Errorf("Launch(db, tunnel) = %v, want it refused: db has no Tunnels", err)
	}
}
