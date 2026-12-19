package workspace

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/sshctl/sshctl/internal/catalog"
	"github.com/sshctl/sshctl/internal/config"
)

const (
	bootstrapOff = "Bootstrap is experimental and off. Turn it on with: sshctl experimental enable bootstrap"
	provisionOff = "Provision is experimental and off. Turn it on with: sshctl experimental enable provision"
)

// offModel is a recording Workspace whose catalog reports off as off.
func offModel(t *testing.T, entries []Entry, off ...string) (*Model, *catalogRecorder) {
	t.Helper()
	m, r := newRecordingModel(t, entries)
	setFeatures(t, r.testCatalog, off...)
	m.reload("", "")
	return m, r
}

// setFeatures turns every Experimental feature on in c's stored config but
// those in off.
func setFeatures(t *testing.T, c *testCatalog, off ...string) {
	t.Helper()
	c.edit(t, func(cfg *config.Config) {
		cfg.Experimental = allFeatures
		for _, feature := range off {
			if err := cfg.Experimental.Set(feature, false); err != nil {
				t.Fatal(err)
			}
		}
	})
}

func TestPrefixIRefusesWhileBootstrapIsOff(t *testing.T) {
	m, r := offModel(t, []Entry{{Alias: "alpha"}}, catalog.FeatureBootstrap)
	press(m, keyPrefix, text("i")[0])
	if len(r.calls) != 0 || m.st.Active() != nil {
		t.Fatalf("Command calls = %v active = %+v, want no tab", r.calls, m.st.Active())
	}
	if m.status != bootstrapOff || !m.statusErr {
		t.Errorf("status = %q (err %v), want %q", m.status, m.statusErr, bootstrapOff)
	}
}

func TestPrefixPRefusesWhileProvisionIsOff(t *testing.T) {
	m, r := offModel(t, []Entry{{Alias: "alpha"}}, catalog.FeatureProvision)
	press(m, keyPrefix, text("p")[0])
	if c := m.confirm(); c != nil {
		t.Fatalf("asked %q, want a refusal", c.question)
	}
	if len(r.calls) != 0 || m.st.Active() != nil {
		t.Fatalf("Command calls = %v active = %+v, want no tab", r.calls, m.st.Active())
	}
	if m.status != provisionOff || !m.statusErr {
		t.Errorf("status = %q (err %v), want %q", m.status, m.statusErr, provisionOff)
	}
}

func TestSaveAndBootstrapKeepsTheFormOpenWhileBootstrapIsOff(t *testing.T) {
	m, r := offModel(t, []Entry{{Alias: "alpha"}}, catalog.FeatureBootstrap)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	press(m, text("a")...)
	if !strings.Contains(screen(m), "^O save and Bootstrap (experimental, off)") {
		t.Fatalf("form does not mark Ctrl+O off:\n%s", screen(m))
	}
	fill(m, "api", "10.0.0.9")
	press(m, keyCtrlO)
	if m.form() == nil || len(r.saves) != 0 || len(r.calls) != 0 {
		t.Fatalf("form = %v saves = %v calls = %v, want the form open and nothing saved", m.form() != nil, r.saves, r.calls)
	}
	if m.form().err != bootstrapOff {
		t.Errorf("form error = %q, want %q", m.form().err, bootstrapOff)
	}
	press(m, keyCtrlS)
	if !slices.Equal(r.saves, []string{"→api"}) || len(r.calls) != 0 {
		t.Errorf("Ctrl+S saves = %v calls = %v, want api saved without Bootstrap", r.saves, r.calls)
	}
}

func TestHelpScreenSaysWhichExperimentalFeaturesAreOff(t *testing.T) {
	for _, tt := range []struct {
		off  []string
		want string
	}{
		{nil, "bootstrap / provision in its own tab"},
		{[]string{catalog.FeatureBootstrap, catalog.FeatureProvision}, "bootstrap / provision in its own tab (experimental, off)"},
		{[]string{catalog.FeatureProvision}, "bootstrap / provision in its own tab (provision off)"},
	} {
		m, _ := offModel(t, nil, tt.off...)
		m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
		press(m, keyPrefix, text("?")[0])
		var line string
		for _, l := range helpScreenLines(m) {
			if strings.Contains(l, "^B i/p") {
				line = strings.TrimSpace(ansi.Strip(l))
			}
		}
		if !strings.HasSuffix(line, tt.want) {
			t.Errorf("off %v: help line = %q, want it to end in %q", tt.off, line, tt.want)
		}
	}
}

func TestReloadPicksUpAFeatureTurnedOn(t *testing.T) {
	m, r := offModel(t, []Entry{{Alias: "alpha"}}, catalog.FeatureBootstrap)
	setFeatures(t, r.testCatalog)
	press(m, keyPrefix, text("R")[0])
	press(m, keyPrefix, text("i")[0])
	if want := (commandCall{"alpha", bootstrapLaunch}); len(r.calls) != 1 || r.calls[0] != want {
		t.Fatalf("Command calls = %v, want [%v]", r.calls, want)
	}
}

// TestBindingsRefuseWhileTheirFeatureIsOff presses every key that declares
// an Experimental feature, in each context it is bound in, with that
// feature off: dispatch refuses with Experimental.Check's message and runs
// nothing, so no handler has to check the feature itself.
func TestBindingsRefuseWhileTheirFeatureIsOff(t *testing.T) {
	pressed := 0
	for _, b := range bindings {
		for ctx, bound := range b.keys {
			for _, bk := range bound {
				for _, feature := range bk.features {
					pressed++
					name := fmt.Sprintf("%s/%d/%s", bk.key, ctx, feature)
					m, r := offModel(t, []Entry{{Alias: "alpha"}, {Alias: "beta", Group: "g"}}, feature)
					m.st.SetCursor("beta")
					before := r.config(t)
					key := text(bk.key)
					if len(key) != 1 {
						t.Fatalf("%s: extend this test to press %q", name, bk.key)
					}
					switch keyContext(ctx) {
					case inPrefix:
						press(m, keyPrefix, key[0])
					case inList:
						m.focus = focusList
						press(m, key[0])
					default:
						t.Fatalf("%s: extend this test to press keys in context %d", name, ctx)
					}
					var snap catalog.Experimental
					_ = snap.Set(feature, false)
					want := snap.Check(feature).Error()
					if m.status != want || !m.statusErr {
						t.Errorf("%s: status = %q (err %v), want %q", name, m.status, m.statusErr, want)
					}
					after := r.config(t)
					if len(r.calls) != 0 || m.st.Active() != nil || m.mode.modal != nil || !reflect.DeepEqual(after.Spaces, before.Spaces) || !reflect.DeepEqual(after.Groups, before.Groups) {
						t.Errorf("%s: calls %v active %+v modal %T, want nothing run", name, r.calls, m.st.Active(), m.mode.modal)
					}
				}
			}
		}
	}
	if pressed == 0 {
		t.Fatal("no key declares an Experimental feature")
	}
}
