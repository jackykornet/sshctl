package workspace

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/sshctl/sshctl/internal/catalog"
)

// networkEntries are web and db in Group prod, which needs a Network, and
// loose, which needs none.
func networkEntries() []Entry {
	return []Entry{
		{Alias: "web", Group: "prod", Tunnels: []Tunnel{panelTunnel}},
		{Alias: "db", Group: "prod"},
		{Alias: "loose"},
	}
}

// newNetworkModel is a recording Workspace over networkEntries whose prod
// Connections need the Network acme, which answers when up is true. probes
// counts the probes run.
func newNetworkModel(t *testing.T, up bool) (m *Model, r *recorder, probes *int) {
	t.Helper()
	m, r = newRecordingCatalogModel(t, &fakeCatalog{entries: networkEntries(), groups: []string{"prod"}})
	n := 0
	m.opts.Network = func(alias string) (NetworkCheck, bool) {
		if alias == "loose" {
			return NetworkCheck{}, false
		}
		return NetworkCheck{Name: "acme", Probe: func() error {
			n++
			if up {
				return nil
			}
			return errors.New(alias + " needs network acme: dc01.acme.local:389 does not answer")
		}}, true
	}
	return m, r, &n
}

// awaitNetwork runs cmd, and every command it batches, until one answers
// with a Network's probe, and hands that answer to m. Other commands, such
// as a status timeout, are left running.
func awaitNetwork(t *testing.T, m *Model, cmd tea.Cmd) {
	t.Helper()
	ch := make(chan tea.Msg, 16)
	var run func(tea.Cmd)
	run = func(c tea.Cmd) {
		if c == nil {
			return
		}
		go func() {
			msg := c()
			if batch, ok := msg.(tea.BatchMsg); ok {
				for _, c := range batch {
					run(c)
				}
				return
			}
			ch <- msg
		}()
	}
	run(cmd)
	timeout := time.After(5 * time.Second)
	for {
		select {
		case msg := <-ch:
			if answer, ok := msg.(networkCheckedMsg); ok {
				m.Update(answer)
				return
			}
		case <-timeout:
			t.Fatal("no network check answered")
		}
	}
}

func TestOpeningWaitsForTheNetwork(t *testing.T) {
	m, r, probes := newNetworkModel(t, true)
	m.st.SetCursor("web")
	cmd := press(m, keyEnter)
	if len(r.calls) != 0 {
		t.Fatalf("started %v before the network answered", r.started())
	}
	if !strings.Contains(m.status, "web: checking network acme") {
		t.Errorf("status = %q, want it to say what is checked", m.status)
	}
	awaitNetwork(t, m, cmd)
	if !slices.Equal(r.started(), []string{"web"}) || m.st.Active() == nil {
		t.Errorf("started %v, want web open once acme answered", r.started())
	}
	if m.status != "" || *probes != 1 {
		t.Errorf("status = %q after %d probes, want it cleared after one", m.status, *probes)
	}
}

func TestADownNetworkOpensNoTab(t *testing.T) {
	m, r, _ := newNetworkModel(t, false)
	m.st.SetCursor("web")
	awaitNetwork(t, m, press(m, keyEnter))
	if len(r.calls) != 0 || m.st.Active() != nil {
		t.Errorf("started %v, want no tab while acme is down", r.started())
	}
	if want := "web needs network acme: dc01.acme.local:389 does not answer"; m.status != want || !m.statusErr {
		t.Errorf("status = %q, want the error %q", m.status, want)
	}
}

func TestAConnectionThatNeedsNoNetworkOpensAtOnce(t *testing.T) {
	m, r, probes := newNetworkModel(t, false)
	m.st.SetCursor("loose")
	press(m, keyEnter)
	if !slices.Equal(r.started(), []string{"loose"}) || *probes != 0 {
		t.Errorf("started %v after %d probes, want loose at once", r.started(), *probes)
	}
}

func TestOpeningAGroupProbesOnceAndOpensNothingWhileDown(t *testing.T) {
	for _, up := range []bool{true, false} {
		m, r, probes := newNetworkModel(t, up)
		m.st.SetCursor("web")
		awaitNetwork(t, m, press(m, keyPrefix, tea.KeyPressMsg{Code: 'g', Text: "g"}))
		want := []string{"db", "web"}
		if !up {
			want = nil
		}
		if !slices.Equal(r.started(), want) || *probes != 1 {
			t.Errorf("up=%v: started %v after %d probes, want %v after one", up, r.started(), *probes, want)
		}
	}
}

func TestATunnelWhoseNetworkIsDownFailsWithItsError(t *testing.T) {
	m, r, _ := newNetworkModel(t, false)
	awaitNetwork(t, m, m.startTunnel("web"))
	run := m.tunnels.get("web")
	if run == nil || !run.failed() || !strings.Contains(run.err, "web needs network acme") {
		t.Fatalf("tunnel = %+v, want it failed with the network's error", run)
	}
	if len(r.calls) != 0 || m.tunnels.count() != 0 {
		t.Errorf("started %v, want no tunnel process", r.started())
	}
	if !strings.Contains(screen(m), "✕") {
		t.Errorf("the Tunnels section does not show the failure:\n%s", screen(m))
	}
}

func TestNSetsTheGroupsNetwork(t *testing.T) {
	m, r, _ := newNetworkModel(t, true)
	r.networks = []catalog.Network{{Name: "acme", Probe: "dc01.acme.local:389"}, {Name: "globex", Probe: "10.0.0.1:22"}}
	m.reload("", "")
	m.st.SetCursor("web")
	press(m, text("N")...)
	status, _ := m.mode.modal.(*networkInput).status()
	for _, want := range []string{"group prod network:", "inherit", "none", "acme", "globex"} {
		if !strings.Contains(status, want) {
			t.Errorf("prompt %q lacks %q", status, want)
		}
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyRight}, tea.KeyPressMsg{Code: tea.KeyRight}, keyEnter)
	if want := []string{"group prod acme"}; !slices.Equal(r.networkOps, want) {
		t.Errorf("network ops = %v, want %v", r.networkOps, want)
	}
	if m.st.OwnNetwork("", "prod") != "acme" {
		t.Errorf("after reload prod chooses %q, want acme", m.st.OwnNetwork("", "prod"))
	}
	m.st.SetCursor("loose")
	press(m, text("N")...)
	if status, _ := m.mode.modal.(*networkInput).status(); !strings.HasPrefix(status, "space default network:") || strings.Contains(status, "inherit") {
		t.Errorf("prompt for an ungrouped Connection = %q, want its Space's, with no inherit", status)
	}
}

func TestNRefusesWhileTheFeatureIsOffOrThereIsNoNetwork(t *testing.T) {
	m, r, _ := newNetworkModel(t, true)
	m.st.SetCursor("web")
	press(m, text("N")...)
	if m.mode.modal != nil || !strings.Contains(m.status, "sshctl network add") {
		t.Errorf("with no Networks: modal %T, status %q, want how to add one", m.mode.modal, m.status)
	}
	r.networks = []catalog.Network{{Name: "acme", Probe: "dc01.acme.local:389"}}
	r.off = []string{catalog.FeatureNetwork}
	m.reload("", "")
	press(m, text("N")...)
	if m.mode.modal != nil || !strings.Contains(m.status, "sshctl experimental enable network") {
		t.Errorf("with the feature off: modal %T, status %q, want it refused", m.mode.modal, m.status)
	}
}
