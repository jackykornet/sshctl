package workspace

import (
	"strings"

	tea "charm.land/bubbletea/v2"
)

// pos is a cell in a Session pane: column x, and row y, which is either
// counted from the top of what the pane shows or, in a selection, a line
// number of the Session's output (see vterm.ViewTop).
type pos struct{ x, y int }

// before reports whether p comes before q in reading order.
func (p pos) before(q pos) bool { return p.y < q.y || p.y == q.y && p.x < q.x }

// selection is text being selected with the mouse in a Session pane: every
// cell from anchor to head in reading order. Their rows are line numbers, so
// the selection stays on its lines as the pane scrolls and output arrives.
type selection struct {
	sess   *Session
	anchor pos
	head   pos
	// dragging is set while the left button is held, and pointer is where
	// the pointer was last seen during the drag.
	dragging bool
	pointer  tea.Mouse
	// scrolling is set while an auto-scroll tick is pending (see autoScroll).
	scrolling bool
	// word is set for a word selected with a double-click, which may be a
	// single cell.
	word bool
	// text is the selected text when it was last set, and pushed and erased
	// the emulator's HistoryPushed and Erased then; see holds.
	text           string
	pushed, erased int
}

// empty reports whether a drag selection covers only the cell it started
// on, which selects nothing.
func (s *selection) empty() bool { return s.anchor == s.head && !s.word }

// shownIn reports whether the selection is drawn over sess's pane, whose
// runner is r.
func (s *selection) shownIn(sess *Session, r *runner) bool {
	return s.sess == sess && r != nil && !s.empty()
}

// remember records the text the selection covers in t now, for holds.
func (s *selection) remember(t *vterm) {
	from, to := s.bounds()
	s.text, s.pushed, s.erased = t.Text(from, to), t.HistoryPushed(), t.Erased()
}

// holds reports whether the selection still covers the text it was made
// on in t: output that only appends keeps it, while a clear screen, a
// cleared history or its lines leaving the history do not.
func (s *selection) holds(t *vterm) bool {
	from, to := s.bounds()
	if t.Erased() != s.erased || t.HistoryPushed() < s.pushed || from.y < t.FirstLine() {
		return false
	}
	was, now := strings.Split(s.text, "\n"), strings.Split(t.Text(from, to), "\n")
	for i := range was {
		if !strings.HasPrefix(now[i], was[i]) {
			return false
		}
	}
	return true
}

// bounds returns the selection's first and last cell in reading order.
func (s *selection) bounds() (from, to pos) {
	if s.head.before(s.anchor) {
		return s.head, s.anchor
	}
	return s.anchor, s.head
}

// span returns the columns [x0, x1) selected on line y of a pane w columns
// wide, and false when none are.
func (s *selection) span(y, w int) (x0, x1 int, ok bool) {
	from, to := s.bounds()
	if y < from.y || y > to.y {
		return 0, 0, false
	}
	x1 = w
	if y == from.y {
		x0 = from.x
	}
	if y == to.y {
		x1 = min(to.x+1, w)
	}
	return x0, x1, x0 < x1
}
