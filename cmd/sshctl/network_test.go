package main

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/sshctl/sshctl/internal/config"
	"github.com/sshctl/sshctl/internal/network"
	"github.com/sshctl/sshctl/internal/tunnel"
)

// networkTree is an app whose Space default needs the Network acme and
// whose Group lab needs globex, with web in no Group, db in lab, and a
// probe that answers only for the addresses in up. It records every ssh
// run and every address probed.
func networkTree(t *testing.T, up ...string) (a *app, out interface{ String() string }, ran *[][]string, probed func() []string) {
	t.Helper()
	cfg := config.New()
	cfg.Networks = []network.Network{{Name: "acme", Probe: "dc01.acme.local:389"}, {Name: "globex", Probe: "10.9.0.1:22"}}
	cfg.Spaces[0].Network = "acme"
	cfg.Groups = []config.Group{{Name: "lab", Network: "globex"}}
	cfg.Connections["db"] = config.Connection{Alias: "db", Group: "lab"}
	cfg.Connections["web"] = config.Connection{Alias: "web", Tunnels: []tunnel.Tunnel{{LocalPort: 8080, RemoteHost: "localhost", RemotePort: 8080}}}
	app, buf := cliTree(t, "Host web\nHost db\n", cfg, "")
	var mu sync.Mutex
	var addrs []string
	app.probe = func(_ context.Context, addr string) error {
		mu.Lock()
		defer mu.Unlock()
		addrs = append(addrs, addr)
		if slices.Contains(up, addr) {
			return nil
		}
		return errors.New("timeout")
	}
	var runs [][]string
	app.runSSH = func(_ context.Context, args []string, _ io.Writer) error {
		runs = append(runs, args)
		return nil
	}
	return app, buf, &runs, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Sorted(slices.Values(addrs))
	}
}

func TestConnectRefusesWhileItsNetworkIsDown(t *testing.T) {
	a, _, ran, probed := networkTree(t)
	err := a.execute([]string{"web"})
	if want := "web needs network acme: dc01.acme.local:389 does not answer"; err == nil || err.Error() != want {
		t.Fatalf("sshctl web = %v, want %q", err, want)
	}
	if len(*ran) != 0 {
		t.Errorf("ran ssh %v while the network is down", *ran)
	}
	if got := probed(); !slices.Equal(got, []string{"dc01.acme.local:389"}) {
		t.Errorf("probed %v, want acme's probe", got)
	}
}

func TestConnectRunsSSHOnceItsNetworkAnswers(t *testing.T) {
	a, _, ran, _ := networkTree(t, "10.9.0.1:22")
	if err := a.execute([]string{"db"}); err != nil {
		t.Fatalf("sshctl db = %v, want ssh to run: lab's globex answers", err)
	}
	if len(*ran) != 1 {
		t.Errorf("ran ssh %v, want once", *ran)
	}
}

// TestEveryWayToStartSSHChecksTheNetwork: tunnel, Bootstrap and Provision
// refuse before ssh runs, as connect does.
func TestEveryWayToStartSSHChecksTheNetwork(t *testing.T) {
	for _, args := range [][]string{
		{"tunnel", "web"},
		{"bootstrap", "web"},
		{"provision", "web"},
		{"-c", "web", "--", "uptime"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			a, _, ran, _ := networkTree(t)
			err := a.execute(args)
			var down *network.DownError
			if !errors.As(err, &down) || down.Alias != "web" || down.Network.Name != "acme" {
				t.Fatalf("%v = %v, want web's acme down", args, err)
			}
			if len(*ran) != 0 {
				t.Errorf("ran ssh %v while the network is down", *ran)
			}
		})
	}
}

func TestNoNetworkIsCheckedWhileTheFeatureIsOff(t *testing.T) {
	a, _, ran, probed := networkTree(t)
	if err := a.catalog().SetFeature(config.FeatureNetwork, false); err != nil {
		t.Fatal(err)
	}
	if err := a.execute([]string{"web"}); err != nil {
		t.Fatal(err)
	}
	if len(*ran) != 1 || len(probed()) != 0 {
		t.Errorf("ran %v and probed %v, want ssh run and nothing probed", *ran, probed())
	}
	if err := a.execute([]string{"network", "list"}); err == nil || !errors.Is(err, config.ErrFeatureOff) {
		t.Errorf("network list = %v, want the feature-off error", err)
	}
}

func TestGroupConnectOpensWhatIsReachable(t *testing.T) {
	a, out, _, probed := networkTree(t, "10.9.0.1:22")
	opened := recordTerminals(a)
	if err := a.execute([]string{"group", "connect", "lab"}); err != nil {
		t.Fatalf("group connect lab = %v, want db opened", err)
	}
	if !slices.Equal(*opened, []string{"db"}) {
		t.Errorf("opened %v, want db", *opened)
	}
	opened = recordTerminals(a)
	err := a.execute([]string{"group", "connect", "0"})
	if err == nil || !strings.Contains(err.Error(), "skipped 1 of 1") {
		t.Errorf("group connect 0 = %v, want web skipped", err)
	}
	if len(*opened) != 0 {
		t.Errorf("opened %v while acme is down", *opened)
	}
	if !strings.Contains(out.String(), "sshctl: skipped web needs network acme") {
		t.Errorf("output %q does not name the skipped Connection", out.String())
	}
	if got := probed(); !slices.Equal(got, []string{"10.9.0.1:22", "dc01.acme.local:389"}) {
		t.Errorf("probed %v, want each Network once", got)
	}
}

// TestReachableProbesEachNetworkOnce: aliases that need different Networks
// are split by whether theirs answers, and each Network is probed once.
func TestReachableProbesEachNetworkOnce(t *testing.T) {
	a, _, _, probed := networkTree(t, "10.9.0.1:22")
	snap, err := a.catalog().Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	ok, skipped := a.reachable(snap, []string{"web", "db", "web"})
	if !slices.Equal(ok, []string{"db"}) || len(skipped) != 2 {
		t.Errorf("reachable = %v, %v, want db and web skipped twice", ok, skipped)
	}
	if got := probed(); !slices.Equal(got, []string{"10.9.0.1:22", "dc01.acme.local:389"}) {
		t.Errorf("probed %v, want each Network once", got)
	}
}

func TestNetworkCommands(t *testing.T) {
	a, out := cliTree(t, "Host web\n", config.New(), "")
	a.probe = func(_ context.Context, addr string) error {
		if addr == "10.9.0.1:22" {
			return nil
		}
		return errors.New("timeout")
	}
	run := func(args ...string) error {
		out.Reset()
		return a.execute(args)
	}
	for _, args := range [][]string{
		{"network", "add", "acme", "dc01.acme.local:389"},
		{"network", "add", "globex", "10.9.0.2:22"},
		{"network", "edit", "globex", "10.9.0.1:22"},
		{"network", "rename", "acme", "acme-vpn"},
		{"space", "network", "default", "acme-vpn"},
		{"group", "add", "lab"},
		{"group", "network", "lab", "globex"},
	} {
		if err := run(args...); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
	}
	if err := run("network", "list"); err != nil {
		t.Fatal(err)
	}
	want := "acme-vpn             dc01.acme.local:389  used by space default\n" +
		"globex               10.9.0.1:22  used by group lab (space default)\n"
	if out.String() != want {
		t.Errorf("network list printed\n%s\nwant\n%s", out.String(), want)
	}
	err := run("network", "check")
	if !errors.Is(err, errNetworkDown) {
		t.Errorf("network check = %v, want errNetworkDown", err)
	}
	if want := "acme-vpn             down: dc01.acme.local:389 does not answer (timeout)\nglobex               up\n"; out.String() != want {
		t.Errorf("network check printed %q, want %q", out.String(), want)
	}
	if err := run("network", "check", "globex"); err != nil {
		t.Errorf("network check globex = %v, want nil", err)
	}
	if err := run("network", "remove", "globex"); err == nil || !strings.Contains(err.Error(), "group lab") {
		t.Errorf("network remove globex = %v, want it refused while lab needs it", err)
	}
	if err := run("group", "list"); err != nil || !strings.Contains(out.String(), "network globex") {
		t.Errorf("group list = %v, printed %q, want lab's network", err, out.String())
	}
	if err := run("space", "list"); err != nil || !strings.Contains(out.String(), "network acme-vpn") {
		t.Errorf("space list = %v, printed %q, want the default Space's network", err, out.String())
	}
	if err := run("space", "network", "default", "inherit"); err == nil {
		t.Error("space network inherit = nil, want it refused")
	}
	for _, args := range [][]string{
		{"group", "network", "lab", "inherit"},
		{"space", "network", "default", "none"},
		{"network", "remove", "globex"},
	} {
		if err := run(args...); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
	}
	cfg := loadCLI(t, a)
	if len(cfg.Networks) != 1 || cfg.Groups[0].Network != "" || cfg.Spaces[0].Network != "" {
		t.Errorf("config = networks %v, group %q, space %q", cfg.Networks, cfg.Groups[0].Network, cfg.Spaces[0].Network)
	}
}

// TestTheWorkspaceChecksTheSameNetwork: the Workspace's check probes the
// Network the CLI would, and reports none for a Connection that needs none.
func TestTheWorkspaceChecksTheSameNetwork(t *testing.T) {
	a, _, _, probed := networkTree(t, "10.9.0.1:22")
	check, ok := a.workspaceOptions().Network("web")
	if !ok || check.Name != "acme" {
		t.Fatalf("Network(web) = %+v, %v, want acme", check, ok)
	}
	if err := check.Probe(); err == nil || err.Error() != "web needs network acme: dc01.acme.local:389 does not answer" {
		t.Errorf("Probe = %v, want acme down", err)
	}
	if check, ok := a.workspaceOptions().Network("db"); !ok || check.Probe() != nil {
		t.Errorf("Network(db) = %+v, %v, want globex, up", check, ok)
	}
	if got := probed(); !slices.Equal(got, []string{"10.9.0.1:22", "dc01.acme.local:389"}) {
		t.Errorf("probed %v", got)
	}
	if err := a.catalog().SetFeature(config.FeatureNetwork, false); err != nil {
		t.Fatal(err)
	}
	if _, ok := a.workspaceOptions().Network("web"); ok {
		t.Error("Network(web) with the feature off reports a check")
	}
}

// TestConnectAnywayToANonConnectionChecksNoNetwork: sshctl -c reaches a
// host that is no Connection, which is in no Space and so needs no
// Network, even when the default Space needs one that is down.
func TestConnectAnywayToANonConnectionChecksNoNetwork(t *testing.T) {
	a, _, ran, probed := networkTree(t)
	if err := a.execute([]string{"-c", "github.com"}); err != nil {
		t.Fatalf("sshctl -c github.com = %v, want ssh run", err)
	}
	if len(*ran) != 1 || len(probed()) != 0 {
		t.Errorf("ran %v and probed %v, want ssh run and nothing probed", *ran, probed())
	}
}

func TestNetworkCheckWithNoNetworksSaysSo(t *testing.T) {
	a, out := cliTree(t, "", config.New(), "")
	if err := a.execute([]string{"network", "check"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "No networks; add one with: sshctl network add") {
		t.Errorf("network check printed %q, want the hint", out.String())
	}
}
