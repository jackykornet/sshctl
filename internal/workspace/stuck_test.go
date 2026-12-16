package workspace

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// within runs fn and fails the test if it has not returned after d, so a
// Workspace that freezes fails the test instead of hanging the suite.
func within(t *testing.T, d time.Duration, what string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn()
	}()
	select {
	case <-done:
	case <-time.After(d):
		t.Fatalf("%s did not return within %v: the Workspace is frozen", what, d)
	}
}

// closeStuckTab closes the shown tab with prefix w and y, each bounded by a
// deadline, and checks that the tab and its process are gone.
func closeStuckTab(t *testing.T, m *Model) {
	t.Helper()
	sess := m.st.Active().CurrentSession()
	within(t, 5*time.Second, "prefix w", func() { press(m, keyPrefix, text("w")[0]) })
	if m.confirm() == nil {
		t.Fatal("closing the live tab should ask first")
	}
	within(t, 5*time.Second, "y", func() { press(m, text("y")...) })
	if m.st.Active() != nil || m.sessions.runner(sess) != nil {
		t.Fatal("prefix w and y should close the stuck tab and release its process")
	}
}

func TestSessionThatStopsReadingInputDoesNotFreezeWorkspace(t *testing.T) {
	// The program never reads its input, so the pseudo-terminal fills up.
	m, _ := newSessionModel(t, script{
		sh:  `stty raw -echo; echo stuck; sleep 30`,
		cmd: `echo stuck& ping -n 30 127.0.0.1 >nul`,
	})
	press(m, keyEnter)
	pump(t, m, func() bool { return strings.Contains(screen(m), "stuck") })
	chunk := strings.Repeat("x", 64*1024)
	for i := 0; i < 16; i++ { // far more than a pseudo-terminal buffers
		within(t, 5*time.Second, "a paste", func() { m.Update(tea.PasteMsg{Content: chunk}) })
	}
	within(t, 5*time.Second, "typing", func() { press(m, text(strings.Repeat("y", 2000))...) })
	within(t, 5*time.Second, "View", func() { m.View() })
	closeStuckTab(t, m)
}

func TestSessionFloodingQueriesDoesNotFreezeWorkspace(t *testing.T) {
	// The program asks for the cursor position in a loop and never reads
	// the replies the emulator sends back.
	m, _ := newSessionModel(t, script{
		sh:  `stty raw -echo; while :; do printf '\033[6n'; done`,
		cmd: "for /l %i in (1,0,2) do @echo \x1b[6n",
	})
	press(m, keyEnter)
	msgs := make(chan tea.Msg, 1)
	end := time.Now().Add(1500 * time.Millisecond)
	for time.Now().Before(end) {
		go func() { msgs <- m.ev.listen()() }()
		select {
		case msg := <-msgs:
			within(t, 5*time.Second, "Update", func() { m.Update(msg) })
		case <-time.After(5 * time.Second):
			t.Fatal("no output from the Session")
		}
		within(t, 5*time.Second, "View", func() { m.View() })
	}
	closeStuckTab(t, m)
}
