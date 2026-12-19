package workspace

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/sshctl/sshctl/internal/config"
)

func TestPOpensThePickerAndEnterSwitchesToAnySpace(t *testing.T) {
	cfg := spaceConfig()
	for i := 4; i <= 11; i++ {
		n := i // s10 and s11 have no number: all 9 are taken
		if n > config.MaxSpaces {
			n = 0
		}
		cfg.Spaces = append(cfg.Spaces, config.Space{Name: fmt.Sprintf("s%d", i), Number: n})
	}
	cfg.Connections["far"] = config.Connection{Alias: "far", Space: "s11"}
	c := newTestCatalog(t, spaceHosts+hostBlocks("far"), cfg)
	m := newStoreModel(t, c)

	press(m, text("P")...)
	if m.picker() == nil {
		t.Fatal("P in the list did not open the Space picker")
	}
	for range 10 {
		press(m, keyDown)
	}
	press(m, keyEnter)
	if m.picker() != nil {
		t.Error("Enter did not close the picker")
	}
	if got := m.st.Space(); got != "s11" {
		t.Fatalf("after Enter on the 11th Space, active Space = %q, want s11", got)
	}
	if got := aliases(m.st.Rows()); !reflect.DeepEqual(got, []string{"far"}) {
		t.Errorf("s11 lists %v, want [far]", got)
	}
	if got := activeSpace(t, c); got != "s11" {
		t.Errorf("saved active Space %q, want s11", got)
	}
}

// A cursor past the last row (the rows shrank under it) names no Space, so
// Enter neither switches nor reports a Space 0.
func TestEnterPastTheLastPickerRowDoesNothing(t *testing.T) {
	c := newSpaceCatalog(t)
	m := newStoreModel(t, c)
	press(m, text("P")...)
	p := m.picker()
	p.cursor = 99
	press(m, keyEnter)
	if m.mode.modal != p {
		t.Fatalf("Enter past the last row: modal %T, want the picker still open", m.mode.modal)
	}
	if status, _ := p.status(); strings.Contains(status, "Space 0") {
		t.Errorf("Enter past the last row said %q", status)
	}
	if got := activeSpace(t, c); got != "" {
		t.Errorf("Enter past the last row saved the active Space %q", got)
	}
}

func TestThePickerOpensOnTheActiveSpaceAndEscClosesIt(t *testing.T) {
	cfg := spaceConfig()
	cfg.ActiveSpace = "globex"
	c := newTestCatalog(t, spaceHosts, cfg)
	m := newStoreModel(t, c)
	press(m, text("P")...)
	if p := m.picker(); p == nil || p.cursor != 2 {
		t.Fatalf("picker = %+v, want its cursor on globex (index 2)", p)
	}
	press(m, keyEsc)
	if m.mode.modal != nil {
		t.Error("Esc did not close the picker")
	}
	if got := activeSpace(t, c); got != "globex" {
		t.Errorf("closing the picker saved the active Space %q", got)
	}
}

func TestThePickerAddsAndRenamesSpaces(t *testing.T) {
	cfg := spaceConfig()
	cfg.ActiveSpace = "acme"
	c := newTestCatalog(t, spaceHosts, cfg)
	m := newStoreModel(t, c)
	press(m, text("P")...)

	// On acme's row, which is in use, a takes the lowest free number.
	press(m, text("a")...)
	press(m, text("initech")...)
	press(m, keyEnter)
	p := m.picker()
	if p == nil || m.mode.modal != p {
		t.Fatalf("after adding, modal = %T, want the picker back", m.mode.modal)
	}
	if tab, _ := p.target(m); tab.Name != "initech" || tab.Number != 4 || p.cursor != 3 {
		t.Fatalf("cursor %d on %+v; want initech added as 4 with the cursor on it", p.cursor, tab)
	}
	if got := m.st.Space(); got != "acme" {
		t.Errorf("adding a Space switched to %q; only Enter switches", got)
	}

	// On the free row 7, a adds a Space with that number.
	p.cursor = 6
	press(m, text("a")...)
	press(m, text("hooli")...)
	press(m, keyEnter)
	if tab, _ := p.target(m); tab.Name != "hooli" || tab.Number != 7 || p.cursor != 6 {
		t.Fatalf("cursor %d on %+v; want hooli added as 7 under the cursor", p.cursor, tab)
	}

	// Rename the active Space acme: it stays active and keeps its list.
	p.cursor = 1
	press(m, text("e")...)
	press(m, keyClear)
	press(m, text("acme-corp")...)
	press(m, keyEnter)
	if got := m.st.Space(); got != "acme-corp" {
		t.Errorf("after renaming the active Space, active Space = %q, want acme-corp", got)
	}
	if got := aliases(m.st.Rows()); !reflect.DeepEqual(got, []string{"db"}) {
		t.Errorf("acme-corp lists %v, want [db]", got)
	}
	if got, want := storedSpaces(t, c), []string{"1 default", "2 acme-corp", "3 globex", "4 initech", "7 hooli"}; !reflect.DeepEqual(got, want) {
		t.Errorf("stored Spaces = %v, want %v", got, want)
	}
}

func TestThePickerOnlyAddsOnAFreeRow(t *testing.T) {
	c := newSpaceCatalog(t) // 1 default, 2 acme, 3 globex
	m := newStoreModel(t, c)
	press(m, text("P")...)
	p := m.picker()
	p.cursor = 4 // 5, free
	for _, k := range []string{"e", "d", "J", "K"} {
		press(m, text(k)...)
		if m.mode.modal != p {
			t.Fatalf("%s on a free row opened %T", k, m.mode.modal)
		}
	}
	press(m, keyEnter)
	if m.mode.modal != p || m.st.Space() != "" {
		t.Errorf("Enter on a free row: modal %T, active %q; want the picker open, nothing switched", m.mode.modal, m.st.Space())
	}
	if status, _ := p.status(); !strings.Contains(status, "no Space 5") {
		t.Errorf("Enter on a free row says %q, want no Space 5", status)
	}
	if got, want := storedSpaces(t, c), []string{"1 default", "2 acme", "3 globex"}; !reflect.DeepEqual(got, want) {
		t.Errorf("keys on a free row left Spaces %v, want %v", got, want)
	}
}

func TestARefusedSpaceNameKeepsThePromptOpenWithTheReason(t *testing.T) {
	c := newSpaceCatalog(t)
	m := newStoreModel(t, c)
	press(m, text("P")...)
	press(m, text("a")...)
	press(m, text("42")...)
	c.spaceErr = errors.New(`"42": a space name cannot be only digits`)
	press(m, keyEnter)
	in, ok := m.mode.modal.(*spaceInput)
	if !ok || !strings.Contains(in.err, "only digits") {
		t.Fatalf("modal = %#v, want the prompt open with the reason", m.mode.modal)
	}
	press(m, keyEsc)
	if m.mode.modal != m.picker() || m.picker() == nil {
		t.Errorf("Esc in the prompt: modal = %T, want the picker", m.mode.modal)
	}
}

func TestThePickerDeletesOnlyAnEmptySpaceOtherThanTheDefault(t *testing.T) {
	cfg := spaceConfig() // default (web, mine; Group prod), acme (db; Group data), globex (empty)
	cfg.ActiveSpace = "globex"
	c := newTestCatalog(t, spaceHosts, cfg)
	m := newStoreModel(t, c)
	press(m, text("P")...)
	p := m.picker()

	tests := []struct {
		cursor int
		want   string
	}{
		{0, "the default space cannot be deleted"},
		{1, `"acme" still has groups data and connections db`},
	}
	for _, tt := range tests {
		p.cursor = tt.cursor // the catalog refuses, naming what is left
		press(m, text("d")...)
		if status, _ := m.mode.modal.status(); m.mode.modal != p || !strings.Contains(status, tt.want) {
			t.Errorf("d on Space %d: modal %T, status %q; want the picker saying %q without asking", tt.cursor+1, m.mode.modal, status, tt.want)
		}
	}
	all := []string{"1 default", "2 acme", "3 globex"}
	if got := storedSpaces(t, c); !reflect.DeepEqual(got, all) {
		t.Fatalf("after the refusals, stored Spaces = %v, want %v", got, all)
	}

	p.cursor = 2
	press(m, text("d")...)
	if c := m.confirm(); c == nil || !strings.Contains(c.question, "Delete space globex?") {
		t.Fatalf("d on the empty globex: modal %#v, want it to ask", m.mode.modal)
	}
	press(m, text("n")...)
	if got := storedSpaces(t, c); m.mode.modal != p || !reflect.DeepEqual(got, all) {
		t.Fatalf("n: modal %T, stored Spaces %v; want the picker back and nothing deleted", m.mode.modal, got)
	}
	press(m, text("d")...)
	press(m, text("y")...)
	if got, want := storedSpaces(t, c), all[:2]; !reflect.DeepEqual(got, want) {
		t.Fatalf("stored Spaces = %v, want %v", got, want)
	}
	if got := len(m.st.SpaceTabs()); got != 2 || m.mode.modal != p || p.cursor != 2 {
		t.Errorf("after deleting: %d Spaces, modal %T, cursor %d; want 2, the picker, cursor still on row 3", got, m.mode.modal, p.cursor)
	}
	if tab, _ := p.target(m); !tab.Free() || tab.Number != 3 {
		t.Errorf("row 3 after deleting globex = %+v, want it free", tab)
	}
	if got := m.st.Space(); got != "" {
		t.Errorf("deleting the active Space left %q active, want the default Space", got)
	}
}

func TestShiftArrowsMoveASpaceToTheNextNumber(t *testing.T) {
	c := newSpaceCatalog(t) // 1 default, 2 acme, 3 globex
	m := newStoreModel(t, c)
	press(m, text("P")...)
	p := m.picker()
	p.cursor = 2
	press(m, keyShiftDown) // into the free 4
	if tab, _ := p.target(m); tab.Name != "globex" || tab.Number != 4 || p.cursor != 3 {
		t.Fatalf("cursor %d on %+v; want globex moved to 4 under the cursor", p.cursor, tab)
	}
	if tab := m.st.SpaceSlots()[2]; !tab.Free() {
		t.Errorf("3 after moving globex away = %+v, want it free", tab)
	}
	press(m, text("K")...) // back into the free 3
	press(m, keyShiftUp)   // into acme's 2: they swap
	if names := slotNames(m); !reflect.DeepEqual(names, []string{"default", "globex", "acme"}) || p.cursor != 1 {
		t.Errorf("Spaces 1-3 %v, cursor %d; want globex and acme swapped, the cursor following globex", names, p.cursor)
	}
	p.cursor = 0
	press(m, keyShiftUp) // 1: nothing above it
	p.cursor = 8
	press(m, text("J")...) // 9 is free: nothing to move
	if got, want := storedSpaces(t, c), []string{"1 default", "2 globex", "3 acme"}; !reflect.DeepEqual(got, want) {
		t.Errorf("stored Spaces = %v, want %v", got, want)
	}
}

// storedSpaces is the Spaces c has stored, as "number name".
func storedSpaces(t *testing.T, c *testCatalog) []string {
	t.Helper()
	var out []string
	for _, s := range c.config(t).Spaces {
		out = append(out, fmt.Sprintf("%d %s", s.Number, s.Name))
	}
	return out
}

// slotNames is the names of Spaces 1-3, "" for a free number.
func slotNames(m *Model) []string {
	var names []string
	for _, tab := range m.st.SpaceSlots()[:3] {
		names = append(names, tab.Name)
	}
	return names
}

func TestSpacePickerGolden(t *testing.T) {
	m := newSpaceModel(t, 80, 13)
	m.st.SetCursor("staging")
	press(m, keyEnter) // a live Session in the default Space
	press(m, keyPrefix, text("2")[0])
	press(m, text("P")...)
	press(m, keyDown)
	golden(t, "space-picker", m)
	// Every key hinted fits at 80 columns, C color before Esc close.
	hint := m.mode.modal.(hinter).hints()[0].String()
	if !strings.HasSuffix(hint, "C color · Esc close") {
		t.Errorf("picker hints = %q, want C color before Esc close at the end", hint)
	}
	if !strings.Contains(screen(m), hint) {
		t.Errorf("picker hints %q cut off at 80 columns:\n%s", hint, screen(m))
	}
}

func TestThePickerRenamesAndMovesTheDefaultSpace(t *testing.T) {
	c := newSpaceCatalog(t) // default (web, mine), acme, globex
	m := newStoreModel(t, c)
	press(m, text("P")...)
	press(m, text("e")...)
	press(m, keyClear)
	press(m, text("home")...)
	press(m, keyEnter)
	press(m, text("J")...)
	if got, want := storedSpaces(t, c), []string{"1 acme", "2 home", "3 globex"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("stored Spaces = %v, want %v", got, want)
	}
	tab := m.st.SpaceSlots()[1]
	if tab.Name != "home" || !tab.Active || m.picker().cursor != 1 {
		t.Errorf("Space 2 %+v, cursor %d; want home, still active, under the cursor", tab, m.picker().cursor)
	}
	if got := aliases(m.st.Rows()); !reflect.DeepEqual(got, []string{"web", "mine"}) {
		t.Errorf("home lists %v, want [web mine]", got)
	}
}
