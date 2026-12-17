package workspace

import (
	"bytes"
	"encoding/base64"
	"io"
	"strings"
	"sync"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/vt"
)

// vterm is the terminal emulator behind one Session's pane. It is the only
// code that depends on charmbracelet/x/vt (see docs/adr/0001), so the
// emulator can be swapped without touching the rest of the Workspace.
type vterm struct {
	em *vt.SafeEmulator
	// writeMu is held by Write (with its trim of the history) and by every
	// method that reads the history or its line numbers.
	writeMu sync.Mutex
	// limit is how many lines of history the pane keeps. vt is given twice as
	// many, so Write can drop the excess itself and count it in dropped.
	limit   int
	dropped int
	// erased counts the times the program erased the whole display (ESC [2J,
	// ESC [3J); see mark.
	erased int
	// copied holds the texts the program copied with OSC 52 during the
	// current Write, which hands them to onClipboard once writeMu is released.
	copied      []string
	onClipboard func(string)
}

// newVterm creates an emulator of w×h cells. onClipboard receives text that
// a remote program copies with OSC 52, from Write with no lock held, so it
// may block until the Workspace takes it.
func newVterm(w, h, scrollback int, onClipboard func(string)) *vterm {
	em := vt.NewSafeEmulator(w, h)
	em.SetScrollbackSize(2 * scrollback)
	t := &vterm{em: em, limit: scrollback, onClipboard: onClipboard}
	// Called from em.Write, under writeMu.
	em.RegisterOscHandler(52, func(data []byte) bool {
		if text, ok := parseOSC52(data); ok && onClipboard != nil {
			t.copied = append(t.copied, text)
		}
		return true
	})
	// Runs before vt's own handler, which it leaves to do the erasing. It is
	// called from em.Write, under writeMu.
	em.RegisterCsiHandler('J', func(params ansi.Params) bool {
		if n, _, _ := params.Param(0, 0); n == 2 || n == 3 {
			t.erased++
		}
		return false
	})
	return t
}

// parseOSC52 decodes "52;<selection>;<base64>" (the "52;" may be absent).
// Queries ("?") are refused so remote programs cannot read the clipboard.
func parseOSC52(data []byte) (string, bool) {
	parts := bytes.Split(data, []byte{';'})
	payload := parts[len(parts)-1]
	if len(parts) < 2 || string(payload) == "?" {
		return "", false
	}
	b, err := base64.StdEncoding.DecodeString(string(payload))
	if err != nil {
		return "", false
	}
	return string(b), true
}

// Write feeds program output into the emulator, then drops the history's
// oldest lines past its limit and counts them (see HistoryPushed). Last it
// hands what the output copied to onClipboard, after releasing writeMu: the
// Workspace takes writeMu to draw, so it must be free while that blocks.
func (t *vterm) Write(p []byte) (int, error) {
	t.writeMu.Lock()
	n, err := t.em.Write(p)
	if excess := t.em.ScrollbackLen() - t.limit; excess > 0 {
		t.em.SetScrollbackSize(t.limit) // keeps the newest lines
		t.em.SetScrollbackSize(2 * t.limit)
		t.dropped += excess
	}
	copied := t.copied
	t.copied = nil
	t.writeMu.Unlock()
	for _, text := range copied {
		t.onClipboard(text)
	}
	return n, err
}

// Read returns bytes the emulator sends to the program: encoded key presses,
// mouse events, pastes and replies to terminal queries.
func (t *vterm) Read(p []byte) (int, error) { return t.em.Read(p) }

// Close stops Read, which ends the goroutine forwarding input to the program.
// It closes only the emulator's input pipe: vt's own Close is not safe to
// call while output is still being written.
func (t *vterm) Close() error {
	if c, ok := t.em.InputPipe().(io.Closer); ok {
		return c.Close()
	}
	return nil
}

func (t *vterm) Resize(w, h int) { t.em.Resize(w, h) }

func (t *vterm) Size() (int, int) { return t.em.Width(), t.em.Height() }

func (t *vterm) SendKey(k tea.KeyPressMsg) { t.em.SendKey(uv.KeyPressEvent(k)) }

func (t *vterm) Paste(s string) { t.em.Paste(s) }

// SendMouse forwards a mouse event (pane coordinates) if the program enabled mouse reporting.
func (t *vterm) SendMouse(msg tea.MouseMsg, x, y int) {
	m := msg.Mouse()
	m.X, m.Y = x, y
	switch msg.(type) {
	case tea.MouseClickMsg:
		t.em.SendMouse(uv.MouseClickEvent(m))
	case tea.MouseReleaseMsg:
		t.em.SendMouse(uv.MouseReleaseEvent(m))
	case tea.MouseWheelMsg:
		t.em.SendMouse(uv.MouseWheelEvent(m))
	case tea.MouseMotionMsg:
		t.em.SendMouse(uv.MouseMotionEvent(m))
	}
}

// AltScreen reports whether a full-screen program (vim, htop) is running.
func (t *vterm) AltScreen() bool { return t.em.IsAltScreen() }

// ScrollbackLen is how many lines of history there are, at most the limit
// newVterm was given.
func (t *vterm) ScrollbackLen() int {
	t.writeMu.Lock()
	defer t.writeMu.Unlock()
	return t.em.ScrollbackLen()
}

// HistoryPushed counts every line that ever entered the history: the lines
// it holds plus the ones dropped from its top. Index i of the history is
// line number HistoryPushed()-ScrollbackLen()+i in that count, so a history
// line keeps its number as output arrives, also once the history is full,
// and the growth of HistoryPushed between two calls is how far the lines
// held moved up. Clearing the history (ESC [3 J) makes it go down. Lines that
// a single Write pushes past twice the limit are dropped by vt uncounted;
// they are older than any the history holds.
func (t *vterm) HistoryPushed() int {
	t.writeMu.Lock()
	defer t.writeMu.Unlock()
	return t.em.ScrollbackLen() + t.dropped
}

// Cursor returns the cursor position and whether it should be shown.
func (t *vterm) Cursor() (x, y int, visible bool) {
	p := t.em.CursorPosition()
	return p.X, p.Y, !t.em.CursorHidden()
}

// ViewTop returns the line number (see HistoryPushed) of the first row the
// view View(scroll) shows. Row y of that view is line ViewTop(scroll)+y:
// history line i is HistoryPushed()-ScrollbackLen()+i, and screen row y is
// HistoryPushed()+y.
func (t *vterm) ViewTop(scroll int) int {
	t.writeMu.Lock()
	defer t.writeMu.Unlock()
	n := t.em.ScrollbackLen()
	return n + t.dropped - max(0, min(scroll, n))
}

// Text returns the plain text of every cell from from to to (inclusive, in
// reading order), whose rows are line numbers (see ViewTop). Each row's
// trailing blanks are trimmed and rows are joined with newlines. vt does not
// record which rows were wrapped, so a wrapped line is split too.
func (t *vterm) Text(from, to pos) string {
	t.writeMu.Lock()
	defer t.writeMu.Unlock()
	return t.text(from, to)
}

// text is Text for a caller that holds writeMu.
func (t *vterm) text(from, to pos) string {
	w, _ := t.Size()
	rows := make([]string, 0, to.y-from.y+1)
	for y := from.y; y <= to.y; y++ {
		x0, x1 := 0, w-1
		if y == from.y {
			x0 = from.x
		}
		if y == to.y {
			x1 = min(to.x, w-1)
		}
		var b strings.Builder
		for x := x0; x <= x1; x++ {
			c := t.cellAt(x, y)
			switch {
			case c == nil:
				b.WriteByte(' ') // past the end of a history line
			case c.Content == "" && c.Width == 0:
				// the second column of a wide character
			default:
				b.WriteString(c.Content)
			}
		}
		rows = append(rows, strings.TrimRight(b.String(), " "))
	}
	return strings.Join(rows, "\n")
}

// mark is the text from one cell to another (see Text) at one moment, with
// what tells whether output since has moved or erased it; see holds.
type mark struct {
	text string
	// y is the line number of the text's first row.
	y int
	// pushed is HistoryPushed then, first the line number of the oldest line
	// the history held, and erased how many times the program had erased the
	// whole display.
	pushed, first, erased int
}

// Mark returns the mark of the cells from from to to, whose rows are line
// numbers (see ViewTop), taken under one lock.
func (t *vterm) Mark(from, to pos) mark {
	t.writeMu.Lock()
	defer t.writeMu.Unlock()
	return mark{
		text:   t.text(from, to),
		y:      from.y,
		pushed: t.em.ScrollbackLen() + t.dropped,
		first:  t.dropped,
		erased: t.erased,
	}
}

// holds reports whether now, a later mark of the same cells, still has the
// text of was: output that only appends keeps it, while erasing the display
// (vt moves only its non-blank lines to the history, so line numbers from
// before no longer name the same lines), clearing the history or the text's
// lines leaving the history do not.
func (was mark) holds(now mark) bool {
	if now.erased != was.erased || now.pushed < was.pushed || was.y < now.first {
		return false
	}
	before, after := strings.Split(was.text, "\n"), strings.Split(now.text, "\n")
	for i := range before {
		if !strings.HasPrefix(after[i], before[i]) {
			return false
		}
	}
	return true
}

// cellAt returns the cell at column x of line number y (see ViewTop), or nil
// past the end of a history line and for a line the history no longer holds.
// The caller holds writeMu.
func (t *vterm) cellAt(x, y int) *uv.Cell {
	pushed := t.em.ScrollbackLen() + t.dropped
	if y >= pushed {
		return t.em.CellAt(x, y-pushed)
	}
	if y < t.dropped {
		return nil
	}
	return t.em.ScrollbackCellAt(x, y-t.dropped)
}

// wordDelimiters end a word for Word, as blanks do. Characters common in
// hosts, paths and URLs (@ : / . - ~) are part of a word.
const wordDelimiters = "\"'`()[]{}<>,;|"

// Word returns the first and last cell of the word at at, whose row is a
// line number (see ViewTop), and false when at is not on a word. A word is a
// run of cells on one row that are neither blank nor in wordDelimiters.
func (t *vterm) Word(at pos) (from, to pos, ok bool) {
	t.writeMu.Lock()
	defer t.writeMu.Unlock()
	w, _ := t.Size()
	cell := t.cellAt
	// inWord reports whether x is part of a word; the second column of a wide
	// character goes with the first.
	inWord := func(x int) bool {
		for ; x >= 0; x-- {
			c := cell(x, at.y)
			switch {
			case c == nil:
				return false
			case c.Content == "" && c.Width == 0:
				continue
			}
			return c.Content != " " && !strings.ContainsAny(c.Content, wordDelimiters)
		}
		return false
	}
	if at.x < 0 || at.x >= w || !inWord(at.x) {
		return pos{}, pos{}, false
	}
	from, to = at, at
	for from.x > 0 && inWord(from.x-1) {
		from.x--
	}
	for to.x < w-1 && inWord(to.x+1) {
		to.x++
	}
	return from, to, true
}

// View renders the pane scrolled back scroll lines into the history as
// styled lines, and returns the line number of its first row (see ViewTop),
// both taken at one moment, so output arriving meanwhile cannot shift one
// against the other.
func (t *vterm) View(scroll int) (lines []string, top int) {
	// SafeEmulator locks only its own methods; the *Scrollback it returns is
	// read unlocked, so hold writeMu to keep the runner's Write out meanwhile.
	t.writeMu.Lock()
	defer t.writeMu.Unlock()
	screen := strings.Split(t.em.Render(), "\n")
	_, h := t.Size()
	if len(screen) > h {
		screen = screen[:h]
	}
	sb := t.em.Scrollback()
	n := sb.Len()
	scroll = max(0, min(scroll, n))
	top = n + t.dropped - scroll
	if scroll == 0 {
		return screen, top
	}
	lines = make([]string, 0, h)
	for i := n - scroll; i < n && len(lines) < h; i++ {
		lines = append(lines, sb.Line(i).Render())
	}
	for i := 0; len(lines) < h && i < len(screen); i++ {
		lines = append(lines, screen[i])
	}
	return lines, top
}
