package workspace

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// scrolledPane returns a pane Workspace whose Session has printed 40 lines,
// scrolled back a line in scroll mode, and what its emulator sends on.
func scrolledPane(t *testing.T) (*Model, *runner, *inputLog) {
	t.Helper()
	var out strings.Builder
	for i := 1; i <= 40; i++ {
		fmt.Fprintf(&out, "line %d\n", i)
	}
	m, sess, in := paneModel(t, Options{}, out.String())
	press(m, keyPrefix, text("s")[0])
	press(m, keyUp)
	r := m.sessions.runner(sess)
	if !m.scrolling() || r.scroll == 0 {
		t.Fatalf("prefix s then ↑ should scroll back: scrolling = %v, offset = %d", m.scrolling(), r.scroll)
	}
	return m, r, in
}

func TestTypingWhileScrolledBackGoesToTheSession(t *testing.T) {
	for _, tc := range []struct {
		name string
		key  tea.KeyPressMsg
		sent string
	}{
		{"l", text("l")[0], "l"},
		{"q", text("q")[0], "q"},
		{"g", text("g")[0], "g"},
		{"j", text("j")[0], "j"},
		{"k", text("k")[0], "k"},
		{"Space", tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}, " "},
		{"Enter", keyEnter, "\r"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, r, in := scrolledPane(t)
			press(m, tc.key)
			if m.scrolling() || r.scroll != 0 {
				t.Fatalf("%s should return to the bottom: scrolling = %v, offset = %d", tc.name, m.scrolling(), r.scroll)
			}
			in.waitFor(t, tc.sent)
		})
	}
}

func TestScrollModeKeysScroll(t *testing.T) {
	for _, tc := range []struct {
		name string
		key  tea.KeyPressMsg
	}{
		{"↑", keyUp},
		{"PgUp", keyPgUp},
		{"Home", keyHome},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, r, _ := scrolledPane(t)
			before := r.scroll
			press(m, tc.key)
			if !m.scrolling() || r.scroll <= before {
				t.Fatalf("%s should scroll further back: scrolling = %v, offset %d -> %d", tc.name, m.scrolling(), before, r.scroll)
			}
		})
	}
	for _, tc := range []struct {
		name string
		key  tea.KeyPressMsg
	}{
		{"↓", keyDown},
		{"PgDn", keyPgDown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, r, _ := scrolledPane(t)
			press(m, keyPgUp)
			before := r.scroll
			press(m, tc.key)
			if r.scroll >= before {
				t.Fatalf("%s should scroll forward: offset %d -> %d", tc.name, before, r.scroll)
			}
		})
	}
}

func TestEndAndEscLeaveScrollModeWithoutReachingTheSession(t *testing.T) {
	for _, tc := range []struct {
		name string
		key  tea.KeyPressMsg
	}{
		{"End", keyEnd},
		{"Esc", keyEsc},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, r, in := scrolledPane(t)
			press(m, tc.key)
			if m.scrolling() || r.scroll != 0 {
				t.Fatalf("%s should return to the bottom: scrolling = %v, offset = %d", tc.name, m.scrolling(), r.scroll)
			}
			press(m, text("z")...)
			in.waitFor(t, "z")
			in.mu.Lock()
			got := in.buf.String()
			in.mu.Unlock()
			if got != "z" {
				t.Fatalf("the Session was sent %q, want only the z typed after %s", got, tc.name)
			}
		})
	}
}

func TestPrefixCommandWorksWhileScrolledBack(t *testing.T) {
	m, r, in := scrolledPane(t)
	press(m, keyPrefix, keyTab)
	if m.focus != focusList {
		t.Fatal("prefix Tab should move focus to the list while scrolled back")
	}
	// The emulator sends its input in order, so once a marker sent after
	// prefix Tab arrives, anything prefix Tab sent would have arrived first.
	r.term.SendKey(tea.KeyPressMsg{Code: 'z', Text: "z"})
	in.waitFor(t, "z")
	in.mu.Lock()
	defer in.mu.Unlock()
	if got := in.buf.String(); got != "z" {
		t.Fatalf("a prefixed command reached the Session: %q", strings.TrimSuffix(got, "z"))
	}
}

func TestEndedTabKeysWorkWhileScrolledBack(t *testing.T) {
	ended := func(t *testing.T) (*Model, *catalogRecorder, *Session) {
		m, r := newRecordingModel(t, []Entry{{Alias: "alpha"}})
		press(m, keyEnter)
		sess := m.st.Active().CurrentSession()
		pump(t, m, func() bool { return sess.Ended })
		press(m, keyPrefix, text("s")[0])
		if !m.scrolling() {
			t.Fatal("prefix s should enter scroll mode on an ended tab")
		}
		return m, r, sess
	}
	t.Run("r reconnects", func(t *testing.T) {
		m, r, _ := ended(t)
		press(m, text("r")...)
		if len(r.calls) != 2 || m.scrolling() {
			t.Fatalf("r should reconnect and leave scroll mode: calls = %v, scrolling = %v", r.started(), m.scrolling())
		}
	})
	t.Run("x closes", func(t *testing.T) {
		m, _, _ := ended(t)
		press(m, text("x")...)
		if m.st.Get("alpha").Open() || m.scrolling() {
			t.Fatal("x should close the ended tab and leave scroll mode")
		}
	})
}

func TestScrollModeLayout(t *testing.T) {
	m, _, _ := scrolledPane(t)
	golden(t, "scroll-mode", m)
}
