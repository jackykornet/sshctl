package workspace

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestInputQueueKeepsAPasteWholeOrDropsIt(t *testing.T) {
	for _, tc := range []struct {
		name      string
		bracketed bool
		small     string // how the small paste reaches the program
	}{
		{"bracketed", true, "\x1b[200~small\x1b[201~"},
		{"plain", false, "small"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			term := newVterm(80, 24, 100, nil)
			if tc.bracketed {
				term.Write([]byte("\x1b[?2004h"))
			}
			// The program has not read most of what the queue holds, and the
			// room left is less than the large paste.
			q := newInputQueue()
			filler := strings.Repeat("f", maxQueuedInput-50*1024)
			q.push([]byte(filler))
			go q.fill(term)
			t.Cleanup(func() { term.Close() })
			term.Paste(strings.Repeat("p", 100*1024))
			term.Paste("small")
			term.SendKey(tea.KeyPressMsg{Code: 'z', Text: "z"})
			// The program reads again.
			in := &inputLog{}
			go q.drain(in)
			in.waitFor(t, "z")
			in.mu.Lock()
			got := strings.TrimPrefix(in.buf.String(), filler)
			in.mu.Unlock()
			if want := tc.small + "z"; got != want {
				n := len(got)
				if n > 80 {
					got = got[:40] + "…" + got[len(got)-40:]
				}
				t.Fatalf("the program was sent %q (%d bytes) after the queued input, want the large paste dropped whole: %q", got, n, want)
			}
		})
	}
}
