package workspace

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/sshctl/sshctl/internal/catalog"
	"github.com/sshctl/sshctl/internal/config"
)

// networkHosts and networkConfig declare web (with the Tunnel panel) and
// db in Group prod, which needs a Network, and loose, which needs none, with
// no Network records.
var networkHosts = hostBlocks("web", "db", "loose")

func networkConfig() config.Config {
	return config.Config{
		Groups: []config.Group{{Name: "prod"}},
		Connections: map[string]config.Connection{
			"web": {Alias: "web", Group: "prod", Tunnels: []Tunnel{panelTunnel}},
			"db":  {Alias: "db", Group: "prod"},
		},
		Experimental: allFeatures,
	}
}

// prodNetwork returns the Network the Group prod has stored.
func prodNetwork(t *testing.T, c *testCatalog) string {
	t.Helper()
	return c.config(t).Groups[0].Network
}

// newNetworkModel is a recording Workspace over networkConfig whose prod
// Connections need the Network acme, which answers when up is true. probes
// counts the probes run.
func newNetworkModel(t *testing.T, up bool) (m *Model, r *catalogRecorder, probes *int) {
	t.Helper()
	m, r = newRecordingTestModel(t, newTestCatalog(t, networkHosts, networkConfig()))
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
	r.edit(t, func(cfg *config.Config) {
		cfg.Networks = []catalog.Network{{Name: "acme", Probe: "dc01.acme.local:389"}, {Name: "globex", Probe: "10.0.0.1:22"}}
	})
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
	if got := prodNetwork(t, r.testCatalog); got != "acme" {
		t.Errorf("stored prod Network = %q, want acme", got)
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
	r.edit(t, func(cfg *config.Config) {
		cfg.Networks = []catalog.Network{{Name: "acme", Probe: "dc01.acme.local:389"}}
		cfg.Experimental.Network = false
	})
	m.reload("", "")
	press(m, text("N")...)
	if m.mode.modal != nil || !strings.Contains(m.status, "sshctl experimental enable network") {
		t.Errorf("with the feature off: modal %T, status %q, want it refused", m.mode.modal, m.status)
	}
}

func TestEnterTwiceWhileProbingOpensOneTab(t *testing.T) {
	m, r, probes := newNetworkModel(t, true)
	m.st.SetCursor("web")
	first := press(m, keyEnter)
	press(m, keyEnter)
	if !strings.Contains(m.status, "still checking network acme") {
		t.Errorf("status = %q, want the second Enter to say the probe is still running", m.status)
	}
	awaitNetwork(t, m, first)
	if !slices.Equal(r.started(), []string{"web"}) || *probes != 1 {
		t.Errorf("started %v after %d probes, want one tab after one probe", r.started(), *probes)
	}
	if c := m.st.Get("web"); len(c.Sessions) != 1 {
		t.Errorf("web has %d tabs, want 1", len(c.Sessions))
	}
}

func TestTAgainWhileProbingCancelsTheTunnelStart(t *testing.T) {
	m, r, _ := newNetworkModel(t, true)
	start := m.toggleTunnel("web")
	if cmd := m.toggleTunnel("web"); !strings.Contains(m.status, "tunnel start cancelled") {
		t.Fatalf("status = %q (cmd %v), want the start cancelled", m.status, cmd != nil)
	}
	awaitNetwork(t, m, start)
	if len(r.calls) != 0 || m.tunnels.get("web") != nil {
		t.Errorf("started %v, tunnel %+v, want nothing once cancelled", r.started(), m.tunnels.get("web"))
	}
}

// TestALateAnswerOpensTheTabInItsOwnSpace: the user switched Space while
// the probe ran, so the tab opens in its own Space without taking focus
// or becoming the new Space's Active connection.
func TestALateAnswerOpensTheTabInItsOwnSpace(t *testing.T) {
	cfg := networkConfig()
	cfg.Spaces = []config.Space{{Name: "default", Number: 1, Default: true}, {Name: "vps", Number: 2}}
	cfg.Connections["vps"] = config.Connection{Alias: "vps", Space: "vps"}
	m, r := newRecordingTestModel(t, newTestCatalog(t, networkHosts+hostBlocks("vps"), cfg))
	m.opts.Network = func(alias string) (NetworkCheck, bool) {
		return NetworkCheck{Name: "acme", Probe: func() error { return nil }}, alias == "web"
	}
	m.st.SetCursor("web")
	cmd := press(m, keyEnter)
	press(m, text("2")...)
	awaitNetwork(t, m, cmd)
	if !slices.Equal(r.started(), []string{"web"}) {
		t.Fatalf("started %v, want web", r.started())
	}
	if m.st.Space() != "vps" || m.st.Active() != nil || m.focus != focusList {
		t.Errorf("Space %q, active %v, focus %v, want vps with nothing active and the list focused", m.st.Space(), m.st.Active(), m.focus)
	}
	if !strings.Contains(m.status, "web: tab opened in space default") {
		t.Errorf("status = %q, want it to say where the tab opened", m.status)
	}
	press(m, text("1")...)
	if c := m.st.Active(); c == nil || c.Alias != "web" {
		t.Errorf("back in Space 1, active = %v, want web", c)
	}
}

func TestAnOrphanedConnectionIsNotProbed(t *testing.T) {
	m, r := newRecordingTestModel(t, newTestCatalog(t, "", config.Config{
		// gone has a description, as metadata with none is not stored.
		Connections:  map[string]config.Connection{"gone": {Alias: "gone", Description: "orphaned"}},
		Experimental: allFeatures,
	}))
	probed := false
	m.opts.Network = func(string) (NetworkCheck, bool) {
		return NetworkCheck{Name: "acme", Probe: func() error { probed = true; return nil }}, true
	}
	m.st.SetCursor("gone")
	press(m, keyEnter)
	if probed || len(r.calls) != 0 || !strings.Contains(m.status, "missing from ssh_config") {
		t.Errorf("probed %v, started %v, status %q, want no probe and the Orphaned message", probed, r.started(), m.status)
	}
}

// TestNKeepsAMissingNetwork: a Network name with no record is offered as
// it is, and the prompt starts on it, so Enter changes nothing; it opens
// even when there is no Network to choose.
func TestNKeepsAMissingNetwork(t *testing.T) {
	m, r, _ := newNetworkModel(t, true)
	r.edit(t, func(cfg *config.Config) { cfg.Groups[0].Network = "oldvpn" })
	m.reload("", "")
	m.st.SetCursor("web")
	press(m, text("N")...)
	in, ok := m.mode.modal.(*networkInput)
	if !ok {
		t.Fatalf("modal = %T, want the Network prompt with no Networks but a missing one", m.mode.modal)
	}
	if status, _ := in.status(); !strings.Contains(status, "oldvpn (missing)") || in.choices[in.cursor] != "oldvpn" {
		t.Errorf("prompt %q on %q, want it on oldvpn (missing)", status, in.choices[in.cursor])
	}
	press(m, keyEnter)
	if got := prodNetwork(t, r.testCatalog); got != "oldvpn" || m.mode.modal != nil {
		t.Errorf("stored prod Network %q, modal %T, want oldvpn kept and the prompt closed", got, m.mode.modal)
	}
}

// TestADifferentRequestWhileProbingGetsItsOwnProbe: an Action asked for
// while a plain tab's probe runs is not lost.
func TestADifferentRequestWhileProbingGetsItsOwnProbe(t *testing.T) {
	m, r, probes := newNetworkModel(t, true)
	plain := m.open("web", Launch{})
	action := m.open("web", Launch{Action: ActionBootstrap})
	awaitNetwork(t, m, plain)
	awaitNetwork(t, m, action)
	if len(r.calls) != 2 || r.calls[1].launch.Action != ActionBootstrap || *probes != 2 {
		t.Errorf("calls %+v after %d probes, want a plain tab and a Bootstrap tab", r.calls, *probes)
	}
}

func TestClosingAnEndedTabWhileItsReconnectIsCheckedSaysNothing(t *testing.T) {
	m, r, _ := newNetworkModel(t, true)
	m.st.SetCursor("web")
	awaitNetwork(t, m, press(m, keyEnter))
	m.st.Active().CurrentSession().Ended = true
	cmd := m.reconnect()
	m.sessions.closeCurrent()
	awaitNetwork(t, m, cmd)
	if m.statusErr || len(r.calls) != 1 {
		t.Errorf("status %q (error %v), calls %v, want nothing after the tab was closed", m.status, m.statusErr, r.started())
	}
}

func TestNothingIsAskedWhileTheFeatureIsOff(t *testing.T) {
	m, r, _ := newNetworkModel(t, false)
	r.edit(t, func(cfg *config.Config) { cfg.Experimental.Network = false })
	m.reload("", "")
	asked := false
	m.opts.Network = func(string) (NetworkCheck, bool) { asked = true; return NetworkCheck{}, false }
	m.st.SetCursor("web")
	press(m, keyEnter)
	if asked || !slices.Equal(r.started(), []string{"web"}) {
		t.Errorf("asked %v, started %v, want web opened without asking", asked, r.started())
	}
}

func TestNSetsAGroupBackToInheritWithNoNetworks(t *testing.T) {
	m, r, _ := newNetworkModel(t, true)
	r.edit(t, func(cfg *config.Config) { cfg.Groups[0].Network = "none" })
	m.reload("", "")
	m.st.SetCursor("web")
	press(m, text("N")...)
	in, ok := m.mode.modal.(*networkInput)
	if !ok || !slices.Equal(in.choices, []string{"", "none"}) {
		t.Fatalf("modal %T, want the prompt with inherit and none", m.mode.modal)
	}
	press(m, tea.KeyPressMsg{Code: tea.KeyLeft}, keyEnter)
	if got := prodNetwork(t, r.testCatalog); got != "" {
		t.Errorf("stored prod Network = %q, want it back to inherit", got)
	}
}
