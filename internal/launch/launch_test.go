package launch_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"

	"github.com/sshctl/sshctl/internal/catalog/catalogtest"
	"github.com/sshctl/sshctl/internal/config"
	"github.com/sshctl/sshctl/internal/launch"
	"github.com/sshctl/sshctl/internal/network"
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

// tree has web in the Space work, which selects its own identity and needs
// the Network office, db in the Group lab of the default Space, which needs
// globex, and gone, an Orphaned connection.
func tree(t *testing.T, networkOn bool, up ...string) (*launch.Launcher, *fakeProber) {
	t.Helper()
	tr := catalogtest.NewTree(t, "Host web\nHost db\nHost plain\n", config.Config{
		Spaces:       []config.Space{{Name: "Default", Default: true}, {Name: "work", Network: "office"}},
		Groups:       []config.Group{{Name: "lab", Network: "globex"}},
		Connections:  map[string]config.Connection{"web": {Alias: "web", Space: "work"}, "db": {Alias: "db", Group: "lab"}, "gone": {Alias: "gone"}},
		Networks:     []network.Network{{Name: "office", Probe: "dc01:389"}, {Name: "globex", Probe: "10.9.0.1:22"}},
		Experimental: config.Experimental{Network: networkOn},
		State:        config.State{SelectedIdentity: "~/.ssh/global", SpaceIdentities: map[string]string{"work": "~/.ssh/work"}},
	})
	p := &fakeProber{up: up}
	return launch.New(tr.Catalog, p.probe), p
}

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

func TestALoginRefuses(t *testing.T) {
	for _, tc := range []struct {
		name, alias string
		up          []string
		check       func(error) bool
		msg         string
	}{
		{"an Orphaned connection", "gone", nil, func(err error) bool { return errors.Is(err, launch.ErrOrphaned) }, "gone is missing from ssh_config"},
		{"while its Space's Network is down", "web", []string{"10.9.0.1:22"}, isDown("web", "office"), "web needs network office: dc01:389 does not answer"},
		{"while its Group's Network is down", "db", []string{"dc01:389"}, isDown("db", "globex"), "db needs network globex: 10.9.0.1:22 does not answer"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l, _ := tree(t, true, tc.up...)
			plan, err := l.Plan([]string{tc.alias}, launch.Login)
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
