package workspace

import (
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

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

// catalogRecorder records what a Workspace asks of its Launch seam, and
// through its testCatalog which Connections were recorded as opened.
type catalogRecorder struct {
	*launches
	*testCatalog
}

// endSession delivers the message sess's runner sends when its process exits
// with code, as if the process had just ended.
func endSession(m *Model, sess *Session, code int) {
	m.Update(sessionEndedMsg{sess: sess, r: m.sessions.runner(sess), code: code})
}

// newRecordingModel returns an 80x12 Workspace over entriesCatalog(entries)
// whose fake Launch seam (launches) records each Launch and runs the test
// binary with no tests, a process that exits at once on every platform. It
// fails for the aliases in fail.
func newRecordingModel(t *testing.T, entries []Entry, fail ...string) (*Model, *catalogRecorder) {
	t.Helper()
	return newRecordingTestModel(t, entriesCatalog(t, entries, config.Config{}), fail...)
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
