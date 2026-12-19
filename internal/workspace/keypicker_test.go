package workspace

import (
	"reflect"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/sshctl/sshctl/internal/config"
)

// newKeyModel is a w by h Workspace whose catalog lists two keys, a
// certificate of the second, and the Spaces default (1, active) and acme
// (2), with id_ed25519 the global Selected identity.
func newKeyModel(t *testing.T, w, h int) (*Model, *testCatalog) {
	t.Helper()
	f := entriesCatalog(t, []Entry{{Alias: "staging", Group: "web"}, {Alias: "db", Space: "acme"}}, config.Config{
		Spaces: []config.Space{{Name: "default", Number: 1, Default: true}, {Name: "acme", Number: 2}},
		Groups: []config.Group{{Name: "web"}},
		State: config.State{
			SelectedIdentity: "/home/me/.ssh/id_ed25519",
			Keys:             []string{"/home/me/.ssh/id_ed25519.pub", "/home/me/.ssh/id_work-cert.pub", "/home/me/.ssh/id_work.pub"},
		},
	})
	m, err := New(Options{Catalog: f})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.closeAll)
	m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	return m, f
}

func TestKeyPickerSetsTheActiveSpacesSelectedIdentity(t *testing.T) {
	m, f := newKeyModel(t, 80, 12)
	press(m, text("2")...) // acme
	press(m, text("I")...)
	press(m, keyDown, keyDown) // OpenSSH default, id_ed25519, id_work
	press(m, keyEnter)
	if got, want := identities(t, f), (storedIdentities{"/home/me/.ssh/id_ed25519", map[string]string{"acme": "/home/me/.ssh/id_work"}}); !reflect.DeepEqual(got, want) {
		t.Fatalf("stored identities = %+v, want %+v", got, want)
	}
	if s := screen(m); !strings.Contains(s, "new tabs in space acme use id_work; open tabs keep their key") {
		t.Errorf("status line does not say what changed:\n%s", s)
	}
	if s := m.sessionStatus(); !strings.Contains(s, "key: id_work") {
		t.Errorf("status line = %q, want acme's new key", s)
	}
	press(m, text("1")...) // the default Space keeps the global one
	if s := m.sessionStatus(); !strings.Contains(s, "key: id_ed25519") {
		t.Errorf("status line = %q, want the global key in the default Space", s)
	}
}

func TestKeyPickerSetsTheGlobalSelectedIdentity(t *testing.T) {
	m, f := newKeyModel(t, 80, 12)
	press(m, keyPrefix, text("I")[0])
	press(m, keyDown) // from id_ed25519, the key in use, to id_work
	press(m, text("g")...)
	if got, want := identities(t, f), (storedIdentities{Global: "/home/me/.ssh/id_work"}); !reflect.DeepEqual(got, want) {
		t.Fatalf("stored identities = %+v, want %+v", got, want)
	}
	press(m, text("I")...) // reopened on id_work, now in use
	press(m, keyUp, keyUp) // OpenSSH default
	press(m, text("g")...)
	if got := identities(t, f); !reflect.DeepEqual(got, storedIdentities{}) {
		t.Fatalf("stored identities = %+v, want none", got)
	}
	if s := m.sessionStatus(); !strings.Contains(s, "key: OpenSSH default") {
		t.Errorf("status line = %q, want OpenSSH default", s)
	}
}

func TestKeyPickerOpenSSHDefaultUnsetsTheSpacesKey(t *testing.T) {
	m, f := newKeyModel(t, 80, 12)
	f.edit(t, func(c *config.Config) { c.SpaceIdentities = map[string]string{"acme": "/home/me/.ssh/id_work"} })
	press(m, keyPrefix, text("R")[0])
	press(m, text("2")...)
	press(m, text("I")...)
	press(m, keyUp, keyUp, keyUp) // to the top: OpenSSH default
	press(m, keyEnter)
	if got, want := identities(t, f), (storedIdentities{Global: "/home/me/.ssh/id_ed25519"}); !reflect.DeepEqual(got, want) {
		t.Fatalf("stored identities = %+v, want %+v", got, want)
	}
	if s := m.sessionStatus(); !strings.Contains(s, "key: id_ed25519") {
		t.Errorf("status line = %q, want acme back on the global key", s)
	}
}

func TestKeyPickerClosesWithoutChanges(t *testing.T) {
	for _, k := range []string{"esc", "q", "I"} {
		m, f := newKeyModel(t, 80, 12)
		before := identities(t, f)
		press(m, text("I")...)
		msg := keyEsc
		if k != "esc" {
			msg = text(k)[0]
		}
		press(m, msg)
		if got := identities(t, f); m.mode.modal != nil || !reflect.DeepEqual(got, before) {
			t.Errorf("%s: modal %T, stored identities %+v; want closed, unchanged", k, m.mode.modal, got)
		}
	}
}

func TestKeyPickerGolden(t *testing.T) {
	m, f := newKeyModel(t, 80, 12)
	f.edit(t, func(c *config.Config) { c.SpaceIdentities = map[string]string{"acme": "/home/me/.ssh/id_work"} })
	press(m, keyPrefix, text("R")[0])
	press(m, text("2")...)
	press(m, text("I")...)
	golden(t, "key-picker", m)
}

// storedIdentities is the Selected identities a catalog stores: the global
// one and each Space's own, by how Connections refer to the Space.
type storedIdentities struct {
	Global string
	Spaces map[string]string
}

// identities returns the Selected identities c stores, a Space map with no
// entries as nil.
func identities(t *testing.T, c *testCatalog) storedIdentities {
	t.Helper()
	cfg := c.config(t)
	out := storedIdentities{Global: cfg.SelectedIdentity}
	if len(cfg.SpaceIdentities) > 0 {
		out.Spaces = cfg.SpaceIdentities
	}
	return out
}
