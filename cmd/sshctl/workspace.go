package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/charmbracelet/x/term"
	"github.com/sshctl/sshctl/internal/catalog"
	"github.com/sshctl/sshctl/internal/launch"
	"github.com/sshctl/sshctl/internal/openssh"
	"github.com/sshctl/sshctl/internal/platform"
	"github.com/sshctl/sshctl/internal/workspace"
)

// interactive reports whether sshctl is attached to a terminal on both ends,
// which the Workspace needs. Otherwise sshctl without arguments prints help.
func interactive(in, out any) bool {
	fi, ok1 := in.(*os.File)
	fo, ok2 := out.(*os.File)
	return ok1 && ok2 && term.IsTerminal(fi.Fd()) && term.IsTerminal(fo.Fd())
}

func (a *app) runWorkspace() error {
	if _, err := exec.LookPath("ssh"); err != nil {
		return fmt.Errorf("the Workspace needs the OpenSSH client: %w", err)
	}
	return workspace.Run(a.workspaceOptions())
}

// workspaceOptions wires the Workspace to the config, the Connection
// catalog, the Launch module and, unless workspace.updateCheck is false, the Update check.
func (a *app) workspaceOptions() workspace.Options {
	opts := workspace.Options{
		Catalog:         catalog.New(a.cfgPath, a.legacy, a.ssh),
		Launch:          workspaceLauncher{a},
		PrefixKey:       a.cfg.Workspace.PrefixKey,
		ListWidth:       a.cfg.ListWidth,
		ScrollbackLines: a.cfg.Workspace.ScrollbackLines,
		Notice:          strings.Join(a.cfg.Notices, "; "),
		ReadClipboard:   platform.ReadClipboard,
		Resolve:         resolveEndpoint,
		CommandNames:    commandNames,
		Version:         buildVersion(),
	}
	if a.cfg.Workspace.ChecksForUpdates() {
		opts.Latest = func() (string, error) {
			rel, err := a.latestRelease()
			return rel.Tag, err
		}
	}
	return opts
}

// resolveTimeout bounds the "ssh -G" behind the Workspace pane's header.
const resolveTimeout = 5 * time.Second

// resolveEndpoint is the user, host and port ssh uses for alias, for the
// Workspace pane's header.
func resolveEndpoint(alias string) (openssh.Endpoint, error) {
	ctx, cancel := context.WithTimeout(context.Background(), resolveTimeout)
	defer cancel()
	// Not openssh.Run: the Workspace owns the terminal.
	return openssh.Resolve(ctx, openssh.RunQuiet, alias)
}

// workspaceLauncher adapts the Launch module to the Workspace's Launch
// seam. It plans each Launch from the config as it is then, so a change made
// with "sshctl key use" applies to the next tab. An Action runs this sshctl
// binary's own command for the alias ("sshctl bootstrap -- <alias>"), which
// plans its own Launch again; a tunnel runs the Connection's Tunnels with
// BatchMode, since it has no terminal to prompt in.
type workspaceLauncher struct{ a *app }

func (w workspaceLauncher) Plan(aliases []string, l workspace.Launch) (workspace.LaunchPlan, error) {
	kind := launch.Login
	switch {
	case l.Action != "":
		kind = launch.Action
	case l.Kind == workspace.LaunchTunnel:
		kind = launch.Tunnels
	}
	p, err := w.a.launcher().Plan(aliases, kind)
	if err != nil {
		return workspace.LaunchPlan{}, err
	}
	var names []string
	for _, n := range p.Networks {
		names = append(names, n.Name)
	}
	return workspace.LaunchPlan{Networks: names, Wait: func() []workspace.LaunchResult {
		rs := p.Wait(context.Background())
		out := make([]workspace.LaunchResult, len(rs))
		for i, r := range rs {
			out[i] = workspace.LaunchResult{Alias: r.Target.Alias, Err: r.Err}
			if r.Err == nil {
				out[i].Argv, out[i].Err = workspaceArgv(r.Target, l)
			}
		}
		return out
	}}, nil
}

// workspaceArgv is the command line that runs l for t.
func workspaceArgv(t launch.Target, l workspace.Launch) ([]string, error) {
	switch {
	case l.Action != "":
		self, err := os.Executable()
		if err != nil {
			return nil, err
		}
		return []string{self, string(l.Action), "--", t.Alias}, nil
	case l.Kind == workspace.LaunchTunnel:
		return t.TunnelArgs(true), nil
	}
	return t.LoginArgs(), nil
}
