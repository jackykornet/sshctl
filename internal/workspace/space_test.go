package workspace

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/sshctl/sshctl/internal/config"
)

// spaceHosts and spaceConfig declare the default Space 1 (web in Group
// prod, and mine) and Spaces 2 acme (db in Group data) and 3 globex
// (empty), showing the default Space.
var spaceHosts = hostBlocks("web", "mine", "db")

func spaceConfig() config.Config {
	return config.Config{
		Spaces: []config.Space{{Name: "default", Number: 1, Default: true}, {Name: "acme", Number: 2}, {Name: "globex", Number: 3}},
		Groups: []config.Group{{Name: "prod"}, {Name: "data", Space: "acme"}},
		Connections: map[string]config.Connection{
			"web":  {Alias: "web", Group: "prod"},
			"mine": {Alias: "mine", Description: "hand written"},
			"db":   {Alias: "db", Space: "acme", Group: "data"},
		},
		Experimental: allFeatures,
	}
}

// newSpaceCatalog is a testCatalog over spaceConfig.
func newSpaceCatalog(t *testing.T) *testCatalog {
	t.Helper()
	return newTestCatalog(t, spaceHosts, spaceConfig())
}

// activeSpace returns the active Space c has stored.
func activeSpace(t *testing.T, c *testCatalog) string {
	t.Helper()
	return c.config(t).ActiveSpace
}

func TestDigitsSwitchAndSaveTheActiveSpace(t *testing.T) {
	c := newSpaceCatalog(t)
	m := newStoreModel(t, c)
	press(m, text("2")...)
	if got := m.st.Space(); got != "acme" {
		t.Fatalf("after 2 in the list, active Space = %q, want acme", got)
	}
	if got := activeSpace(t, c); got != "acme" {
		t.Errorf("after 2, saved active Space %q, want acme", got)
	}
	if got := aliases(m.st.Rows()); !reflect.DeepEqual(got, []string{"db"}) {
		t.Errorf("acme lists %v, want [db]", got)
	}
	m.focus = focusPane
	press(m, keyPrefix, text("1")[0])
	if got := m.st.Space(); got != "" {
		t.Fatalf("after prefix 1 in the pane, active Space = %q, want the default", got)
	}
	if m.focus != focusList {
		t.Error("a Space with no Active connection should give the list focus")
	}
	press(m, text("9")...)
	if got := m.st.Space(); got != "" || !m.statusErr || !strings.Contains(m.status, "no Space 9") {
		t.Errorf("9 with 3 Spaces: Space %q, status %q; want it refused", got, m.status)
	}
	if got := activeSpace(t, c); got != "" {
		t.Errorf("saved active Space %q, want the default", got)
	}
}

func TestADigitSwitchesByTheSpacesOwnNumber(t *testing.T) {
	cfg := spaceConfig()
	cfg.Spaces[2].Number = 4 // 3 is free
	c := newTestCatalog(t, spaceHosts, cfg)
	m := newStoreModel(t, c)
	press(m, text("3")...)
	if got := m.st.Space(); got != "" || !m.statusErr || !strings.Contains(m.status, "no Space 3") {
		t.Errorf("3 on a free number: Space %q, status %q; want it refused", got, m.status)
	}
	m.focus = focusPane
	press(m, keyPrefix, text("4")[0])
	if got := m.st.Space(); got != "globex" {
		t.Errorf("prefix 4: active Space %q, want globex", got)
	}
	if got := activeSpace(t, c); got != "globex" {
		t.Errorf("saved active Space %q, want globex", got)
	}
}

func TestTheWorkspaceOpensOnTheSavedActiveSpace(t *testing.T) {
	cfg := spaceConfig()
	cfg.ActiveSpace = "acme"
	m := newStoreModel(t, newTestCatalog(t, spaceHosts, cfg))
	if got := aliases(m.st.Rows()); !reflect.DeepEqual(got, []string{"db"}) {
		t.Errorf("rows = %v, want acme's [db]", got)
	}
}

func TestNewConnectionsAndGroupsGoIntoTheActiveSpace(t *testing.T) {
	cfg := spaceConfig()
	cfg.ActiveSpace = "acme"
	c := newTestCatalog(t, spaceHosts, cfg)
	m := newStoreModel(t, c)

	m.st.SetCursor("db")
	press(m, text("a")...)
	fill(m, "api", "10.0.0.9")
	press(m, keyCtrlS)
	if api := c.config(t).Connections["api"]; api.Space != "acme" || api.Group != "data" {
		t.Fatalf("saved api %+v, want it in acme's data", api)
	}
	if got := aliases(m.st.Rows()); !reflect.DeepEqual(got, []string{"api", "db"}) {
		t.Errorf("acme lists %v, want the new api with db", got)
	}

	m.st.SetCursorGroup("data")
	press(m, text("a")...)
	press(m, text("ops")...)
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	m.st.SetCursorGroup("data")
	press(m, text("e")...)
	press(m, keyClear)
	press(m, text("stats")...)
	press(m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if got, want := c.config(t).Groups, []config.Group{{Name: "prod"}, {Name: "stats", Space: "acme"}, {Name: "ops", Space: "acme"}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("stored Groups = %+v, want ops added and data renamed to stats in acme", got)
	}
}

// newSpaceModel is newTestModel's Workspace with Spaces 2 acme (db in Group
// data) and 5 idle as well, w by h; 3, 4 and 6-9 are free.
func newSpaceModel(t *testing.T, w, h int) *Model {
	t.Helper()
	return newSpaceModelWide(t, w, h, 0)
}

// newSpaceModelWide is newSpaceModel with a list listWidth columns wide
// (0 for the default).
func newSpaceModelWide(t *testing.T, w, h, listWidth int) *Model {
	t.Helper()
	c := newTestCatalog(t, hostBlocks("staging", "prod-web", "db"), config.Config{
		Spaces: []config.Space{{Name: "default", Number: 1, Default: true}, {Name: "acme", Number: 2}, {Name: "idle", Number: 5}},
		Groups: []config.Group{{Name: "web"}, {Name: "data", Space: "acme"}},
		Connections: map[string]config.Connection{
			"staging":  {Alias: "staging", Group: "web"},
			"prod-web": {Alias: "prod-web", Description: "public site", Group: "web"},
			"db":       {Alias: "db", Space: "acme", Group: "data"},
		},
		Experimental: allFeatures,
		State:        config.State{SelectedIdentity: "/home/me/.ssh/id_ed25519"},
	})
	m, err := New(Options{ListWidth: listWidth, Catalog: c})
	if err != nil {
		t.Fatal(err)
	}
	m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	return m
}

func TestSpaceBarGolden(t *testing.T) {
	m := newSpaceModel(t, 80, 8)
	m.st.SetCursor("staging")
	press(m, keyEnter)                // a live Session in the default Space
	press(m, keyPrefix, text("2")[0]) // the pane has focus
	golden(t, "spaces", m)

	m.st.SetCursor("db")
	press(m, keyEnter)
	golden(t, "spaces-open", m)
}

// A list wide enough for [1] [2] … [9] spaces the numbers out.
func TestSpaceBarWideGolden(t *testing.T) {
	m := newSpaceModelWide(t, 100, 8, 40)
	golden(t, "spaces-wide", m)
}

func TestSpaceBarStylesActiveLiveAndIdleSpaces(t *testing.T) {
	m := newSpaceModel(t, 80, 8)
	m.st.SetCursor("staging")
	press(m, keyEnter)
	press(m, keyPrefix, text("2")[0])
	free := func(n int) string { return spaceFreeStyle.Render(fmt.Sprintf("[%d]", n)) }
	parts := []string{"[1]", accentStyle.Render("[2]"), free(3), free(4), dimStyle.Render("[5]"), free(6), free(7), free(8), free(9)}
	named := []string{"[1] default", accentStyle.Render("[2] acme"), dimStyle.Render("[5] idle")}
	if got, want := m.spaceBar(80), " "+strings.Join(named, "  "); got != want {
		t.Errorf("space bar = %q, want %q", got, want)
	}
	// Too narrow for the names and for gaps, every Space number shows,
	// closed up.
	if got, want := m.spaceBar(28), " "+strings.Join(parts, ""); got != want {
		t.Errorf("space bar in 28 columns = %q, want %q", got, want)
	}
}

func TestReloadOpensTheSavedSpaceWhenTheActiveOneIsGone(t *testing.T) {
	cfg := spaceConfig()
	cfg.ActiveSpace = "acme"
	c := newTestCatalog(t, spaceHosts, cfg)
	m := newStoreModel(t, c)
	c.edit(t, func(cfg *config.Config) {
		cfg.RenameSpace("acme", "acme-corp") // in another terminal
	})
	press(m, keyPrefix, text("R")[0])
	if got := m.st.Space(); got != "acme-corp" {
		t.Errorf("after the reload, active Space = %q, want acme-corp", got)
	}
}

func TestTheStatusBarShowsTheActiveSpacesKey(t *testing.T) {
	cfg := spaceConfig()
	cfg.SelectedIdentity = "/home/me/.ssh/id_global"
	cfg.SpaceIdentities = map[string]string{"acme": "/home/me/.ssh/id_acme"}
	m := newStoreModel(t, newTestCatalog(t, spaceHosts, cfg))
	if got := ansi.Strip(m.sessionStatus()); !strings.HasSuffix(got, "key: id_global") {
		t.Errorf("default Space status %q, want the global key", got)
	}
	press(m, text("2")...)
	if got := ansi.Strip(m.sessionStatus()); !strings.HasSuffix(got, "key: id_acme") {
		t.Errorf("acme status %q, want acme's key", got)
	}
}

func TestCollapsingAGroupInAnotherSpaceHidesItsConnections(t *testing.T) {
	c := newSpaceCatalog(t)
	m := newStoreModel(t, c)
	press(m, text("2")...)
	m.st.SetCursorGroup("data")
	press(m, keyEnter)
	list := strings.Join(plainList(m), "\n")
	if !strings.Contains(list, "▸ 1 data") || strings.Contains(list, "db") {
		t.Fatalf("acme list after collapsing data:\n%s", list)
	}
	if got, want := c.config(t).CollapsedGroups, []string{"acme/data"}; !reflect.DeepEqual(got, want) {
		t.Errorf("saved %v, want %v", got, want)
	}
}
