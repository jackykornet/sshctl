package workspace

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// Tests for the Session lifecycle module (m.sessions): open, end, reconnect,
// close and stale runner events.

func TestFailedStartLeavesNoTabAndKeepsActiveConnection(t *testing.T) {
	m, r := newRecordingModel(t, []Entry{{Alias: "alpha"}, {Alias: "beta"}}, "beta")
	openTab(t, m, "alpha", Launch{})
	_, err := m.sessions.open("beta", Launch{}, []string{"sshctl-test-no-such-program"})
	var se *startError
	if !errors.As(err, &se) || se.alias != "beta" {
		t.Fatalf("err = %v, want a startError for beta", err)
	}
	if m.st.Get("beta").Open() {
		t.Fatal("a Session that failed to start must leave no tab behind")
	}
	if a := m.st.Active(); a == nil || a.Alias != "alpha" {
		t.Fatalf("active = %v, want alpha unchanged", a)
	}
	if got := r.started(); len(got) != 1 {
		t.Fatalf("Launch calls = %v", got)
	}
}

func TestEndedProcessEndsSessionWithExitCode(t *testing.T) {
	m, _ := newSessionModel(t, script{sh: `exit 3`, cmd: `exit 3`})
	sess := openTab(t, m, "alpha", Launch{})
	pump(t, m, func() bool { return sess.Ended })
	if sess.ExitCode != 3 || !m.st.Get("alpha").Open() {
		t.Fatalf("exit = %d open = %v; an ended tab keeps its Connection open", sess.ExitCode, m.st.Get("alpha").Open())
	}
}

func TestReconnectRestartsEndedSessionAndIgnoresOldRunner(t *testing.T) {
	m, r := newRecordingModel(t, []Entry{{Alias: "alpha"}})
	sess := openTab(t, m, "alpha", Launch{Action: ActionBootstrap})
	pump(t, m, func() bool { return sess.Ended })
	old := m.sessions.runner(sess)
	if err := reconnectTab(m, sess); err != nil {
		t.Fatal(err)
	}
	if sess.Ended || sess.ExitCode != 0 || m.sessions.runner(sess) == old {
		t.Fatal("reconnect should start a new live process in the same tab")
	}
	m.Update(sessionEndedMsg{sess: sess, r: old, code: 7})
	if sess.Ended {
		t.Fatal("an ended message from the replaced runner must be ignored")
	}
	if want := (commandCall{"alpha", Launch{Action: ActionBootstrap}}); len(r.calls) != 2 || r.calls[1] != want {
		t.Fatalf("Launch calls = %v, want a second %v", r.calls, want)
	}
}

func TestReconnectRefusesLiveOrOrphanedSession(t *testing.T) {
	m, r := newRecordingModel(t, []Entry{{Alias: "alpha"}})
	press(m, keyEnter)
	sess := m.st.Active().CurrentSession()
	if err := m.sessions.reconnect(sess, nil); err == nil || len(r.calls) != 1 {
		t.Fatalf("reconnecting a live Session: err = %v calls = %v", err, r.calls)
	}
	pump(t, m, func() bool { return sess.Ended })
	r.fakeCatalog.entries = []Entry{{Alias: "alpha", Orphaned: true}} // alpha's Host is gone
	m.reconnect()
	if !strings.Contains(m.status, "alpha is missing from ssh_config") || !sess.Ended || len(r.calls) != 1 {
		t.Fatalf("reconnecting an orphaned Connection: status = %q ended = %v calls = %v", m.status, sess.Ended, r.calls)
	}
}

func TestClosingLastTabClosesConnectionAndRunner(t *testing.T) {
	m, _ := newSessionModel(t, script{sh: `sleep 30`, cmd: `ping -n 30 127.0.0.1 >nul`})
	a := openTab(t, m, "alpha", Launch{})
	b := openTab(t, m, "alpha", Launch{})
	if m.sessions.runner(a) == nil || m.sessions.runner(b) == nil {
		t.Fatal("both tabs should have a process")
	}
	if got := m.sessions.closeCurrent(); got != b || !m.st.Get("alpha").Open() {
		t.Fatalf("closed %v; alpha should stay open with one tab", got)
	}
	if got := m.sessions.closeCurrent(); got != a || m.st.Get("alpha").Open() || m.st.Active() != nil {
		t.Fatalf("closed %v; closing the last tab should leave alpha not open", got)
	}
	if m.sessions.runner(a) != nil || m.sessions.runner(b) != nil {
		t.Fatal("closed tabs must release their runners")
	}
	// Both processes were killed, so both report ending long before sleep 30 would.
	ended := map[*Session]bool{}
	deadline := time.After(5 * time.Second)
	for len(ended) < 2 {
		select {
		case msg := <-m.ev.ch:
			if e, ok := msg.(sessionEndedMsg); ok {
				ended[e.sess] = true
			}
		case <-deadline:
			t.Fatalf("processes still running after close: ended = %v", ended)
		}
	}
}
