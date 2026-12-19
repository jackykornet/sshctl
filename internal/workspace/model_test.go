package workspace

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/sshctl/sshctl/internal/config"
)

var updateGolden = flag.Bool("update", false, "rewrite golden files")

func newTestModel(t *testing.T, w, h int) *Model {
	t.Helper()
	m, err := New(Options{Catalog: entriesCatalog(t, []Entry{
		{Alias: "staging", Group: "web"},
		{Alias: "prod-web", Description: "public site", Group: "web"},
		{Alias: "db-main", Description: "postgres"},
		{Alias: "old-box", Description: "retired", Orphaned: true},
	}, config.Config{
		Groups: []config.Group{{Name: "web"}},
		State:  config.State{SelectedIdentity: "/home/me/.ssh/id_ed25519"},
	}), Version: testVersion})
	if err != nil {
		t.Fatal(err)
	}
	m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	return m
}

// testVersion is the build version the golden layouts show.
const testVersion = "v1.2.3"

func press(m *Model, keys ...tea.KeyPressMsg) tea.Cmd {
	var cmd tea.Cmd
	for _, k := range keys {
		_, cmd = m.Update(k)
	}
	return cmd
}

func text(s string) []tea.KeyPressMsg {
	var out []tea.KeyPressMsg
	for _, r := range s {
		out = append(out, tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	return out
}

var (
	keyEnter  = tea.KeyPressMsg{Code: tea.KeyEnter}
	keyDown   = tea.KeyPressMsg{Code: tea.KeyDown}
	keyPrefix = tea.KeyPressMsg{Code: 'b', Mod: tea.ModCtrl}
)

func golden(t *testing.T, name string, m *Model) {
	t.Helper()
	compareGolden(t, name, ansi.Strip(m.render()), m.w)
}

// compareGolden checks got, a screen of w-column lines, against
// testdata/name.golden, or rewrites it with -update.
func compareGolden(t *testing.T, name, got string, w int) {
	t.Helper()
	for i, line := range strings.Split(got, "\n") {
		if lw := ansi.StringWidth(line); lw != w {
			t.Errorf("line %d is %d columns wide, want %d: %q", i, lw, w, line)
		}
	}
	path := filepath.Join("testdata", name+".golden")
	if *updateGolden {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run go test ./internal/workspace -update)", err)
	}
	if got != string(want) {
		t.Errorf("%s mismatch\n--- got ---\n%s\n--- want ---\n%s", name, got, want)
	}
}

func TestLayoutGolden(t *testing.T) {
	t.Run("initial", func(t *testing.T) {
		golden(t, "initial", newTestModel(t, 80, 10))
	})
	t.Run("open connection stays in its group", func(t *testing.T) {
		m := newTestModel(t, 80, 10)
		press(m, keyDown, keyEnter)       // prod-web, under the web header
		press(m, keyPrefix, text("n")[0]) // second tab
		golden(t, "open", m)
	})
	t.Run("filter", func(t *testing.T) {
		m := newTestModel(t, 80, 10)
		press(m, text("/web")...)
		golden(t, "filter", m)
	})
	t.Run("narrow terminal hides list", func(t *testing.T) {
		m := newTestModel(t, 50, 6)
		m.st.SetCursor("db-main")
		press(m, keyEnter)
		golden(t, "narrow", m)
	})
	t.Run("delete group asks", func(t *testing.T) {
		m := newTestModel(t, 80, 10)
		press(m, text("d")...) // the cursor starts on web's header
		golden(t, "group-delete", m)
	})
	t.Run("rename group prompt", func(t *testing.T) {
		m := newTestModel(t, 80, 10)
		press(m, text("e")...)
		press(m, text("-1")...)
		golden(t, "group-rename", m)
	})
	t.Run("help", func(t *testing.T) {
		m := newTestModel(t, 80, 24)
		press(m, keyPrefix, text("?")[0])
		golden(t, "help", m)
	})
	t.Run("status bar shows the version when wide", func(t *testing.T) {
		m := newTestModel(t, 140, 8)
		golden(t, "version-wide", m)
	})
	t.Run("status bar drops the version when narrow", func(t *testing.T) {
		m := newTestModel(t, 80, 8)
		golden(t, "version-narrow", m)
	})
	t.Run("help header shows the version", func(t *testing.T) {
		m := newTestModel(t, 60, 6)
		press(m, keyPrefix, text("?")[0])
		golden(t, "version-help", m)
	})
	t.Run("help scrolled", func(t *testing.T) {
		m := newTestModel(t, 80, 12)
		press(m, keyPrefix, text("?")[0])
		press(m, keyDown)
		golden(t, "help-scrolled", m)
	})
	t.Run("add form", func(t *testing.T) {
		m := newTestModel(t, 80, 16)
		m.st.SetCursor("staging") // on a header, a adds a Group
		press(m, text("a")...)
		golden(t, "add-form", m)
	})
	t.Run("move prompt", func(t *testing.T) {
		m := newTestModel(t, 80, 10)
		m.st.SetCursor("staging")
		press(m, keyPrefix, text("m")[0])
		golden(t, "move-prompt", m)
	})
}

func TestActivityMarkersGolden(t *testing.T) {
	m := newTestModel(t, 80, 8)
	press(m, keyDown, keyEnter) // prod-web 1
	press(m, keyPrefix, tea.KeyPressMsg{Code: tea.KeyTab})
	m.st.SetCursor("db-main")
	press(m, keyEnter) // db-main 1
	press(m, keyPrefix, text("n")[0], keyPrefix, text("n")[0])
	prod, db := m.st.Get("prod-web"), m.st.Get("db-main")
	m.st.MarkActivity(prod.Sessions[0])
	m.st.MarkActivity(db.Sessions[0])
	m.st.MarkActivity(db.Sessions[1])
	endSession(m, db.Sessions[1], 1)
	m.st.MarkActivity(db.Sessions[2]) // shown: never marked
	golden(t, "activity", m)

	press(m, keyPrefix, text("[")[0], keyPrefix, text("[")[0]) // through db-main 2 to db-main 1
	golden(t, "activity-cleared", m)
}

func TestTabBarScrollsToCurrentTab(t *testing.T) {
	m := newTestModel(t, 70, 6)
	m.st.SetCursor("db-main")
	press(m, keyEnter) // db-main 1
	for range 6 {
		press(m, keyPrefix, text("n")[0])
	}
	bar, spans := m.tabBar(m.w - m.paneOffset())
	bar = ansi.Strip(bar)
	if !strings.HasPrefix(bar, "‹") || !strings.Contains(bar, " 7 ssh │ + ") {
		t.Fatalf("tab bar should scroll to show tab 7: %q", bar)
	}
	if last := spans[len(spans)-2]; last.index != 6 { // the last span is the +
		t.Fatalf("last visible tab = %d, want 6", last.index)
	}
}

func TestQuitConfirmsWhenSessionsAreLive(t *testing.T) {
	m := newTestModel(t, 80, 10)
	if cmd := press(m, text("q")...); !isQuit(cmd) {
		t.Fatal("q with no sessions should quit immediately")
	}
	m.st.SetCursor("db-main")
	press(m, keyEnter)
	if cmd := press(m, keyPrefix, text("q")[0]); cmd != nil || m.confirm() == nil {
		t.Fatal("quit with a live session should ask first")
	}
	if cmd := press(m, text("n")...); cmd != nil || m.confirm() != nil {
		t.Fatal("answering n should cancel")
	}
	press(m, keyPrefix, text("q")[0])
	if cmd := press(m, text("y")...); !isQuit(cmd) {
		t.Fatal("answering y should quit")
	}
}

func TestCloseTabConfirmsOnlyWhenLive(t *testing.T) {
	m := newTestModel(t, 80, 10)
	m.st.SetCursor("db-main")
	press(m, keyEnter)
	press(m, keyPrefix, text("w")[0])
	if m.confirm() == nil {
		t.Fatal("closing a live tab should ask first")
	}
	press(m, text("y")...)
	if m.st.Active() != nil || m.focus != focusList {
		t.Fatal("closing the last tab should return focus to the list")
	}
	press(m, keyEnter)
	c := m.st.Active()
	endSession(m, c.CurrentSession(), 1)
	press(m, keyPrefix, text("w")[0])
	if m.confirm() != nil || m.st.Active() != nil {
		t.Fatal("closing an ended tab should not ask")
	}
}

func TestEnterOnOrphanedConnectionShowsError(t *testing.T) {
	m := newTestModel(t, 80, 10)
	m.opts.Launch = &launches{conns: m.opts.Catalog.(*testCatalog).conns(t)}
	m.st.SetCursor("old-box")
	press(m, keyEnter)
	if m.st.Active() != nil || !m.statusErr || !strings.Contains(m.status, "missing") {
		t.Fatalf("status = %q, active = %v", m.status, m.st.Active())
	}
}

func TestClickOpenConnectionActivatesIt(t *testing.T) {
	m := newTestModel(t, 80, 10)
	m.st.SetCursor("db-main")
	press(m, keyEnter)                                     // opens db-main (row 4), focus moves to the pane
	press(m, keyPrefix, tea.KeyPressMsg{Code: tea.KeyTab}) // focus back to the list
	m.st.SetCursor("prod-web")
	press(m, keyEnter) // opens prod-web (row 1), now active
	m.Update(tea.MouseClickMsg{X: 3, Y: 4, Button: tea.MouseLeft})
	if m.st.Active().Alias != "db-main" || m.focus != focusPane {
		t.Fatalf("active = %s focus = %v", m.st.Active().Alias, m.focus)
	}
}

func isQuit(cmd tea.Cmd) bool {
	if cmd == nil {
		return false
	}
	_, ok := cmd().(tea.QuitMsg)
	return ok
}

// The help header always shows the version; the status bar shows it only
// when it fits beside every hint, and drops it before any hint.
func TestVersionShown(t *testing.T) {
	statusLine := func(m *Model) string {
		lines := strings.Split(ansi.Strip(m.render()), "\n")
		return lines[len(lines)-1]
	}
	wide := newTestModel(t, 140, 8)
	if got := statusLine(wide); !strings.HasSuffix(strings.TrimRight(got, " "), "sshctl "+testVersion) {
		t.Errorf("wide status bar = %q, want the version at its right", got)
	}
	// Room for the key and the hints but not the version as well: the
	// version goes first.
	keyed := newTestModel(t, 120, 8)
	if got := statusLine(keyed); !strings.Contains(got, "key: id_ed25519") || strings.Contains(got, testVersion) {
		t.Errorf("status bar = %q, want the key and no version", got)
	}
	narrow := newTestModel(t, 80, 8)
	if got := statusLine(narrow); strings.Contains(got, testVersion) {
		t.Errorf("narrow status bar = %q, want no version", got)
	}
	help := newTestModel(t, 50, 8)
	press(help, keyPrefix, text("?")[0])
	if title := strings.Split(ansi.Strip(help.render()), "\n")[0]; !strings.Contains(title, "sshctl "+testVersion) {
		t.Errorf("help header = %q, want the version", title)
	}
}
