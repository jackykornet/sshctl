package workspace

import (
	"errors"
	"reflect"
	"testing"

	"github.com/sshctl/sshctl/internal/catalog"
)

func aliases[T Row | *Connection](rows []T) []string {
	out := []string{}
	for _, r := range rows {
		switch r := any(r).(type) {
		case *Connection:
			out = append(out, r.Alias)
		case Row:
			if !r.Header() {
				out = append(out, r.Conn.Alias)
			}
		}
	}
	return out
}

// rowNames lists rows with each group header as "[group]" ("[]" for ungrouped).
func rowNames(rows []Row) []string {
	out := []string{}
	for _, r := range rows {
		if r.Header() {
			out = append(out, "["+r.Group+"]")
		} else {
			out = append(out, r.Conn.Alias)
		}
	}
	return out
}

// apply applies the State's Snapshot as change leaves it, as a reload does.
func apply(s *State, change func(*Snapshot)) {
	snap := s.Snapshot()
	change(&snap)
	s.Apply(snap)
}

func sample() *State {
	return NewState(Snapshot{Entries: []Entry{
		{Alias: "staging", Group: "web"},
		{Alias: "prod-web", Description: "public site", Group: "web"},
		{Alias: "db-main", Description: "postgres"},
		{Alias: "old-box", Description: "retired", Orphaned: true},
	}})
}

func TestGroupToOpenListsClosedLoadedMembersInListOrder(t *testing.T) {
	s := NewState(Snapshot{Entries: []Entry{
		{Alias: "web-2", Group: "web"},
		{Alias: "web-1", Group: "web"},
		{Alias: "web-open", Group: "web"},
		{Alias: "web-gone", Group: "web", Orphaned: true},
		{Alias: "db", Group: "data"},
		{Alias: "loose"},
	}})
	mustOpen(t, s, "web-open")
	mustOpen(t, s, "db")
	s.SetFilter("loose") // the filter must not hide group members
	tests := []struct {
		group string
		want  []string
	}{
		{"web", []string{"web-1", "web-2"}},
		{"data", []string{}},
		{"", []string{}},
	}
	for _, tt := range tests {
		if got := aliases(s.GroupToOpen(tt.group)); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("GroupToOpen(%q) = %v, want %v", tt.group, got, tt.want)
		}
	}
}

func TestRowsListGroupsThenUngroupedAndNeverReorderOnOpen(t *testing.T) {
	s := NewState(Snapshot{Entries: []Entry{
		{Alias: "zed", Group: "batch"},
		{Alias: "staging", Group: "web"},
		{Alias: "prod-web", Group: "web"},
		{Alias: "db-main"},
		{Alias: "old-box", Orphaned: true},
	}})
	want := []string{"[batch]", "zed", "[web]", "prod-web", "staging", "[]", "db-main", "old-box"}
	if got := rowNames(s.Rows()); !reflect.DeepEqual(got, want) {
		t.Fatalf("rows = %v, want %v", got, want)
	}
	mustOpen(t, s, "staging")
	mustOpen(t, s, "db-main")
	if got := rowNames(s.Rows()); !reflect.DeepEqual(got, want) {
		t.Fatalf("opening reordered rows: %v, want %v", got, want)
	}
}

func TestRowsWithoutGroupsHaveNoHeaders(t *testing.T) {
	s := NewState(Snapshot{Entries: []Entry{{Alias: "b"}, {Alias: "a"}}})
	s.ShowUngrouped(true) // there is no group to drag out of
	if got, want := rowNames(s.Rows()), []string{"a", "b"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("rows = %v, want %v", got, want)
	}
}

func TestCollapsedGroupHidesMembersAndKeepsCursorOnHeader(t *testing.T) {
	s := sample()
	s.SetCursor("staging")
	s.SetCollapsed("web", true)
	if got, want := rowNames(s.Rows()), []string{"[web]", "[]", "db-main", "old-box"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("rows = %v, want %v", got, want)
	}
	if r, ok := s.CursorRow(); !ok || !r.Header() || r.Group != "web" {
		t.Fatalf("cursor = %+v, want the web header", r)
	}
	if s.Cursor() != nil {
		t.Fatal("Cursor() must be nil on a header")
	}
	mustOpen(t, s, "prod-web") // opening a hidden member keeps the group collapsed
	if got := rowNames(s.Rows())[0:2]; !reflect.DeepEqual(got, []string{"[web]", "[]"}) {
		t.Fatalf("rows = %v", got)
	}
	if r, _ := s.CursorRow(); !r.Header() || s.Active().Alias != "prod-web" {
		t.Fatalf("cursor = %+v active = %s", r, s.Active().Alias)
	}
	s.SetCollapsed("web", false)
	if got := s.CollapsedGroups(); len(got) != 0 {
		t.Fatalf("collapsed = %v", got)
	}
}

func TestFilterShowsCollapsedMatchesAndDropsEmptyGroups(t *testing.T) {
	s := sample()
	s.SetCollapsed("web", true)
	s.SetFilter("public")
	if got, want := rowNames(s.Rows()), []string{"[web]", "prod-web"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("rows = %v, want %v", got, want)
	}
}

func TestSetGroupMovesConnectionBetweenGroups(t *testing.T) {
	s := sample()
	s.SetGroup("db-main", "web")
	s.SetGroup("staging", "")
	want := []string{"[web]", "db-main", "prod-web", "[]", "old-box", "staging"}
	if got := rowNames(s.Rows()); !reflect.DeepEqual(got, want) {
		t.Fatalf("rows = %v, want %v", got, want)
	}
	s.SetGroup("old-box", "web")
	s.SetGroup("staging", "web")
	if got := rowNames(s.Rows()); !reflect.DeepEqual(got, []string{"[web]", "db-main", "old-box", "prod-web", "staging"}) {
		t.Fatalf("empty ungrouped section should not be listed: %v", got)
	}
	s.ShowUngrouped(true)
	if got := rowNames(s.Rows()); got[len(got)-1] != "[]" {
		t.Fatalf("ShowUngrouped should list an empty ungrouped header: %v", got)
	}
}

func TestCycleActiveReachesConnectionsInCollapsedGroups(t *testing.T) {
	s := sample()
	mustOpen(t, s, "staging")
	mustOpen(t, s, "db-main")
	s.SetCollapsed("web", true)
	s.CycleActive(-1)
	if s.Active().Alias != "staging" {
		t.Fatalf("active = %s, want staging", s.Active().Alias)
	}
}

func TestOpenSessionNumbersTabsAndActivates(t *testing.T) {
	s := sample()
	a := mustOpen(t, s, "prod-web")
	b := mustOpen(t, s, "prod-web")
	if a.N != 1 || b.N != 2 {
		t.Fatalf("tab numbers = %d, %d", a.N, b.N)
	}
	if s.Active().Alias != "prod-web" || s.Active().CurrentSession() != b {
		t.Fatal("new tab should be current on the active connection")
	}
	s.SelectTab(-1)
	s.CloseCurrent() // closes tab 1
	c := mustOpen(t, s, "prod-web")
	if c.N != 3 {
		t.Fatalf("tab numbers must not be reused, got %d", c.N)
	}
}

func TestClosingLastTabStopsBeingOpen(t *testing.T) {
	s := sample()
	mustOpen(t, s, "db-main")
	mustOpen(t, s, "staging")
	s.Activate("db-main")
	s.CloseCurrent()
	if s.Get("db-main").Open() || s.Active() != nil {
		t.Fatal("db-main should be closed with no active connection")
	}
}

func TestEndedSessionKeepsConnectionOpen(t *testing.T) {
	s := sample()
	sess := mustOpen(t, s, "db-main")
	sess.Ended, sess.ExitCode = true, 255 // as the Session lifecycle does when its process exits
	c := s.Get("db-main")
	if !c.Open() || !c.AllEnded() || c.LiveSessions() != 0 || sess.ExitCode != 255 {
		t.Fatalf("unexpected state: open=%v allEnded=%v exit=%d", c.Open(), c.AllEnded(), sess.ExitCode)
	}
	mustOpen(t, s, "db-main")
	if c.AllEnded() || s.LiveSessions() != 1 {
		t.Fatal("a new live tab means not all ended")
	}
}

func TestFilterKeepsOpenConnectionsVisible(t *testing.T) {
	s := sample()
	mustOpen(t, s, "db-main")
	tests := []struct {
		filter string
		want   []string
	}{
		{"web", []string{"prod-web", "staging", "db-main"}}, // group match
		{"PUBLIC", []string{"prod-web", "db-main"}},         // description, case-insensitive
		{"zzz", []string{"db-main"}},
		{"", []string{"prod-web", "staging", "db-main", "old-box"}},
	}
	for _, tt := range tests {
		s.SetFilter(tt.filter)
		if got := aliases(s.Rows()); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("filter %q: rows = %v, want %v", tt.filter, got, tt.want)
		}
	}
}

func TestReloadKeepsOpenSessionsAndOrphansVanishedHosts(t *testing.T) {
	s := sample()
	mustOpen(t, s, "staging")
	apply(s, func(snap *Snapshot) { snap.Entries = []Entry{{Alias: "prod-web"}, {Alias: "new-host"}} })
	st := s.Get("staging")
	if st == nil || !st.Orphaned || len(st.Sessions) != 1 {
		t.Fatalf("staging should stay open and become orphaned: %#v", st)
	}
	if s.Get("db-main") != nil {
		t.Fatal("closed connection missing from reload should disappear")
	}
	s.CloseCurrent()
	if s.Get("staging") != nil {
		t.Fatal("orphan without metadata should disappear once closed")
	}
	if got := aliases(s.Rows()); !reflect.DeepEqual(got, []string{"new-host", "prod-web"}) {
		t.Fatalf("rows = %v", got)
	}
}

func TestCursorAndCycleActive(t *testing.T) {
	s := sample()
	if r, _ := s.CursorRow(); !r.Header() || r.Group != "web" {
		t.Fatalf("cursor starts on the first row, the web header, got %+v", r)
	}
	s.MoveCursor(10)
	if s.Cursor().Alias != "old-box" {
		t.Fatalf("cursor clamps to last row, got %s", s.Cursor().Alias)
	}
	mustOpen(t, s, "prod-web")
	mustOpen(t, s, "staging")
	s.CycleActive(1)
	if s.Active().Alias != "prod-web" {
		t.Fatalf("cycle wraps to first open connection, got %s", s.Active().Alias)
	}
	s.CycleActive(-1)
	if s.Active().Alias != "staging" {
		t.Fatalf("cycle back, got %s", s.Active().Alias)
	}
}

func TestActivityMarksOnlySessionsNotShown(t *testing.T) {
	s := sample()
	db1 := mustOpen(t, s, "db-main")
	db2 := mustOpen(t, s, "db-main") // shown tab of db-main
	web := mustOpen(t, s, "staging")
	s.Activate("db-main") // staging is now in the background

	s.MarkActivity(db2)
	if db2.Unseen {
		t.Fatal("output in the shown tab must not mark it")
	}
	s.MarkActivity(db1)
	if !db1.Unseen || !s.Get("db-main").Unseen() {
		t.Fatal("output in a background tab marks the tab and its Connection")
	}
	s.MarkActivity(web)
	if !web.Unseen || !s.Get("staging").Unseen() {
		t.Fatal("output in a non-active Connection marks its tab and row")
	}
}

func TestShowingATabClearsItsActivity(t *testing.T) {
	tests := []struct {
		name string
		show func(s *State)
	}{
		{"select previous tab", func(s *State) { s.SelectTab(-1) }},
		{"select tab by index", func(s *State) { s.SelectTabIndex(0) }},
		{"close the shown tab", func(s *State) { s.CloseCurrent() }},
		{"activate its connection", func(s *State) { s.Activate("staging"); s.Activate("db-main"); s.SelectTab(-1) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := sample()
			db1 := mustOpen(t, s, "db-main")
			mustOpen(t, s, "db-main")
			s.MarkActivity(db1)
			mustOpen(t, s, "staging")
			s.Activate("db-main")
			tt.show(s)
			if db1.Unseen || s.Get("db-main").Unseen() {
				t.Fatal("the shown tab and its row should be cleared")
			}
		})
	}
}

func TestActivatingConnectionClearsOnlyItsShownTab(t *testing.T) {
	s := sample()
	a1 := mustOpen(t, s, "db-main")
	a2 := mustOpen(t, s, "db-main")
	mustOpen(t, s, "staging")
	s.MarkActivity(a1)
	s.MarkActivity(a2)
	s.CycleActive(1) // db-main, showing tab 2
	if a2.Unseen || !a1.Unseen || !s.Get("db-main").Unseen() {
		t.Fatalf("a1=%v a2=%v: only the shown tab clears; the row stays marked", a1.Unseen, a2.Unseen)
	}
}

func mustOpen(t *testing.T, s *State, alias string) *Session {
	t.Helper()
	sess, err := s.OpenSession(alias)
	if err != nil {
		t.Fatal(err)
	}
	return sess
}

func TestRowsListStoredGroupsInOrderIncludingEmptyOnes(t *testing.T) {
	s := NewState(Snapshot{Entries: []Entry{
		{Alias: "zed", Group: "batch"},
		{Alias: "web-1", Group: "web"},
		{Alias: "stray", Group: "adhoc"}, // no record: listed after the stored Groups
		{Alias: "loose"},
	}})
	apply(s, func(snap *Snapshot) { snap.Groups = []Group{{Name: "web"}, {Name: "spare"}, {Name: "batch"}} })
	want := []string{"[web]", "web-1", "[spare]", "[batch]", "zed", "[adhoc]", "stray", "[]", "loose"}
	if got := rowNames(s.Rows()); !reflect.DeepEqual(got, want) {
		t.Fatalf("rows = %v, want %v", got, want)
	}
	s.SetFilter("web")
	if got, want := rowNames(s.Rows()), []string{"[web]", "web-1"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("filtered rows = %v, want %v", got, want)
	}
}

func TestOnlyEmptyGroupsStillShowHeaders(t *testing.T) {
	s := NewState(Snapshot{Entries: []Entry{{Alias: "a"}}})
	apply(s, func(snap *Snapshot) { snap.Groups = []Group{{Name: "spare"}} })
	if got, want := rowNames(s.Rows()), []string{"[spare]", "[]", "a"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("rows = %v, want %v", got, want)
	}
	if !s.HasGroup("spare") || s.HasGroup("nowhere") || s.HasGroup("") {
		t.Fatal("HasGroup should know exactly the listed Groups")
	}
}

// What the user types for a Group is a Group number (its position among
// the stored Groups, 0 for ungrouped) or a name.
func TestResolveGroupTakesANumberOrAName(t *testing.T) {
	s := NewState(Snapshot{Entries: []Entry{{Alias: "stray", Group: "adhoc"}}})
	apply(s, func(snap *Snapshot) { snap.Groups = []Group{{Name: "prod"}, {Name: "staging"}} })
	tests := []struct {
		in, want string
		err      error
	}{
		{"1", "prod", nil},
		{"2", "staging", nil},
		{"0", "", nil},
		{"3", "", catalog.ErrUnknownGroupNumber}, // adhoc has no record, so no number
		{"01", "prod", nil},
		{"staging", "staging", nil},
		{"new", "", catalog.ErrUnknownGroup}, // the caller offers to create it
		{"adhoc", "", catalog.ErrUnknownGroup},
	}
	for _, tt := range tests {
		got, err := s.ResolveGroup(tt.in)
		if got != tt.want || !errors.Is(err, tt.err) || (err == nil) != (tt.err == nil) {
			t.Errorf("ResolveGroup(%q) = %q, %v; want %q, %v", tt.in, got, err, tt.want, tt.err)
		}
	}
}

// spaced is a State with the default Space home (web-1 in Group web, and
// loose) and Space acme (db in Group prod, its own Group web holding api,
// and the empty Group spare), showing home.
func spaced() *State {
	s := NewState(Snapshot{Entries: []Entry{
		{Alias: "web-1", Group: "web"},
		{Alias: "loose"},
		{Alias: "db", Space: "acme", Group: "prod"},
		{Alias: "api", Space: "acme", Group: "web"},
	}})
	apply(s, func(snap *Snapshot) {
		snap.Spaces = []Space{{Name: "home", Number: 1, Default: true}, {Name: "acme", Number: 2}}
	})
	apply(s, func(snap *Snapshot) {
		snap.Groups = []Group{{Name: "web"}, {Name: "prod", Space: "acme"}, {Name: "web", Space: "acme"}, {Name: "spare", Space: "acme"}}
	})
	return s
}

func TestRowsShowOnlyTheActiveSpace(t *testing.T) {
	s := spaced()
	if got, want := rowNames(s.Rows()), []string{"[web]", "web-1", "[]", "loose"}; !reflect.DeepEqual(got, want) {
		t.Errorf("home rows = %v, want %v", got, want)
	}
	s.SetSpace("acme")
	if got, want := rowNames(s.Rows()), []string{"[prod]", "db", "[web]", "api", "[spare]"}; !reflect.DeepEqual(got, want) {
		t.Errorf("acme rows = %v, want %v", got, want)
	}
	if got := s.GroupPosition("spare"); got != 3 {
		t.Errorf("acme's Group number of spare = %d, want 3", got)
	}
	if got, err := s.ResolveGroup("2"); err != nil || got != "web" {
		t.Errorf("acme's Group 2 = %q, %v; want web", got, err)
	}
	if got := aliases(s.Members("web")); !reflect.DeepEqual(got, []string{"api"}) {
		t.Errorf("acme's web members = %v, want [api]", got)
	}
}

// Applying a later Snapshot, as a reload does, keeps the active Space and
// the collapsed Groups the State has, whatever the Snapshot says.
func TestApplyKeepsTheActiveSpaceAndCollapsedGroups(t *testing.T) {
	snap := Snapshot{
		Entries:     []Entry{{Alias: "web-1", Group: "web"}, {Alias: "db", Space: "acme", Group: "prod"}},
		Spaces:      []Space{{Name: "home", Number: 1, Default: true}, {Name: "acme", Number: 2}},
		Groups:      []Group{{Name: "web"}, {Name: "prod", Space: "acme"}},
		ActiveSpace: "acme",
		Collapsed:   []string{catalog.CollapsedKey("", "web")},
	}
	s := NewState(snap)
	if s.Space() != "acme" || !reflect.DeepEqual(s.CollapsedGroups(), snap.Collapsed) {
		t.Fatalf("NewState: Space %q, collapsed %v; want acme and %v", s.Space(), s.CollapsedGroups(), snap.Collapsed)
	}
	s.SetSpace("")
	s.SetCollapsed("web", false)
	s.Apply(snap)
	if s.Space() != "" || len(s.CollapsedGroups()) != 0 {
		t.Errorf("after Apply: Space %q, collapsed %v; want the default Space and none", s.Space(), s.CollapsedGroups())
	}
}

func TestCollapsedGroupsAreKeptPerSpace(t *testing.T) {
	s := spaced()
	s.SetCollapsed("web", true)
	s.SetSpace("acme")
	if s.Collapsed("web") {
		t.Error("collapsing home's web collapsed acme's web")
	}
	s.SetCollapsed("prod", true)
	if got, want := s.CollapsedGroups(), []string{"acme/prod", "web"}; !reflect.DeepEqual(got, want) {
		t.Errorf("collapsed = %v, want %v", got, want)
	}
}

func TestCollapsedGroupHidesMembersInEverySpace(t *testing.T) {
	s := spaced()
	s.SetSpace("acme")
	s.SetCollapsed("prod", true)
	if got, want := rowNames(s.Rows()), []string{"[prod]", "[web]", "api", "[spare]"}; !reflect.DeepEqual(got, want) {
		t.Errorf("acme rows with prod collapsed = %v, want %v", got, want)
	}
	s.SetCollapsed("prod", false)
	if got, want := rowNames(s.Rows()), []string{"[prod]", "db", "[web]", "api", "[spare]"}; !reflect.DeepEqual(got, want) {
		t.Errorf("acme rows with prod expanded = %v, want %v", got, want)
	}
}

func TestCollapsingAGroupLeavesTheSameNameInOtherSpaces(t *testing.T) {
	s := spaced()
	s.SetCollapsed("web", true)
	s.SetSpace("acme")
	if got, want := rowNames(s.Rows()), []string{"[prod]", "db", "[web]", "api", "[spare]"}; !reflect.DeepEqual(got, want) {
		t.Errorf("acme rows with home's web collapsed = %v, want %v", got, want)
	}
	s.SetCollapsed("web", true)
	s.SetCollapsed("prod", true)
	s.SetSpace("")
	s.SetCollapsed("web", false)
	if got, want := rowNames(s.Rows()), []string{"[web]", "web-1", "[]", "loose"}; !reflect.DeepEqual(got, want) {
		t.Errorf("home rows with acme's web collapsed = %v, want %v", got, want)
	}
}

func TestEachSpaceKeepsItsActiveConnectionAndCyclesWithinIt(t *testing.T) {
	s := spaced()
	mustOpen(t, s, "web-1")
	mustOpen(t, s, "loose")
	s.SetSpace("acme")
	if s.Active() != nil {
		t.Fatalf("acme's active = %s, want none", s.Active().Alias)
	}
	s.CycleActive(1)
	if s.Active() != nil {
		t.Fatalf("cycling in acme activated %s from home", s.Active().Alias)
	}
	mustOpen(t, s, "db")
	mustOpen(t, s, "api")
	s.CycleActive(1)
	if got := s.Active().Alias; got != "db" {
		t.Errorf("after api, cycling in acme gave %s, want db", got)
	}
	s.SetSpace("")
	if got := s.Active(); got == nil || got.Alias != "loose" {
		t.Errorf("back in home, active = %v, want loose", got)
	}
	if c, ok := s.CursorRow(); !ok || c.Conn == nil || c.Conn.Alias != "loose" {
		t.Errorf("back in home, cursor = %+v, want on loose", c)
	}
	if got := s.LiveSessions(); got != 4 {
		t.Errorf("live sessions = %d, want all 4, every Space's", got)
	}
}

func TestSpaceTabsMarkTheActiveSpaceAndLiveSessions(t *testing.T) {
	s := spaced()
	apply(s, func(snap *Snapshot) {
		snap.Spaces = []Space{{Name: "home", Number: 1, Default: true}, {Name: "acme", Number: 2}, {Name: "idle", Number: 3}}
	})
	sess := mustOpen(t, s, "web-1")
	s.SetSpace("acme")
	want := []SpaceTab{{Name: "home", Number: 1, Live: true}, {Name: "acme", Ref: "acme", Number: 2, Active: true}, {Name: "idle", Ref: "idle", Number: 3}}
	if got := s.SpaceTabs(); !reflect.DeepEqual(got, want) {
		t.Errorf("tabs = %+v, want %+v", got, want)
	}
	sess.Ended = true
	if got := s.SpaceTabs(); got[0].Live {
		t.Error("a Space whose only Session ended is still live")
	}
}

func TestSwitchingToASpaceWithNothingOpenPutsTheCursorOnItsFirstRow(t *testing.T) {
	s := spaced()
	s.SetCursorGroup("web") // acme has a Group web too
	s.SetSpace("acme")
	if r, ok := s.CursorRow(); !ok || !r.Header() || r.Group != "prod" {
		t.Errorf("cursor = %+v, want acme's first row, the prod header", r)
	}
}

func TestRenameSpaceKeepsItsActiveConnectionAndCollapsedGroups(t *testing.T) {
	s := spaced()
	s.SetSpace("acme")
	if _, err := s.OpenSession("db"); err != nil {
		t.Fatal(err)
	}
	s.SetCollapsed("web", true)
	s.SetSpace("")
	s.SetCollapsed("web", true) // home's own web stays collapsed
	s.SetSpace("acme")

	s.RenameSpace("acme", "acme-corp")
	if got := s.Space(); got != "acme-corp" {
		t.Fatalf("active Space = %q, want acme-corp", got)
	}
	if c := s.Active(); c == nil || c.Alias != "db" {
		t.Errorf("Active connection = %v, want db", c)
	}
	if !s.Collapsed("web") {
		t.Error("acme-corp's Group web is no longer collapsed")
	}
	if got, want := s.CollapsedGroups(), []string{"acme-corp/web", "web"}; !reflect.DeepEqual(got, want) {
		t.Errorf("CollapsedGroups = %q, want %q", got, want)
	}
	if got, want := rowNames(s.Rows()), []string{"[prod]", "db", "[web]", "[spare]"}; !reflect.DeepEqual(got, want) {
		t.Errorf("rows = %v, want %v", got, want)
	}
	if tabs := s.SpaceTabs(); tabs[1].Name != "acme-corp" || !tabs[1].Active {
		t.Errorf("Space tabs = %+v, want acme-corp second and active", tabs)
	}

	s.RenameSpace("home", "house") // the default Space: Connections refer to it as ""
	if got := s.Space(); got != "acme-corp" || s.SpaceTabs()[0].Name != "house" {
		t.Errorf("after renaming the default Space: active %q, tabs %+v", got, s.SpaceTabs())
	}
}

func TestTheFilterSearchesEverySpace(t *testing.T) {
	s := spaced() // home: web-1 (web), loose; acme: db (prod), api (web)
	if _, err := s.OpenSession("loose"); err != nil {
		t.Fatal(err)
	}
	s.SetFilter("e") // web-1 and api's Group web; loose is open
	if !s.CrossSpace() {
		t.Fatal("a filter with several Spaces is not cross-Space")
	}
	// Space by Space in the user's order, then by Group, then alias; no headers.
	if got, want := rowNames(s.Rows()), []string{"web-1", "loose", "api"}; !reflect.DeepEqual(got, want) {
		t.Errorf("rows = %v, want %v", got, want)
	}
	s.SetFilter("db")
	if got, want := rowNames(s.Rows()), []string{"loose", "db"}; !reflect.DeepEqual(got, want) {
		t.Errorf("rows for db = %v, want the open loose and acme's db", got)
	}
	s.SetFilter("")
	if s.CrossSpace() {
		t.Error("with no filter the list is still cross-Space")
	}
	if got, want := rowNames(s.Rows()), []string{"[web]", "web-1", "[]", "loose"}; !reflect.DeepEqual(got, want) {
		t.Errorf("rows without the filter = %v, want home's list %v", got, want)
	}
}

func TestTheFilterStaysInTheSpaceWithOnlyOneSpace(t *testing.T) {
	s := sample()
	s.SetFilter("web")
	if s.CrossSpace() {
		t.Error("with one Space the filter is cross-Space")
	}
}

func TestResolveSpaceTakesANumberOrAName(t *testing.T) {
	s := spaced() // home (the default Space), acme
	tests := []struct {
		in, want string
		ok       bool
	}{
		{"1", "", true},
		{"home", "", true},
		{"2", "acme", true},
		{"acme", "acme", true},
		{"3", "", false},
		{"globex", "", false},
		{"", "", false},
	}
	for _, tt := range tests {
		got, err := s.ResolveSpace(tt.in)
		if ok := err == nil; got != tt.want || ok != tt.ok || !ok && !errors.Is(err, catalog.ErrUnknownSpace) {
			t.Errorf("ResolveSpace(%q) = %q, %v; want %q, %v", tt.in, got, ok, tt.want, tt.ok)
		}
	}
}

func TestSpacesKeepTheirOwnNumbers(t *testing.T) {
	s := spaced()
	// home is 4 and acme 2; Spaces 1 and 3 are free; far has no number.
	apply(s, func(snap *Snapshot) {
		snap.Spaces = []Space{{Name: "acme", Number: 2}, {Name: "home", Number: 4, Default: true}, {Name: "far"}}
	})
	for _, tt := range []struct {
		n    int
		want string
		ok   bool
	}{{1, "", false}, {2, "acme", true}, {3, "", false}, {4, "", true}, {0, "", false}} {
		if got, ok := s.SpaceRef(tt.n); got != tt.want || ok != tt.ok {
			t.Errorf("SpaceRef(%d) = %q, %v; want %q, %v", tt.n, got, ok, tt.want, tt.ok)
		}
	}
	if got, err := s.ResolveSpace("3"); err == nil {
		t.Errorf("ResolveSpace(3) = %q on a free number", got)
	}
	want := []SpaceTab{{Number: 1}, {Name: "acme", Ref: "acme", Number: 2}, {Number: 3}, {Name: "home", Number: 4, Active: true},
		{Number: 5}, {Number: 6}, {Number: 7}, {Number: 8}, {Number: 9}, {Name: "far", Ref: "far"}}
	if got := s.SpaceSlots(); !reflect.DeepEqual(got, want) {
		t.Errorf("SpaceSlots = %+v\nwant %+v", got, want)
	}
}

func TestGroupNumbersResolveWithinTheSpaceGiven(t *testing.T) {
	s := spaced() // showing home, whose only Group is web
	if got := s.SpaceGroups("acme"); !reflect.DeepEqual(got, []string{"prod", "web", "spare"}) {
		t.Errorf("SpaceGroups(acme) = %v, want [prod web spare]", got)
	}
	if got, err := s.ResolveGroupIn("acme", "3"); err != nil || got != "spare" {
		t.Errorf("ResolveGroupIn(acme, 3) = %q, %v; want spare", got, err)
	}
	want := "no group number 3 in Space home; its groups are 1 web"
	if _, err := s.ResolveGroupIn("", "3"); err == nil || err.Error() != want {
		t.Errorf("ResolveGroupIn(home, 3) = %v, want the catalog's %s", err, want)
	}
}

func TestAnActiveConnectionMovedToAnotherSpaceStaysActiveThere(t *testing.T) {
	s := spaced() // home: web-1, loose; acme: db, api
	if _, err := s.OpenSession("loose"); err != nil {
		t.Fatal(err)
	}
	apply(s, func(snap *Snapshot) {
		snap.Entries = []Entry{
			{Alias: "web-1", Group: "web"},
			{Alias: "loose", Space: "acme"}, // moved, with its Session
			{Alias: "db", Space: "acme", Group: "prod"},
			{Alias: "api", Space: "acme", Group: "web"},
		}
	})
	if c := s.Active(); c != nil {
		t.Errorf("home's Active connection = %s, want none once loose left", c.Alias)
	}
	s.SetSpace("acme")
	if c := s.Active(); c == nil || c.Alias != "loose" {
		t.Errorf("acme's Active connection = %v, want loose", c)
	}
}

// OtherSpaceNumber numbers the Space a Connection is in, or the one it was
// last seen in once it has left the list, only when that is not the active
// Space.
func TestOtherSpaceNumber(t *testing.T) {
	s := spaced()
	for _, tc := range []struct {
		alias, last string
		want        int
	}{
		{"loose", "", 0},
		{"db", "", 2},
		{"db", "nowhere", 2},
		{"gone", "acme", 2},
		{"gone", "", 0},
		{"gone", "nowhere", 0},
	} {
		if got := s.OtherSpaceNumber(tc.alias, tc.last); got != tc.want {
			t.Errorf("OtherSpaceNumber(%q, %q) = %d, want %d", tc.alias, tc.last, got, tc.want)
		}
	}
	s.SetSpace("acme")
	if got := s.OtherSpaceNumber("loose", ""); got != 1 {
		t.Errorf("from acme, loose is in Space %d, want 1", got)
	}
}

func TestOwnNetworkIsWhatTheSpaceOrGroupStores(t *testing.T) {
	s := NewState(Snapshot{
		Spaces: []Space{{Name: "default", Default: true, Network: "office"}, {Name: "acme", Network: "vpn"}},
		Groups: []Group{{Space: "acme", Name: "prod"}, {Space: "acme", Name: "lab", Network: "none"}},
	})
	for _, tc := range []struct{ ref, group, want string }{
		{"", "", "office"},
		{"acme", "", "vpn"},
		{"acme", "prod", ""},
		{"acme", "lab", "none"},
		{"gone", "", ""},
	} {
		if got := s.OwnNetwork(tc.ref, tc.group); got != tc.want {
			t.Errorf("OwnNetwork(%q, %q) = %q, want %q", tc.ref, tc.group, got, tc.want)
		}
	}
}
