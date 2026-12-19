package launch_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/sshctl/sshctl/internal/catalog/catalogtest"
	"github.com/sshctl/sshctl/internal/config"
	"github.com/sshctl/sshctl/internal/launch"
	"github.com/sshctl/sshctl/internal/network"
	"github.com/sshctl/sshctl/internal/tunnel"
)

// fakeProber answers for the addresses in up and records every address
// it was asked.
type fakeProber struct {
	up     []string
	mu     sync.Mutex
	probed []string
}

func (f *fakeProber) probe(_ context.Context, addr string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.probed = append(f.probed, addr)
	if slices.Contains(f.up, addr) {
		return nil
	}
	return errors.New("timeout")
}

func (f *fakeProber) addrs() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Sorted(slices.Values(f.probed))
}

// tree has web and api in the Space work, which selects its own identity
// and needs the Network office, db in the Group lab of the default Space,
// which needs globex, and gone, an Orphaned connection. web and api have a
// Tunnel each; db has none.
func tree(t *testing.T, networkOn bool, up ...string) (*launch.Launcher, *fakeProber) {
	t.Helper()
	tr := catalogtest.NewTree(t, "Host web\nHost api\nHost db\nHost plain\n", config.Config{
		Spaces:       []config.Space{{Name: "Default", Default: true}, {Name: "work", Network: "office"}},
		Groups:       []config.Group{{Name: "lab", Network: "globex"}},
		Connections:  map[string]config.Connection{"web": {Alias: "web", Space: "work", Tunnels: []tunnel.Tunnel{webTunnel}}, "api": {Alias: "api", Space: "work", Tunnels: []tunnel.Tunnel{apiTunnel}}, "db": {Alias: "db", Group: "lab"}, "gone": {Alias: "gone"}},
		Networks:     []network.Network{{Name: "office", Probe: "dc01:389"}, {Name: "globex", Probe: "10.9.0.1:22"}},
		Experimental: config.Experimental{Network: networkOn},
		State:        config.State{SelectedIdentity: "~/.ssh/global", SpaceIdentities: map[string]string{"work": "~/.ssh/work"}},
	})
	p := &fakeProber{up: up}
	return launch.New(tr.Catalog, p.probe), p
}

var (
	webTunnel = tunnel.Tunnel{LocalPort: 8080, RemoteHost: "localhost", RemotePort: 80}
	apiTunnel = tunnel.Tunnel{Name: "pg", LocalPort: 5432, RemoteHost: "db.internal", RemotePort: 5432}
)

func TestALoginTargetsTheConnectionWithItsSelectedIdentity(t *testing.T) {
	l, _ := tree(t, false)
	plan, err := l.Plan([]string{"web", "plain"}, launch.Login)
	if err != nil {
		t.Fatal(err)
	}
	got := plan.Wait(context.Background())
	if len(got) != 2 || got[0].Err != nil || got[1].Err != nil {
		t.Fatalf("Wait = %+v, want two targets", got)
	}
	if want := []string{"ssh", "-i", "~/.ssh/work", "web", "uptime"}; !slices.Equal(got[0].Target.LoginArgs("uptime"), want) {
		t.Errorf("web LoginArgs = %q, want %q", got[0].Target.LoginArgs("uptime"), want)
	}
	if got[1].Target.Alias != "plain" || got[1].Target.Identity != "~/.ssh/global" {
		t.Errorf("plain = %+v, want the global identity", got[1].Target)
	}
}

func TestEveryKindRefuses(t *testing.T) {
	orphaned := func(err error) bool { return errors.Is(err, launch.ErrOrphaned) }
	notAConnection := func(err error) bool { return errors.Is(err, launch.ErrNotAConnection) }
	noTunnels := func(err error) bool { return errors.Is(err, launch.ErrNoTunnels) }
	for _, tc := range []struct {
		name, alias string
		kinds       []launch.Kind
		up          []string
		check       func(error) bool
		msg         string
	}{
		{"an Orphaned connection", "gone", []launch.Kind{launch.Login, launch.Tunnels, launch.Action}, nil, orphaned, "gone is missing from ssh_config"},
		{"while its Space's Network is down", "web", []launch.Kind{launch.Login, launch.Tunnels, launch.Action}, []string{"10.9.0.1:22"}, isDown("web", "office"), "web needs network office: dc01:389 does not answer"},
		{"while its Group's Network is down", "db", []launch.Kind{launch.Login, launch.Action}, []string{"dc01:389"}, isDown("db", "globex"), "db needs network globex: 10.9.0.1:22 does not answer"},
		{"an alias that is not a Connection", "elsewhere", []launch.Kind{launch.Tunnels, launch.Action}, nil, notAConnection, "elsewhere is not a Connection"},
		{"a Connection with no Tunnels", "db", []launch.Kind{launch.Tunnels}, nil, noTunnels, "db has no tunnels"},
	} {
		for _, kind := range tc.kinds {
			t.Run(fmt.Sprintf("%s/%v", tc.name, kind), func(t *testing.T) {
				l, _ := tree(t, true, tc.up...)
				plan, err := l.Plan([]string{tc.alias}, kind)
				if err != nil {
					t.Fatal(err)
				}
				got := plan.Wait(context.Background())
				if len(got) != 1 || !tc.check(got[0].Err) || got[0].Err.Error() != tc.msg {
					t.Fatalf("Wait = %+v, want the refusal %q", got, tc.msg)
				}
			})
		}
	}
}

func TestATunnelsLaunchRefusesNoTunnelsBeforeProbing(t *testing.T) {
	l, p := tree(t, true)
	plan, err := l.Plan([]string{"db"}, launch.Tunnels)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Networks) != 0 {
		t.Errorf("Networks = %+v, want none for a refused target", plan.Networks)
	}
	plan.Wait(context.Background())
	if len(p.addrs()) != 0 {
		t.Errorf("probed %q", p.addrs())
	}
}

func TestAnOrphanedConnectionIsRefusedBeforeProbing(t *testing.T) {
	tr := catalogtest.NewTree(t, "", config.Config{
		Groups:       []config.Group{{Name: "lab", Network: "globex"}},
		Connections:  map[string]config.Connection{"gone": {Alias: "gone", Group: "lab"}},
		Networks:     []network.Network{{Name: "globex", Probe: "10.9.0.1:22"}},
		Experimental: config.Experimental{Network: true},
	})
	p := &fakeProber{}
	plan, err := launch.New(tr.Catalog, p.probe).Plan([]string{"gone"}, launch.Login)
	if err != nil {
		t.Fatal(err)
	}
	got := plan.Wait(context.Background())
	if len(plan.Networks) != 0 || len(p.addrs()) != 0 {
		t.Errorf("Networks %+v, probed %q, want none for an Orphaned connection", plan.Networks, p.addrs())
	}
	if len(got) != 1 || !errors.Is(got[0].Err, launch.ErrOrphaned) {
		t.Errorf("Wait = %+v, want gone refused as Orphaned", got)
	}
}

func TestATunnelsLaunchTargetsEveryTunnel(t *testing.T) {
	l, _ := tree(t, true, "dc01:389")
	plan, err := l.Plan([]string{"api"}, launch.Tunnels)
	if err != nil {
		t.Fatal(err)
	}
	got := plan.Wait(context.Background())
	if len(got) != 1 || got[0].Err != nil {
		t.Fatalf("Wait = %+v, want api", got)
	}
	want := []string{"ssh", "-N", "-o", "ExitOnForwardFailure=yes", "-o", "ServerAliveInterval=30", "-o", "ServerAliveCountMax=3", "-i", "~/.ssh/work", "-L", "5432:db.internal:5432", "api"}
	if args := got[0].Target.TunnelArgs(false); !slices.Equal(args, want) {
		t.Errorf("TunnelArgs(false) = %q, want %q", args, want)
	}
	batch := got[0].Target.TunnelArgs(true)
	if !slices.Contains(batch, "BatchMode=yes") {
		t.Errorf("TunnelArgs(true) = %q, want BatchMode", batch)
	}
}

func TestAnActionTargetsTheConnectionWithItsSelectedIdentity(t *testing.T) {
	l, _ := tree(t, true, "dc01:389")
	plan, err := l.Plan([]string{"web"}, launch.Action)
	if err != nil {
		t.Fatal(err)
	}
	got := plan.Wait(context.Background())
	if len(got) != 1 || got[0].Err != nil || got[0].Target.Alias != "web" || got[0].Target.Identity != "~/.ssh/work" || got[0].Target.Entry.Space != "work" {
		t.Errorf("Wait = %+v, want web in work with ~/.ssh/work", got)
	}
}

func TestAnActionTargetMayHaveNoSelectedIdentity(t *testing.T) {
	tr := catalogtest.NewTree(t, "Host web\n", config.Config{})
	plan, err := launch.New(tr.Catalog, (&fakeProber{}).probe).Plan([]string{"web"}, launch.Action)
	if err != nil {
		t.Fatal(err)
	}
	got := plan.Wait(context.Background())
	if len(got) != 1 || got[0].Err != nil || got[0].Target.Identity != "" {
		t.Errorf("Wait = %+v, want web with no identity", got)
	}
}

func TestABatchProbesASharedNetworkOnce(t *testing.T) {
	for _, kind := range []launch.Kind{launch.Login, launch.Tunnels, launch.Action} {
		t.Run(fmt.Sprint(kind), func(t *testing.T) {
			l, p := tree(t, true)
			plan, err := l.Plan([]string{"web", "api"}, kind)
			if err != nil {
				t.Fatal(err)
			}
			got := plan.Wait(context.Background())
			if want := []string{"dc01:389"}; !slices.Equal(p.addrs(), want) {
				t.Errorf("probed %q, want %q", p.addrs(), want)
			}
			if len(got) != 2 || !isDown("web", "office")(got[0].Err) || !isDown("api", "office")(got[1].Err) {
				t.Errorf("Wait = %+v, want web and api refused", got)
			}
		})
	}
}

func isDown(alias, name string) func(error) bool {
	return func(err error) bool {
		var down *network.DownError
		return errors.As(err, &down) && down.Alias == alias && down.Network.Name == name
	}
}

func TestALoginPassesThroughAnAliasThatIsNotAConnection(t *testing.T) {
	l, p := tree(t, true)
	plan, err := l.Plan([]string{"elsewhere"}, launch.Login)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Networks) != 0 {
		t.Errorf("Networks = %+v, want none", plan.Networks)
	}
	got := plan.Wait(context.Background())
	if want := []string{"ssh", "-i", "~/.ssh/global", "elsewhere"}; len(got) != 1 || got[0].Err != nil || !slices.Equal(got[0].Target.LoginArgs(), want) {
		t.Errorf("Wait = %+v, want %q", got, want)
	}
	if len(p.addrs()) != 0 {
		t.Errorf("probed %q", p.addrs())
	}
}

func TestAPlanProbesEachNetworkOnce(t *testing.T) {
	l, p := tree(t, true, "dc01:389")
	plan, err := l.Plan([]string{"web", "db", "web", "gone", "plain"}, launch.Login)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, n := range plan.Networks {
		names = append(names, n.Name)
	}
	if want := []string{"office", "globex"}; !slices.Equal(names, want) {
		t.Errorf("Networks = %q, want %q", names, want)
	}
	got := plan.Wait(context.Background())
	if want := []string{"10.9.0.1:22", "dc01:389"}; !slices.Equal(p.addrs(), want) {
		t.Errorf("probed %q, want %q", p.addrs(), want)
	}
	var errs []bool
	for _, r := range got {
		errs = append(errs, r.Err != nil)
	}
	if want := []bool{false, true, false, true, false}; !slices.Equal(errs, want) {
		t.Errorf("refused = %v, want %v (%+v)", errs, want, got)
	}
}

func TestAPlanHasNoNetworksWhileTheFeatureIsOff(t *testing.T) {
	l, p := tree(t, false)
	plan, err := l.Plan([]string{"web", "db"}, launch.Login)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Networks) != 0 {
		t.Errorf("Networks = %+v, want none", plan.Networks)
	}
	for _, r := range plan.Wait(context.Background()) {
		if r.Err != nil {
			t.Errorf("%s refused: %v", r.Target.Alias, r.Err)
		}
	}
	if len(p.addrs()) != 0 {
		t.Errorf("probed %q", p.addrs())
	}
}

// TestWaitBoundsEachProbeByTheNetworkTimeout: a Prober of its own, which
// may not bound itself as network.Probe does, is still given at most
// network.Timeout.
func TestWaitBoundsEachProbeByTheNetworkTimeout(t *testing.T) {
	tr := catalogtest.NewTree(t, "Host web\n", config.Config{
		Spaces:       []config.Space{{Name: "Default", Default: true, Network: "office"}},
		Networks:     []network.Network{{Name: "office", Probe: "dc01:389"}},
		Experimental: config.Experimental{Network: true},
	})
	var left time.Duration
	var bounded bool
	probe := func(ctx context.Context, _ string) error {
		var deadline time.Time
		deadline, bounded = ctx.Deadline()
		left = time.Until(deadline)
		return nil
	}
	plan, err := launch.New(tr.Catalog, probe).Plan([]string{"web"}, launch.Login)
	if err != nil {
		t.Fatal(err)
	}
	plan.Wait(context.Background())
	if !bounded || left > network.Timeout {
		t.Errorf("probe deadline set %v, %v left, want at most %v", bounded, left, network.Timeout)
	}
}
