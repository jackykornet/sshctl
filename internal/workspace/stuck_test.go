package workspace

import (
	"io"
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
	// On Windows conhost may go on reading the ConPTY's input into its own
	// console buffer whether or not ping reads it, so the input side might
	// never fill there and this variant might not freeze even without the
	// input queue. It still checks the rest on Windows: input to a program
	// that ignores it returns at once, and prefix w closes the tab and ends
	// the process through the ConPTY's Close (see ptyIO).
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

func TestSessionFloodingClipboardDoesNotFreezeWorkspace(t *testing.T) {
	// The program copies to the clipboard (OSC 52) more often than the
	// Workspace takes the copies, while the pane is scrolled back.
	m, sess, _ := paneModel(t, Options{}, strings.Repeat("line\n", 40))
	r := m.sessions.runner(sess)
	w, h := m.paneSize()
	r.term = newVterm(w, h, 100, m.ev.clipboard)
	go io.Copy(io.Discard, r.term)
	t.Cleanup(func() { r.term.Close() })
	r.term.Write([]byte(strings.Repeat("line\r\n", 40)))
	m.scrollBy(r, 5)
	copies := cap(m.ev.ch) + 4
	go r.term.Write([]byte(strings.Repeat("\x1b]52;c;aGVsbG8=\x07", copies)))
	deadline := time.Now().Add(5 * time.Second)
	for len(m.ev.ch) < cap(m.ev.ch) {
		if time.Now().After(deadline) {
			t.Fatal("the copies never reached the Workspace")
		}
		time.Sleep(time.Millisecond)
	}
	within(t, 5*time.Second, "View", func() { m.View() })
	within(t, 5*time.Second, "typing", func() { press(m, text("a")...) })
	for i := 0; i < copies; i++ {
		select {
		case msg := <-m.ev.ch:
			if c, ok := msg.(clipboardMsg); !ok || c.text != "hello" {
				t.Fatalf("got %#v, want the copied text", msg)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("got %d copies, want all %d", i, copies)
		}
	}
}
