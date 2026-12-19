package workspace

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/sshctl/sshctl/internal/catalog"
	"github.com/sshctl/sshctl/internal/catalog/catalogtest"
	"github.com/sshctl/sshctl/internal/config"
	"github.com/sshctl/sshctl/internal/launch"
	"github.com/sshctl/sshctl/internal/network"
	"github.com/sshctl/sshctl/internal/openssh"
)

type commandCall struct {
	alias  string
	launch Launch
}

// fakeCatalog stands in for the Connection catalog. Snapshot lists entries
// (with identity and startCollapsed) or fails with loadErr. It has the
// default Space, then spaces, with activeSpace active and spaceGroups as
// their Groups; SetActiveSpace records and changes activeSpace. It records every
// call, fails SetGroup while failGroup is set, fails each Save with the next
// error in saveErrs, and otherwise lists the saved Spec as it is (or drops
// the deleted alias) on the next Snapshot. RecordOpen puts the alias first
// in history, which History returns. Snapshot reports include, the
// Include ssh_config lacks, until AddInclude is called. ProvisionRepo fails
// with provision[alias], or returns a repo. The catalog's own rules are
// tested in internal/catalog.
type fakeCatalog struct {
	entries        []Entry
	groups         []string // the default Space's stored Group names, in order
	spaces         []Space  // the Spaces other than the default Space, in order
	defaultName    string   // the default Space's name; "" reads as "default"
	defaultAt      int      // the default Space's index among all Spaces, which numbers it
	defaultNumber  int      // the default Space's number, once numbered
	numbered       bool     // whether the Spaces have their numbers
	spaceGroups    []Group  // the other Spaces' Groups
	activeSpace    string
	identity       string
	spaceKeys      map[string]string // SpaceIdentities
	keys           []string          // what Keys lists
	identityOps    []string          // "global key" or "space name key", one per SetIdentity or SetSpaceIdentity
	startCollapsed []string
	loadErr        error
	failGroup      bool
	include        *IncludeError
	provision      map[string]error // ProvisionRepo's error per alias
	history        []string         // History, most recent first
	// off lists the Experimental features Snapshot reports off; every
	// other one is on, so tests of Bootstrap, Provision and Network need
	// not turn them on.
	off []string

	loads     int
	opened    []string    // RecordOpen aliases
	moves     [][2]string // SetGroup alias, group
	collapsed [][]string  // SetCollapsed groups
	saves     []string    // "old→alias", one per Save
	specs     []Spec
	deletes   []string
	includes  int
	saveErrs  []error

	groupMoves   [][2]any // MoveGroup name, position
	moveGroupErr error
	groupOps     []string // "add x", "rename x→y", "delete x", one per Group call
	groupErr     error    // returned by the next Group call, which then changes nothing
	groupSpaces  []string // the Space of each Group call
	activeSaves  []string // SetActiveSpace spaces
	spaceOps     []string // "add x", "add x at 3", "rename x→y", "delete x", "move x 2", one per Space call
	spaceErr     error    // returned by the next Space call, which then changes nothing

	// groupColors and spaceColors are the Indicator colors Snapshot gives
	// Groups, by catalog.CollapsedKey, and Spaces, by how Connections refer
	// to them; SetGroupColor and SetSpaceColor change them and record
	// "group x red" or "space x none" in colorOps.
	groupColors map[string]string
	spaceColors map[string]string
	colorOps    []string

	// updateCheck is the last Update check UpdateCheck returns;
	// RecordUpdateCheck replaces it and records it in updateChecks.
	updateCheck  *config.UpdateCheck
	updateChecks []config.UpdateCheck

	// networks are the Networks Snapshot lists; groupNetworks and
	// spaceNetworks what Groups (by catalog.CollapsedKey) and Spaces (by
	// how Connections refer to them) choose. SetGroupNetwork and
	// SetSpaceNetwork change them and record "group x acme" or "space x
	// none" in networkOps.
	networks      []catalog.Network
	groupNetworks map[string]string
	spaceNetworks map[string]string
	networkOps    []string
}

func (f *fakeCatalog) SetGroupNetwork(space, group, choice string) error {
	f.networkOps = append(f.networkOps, "group "+catalog.CollapsedKey(space, group)+" "+cmp.Or(choice, "inherit"))
	if f.groupNetworks == nil {
		f.groupNetworks = map[string]string{}
	}
	f.groupNetworks[catalog.CollapsedKey(space, group)] = choice
	return nil
}

func (f *fakeCatalog) SetSpaceNetwork(space, choice string) error {
	f.networkOps = append(f.networkOps, "space "+space+" "+cmp.Or(choice, "none"))
	ref, ok := catalog.Snapshot{Spaces: f.allSpaces()}.SpaceRef(space)
	if !ok {
		return catalog.ErrUnknownSpace
	}
	if f.spaceNetworks == nil {
		f.spaceNetworks = map[string]string{}
	}
	f.spaceNetworks[ref] = choice
	return nil
}

func (f *fakeCatalog) SetGroupColor(space, group, color string) error {
	f.colorOps = append(f.colorOps, "group "+catalog.CollapsedKey(space, group)+" "+cmp.Or(color, "none"))
	if f.groupColors == nil {
		f.groupColors = map[string]string{}
	}
	f.groupColors[catalog.CollapsedKey(space, group)] = color
	return nil
}

func (f *fakeCatalog) SetSpaceColor(space, color string) error {
	f.colorOps = append(f.colorOps, "space "+space+" "+cmp.Or(color, "none"))
	ref, ok := catalog.Snapshot{Spaces: f.allSpaces()}.SpaceRef(space)
	if !ok {
		return catalog.ErrUnknownSpace
	}
	if f.spaceColors == nil {
		f.spaceColors = map[string]string{}
	}
	f.spaceColors[ref] = color
	return nil
}

// spaceOp records op and returns spaceErr, once.
func (f *fakeCatalog) spaceOp(op string) error {
	f.spaceOps = append(f.spaceOps, op)
	err := f.spaceErr
	f.spaceErr = nil
	return err
}

// number gives the Spaces their numbers the first time, as Load migrates
// a Version 4 config: the default Space sits at defaultAt among spaces,
// and each Space without a number takes the lowest free one, in that order,
// while there is one.
func (f *fakeCatalog) number() {
	if f.numbered {
		return
	}
	f.numbered = true
	all := slices.Insert(slices.Clone(f.spaces), f.defaultAt, Space{Default: true, Number: f.defaultNumber})
	for i := range all {
		if all[i].Number == 0 {
			all[i].Number = catalog.Snapshot{Spaces: all}.FreeSpaceNumber()
		}
	}
	f.spaces = nil
	for _, s := range all {
		if s.Default {
			f.defaultNumber = s.Number
		} else {
			f.spaces = append(f.spaces, s)
		}
	}
}

// allSpaces returns every Space, the default Space among them, in number
// order, any without a number last.
func (f *fakeCatalog) allSpaces() []Space {
	f.number()
	name := f.defaultName
	if name == "" {
		name = "default"
	}
	all := append([]Space{{Name: name, Number: f.defaultNumber, Default: true}}, f.spaces...)
	order := func(s Space) int {
		if s.Number == 0 {
			return catalog.MaxSpaces + 1
		}
		return s.Number
	}
	slices.SortStableFunc(all, func(a, b Space) int { return order(a) - order(b) })
	return all
}

// spaceIndex returns the index in spaces of the Space name, or -1 (also for
// the default Space, which spaces does not hold).
func (f *fakeCatalog) spaceIndex(name string) int {
	return slices.IndexFunc(f.spaces, func(s Space) bool { return s.Name == name })
}

// numberOf points at the number of the Space name, the default Space too,
// or is nil when there is no such Space.
func (f *fakeCatalog) numberOf(name string) *int {
	f.number()
	if i := f.spaceIndex(name); i >= 0 {
		return &f.spaces[i].Number
	}
	if s := f.allSpaces(); slices.ContainsFunc(s, func(s Space) bool { return s.Default && s.Name == name }) {
		return &f.defaultNumber
	}
	return nil
}

// numberedSpace returns the number pointer of the Space with number n, or
// nil.
func (f *fakeCatalog) numberedSpace(n int) *int {
	if s, ok := (catalog.Snapshot{Spaces: f.allSpaces()}).SpaceNumbered(n); ok {
		return f.numberOf(s.Name)
	}
	return nil
}

// AddSpace adds name with the lowest free number.
func (f *fakeCatalog) AddSpace(name string) error {
	if err := f.spaceOp("add " + name); err != nil {
		return err
	}
	n := catalog.Snapshot{Spaces: f.allSpaces()}.FreeSpaceNumber()
	if n == 0 {
		return catalog.ErrSpacesFull
	}
	f.spaces = append(f.spaces, Space{Name: name, Number: n})
	return nil
}

// AddSpaceAt adds name with the number n, refusing a taken one.
func (f *fakeCatalog) AddSpaceAt(name string, n int) error {
	if err := f.spaceOp(fmt.Sprintf("add %s at %d", name, n)); err != nil {
		return err
	}
	if f.numberedSpace(n) != nil {
		return catalog.ErrSpaceNumberTaken
	}
	f.spaces = append(f.spaces, Space{Name: name, Number: n})
	return nil
}

// RenameSpace renames a Space after the default Space, moving its Groups,
// Connections and active state with it, as the catalog does.
func (f *fakeCatalog) RenameSpace(old, name string) error {
	if err := f.spaceOp("rename " + old + "→" + name); err != nil {
		return err
	}
	i := f.spaceIndex(old)
	if i < 0 {
		f.defaultName = name // Connections refer to the default Space as ""
		return nil
	}
	f.spaces[i].Name = name
	for j := range f.spaceGroups {
		if f.spaceGroups[j].Space == old {
			f.spaceGroups[j].Space = name
		}
	}
	for j := range f.entries {
		if f.entries[j].Space == old {
			f.entries[j].Space = name
		}
	}
	if f.activeSpace == old {
		f.activeSpace = name
	}
	return nil
}

func (f *fakeCatalog) DeleteSpace(name string) error {
	if err := f.spaceOp("delete " + name); err != nil {
		return err
	}
	if i := f.spaceIndex(name); i >= 0 {
		f.spaces = slices.Delete(f.spaces, i, i+1)
	}
	if f.activeSpace == name {
		f.activeSpace = ""
	}
	return nil
}

// MoveSpace gives the Space name, the default Space too, the number n,
// swapping with the Space that has it.
func (f *fakeCatalog) MoveSpace(name string, n int) error {
	if err := f.spaceOp(fmt.Sprintf("move %s %d", name, n)); err != nil {
		return err
	}
	num := f.numberOf(name)
	if num == nil || n < 1 || n > catalog.MaxSpaces {
		return errors.New("bad space move")
	}
	if other := f.numberedSpace(n); other != nil {
		if *num == 0 {
			return catalog.ErrSpaceNumberTaken
		}
		*other = *num
	}
	*num = n
	return nil
}

func (f *fakeCatalog) Snapshot() (Snapshot, error) {
	f.loads++
	snap := Snapshot{Entries: append([]Entry(nil), f.entries...), Identity: f.identity, SpaceIdentities: f.spaceKeys, Collapsed: f.startCollapsed, ActiveSpace: f.activeSpace}
	snap.Spaces = f.allSpaces()
	for _, feature := range []string{catalog.FeatureBootstrap, catalog.FeatureProvision, catalog.FeatureNetwork} {
		if err := snap.Experimental.Set(feature, !slices.Contains(f.off, feature)); err != nil {
			panic(err)
		}
	}
	for _, g := range f.groups {
		snap.Groups = append(snap.Groups, catalog.Group{Name: g})
	}
	snap.Groups = append(snap.Groups, f.spaceGroups...)
	for i, g := range snap.Groups {
		snap.Groups[i].Color = f.groupColors[catalog.CollapsedKey(g.Space, g.Name)]
		snap.Groups[i].Network = f.groupNetworks[catalog.CollapsedKey(g.Space, g.Name)]
	}
	for i, s := range snap.Spaces {
		ref, _ := snap.SpaceRef(s.Name)
		snap.Spaces[i].Color = f.spaceColors[ref]
		snap.Spaces[i].Network = f.spaceNetworks[ref]
	}
	snap.Networks = slices.Clone(f.networks)
	if f.includes == 0 {
		snap.Include = f.include
	}
	return snap, f.loadErr
}

func (f *fakeCatalog) RecordOpen(alias string) error {
	f.opened = append(f.opened, alias)
	f.history = append([]string{alias}, slices.DeleteFunc(f.history, func(a string) bool { return a == alias })...)
	return nil
}

func (f *fakeCatalog) History() ([]string, error) { return slices.Clone(f.history), nil }

func (f *fakeCatalog) UpdateCheck() (*config.UpdateCheck, error) { return f.updateCheck, nil }

func (f *fakeCatalog) RecordUpdateCheck(latest string, at time.Time) error {
	c := config.UpdateCheck{CheckedAt: at, Latest: latest}
	f.updateChecks = append(f.updateChecks, c)
	f.updateCheck = &c
	return nil
}

func (f *fakeCatalog) SetGroup(alias, group string) error {
	if f.failGroup {
		return errors.New("disk full")
	}
	f.moves = append(f.moves, [2]string{alias, group})
	return nil
}

func (f *fakeCatalog) SetCollapsed(groups []string) error {
	f.collapsed = append(f.collapsed, groups)
	return nil
}

func (f *fakeCatalog) Save(old string, s Spec) error {
	f.saves = append(f.saves, old+"→"+s.Alias)
	f.specs = append(f.specs, s)
	if len(f.saveErrs) > 0 {
		err := f.saveErrs[0]
		f.saveErrs = f.saveErrs[1:]
		if err != nil {
			return err
		}
	}
	f.entries = slices.DeleteFunc(f.entries, func(e Entry) bool { return e.Alias == old })
	f.entries = append(f.entries, Entry{Alias: s.Alias, Description: s.Description, Space: s.Space, Group: s.Group, Managed: s.Managed, Host: s.Host, Tunnels: s.Tunnels})
	return nil
}

func (f *fakeCatalog) Delete(alias string) error {
	f.deletes = append(f.deletes, alias)
	f.entries = slices.DeleteFunc(f.entries, func(e Entry) bool { return e.Alias == alias })
	return nil
}

func (f *fakeCatalog) AddInclude() error { f.includes++; return nil }

func (f *fakeCatalog) SetActiveSpace(space string) error {
	f.activeSaves = append(f.activeSaves, space)
	f.activeSpace = space
	return nil
}

// MoveGroup records the call and, unless moveGroupErr is set, puts name at
// position (from 1) in groups.
func (f *fakeCatalog) MoveGroup(_, name string, position int) error {
	f.groupMoves = append(f.groupMoves, [2]any{name, position})
	if f.moveGroupErr != nil {
		return f.moveGroupErr
	}
	i := slices.Index(f.groups, name)
	if i < 0 || position < 1 || position > len(f.groups) {
		return errors.New("bad group move")
	}
	f.groups = slices.Insert(slices.Delete(f.groups, i, i+1), position-1, name)
	return nil
}

// groupOp records op on space's Group and returns groupErr, once.
func (f *fakeCatalog) groupOp(space, op string) error {
	f.groupOps = append(f.groupOps, op)
	f.groupSpaces = append(f.groupSpaces, space)
	err := f.groupErr
	f.groupErr = nil
	return err
}

func (f *fakeCatalog) AddGroup(space, name string) error {
	if err := f.groupOp(space, "add "+name); err != nil {
		return err
	}
	f.groups = append(f.groups, name)
	return nil
}

func (f *fakeCatalog) RenameGroup(space, old, name string) error {
	if err := f.groupOp(space, "rename "+old+"→"+name); err != nil {
		return err
	}
	f.regroup(old, name)
	return nil
}

func (f *fakeCatalog) DeleteGroup(space, name string) error {
	if err := f.groupOp(space, "delete "+name); err != nil {
		return err
	}
	f.regroup(name, "")
	return nil
}

// regroup renames the Group old to name, or deletes it when name is "",
// moving its members with it.
func (f *fakeCatalog) regroup(old, name string) {
	if i := slices.Index(f.groups, old); i >= 0 {
		if name == "" {
			f.groups = slices.Delete(f.groups, i, i+1)
		} else {
			f.groups[i] = name
		}
	}
	for i := range f.entries {
		if f.entries[i].Group == old {
			f.entries[i].Group = name
		}
	}
}

func (f *fakeCatalog) Keys() ([]string, error) { return f.keys, nil }

func (f *fakeCatalog) SetIdentity(key string) error {
	f.identityOps = append(f.identityOps, "global "+key)
	f.identity = key
	return nil
}

// SetSpaceIdentity sets, or with key "" unsets, the Space name's own key,
// keyed as Connections refer to the Space ("" for the default Space).
func (f *fakeCatalog) SetSpaceIdentity(name, key string) error {
	f.identityOps = append(f.identityOps, "space "+name+" "+key)
	ref := name
	if f.spaceIndex(name) < 0 {
		ref = ""
	}
	if key == "" {
		delete(f.spaceKeys, ref)
		return nil
	}
	if f.spaceKeys == nil {
		f.spaceKeys = map[string]string{}
	}
	f.spaceKeys[ref] = key
	return nil
}

func (f *fakeCatalog) ProvisionRepo(alias string) (string, error) {
	if err := f.provision[alias]; err != nil {
		return "", err
	}
	return "https://example.com/dotfiles.git", nil
}

// testCatalog is the real Connection catalog over a catalogtest tree, so
// Workspace tests run against the catalog's own rules rather than a copy of
// them. It adds only what tests inject or record: Snapshot fails with
// loadErr while it is set and counts loads; the next Space operation (add,
// add at, rename, delete, move) fails with spaceErr and the next Group
// operation (add, rename, delete) with groupErr, each changing nothing;
// SetGroup fails with setGroupErr and MoveGroup with moveGroupErr while
// they are set, changing nothing; SetCollapsed records the Groups of each
// call in collapsed. RecordOpen records the alias in opened. Save records "old→alias" in saves
// and fails with the next error in saveErrs, changing nothing (a nil one
// saves); Snapshot reports include, the Include ssh_config lacks, until
// AddInclude, which counts its calls in includes. Tests declare their
// Connections as Host blocks and their Spaces, Groups, colors and Networks
// as a stored config.Config.
type testCatalog struct {
	*catalog.Catalog
	tree *catalogtest.Tree

	loadErr  error
	loads    int
	spaceErr error
	groupErr error
	opened   []string
	saveErrs []error
	saves    []string
	include  *IncludeError
	includes int

	setGroupErr  error
	moveGroupErr error
	collapsed    [][]string
}

func (c *testCatalog) SetGroup(alias, group string) error {
	if c.setGroupErr != nil {
		return c.setGroupErr
	}
	return c.Catalog.SetGroup(alias, group)
}

func (c *testCatalog) MoveGroup(space, name string, position int) error {
	if c.moveGroupErr != nil {
		return c.moveGroupErr
	}
	return c.Catalog.MoveGroup(space, name, position)
}

func (c *testCatalog) SetCollapsed(groups []string) error {
	c.collapsed = append(c.collapsed, groups)
	return c.Catalog.SetCollapsed(groups)
}

// newTestCatalog returns a testCatalog over an ssh_config holding hosts and
// a sshctl config holding cfg.
func newTestCatalog(t testing.TB, hosts string, cfg config.Config) *testCatalog {
	t.Helper()
	tr := catalogtest.NewTree(t, hosts, cfg)
	return &testCatalog{Catalog: tr.Catalog, tree: tr}
}

// entriesCatalog returns a testCatalog listing entries over the stored cfg,
// every Experimental feature on when cfg turns none on: each Connection not
// Orphaned has a Host block, in sshctl's hosts file with its Host when it is
// Managed and a bare one in the user's ssh_config otherwise, and each with a
// description, Space, Group or Tunnels has them stored. Load adds the Spaces
// and Groups they name that cfg does not.
func entriesCatalog(t testing.TB, entries []Entry, cfg config.Config) *testCatalog {
	t.Helper()
	var hosts string
	var managed []Entry
	for _, e := range entries {
		switch {
		case e.Orphaned:
		case e.Managed:
			managed = append(managed, e)
		default:
			hosts += hostBlocks(e.Alias)
		}
		if e.Description != "" || e.Space != "" || e.Group != "" || len(e.Tunnels) > 0 || e.Orphaned {
			if cfg.Connections == nil {
				cfg.Connections = map[string]config.Connection{}
			}
			cfg.Connections[e.Alias] = config.Connection{Alias: e.Alias, Description: e.Description, Space: e.Space, Group: e.Group, Tunnels: e.Tunnels}
		}
	}
	if cfg.Experimental == (config.Experimental{}) {
		cfg.Experimental = allFeatures
	}
	c := newTestCatalog(t, hosts, cfg)
	for _, e := range managed {
		if err := c.tree.SSH.SaveHost("", openssh.Host{Alias: e.Alias, Endpoint: e.Host}); err != nil {
			t.Fatal(err)
		}
	}
	return c
}

// orphan takes alias's bare Host block out of the user's ssh_config, as
// another terminal would, keeping its sshctl metadata (a description when
// it has none), so alias is an Orphaned connection.
func (c *testCatalog) orphan(t testing.TB, alias string) {
	t.Helper()
	c.edit(t, func(cfg *config.Config) {
		if _, ok := cfg.Connections[alias]; !ok {
			if cfg.Connections == nil {
				cfg.Connections = map[string]config.Connection{}
			}
			cfg.Connections[alias] = config.Connection{Alias: alias, Description: "gone"}
		}
	})
	path := c.tree.SSH.SSHConfig
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(data), "\n")
	lines = slices.DeleteFunc(lines, func(l string) bool { return l == "Host "+alias })
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")), 0o600); err != nil {
		t.Fatal(err)
	}
}

// setHosts replaces the user's own Host blocks in ssh_config with hosts, as
// another terminal would.
func (c *testCatalog) setHosts(t testing.TB, hosts string) {
	t.Helper()
	if err := os.WriteFile(c.tree.SSH.SSHConfig, []byte(openssh.IncludeLine+"\n"+hosts), 0o600); err != nil {
		t.Fatal(err)
	}
}

// conns returns the Connections c lists at each call, for launches.conns.
func (c *testCatalog) conns(t testing.TB) func() []Entry {
	return func() []Entry {
		snap, err := c.Catalog.Snapshot() // not counted as a load
		if err != nil {
			t.Error(err)
		}
		return snap.Entries
	}
}

// spec returns alias as c lists it now, as a Spec, and whether c lists it.
func (c *testCatalog) spec(t testing.TB, alias string) (Spec, bool) {
	t.Helper()
	snap, err := c.Catalog.Snapshot() // not counted as a load
	if err != nil {
		t.Fatal(err)
	}
	e, ok := snap.Entry(alias)
	if !ok {
		return Spec{}, false
	}
	return catalog.SpecFor(e), true
}

// hostBlocks is ssh_config text with a bare Host block per alias.
func hostBlocks(aliases ...string) string {
	var out string
	for _, a := range aliases {
		out += "Host " + a + "\n"
	}
	return out
}

// allFeatures turns every Experimental feature on.
var allFeatures = config.Experimental{Bootstrap: true, Provision: true, Network: true}

// config returns the sshctl config as it is stored now.
func (c *testCatalog) config(t testing.TB) *config.Config {
	t.Helper()
	return c.tree.Config(t)
}

// edit changes the stored sshctl config, as another terminal would.
func (c *testCatalog) edit(t testing.TB, change func(*config.Config)) {
	t.Helper()
	cfg := c.config(t)
	change(cfg)
	c.tree.Seed(t, cfg)
}

func (c *testCatalog) Snapshot() (Snapshot, error) {
	c.loads++
	if c.loadErr != nil {
		return Snapshot{}, c.loadErr
	}
	snap, err := c.Catalog.Snapshot()
	if c.includes == 0 && c.include != nil {
		snap.Include = c.include
	}
	return snap, err
}

func (c *testCatalog) Save(old string, s Spec) error {
	c.saves = append(c.saves, old+"→"+s.Alias)
	if len(c.saveErrs) > 0 {
		err := c.saveErrs[0]
		c.saveErrs = c.saveErrs[1:]
		if err != nil {
			return err
		}
	}
	return c.Catalog.Save(old, s)
}

func (c *testCatalog) AddInclude() error {
	c.includes++
	return c.Catalog.AddInclude()
}

func (c *testCatalog) RecordOpen(alias string) error {
	c.opened = append(c.opened, alias)
	return c.Catalog.RecordOpen(alias)
}

// spaceFails returns spaceErr, once.
func (c *testCatalog) spaceFails() error {
	err := c.spaceErr
	c.spaceErr = nil
	return err
}

// groupFails returns groupErr, once.
func (c *testCatalog) groupFails() error {
	err := c.groupErr
	c.groupErr = nil
	return err
}

func (c *testCatalog) AddSpace(name string) error {
	if err := c.spaceFails(); err != nil {
		return err
	}
	return c.Catalog.AddSpace(name)
}

func (c *testCatalog) AddSpaceAt(name string, n int) error {
	if err := c.spaceFails(); err != nil {
		return err
	}
	return c.Catalog.AddSpaceAt(name, n)
}

func (c *testCatalog) RenameSpace(old, name string) error {
	if err := c.spaceFails(); err != nil {
		return err
	}
	return c.Catalog.RenameSpace(old, name)
}

func (c *testCatalog) DeleteSpace(name string) error {
	if err := c.spaceFails(); err != nil {
		return err
	}
	return c.Catalog.DeleteSpace(name)
}

func (c *testCatalog) MoveSpace(name string, n int) error {
	if err := c.spaceFails(); err != nil {
		return err
	}
	return c.Catalog.MoveSpace(name, n)
}

func (c *testCatalog) AddGroup(space, name string) error {
	if err := c.groupFails(); err != nil {
		return err
	}
	return c.Catalog.AddGroup(space, name)
}

func (c *testCatalog) RenameGroup(space, old, name string) error {
	if err := c.groupFails(); err != nil {
		return err
	}
	return c.Catalog.RenameGroup(space, old, name)
}

func (c *testCatalog) DeleteGroup(space, name string) error {
	if err := c.groupFails(); err != nil {
		return err
	}
	return c.Catalog.DeleteGroup(space, name)
}

// launches is the fake Launch seam (Options.Launch). It refuses as the
// Launch module does, from the Connections conns lists: an Orphaned
// connection, a Connection with no Tunnels for a tunnel, and an alias that
// is no Connection except for a login. The Network an alias needs is in
// networks; Wait probes each one a Launch needs once, counting probes, and
// refuses the aliases that need one up says is down (nil up: every one
// answers) with a *network.DownError. Every other alias Wait records in
// calls, with its Launch, and gives argv(alias), by default the test binary
// with no tests, a process that exits at once on every platform; the
// aliases in fail it refuses with "no route to host" instead.
type launches struct {
	conns    func() []Entry
	argv     func(alias string) []string
	fail     []string
	networks map[string]network.Network
	up       func(network.Network) bool
	probes   int
	calls    []commandCall
}

func (f *launches) Plan(aliases []string, l Launch) (LaunchPlan, error) {
	entries := f.conns()
	rs := make([]LaunchResult, len(aliases))
	needs := map[int]network.Network{}
	var nets []network.Network
	for i, alias := range aliases {
		rs[i].Alias = alias
		j := slices.IndexFunc(entries, func(e Entry) bool { return e.Alias == alias })
		switch {
		case j < 0 && (l.Action != "" || l.Kind == LaunchTunnel):
			rs[i].Err = &launch.Refusal{Alias: alias, Err: launch.ErrNotAConnection}
		case j < 0:
		case entries[j].Orphaned:
			rs[i].Err = &launch.Refusal{Alias: alias, Err: launch.ErrOrphaned}
		case l.Action == "" && l.Kind == LaunchTunnel && len(entries[j].Tunnels) == 0:
			rs[i].Err = &launch.Refusal{Alias: alias, Err: launch.ErrNoTunnels}
		default:
			if n, ok := f.networks[alias]; ok {
				needs[i] = n
				if !slices.Contains(nets, n) {
					nets = append(nets, n)
				}
			}
		}
	}
	var names []string
	for _, n := range nets {
		names = append(names, n.Name)
	}
	return LaunchPlan{Networks: names, Wait: func() []LaunchResult {
		down := map[string]bool{}
		for _, n := range nets {
			f.probes++
			down[n.Name] = f.up != nil && !f.up(n)
		}
		out := slices.Clone(rs)
		for i := range out {
			alias := out[i].Alias
			if n, ok := needs[i]; ok && down[n.Name] {
				out[i].Err = &network.DownError{Alias: alias, Network: n, Err: errors.New("timeout")}
			}
			if out[i].Err != nil {
				continue
			}
			f.calls = append(f.calls, commandCall{alias, l})
			switch {
			case slices.Contains(f.fail, alias):
				out[i].Err = errors.New("no route to host")
			case f.argv != nil:
				out[i].Argv = f.argv(alias)
			default:
				out[i].Argv = []string{os.Args[0], "-test.run=^$"}
			}
		}
		return out
	}}, nil
}

// started returns the aliases Wait gave an argv or a failure, in order.
func (f *launches) started() []string {
	var out []string
	for _, c := range f.calls {
		out = append(out, c.alias)
	}
	return out
}

// launchArgv plans l for alias through m's Launch seam and waits, as the
// Workspace does before it starts a process: the argv, or the refusal.
func launchArgv(m *Model, alias string, l Launch) ([]string, error) {
	p, err := m.opts.Launch.Plan([]string{alias}, l)
	if err != nil {
		return nil, err
	}
	r := p.Wait()[0]
	return r.Argv, r.Err
}

// openTab opens a tab for alias running what the Launch seam gives for l.
func openTab(t *testing.T, m *Model, alias string, l Launch) *Session {
	t.Helper()
	argv, err := launchArgv(m, alias, l)
	if err != nil {
		t.Fatal(err)
	}
	sess, err := m.sessions.open(alias, l, argv)
	if err != nil {
		t.Fatal(err)
	}
	return sess
}

// reconnectTab reconnects sess with what the Launch seam gives for its
// Launch, as m.reconnect does once the plan answers.
func reconnectTab(m *Model, sess *Session) error {
	var argv []string
	if c := m.st.connectionOf(sess); c != nil {
		var err error
		if argv, err = launchArgv(m, c.Alias, sess.Launch); err != nil {
			return err
		}
	}
	return m.sessions.reconnect(sess, argv)
}

// recorder records what a Workspace asks of its Launch seam, and through
// its fakeCatalog which Connections were recorded as opened.
type recorder struct {
	*launches
	*fakeCatalog
}

// catalogRecorder is a recorder over a testCatalog.
type catalogRecorder struct {
	*launches
	*testCatalog
}

// endSession delivers the message sess's runner sends when its process exits
// with code, as if the process had just ended.
func endSession(m *Model, sess *Session, code int) {
	m.Update(sessionEndedMsg{sess: sess, r: m.sessions.runner(sess), code: code})
}

// newRecordingModel returns an 80x12 Workspace over entriesCatalog's
// entries whose fake
// Launch seam (launches) records each Launch and runs the test binary with
// no tests, a process that exits at once on every platform. It fails for the
// aliases in fail.
func newRecordingModel(t *testing.T, entries []Entry, fail ...string) (*Model, *catalogRecorder) {
	t.Helper()
	return newRecordingTestModel(t, entriesCatalog(t, entries, config.Config{}), fail...)
}

// newRecordingCatalogModel is newRecordingModel over the catalog f.
func newRecordingCatalogModel(t *testing.T, f *fakeCatalog, fail ...string) (*Model, *recorder) {
	t.Helper()
	r := &recorder{launches: &launches{conns: func() []Entry { return f.entries }, fail: fail}, fakeCatalog: f}
	return newLaunchModel(t, f, r.launches), r
}

// newRecordingTestModel is newRecordingModel over the testCatalog c.
func newRecordingTestModel(t *testing.T, c *testCatalog, fail ...string) (*Model, *catalogRecorder) {
	t.Helper()
	r := &catalogRecorder{launches: &launches{conns: c.conns(t), fail: fail}, testCatalog: c}
	return newLaunchModel(t, c, r.launches), r
}

// newLaunchModel returns an 80x12 Workspace over c whose Launch seam is l.
func newLaunchModel(t *testing.T, c Catalog, l Launcher) *Model {
	t.Helper()
	m, err := New(Options{Catalog: c, Launch: l})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.closeAll)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 12})
	return m
}
