package catalog_test

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	. "github.com/sshctl/sshctl/internal/catalog"
	"github.com/sshctl/sshctl/internal/catalog/catalogtest"
	"github.com/sshctl/sshctl/internal/config"
)

// spaceNames lists the Snapshot's Spaces by name, in order.
func spaceNames(t *testing.T, tr *catalogtest.Tree) []string {
	t.Helper()
	snap, err := tr.Catalog.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, s := range snap.Spaces {
		names = append(names, s.Name)
	}
	return names
}

// spaceNumbers lists the Snapshot's Spaces as name:number, in order.
func spaceNumbers(t *testing.T, tr *catalogtest.Tree) []string {
	t.Helper()
	snap, err := tr.Catalog.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, s := range snap.Spaces {
		got = append(got, fmt.Sprintf("%s:%d", s.Name, s.Number))
	}
	return got
}

func TestDeletingASpaceLeavesItsNumberFree(t *testing.T) {
	tr := catalogtest.NewTree(t, "", config.Config{})
	for _, name := range []string{"acme", "globex", "initech"} {
		if err := tr.Catalog.AddSpace(name); err != nil {
			t.Fatal(err)
		}
	}
	if err := tr.Catalog.DeleteSpace("acme"); err != nil {
		t.Fatal(err)
	}
	if got, want := spaceNumbers(t, tr), []string{"default:1", "globex:3", "initech:4"}; !slices.Equal(got, want) {
		t.Errorf("after deleting acme, spaces = %v, want %v", got, want)
	}
	if err := tr.Catalog.AddSpace("hooli"); err != nil {
		t.Fatal(err)
	}
	if got, want := spaceNumbers(t, tr), []string{"default:1", "hooli:2", "globex:3", "initech:4"}; !slices.Equal(got, want) {
		t.Errorf("a new Space takes the lowest free number: spaces = %v, want %v", got, want)
	}
}

func TestAddSpaceAtPutsTheSpaceAtAFreeNumber(t *testing.T) {
	tr := catalogtest.NewTree(t, "", config.Config{})
	if err := tr.Catalog.AddSpaceAt("acme", 4); err != nil {
		t.Fatal(err)
	}
	if got, want := spaceNumbers(t, tr), []string{"default:1", "acme:4"}; !slices.Equal(got, want) {
		t.Errorf("spaces = %v, want %v", got, want)
	}
	for number, want := range map[int]error{1: ErrSpaceNumberTaken, 4: ErrSpaceNumberTaken, 0: ErrSpaceNumber, 10: ErrSpaceNumber} {
		if err := tr.Catalog.AddSpaceAt("globex", number); !errors.Is(err, want) {
			t.Errorf("AddSpaceAt(globex, %d) = %v, want %v", number, err, want)
		}
	}
}

func TestAddSpaceRefusesATenthSpace(t *testing.T) {
	tr := catalogtest.NewTree(t, "", config.Config{})
	for i := 2; i <= 9; i++ {
		if err := tr.Catalog.AddSpace(fmt.Sprintf("s%d", i)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tr.Catalog.AddSpace("s10"); !errors.Is(err, ErrSpacesFull) {
		t.Errorf("AddSpace(s10) = %v, want ErrSpacesFull", err)
	}
	if got := spaceNumbers(t, tr); len(got) != 9 || got[8] != "s9:9" {
		t.Errorf("spaces = %v, want default and s2 to s9 numbered 1 to 9", got)
	}
}

func TestAddSpaceAddsAnEmptySpaceAndRefusesABadName(t *testing.T) {
	tr := catalogtest.NewTree(t, "", config.Config{})
	for _, name := range []string{"acme", "globex"} {
		if err := tr.Catalog.AddSpace(name); err != nil {
			t.Fatal(err)
		}
	}
	if got, want := spaceNames(t, tr), []string{config.DefaultSpaceName, "acme", "globex"}; !slices.Equal(got, want) {
		t.Errorf("spaces = %v, want %v", got, want)
	}
	for name, want := range map[string]error{"acme": ErrSpaceExists, config.DefaultSpaceName: ErrSpaceExists, "7": config.ErrSpaceName, "a/b": config.ErrSpaceName} {
		if err := tr.Catalog.AddSpace(name); !errors.Is(err, want) {
			t.Errorf("AddSpace(%q) = %v, want %v", name, err, want)
		}
	}
}

func TestGroupNamesAreUniqueOnlyWithinASpace(t *testing.T) {
	tr := catalogtest.NewTree(t, "", config.Config{})
	if err := tr.Catalog.AddSpace("acme"); err != nil {
		t.Fatal(err)
	}
	for _, space := range []string{"", "acme"} {
		if err := tr.Catalog.AddGroup(space, "prod"); err != nil {
			t.Fatalf("AddGroup(%q, prod) = %v", space, err)
		}
	}
	if err := tr.Catalog.AddGroup("acme", "prod"); !errors.Is(err, ErrGroupExists) {
		t.Errorf("second prod in acme = %v, want ErrGroupExists", err)
	}
	if err := tr.Catalog.AddGroup("nowhere", "prod"); !errors.Is(err, ErrUnknownSpace) {
		t.Errorf("AddGroup in an unknown Space = %v, want ErrUnknownSpace", err)
	}
	snap, err := tr.Catalog.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if !snap.HasGroup("", "prod") || !snap.HasGroup("acme", "prod") || len(snap.Groups) != 2 {
		t.Errorf("Groups = %+v, want prod in both Spaces", snap.Groups)
	}
}

func TestSaveAddsAConnectionToASpace(t *testing.T) {
	tr := catalogtest.NewTree(t, "", config.Config{})
	if err := tr.Catalog.AddSpace("acme"); err != nil {
		t.Fatal(err)
	}
	if err := tr.Catalog.AddGroup("acme", "prod"); err != nil {
		t.Fatal(err)
	}
	if err := tr.Catalog.Save("", Spec{Alias: "api", Space: "acme", Group: "prod", Managed: true, Host: Host{HostName: "h"}}); err != nil {
		t.Fatal(err)
	}
	if err := tr.Catalog.Save("", Spec{Alias: "web", Group: "prod", Managed: true, Host: Host{HostName: "w"}}); !errors.Is(err, ErrUnknownGroup) {
		t.Errorf("Save into the default Space's missing prod = %v, want ErrUnknownGroup", err)
	}
	snap, err := tr.Catalog.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if e, _ := snap.Entry("api"); e.Space != "acme" || e.Group != "prod" {
		t.Errorf("api = %+v, want acme's prod", e)
	}
}

func TestSetSpaceMovesAConnectionAndLeavesItUngrouped(t *testing.T) {
	tr := catalogtest.NewTree(t, "Host mine\n  HostName m\n", config.Config{})
	addGroups(t, tr, "home")
	if err := tr.Catalog.AddSpace("prive"); err != nil {
		t.Fatal(err)
	}
	if err := tr.Catalog.Save("mine", Spec{Alias: "mine", Description: "laptop", Group: "home"}); err != nil {
		t.Fatal(err)
	}
	if err := tr.Catalog.SetSpace("mine", "prive"); err != nil {
		t.Fatal(err)
	}
	got := tr.Config(t).Connections["mine"]
	if got.Space != "prive" || got.Group != "" || got.Description != "laptop" {
		t.Errorf("mine = %+v, want in prive, ungrouped, still described", got)
	}
	if err := tr.Catalog.SetSpace("mine", config.DefaultSpaceName); err != nil {
		t.Fatal(err)
	}
	if got := tr.Config(t).Connections["mine"]; got.Space != "" {
		t.Errorf("mine = %+v, want back in the default Space", got)
	}
	if err := tr.Catalog.SetSpace("mine", "nowhere"); !errors.Is(err, ErrUnknownSpace) {
		t.Errorf("SetSpace to an unknown Space = %v, want ErrUnknownSpace", err)
	}
}

func TestDeleteSpaceRefusesTheDefaultAndANonEmptySpace(t *testing.T) {
	tr := catalogtest.NewTree(t, "Host mine\n  HostName m\n", config.Config{})
	if err := tr.Catalog.AddSpace("acme"); err != nil {
		t.Fatal(err)
	}
	if err := tr.Catalog.AddGroup("acme", "prod"); err != nil {
		t.Fatal(err)
	}
	if err := tr.Catalog.SetSpace("mine", "acme"); err != nil {
		t.Fatal(err)
	}
	if err := tr.Catalog.DeleteSpace(config.DefaultSpaceName); !errors.Is(err, ErrDefaultSpace) {
		t.Errorf("deleting the default Space = %v, want ErrDefaultSpace", err)
	}
	err := tr.Catalog.DeleteSpace("acme")
	if !errors.Is(err, ErrSpaceNotEmpty) {
		t.Fatalf("deleting acme = %v, want ErrSpaceNotEmpty", err)
	}
	if want := `"acme" still has groups prod and connections mine: the space is not empty`; err.Error() != want {
		t.Errorf("error = %q, want %q", err, want)
	}
	if err := tr.Catalog.DeleteGroup("acme", "prod"); err != nil {
		t.Fatal(err)
	}
	if err := tr.Catalog.SetSpace("mine", ""); err != nil {
		t.Fatal(err)
	}
	if err := tr.Catalog.SetActiveSpace("acme"); err != nil {
		t.Fatal(err)
	}
	if err := tr.Catalog.DeleteSpace("acme"); err != nil {
		t.Fatal(err)
	}
	snap, err := tr.Catalog.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Spaces) != 1 || snap.ActiveSpace != "" {
		t.Errorf("Spaces %+v, active %q; want only the default Space, active", snap.Spaces, snap.ActiveSpace)
	}
}

func TestRenameSpaceKeepsItsGroupsConnectionsAndActiveState(t *testing.T) {
	tr := catalogtest.NewTree(t, "Host api\n  HostName a\n", config.Config{})
	if err := tr.Catalog.AddSpace("acme"); err != nil {
		t.Fatal(err)
	}
	if err := tr.Catalog.AddGroup("acme", "prod"); err != nil {
		t.Fatal(err)
	}
	if err := tr.Catalog.Save("api", Spec{Alias: "api", Space: "acme", Group: "prod"}); err != nil {
		t.Fatal(err)
	}
	if err := tr.Catalog.SetCollapsed([]string{config.CollapsedKey("acme", "prod")}); err != nil {
		t.Fatal(err)
	}
	if err := tr.Catalog.SetActiveSpace("acme"); err != nil {
		t.Fatal(err)
	}
	if err := tr.Catalog.RenameSpace("acme", "globex"); err != nil {
		t.Fatal(err)
	}
	snap, err := tr.Catalog.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if e, _ := snap.Entry("api"); e.Space != "globex" || e.Group != "prod" || !snap.HasGroup("globex", "prod") {
		t.Errorf("api = %+v, Groups %+v; want both in globex", e, snap.Groups)
	}
	if snap.ActiveSpace != "globex" || !slices.Equal(snap.Collapsed, []string{"globex/prod"}) {
		t.Errorf("active %q, collapsed %v; want globex, [globex/prod]", snap.ActiveSpace, snap.Collapsed)
	}
	if err := tr.Catalog.RenameSpace("", "homelab"); err != nil {
		t.Fatal(err)
	}
	if got, want := spaceNames(t, tr), []string{"homelab", "globex"}; !slices.Equal(got, want) {
		t.Errorf("spaces = %v, want %v", got, want)
	}
	if err := tr.Catalog.RenameSpace("homelab", "globex"); !errors.Is(err, ErrSpaceExists) {
		t.Errorf("renaming onto a taken name = %v, want ErrSpaceExists", err)
	}
}

func TestMoveSpaceSwapsWithATakenNumberAndMovesToAFreeOne(t *testing.T) {
	tr := catalogtest.NewTree(t, "", config.Config{})
	for _, name := range []string{"acme", "globex"} {
		if err := tr.Catalog.AddSpace(name); err != nil {
			t.Fatal(err)
		}
	}
	if err := tr.Catalog.MoveSpace("globex", 1); err != nil {
		t.Fatal(err)
	}
	if got, want := spaceNumbers(t, tr), []string{"globex:1", "acme:2", "default:3"}; !slices.Equal(got, want) {
		t.Errorf("after moving globex to 1, spaces = %v, want %v", got, want)
	}
	if err := tr.Catalog.MoveSpace("acme", 7); err != nil {
		t.Fatal(err)
	}
	if got, want := spaceNumbers(t, tr), []string{"globex:1", "default:3", "acme:7"}; !slices.Equal(got, want) {
		t.Errorf("after moving acme to 7, spaces = %v, want %v", got, want)
	}
	for _, n := range []int{0, 10} {
		if err := tr.Catalog.MoveSpace("acme", n); !errors.Is(err, ErrSpaceNumber) {
			t.Errorf("MoveSpace(acme, %d) = %v, want ErrSpaceNumber", n, err)
		}
	}
}

// A Space without a number (one past the ninth in an older config) can be
// given a free number, but not one another Space has, which would leave
// that Space without one.
func TestMoveSpaceNumbersASpaceThatHasNone(t *testing.T) {
	spaces := `{"name":"default","default":true}`
	for i := 2; i <= 10; i++ {
		spaces += fmt.Sprintf(`,{"name":"s%d"}`, i)
	}
	tr := catalogtest.NewTree(t, "", config.Config{})
	if err := os.WriteFile(tr.ConfigPath, []byte(`{"version":4,"spaces":[`+spaces+`],"connections":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := tr.Catalog.MoveSpace("s10", 2); !errors.Is(err, ErrSpaceNumberTaken) {
		t.Errorf("MoveSpace(s10, 2) = %v, want ErrSpaceNumberTaken", err)
	}
	if err := tr.Catalog.DeleteSpace("s5"); err != nil {
		t.Fatal(err)
	}
	if err := tr.Catalog.MoveSpace("s10", 5); err != nil {
		t.Fatal(err)
	}
	if got := spaceNumbers(t, tr); len(got) < 5 || got[4] != "s10:5" {
		t.Errorf("spaces = %v, want s10 at 5", got)
	}
}

// A Version 5 config keeps a Space without a number unnumbered across
// loads: a number freed by a delete stays free until the user gives it.
func TestDeletingASpaceDoesNotNumberAnUnnumberedOne(t *testing.T) {
	spaces := `{"name":"default","number":1,"default":true}`
	for i := 2; i <= 9; i++ {
		spaces += fmt.Sprintf(`,{"name":"s%d","number":%d}`, i, i)
	}
	spaces += `,{"name":"s10"}`
	tr := catalogtest.NewTree(t, "", config.Config{})
	if err := os.WriteFile(tr.ConfigPath, []byte(`{"version":5,"spaces":[`+spaces+`],"connections":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := tr.Catalog.DeleteSpace("s5"); err != nil {
		t.Fatal(err)
	}
	want := []string{"default:1", "s2:2", "s3:3", "s4:4", "s6:6", "s7:7", "s8:8", "s9:9", "s10:0"}
	if got := spaceNumbers(t, tr); !slices.Equal(got, want) {
		t.Errorf("after deleting s5, spaces = %v, want %v", got, want)
	}
	if got := spaceNumbers(t, tr); !slices.Equal(got, want) {
		t.Errorf("after reloading, spaces = %v, want %v", got, want)
	}
}

func TestMoveGroupCountsWithinItsSpace(t *testing.T) {
	tr := catalogtest.NewTree(t, "", config.Config{})
	if err := tr.Catalog.AddSpace("acme"); err != nil {
		t.Fatal(err)
	}
	for _, g := range [][2]string{{"", "a"}, {"acme", "x"}, {"", "b"}, {"acme", "y"}} {
		if err := tr.Catalog.AddGroup(g[0], g[1]); err != nil {
			t.Fatal(err)
		}
	}
	if err := tr.Catalog.MoveGroup("acme", "y", 1); err != nil {
		t.Fatal(err)
	}
	if got, want := groupNames(t, tr), []string{"a", "y", "b", "x"}; !slices.Equal(got, want) {
		t.Errorf("groups = %v, want %v (acme's swapped, the default Space's in place)", got, want)
	}
	if err := tr.Catalog.MoveGroup("acme", "y", 3); !errors.Is(err, ErrGroupPosition) {
		t.Errorf("MoveGroup past acme's 2 Groups = %v, want ErrGroupPosition", err)
	}
}

func TestSetGroupFindsTheGroupInTheConnectionsSpace(t *testing.T) {
	tr := catalogtest.NewTree(t, "Host api\n  HostName a\n", config.Config{})
	if err := tr.Catalog.AddSpace("acme"); err != nil {
		t.Fatal(err)
	}
	if err := tr.Catalog.AddGroup("", "prod"); err != nil {
		t.Fatal(err)
	}
	if err := tr.Catalog.SetSpace("api", "acme"); err != nil {
		t.Fatal(err)
	}
	if err := tr.Catalog.SetGroup("api", "prod"); !errors.Is(err, ErrUnknownGroup) {
		t.Errorf("SetGroup to the default Space's prod = %v, want ErrUnknownGroup", err)
	}
	if err := tr.Catalog.AddGroup("acme", "prod"); err != nil {
		t.Fatal(err)
	}
	if err := tr.Catalog.SetGroup("api", "prod"); err != nil {
		t.Fatal(err)
	}
	if got := tr.Config(t).Connections["api"]; got.Space != "acme" || got.Group != "prod" {
		t.Errorf("api = %+v, want acme's prod", got)
	}
}

func TestProvisionRepoUsesTheGroupOfTheConnectionsSpace(t *testing.T) {
	tr := catalogtest.NewTree(t, "Host api\n  HostName a\n", config.Config{})
	if err := tr.Catalog.AddSpace("acme"); err != nil {
		t.Fatal(err)
	}
	for _, space := range []string{"", "acme"} {
		if err := tr.Catalog.AddGroup(space, "prod"); err != nil {
			t.Fatal(err)
		}
	}
	if err := tr.Catalog.SetGroupDotfiles("", "prod", config.DotfilesNone); err != nil {
		t.Fatal(err)
	}
	if err := tr.Catalog.SetGroupDotfiles("acme", "prod", "https://example.com/acme.git"); err != nil {
		t.Fatal(err)
	}
	if err := tr.Catalog.Save("api", Spec{Alias: "api", Space: "acme", Group: "prod"}); err != nil {
		t.Fatal(err)
	}
	if repo, err := tr.Catalog.ProvisionRepo("api"); err != nil || repo != "https://example.com/acme.git" {
		t.Errorf("ProvisionRepo = %q, %v; want acme's prod repo", repo, err)
	}
}

func TestSnapshotResolvesSpaceNamesAndListsASpacesGroups(t *testing.T) {
	snap := Snapshot{
		Spaces: []Space{{Name: "home", Default: true}, {Name: "acme"}},
		Groups: []Group{{Name: "prod"}, {Name: "prod", Space: "acme"}, {Name: "web"}, {Name: "data", Space: "acme"}},
	}
	for name, want := range map[string]string{"home": "", "": "", "acme": "acme"} {
		if ref, ok := snap.SpaceRef(name); !ok || ref != want {
			t.Errorf("SpaceRef(%q) = %q, %v; want %q, true", name, ref, ok, want)
		}
	}
	if _, ok := snap.SpaceRef("nowhere"); ok {
		t.Error("SpaceRef(nowhere) found a Space")
	}
	if got, want := snap.GroupNames(""), []string{"prod", "web"}; !slices.Equal(got, want) {
		t.Errorf("GroupNames(home) = %v, want %v", got, want)
	}
	if got, want := snap.GroupNames("acme"), []string{"prod", "data"}; !slices.Equal(got, want) {
		t.Errorf("GroupNames(acme) = %v, want %v", got, want)
	}
}

func TestProvisionRepoTakesTheGroupThenTheSpaceThenTheGlobalRepo(t *testing.T) {
	const global, space, group = "https://example.com/global.git", "https://example.com/acme.git", "https://example.com/prod.git"
	for _, tc := range []struct {
		name                 string
		global, space, group string
		grouped              bool
		want                 string
		err                  error
	}{
		{"group wins", global, space, group, true, group, nil},
		{"unset group falls back to the space", global, space, "", true, space, nil},
		{"ungrouped uses the space", global, space, group, false, space, nil},
		{"unset space falls back to global", global, "", "", true, global, nil},
		{"space none refuses despite global", global, config.DotfilesNone, "", true, "", ErrProvisionRefused},
		{"group repo wins over space none", global, config.DotfilesNone, group, true, group, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := config.New()
			cfg.Provision.Dotfiles = tc.global
			cfg.Spaces = append(cfg.Spaces, config.Space{Name: "acme", Dotfiles: tc.space})
			cfg.Groups = []config.Group{{Name: "prod", Space: "acme", Dotfiles: tc.group}}
			c := config.Connection{Alias: "web", Space: "acme"}
			if tc.grouped {
				c.Group = "prod"
			}
			cfg.Connections["web"] = c
			tr := catalogtest.NewTree(t, "Host web\n", *cfg)
			got, err := tr.Catalog.ProvisionRepo("web")
			if !errors.Is(err, tc.err) || got != tc.want {
				t.Errorf("ProvisionRepo = %q, %v; want %q, %v", got, err, tc.want, tc.err)
			}
			if tc.err != nil && !strings.Contains(err.Error(), "space acme") {
				t.Errorf("refusal %q does not name the space", err)
			}
		})
	}
}

func TestSetSpaceDotfilesSavesOnTheSpaceRecord(t *testing.T) {
	tr := catalogtest.NewTree(t, "", config.Config{})
	if err := tr.Catalog.AddSpace("acme"); err != nil {
		t.Fatal(err)
	}
	if err := tr.Catalog.SetSpaceDotfiles("acme", "https://example.com/acme.git"); err != nil {
		t.Fatal(err)
	}
	if err := tr.Catalog.SetSpaceDotfiles("default", config.DotfilesNone); err != nil {
		t.Fatal(err)
	}
	cfg := tr.Config(t)
	if got := cfg.Spaces[1].Dotfiles; got != "https://example.com/acme.git" {
		t.Errorf("acme's dotfiles = %q", got)
	}
	if got := cfg.Spaces[0].Dotfiles; got != config.DotfilesNone {
		t.Errorf("the default Space's dotfiles = %q, want none", got)
	}
	if err := tr.Catalog.SetSpaceDotfiles("nope", "x"); !errors.Is(err, ErrUnknownSpace) {
		t.Errorf("SetSpaceDotfiles(nope) = %v, want ErrUnknownSpace", err)
	}
}

func TestASpacesSelectedIdentityAppliesToItsConnections(t *testing.T) {
	cfg := config.New()
	cfg.Spaces = append(cfg.Spaces, config.Space{Name: "acme"}, config.Space{Name: "globex"})
	cfg.Connections["db"] = config.Connection{Alias: "db", Space: "acme"}
	cfg.Connections["web"] = config.Connection{Alias: "web", Space: "globex"}
	cfg.SelectedIdentity = "/k/global"
	tr := catalogtest.NewTree(t, "Host web\nHost db\nHost loose\n", *cfg)
	if err := tr.Catalog.SetSpaceIdentity("acme", "/k/acme"); err != nil {
		t.Fatal(err)
	}
	for alias, want := range map[string]string{"db": "/k/acme", "web": "/k/global", "loose": "/k/global"} {
		if got, err := tr.Catalog.IdentityFor(alias); err != nil || got != want {
			t.Errorf("IdentityFor(%s) = %q, %v; want %q", alias, got, err, want)
		}
	}
	snap, err := tr.Catalog.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if got := snap.SpaceIdentity("acme"); got != "/k/acme" {
		t.Errorf("Snapshot.SpaceIdentity(acme) = %q", got)
	}
	if got := snap.SpaceIdentity("globex"); got != "/k/global" {
		t.Errorf("Snapshot.SpaceIdentity(globex) = %q, want the global one", got)
	}

	// The key follows a renamed Space, and goes with a deleted one.
	if err := tr.Catalog.RenameSpace("acme", "acme-corp"); err != nil {
		t.Fatal(err)
	}
	if got, _ := tr.Catalog.IdentityFor("db"); got != "/k/acme" {
		t.Errorf("after the rename, IdentityFor(db) = %q, want /k/acme", got)
	}
	if err := tr.Catalog.SetSpaceIdentity("globex", "/k/globex"); err != nil {
		t.Fatal(err)
	}
	if err := tr.Catalog.SetSpace("web", "default"); err != nil {
		t.Fatal(err)
	}
	if err := tr.Catalog.DeleteSpace("globex"); err != nil {
		t.Fatal(err)
	}
	if got := tr.Config(t).SpaceIdentities; len(got) != 1 || got["acme-corp"] != "/k/acme" {
		t.Errorf("SpaceIdentities = %v, want only acme-corp's", got)
	}

	if err := tr.Catalog.SetSpaceIdentity("acme-corp", ""); err != nil {
		t.Fatal(err)
	}
	if got, _ := tr.Catalog.IdentityFor("db"); got != "/k/global" {
		t.Errorf("after unsetting, IdentityFor(db) = %q, want the global one", got)
	}
	if err := tr.Catalog.SetSpaceIdentity("nope", "/k"); !errors.Is(err, ErrUnknownSpace) {
		t.Errorf("SetSpaceIdentity(nope) = %v, want ErrUnknownSpace", err)
	}
}
