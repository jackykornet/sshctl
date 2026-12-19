package workspace

import (
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/sshctl/sshctl/internal/config"
)

// newUpdateModel is a w×h Workspace at version whose catalog holds cache as
// the last Update check, and whose Latest answers with latest, counting its
// calls. A nil latest leaves Options.Latest nil, as workspace.updateCheck
// false does.
func newUpdateModel(t *testing.T, w, h int, version string, cache *config.UpdateCheck, latest func() (string, error)) (*Model, *testCatalog, *atomic.Int32) {
	t.Helper()
	calls := &atomic.Int32{}
	cat := entriesCatalog(t, []Entry{
		{Alias: "staging", Group: "web"},
		{Alias: "db-main", Description: "postgres"},
	}, config.Config{
		Groups: []config.Group{{Name: "web"}},
		State:  config.State{UpdateCheck: cache},
	})
	opts := Options{Catalog: cat, Version: version}
	if latest != nil {
		opts.Latest = func() (string, error) {
			calls.Add(1)
			return latest()
		}
	}
	m, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	return m, cat, calls
}

// sameCheck reports whether the stored Update check a is b.
func sameCheck(a, b *config.UpdateCheck) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Latest == b.Latest && a.CheckedAt.Equal(b.CheckedAt)
}

// answer is a Latest that finds tag.
func answer(tag string) func() (string, error) {
	return func() (string, error) { return tag, nil }
}

func TestUpdateCheckRunsWithNoRecentCheck(t *testing.T) {
	for name, cache := range map[string]*config.UpdateCheck{
		"never checked":     nil,
		"checked a day ago": {CheckedAt: time.Now().Add(-25 * time.Hour), Latest: "v0.7.0"},
	} {
		t.Run(name, func(t *testing.T) {
			before := time.Now()
			m, cat, calls := newUpdateModel(t, 160, 8, "v0.7.0", cache, answer("v0.8.0"))
			pump(t, m, func() bool { return strings.Contains(screen(m), "v0.7.0 → v0.8.0") })
			if n := calls.Load(); n != 1 {
				t.Errorf("Latest ran %d times, want once", n)
			}
			if got := cat.config(t).UpdateCheck; got == nil || got.Latest != "v0.8.0" || got.CheckedAt.Before(before) {
				t.Errorf("recorded %+v, want v0.8.0 checked now", got)
			}
		})
	}
}

// A known update shows in the status bar and the help header, linked to
// the Install guide, with no modal and no status message.
func TestKnownUpdateShows(t *testing.T) {
	fresh := &config.UpdateCheck{CheckedAt: time.Now().Add(-time.Hour), Latest: "v0.8.0"}
	t.Run("status bar", func(t *testing.T) {
		m, _, _ := newUpdateModel(t, 160, 6, "v0.7.0", fresh, answer("v0.8.0"))
		golden(t, "update-status", m)
	})
	t.Run("help header", func(t *testing.T) {
		m, _, _ := newUpdateModel(t, 100, 6, "v0.7.0", fresh, answer("v0.8.0"))
		press(m, keyPrefix, text("?")[0])
		golden(t, "update-help", m)
		if title := strings.Split(m.render(), "\n")[0]; !strings.Contains(title, "https://github.com/jackykornet/sshctl/blob/main/docs/install.md") {
			t.Errorf("help header %q does not link the Install guide", title)
		}
	})
	t.Run("not when the latest is no newer", func(t *testing.T) {
		m, _, _ := newUpdateModel(t, 160, 6, "v0.8.0", fresh, answer("v0.8.0"))
		if s := screen(m); strings.Contains(s, "→") || !strings.Contains(s, "sshctl v0.8.0") {
			t.Errorf("screen:\n%s\nwant the version alone", s)
		}
	})
}

// quiet fails t if the Workspace gets a message within a moment: no
// Update check answered.
func quiet(t *testing.T, m *Model) {
	t.Helper()
	select {
	case msg := <-m.ev.ch:
		t.Errorf("got %#v, want no Update check", msg)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestUpdateCheckDoesNotRun(t *testing.T) {
	fresh := &config.UpdateCheck{CheckedAt: time.Now().Add(-23 * time.Hour), Latest: "v0.8.0"}
	for _, tt := range []struct {
		name    string
		version string
		cache   *config.UpdateCheck
		latest  func() (string, error)
		shows   string
	}{
		{"for a dev build", "dev", nil, answer("v0.8.0"), "sshctl dev"},
		{"for a pseudo-version", "v0.7.1-0.20261201120000-abcdef123456", nil, answer("v0.8.0"), "sshctl v0.7.1-0."},
		{"with updateCheck false", "v0.7.0", fresh, nil, "sshctl v0.7.0 "},
		{"within a day of the last check", "v0.7.0", fresh, answer("v0.9.0"), "sshctl v0.7.0 → v0.8.0"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m, cat, calls := newUpdateModel(t, 160, 8, tt.version, tt.cache, tt.latest)
			quiet(t, m)
			if n := calls.Load(); n != 0 {
				t.Errorf("Latest ran %d times, want none", n)
			}
			if got := cat.config(t).UpdateCheck; !sameCheck(got, tt.cache) {
				t.Errorf("recorded %+v, want no Update check", got)
			}
			if s := screen(m); !strings.Contains(s, tt.shows) || strings.Contains(s, "→") != strings.Contains(tt.shows, "→") {
				t.Errorf("screen:\n%s\nwant %q", s, tt.shows)
			}
		})
	}
}

func TestFailedUpdateCheckChangesNothing(t *testing.T) {
	stale := &config.UpdateCheck{CheckedAt: time.Now().Add(-48 * time.Hour), Latest: "v0.7.0"}
	m, cat, calls := newUpdateModel(t, 160, 8, "v0.7.0", stale, func() (string, error) {
		return "", errors.New("no network")
	})
	before := screen(m)
	select {
	case msg := <-m.ev.ch: // the failed check's answer
		m.Update(msg)
	case <-time.After(5 * time.Second):
		t.Fatal("the Update check did not answer")
	}
	if n := calls.Load(); n != 1 {
		t.Errorf("Latest ran %d times, want once", n)
	}
	if after := screen(m); after != before {
		t.Errorf("screen changed:\n%s\nwas:\n%s", after, before)
	}
	if got := cat.config(t).UpdateCheck; !sameCheck(got, stale) {
		t.Errorf("recorded %+v, want the cache left alone", got)
	}
}
