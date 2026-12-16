package workspace

import (
	"fmt"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
)

// doubleClickTime is the longest time between the two clicks of a double-click.
var doubleClickTime = 500 * time.Millisecond

// autoScrollEvery is how often a selection drag held above or below the pane
// scrolls it, by a line for each row the pointer is past the pane's edge.
var autoScrollEvery = 50 * time.Millisecond

// autoScrollMsg is the tick of a selection drag held past the pane's edge.
type autoScrollMsg struct{ sel *selection }

// paneClick is a left click in a Session's pane, kept to recognize the
// second click of a double-click.
type paneClick struct {
	sess *Session
	at   pos
	when time.Time
}

// drag is a Connection, or a Group header when group is set, held down with
// the left mouse button in the list.
type drag struct {
	alias string
	group string
	fromY int
	// moving is set once the pointer leaves the row it was pressed on.
	moving bool
	// target is the group under the pointer; ok is false off the list, and
	// for a header drag anywhere but another stored Group's header.
	target string
	ok     bool
}

func (m *Model) mouse(msg tea.MouseMsg) tea.Cmd {
	if m.mode.modal != nil {
		return nil
	}
	mm := msg.Mouse()
	if sel := m.mode.sel; sel != nil && sel.dragging {
		switch msg.(type) {
		case tea.MouseMotionMsg:
			return m.dragSelection(mm)
		case tea.MouseWheelMsg:
			if r := m.sessions.runner(sel.sess); r != nil {
				switch mm.Button {
				case tea.MouseWheelUp:
					m.scrollBy(r, wheelLines)
				case tea.MouseWheelDown:
					m.scrollBy(r, -wheelLines)
				}
			}
			return m.dragSelection(mm)
		case tea.MouseReleaseMsg:
			return m.copySelection(mm)
		}
	}
	if _, ok := msg.(tea.MouseClickMsg); ok {
		m.clearSelection()
	}
	if m.mode.drag != nil {
		switch msg.(type) {
		case tea.MouseMotionMsg:
			m.dragOver(mm)
			return nil
		case tea.MouseReleaseMsg:
			return m.drop(mm)
		}
	}
	f := m.frame()
	if mm.Y < f.mainTop || mm.Y >= f.mainEnd() {
		return nil
	}
	lw := m.listWidth()
	if mm.X < lw {
		return m.listMouse(msg, mm)
	}
	paneX := mm.X - m.paneOffset()
	if paneX < 0 {
		return nil // the separator column
	}
	if mm.Y < f.tabRow {
		return nil // the pane's header
	}
	if mm.Y == f.tabRow {
		if click, ok := msg.(tea.MouseClickMsg); ok && click.Button == tea.MouseLeft {
			return m.clickTab(paneX)
		}
		return nil
	}
	s, r := m.currentRunner()
	if s == nil || r == nil {
		return nil
	}
	if _, ok := msg.(tea.MouseClickMsg); ok {
		m.focus = focusPane
	}
	// Full-screen programs get the mouse; otherwise the wheel scrolls history.
	if r.term.AltScreen() && !s.Ended {
		r.term.SendMouse(msg, paneX, mm.Y-f.bodyTop)
		return nil
	}
	switch msg.(type) {
	case tea.MouseWheelMsg:
		switch mm.Button {
		case tea.MouseWheelUp:
			m.scrollBy(r, wheelLines)
		case tea.MouseWheelDown:
			m.scrollBy(r, -wheelLines)
		}
	case tea.MouseClickMsg:
		switch {
		case mm.Button == tea.MouseLeft:
			// Output shown before the press must not clear the new selection.
			m.sessions.takeActivity()
			p := m.panePos(mm)
			if m.doubleClick(s, p) {
				return m.selectWord(s, r, p)
			}
			p.y += r.term.ViewTop(r.scroll)
			sel := &selection{sess: s, anchor: p, head: p, dragging: true, pointer: mm}
			sel.remember(r.term)
			m.setMode(mode{kind: modeSelect, sel: sel})
		case mm.Button == tea.MouseRight && !s.Ended:
			return m.startPaste(s)
		}
	}
	return nil
}

// clickTab follows a left click at column x of the tab line: it selects
// the tab there, or opens a new one on [+] as the new-tab key does.
func (m *Model) clickTab(x int) tea.Cmd {
	_, spans := m.tabBar(m.w - m.paneOffset())
	var cmd tea.Cmd
	for _, sp := range spans {
		if x < sp.start || x >= sp.end {
			continue
		}
		if sp.index == newTabSpan {
			m.focus = focusPane // a new tab is for the Active connection
			if bk, ok := findKey(m.contextKeys(inPrefix), "n"); ok {
				cmd = bk.run(m, tea.KeyPressMsg{Code: 'n', Text: "n"})
			}
		} else {
			m.st.SelectTabIndex(sp.index)
		}
		m.stopScroll()
	}
	if m.st.Active() != nil {
		m.focus = focusPane
	}
	return cmd
}

// panePos returns the pane body cell under the pointer, clamped to the pane.
func (m *Model) panePos(mm tea.Mouse) pos {
	w, h := m.paneSize()
	return pos{
		x: max(0, min(mm.X-m.paneOffset(), w-1)),
		y: max(0, min(mm.Y-m.frame().bodyTop, h-1)),
	}
}

// copySelection ends a selection drag at the pointer and copies the selected
// text to the system clipboard. A press and release on one cell selects
// nothing. The pane stays scrolled where the drag left it.
func (m *Model) copySelection(mm tea.Mouse) tea.Cmd {
	m.dragSelection(mm)
	m.mode.sel.dragging = false
	return m.copySelected()
}

// dragSelection extends the selection being dragged to the pointer at mm.
// Past the pane's top or bottom edge it starts the auto-scroll ticks.
func (m *Model) dragSelection(mm tea.Mouse) tea.Cmd {
	sel := m.mode.sel
	sel.pointer = mm
	m.extendSelection()
	if m.pastEdge(mm) == 0 || sel.scrolling {
		return nil
	}
	sel.scrolling = true
	return autoScrollTick(sel)
}

func autoScrollTick(sel *selection) tea.Cmd {
	return tea.Tick(autoScrollEvery, func(time.Time) tea.Msg { return autoScrollMsg{sel} })
}

// autoScroll scrolls the pane of a selection drag held past its edge, by a
// line per row the pointer is past it, and extends the selection.
func (m *Model) autoScroll(msg autoScrollMsg) tea.Cmd {
	sel := msg.sel
	if sel != m.mode.sel || !sel.dragging {
		return nil
	}
	d := m.pastEdge(sel.pointer)
	r := m.sessions.runner(sel.sess)
	if d == 0 || r == nil {
		sel.scrolling = false
		return nil
	}
	m.scrollBy(r, d)
	m.extendSelection()
	return autoScrollTick(sel)
}

// pastEdge returns how many rows the pointer at mm is above the pane's body
// (positive) or below it (negative), and 0 over it.
func (m *Model) pastEdge(mm tea.Mouse) int {
	_, h := m.paneSize()
	top := m.frame().bodyTop
	switch {
	case mm.Y < top:
		return top - mm.Y
	case mm.Y >= top+h:
		return top + h - 1 - mm.Y
	}
	return 0
}

// extendSelection moves the head of the selection being dragged to the
// line under its pointer in the pane as it is scrolled now.
func (m *Model) extendSelection() {
	sel := m.mode.sel
	r := m.sessions.runner(sel.sess)
	if r == nil {
		return
	}
	p := m.panePos(sel.pointer)
	sel.head = pos{p.x, r.term.ViewTop(r.scroll) + p.y}
	sel.remember(r.term)
}

// doubleClick records a left click at p in sess's pane and reports whether
// it is the second of a double-click: on the same cell as the click before,
// within doubleClickTime.
func (m *Model) doubleClick(sess *Session, p pos) bool {
	now := time.Now()
	prev := m.lastClick
	m.lastClick = paneClick{sess: sess, at: p, when: now}
	if prev.sess == sess && prev.at == p && now.Sub(prev.when) < doubleClickTime {
		m.lastClick = paneClick{} // a third click starts over
		return true
	}
	return false
}

// selectWord selects the word at p in sess's pane, whose runner is r, and
// copies it. Off a word it selects nothing.
func (m *Model) selectWord(sess *Session, r *runner, p pos) tea.Cmd {
	p.y += r.term.ViewTop(r.scroll)
	from, to, ok := r.term.Word(p)
	if !ok {
		m.clearSelection()
		return nil
	}
	sel := &selection{sess: sess, anchor: from, head: to, word: true}
	sel.remember(r.term)
	m.setMode(mode{kind: modeSelect, sel: sel})
	return m.copySelected()
}

// copySelected copies the selected text to the system clipboard and says how
// much it copied. A selection with no text is dropped.
func (m *Model) copySelected() tea.Cmd {
	sel := m.mode.sel
	r := m.sessions.runner(sel.sess)
	if sel.empty() || r == nil {
		m.clearSelection()
		return nil
	}
	from, to := sel.bounds()
	text := r.term.Text(from, to)
	if text == "" {
		m.clearSelection()
		return nil
	}
	return tea.Batch(tea.SetClipboard(text), m.setStatus(fmt.Sprintf("copied %d characters", utf8.RuneCountInString(text)), false))
}

func (m *Model) listMouse(msg tea.MouseMsg, mm tea.Mouse) tea.Cmd {
	switch msg.(type) {
	case tea.MouseWheelMsg:
		switch mm.Button {
		case tea.MouseWheelUp:
			m.moveCursor(-1)
		case tea.MouseWheelDown:
			m.moveCursor(1)
		}
	case tea.MouseClickMsg:
		if mm.Button != tea.MouseLeft {
			return nil
		}
		if i, ok := m.tunnelRowAt(mm.X, mm.Y); ok {
			m.tunnelCursor = i
			m.focus = focusList
			return nil
		}
		row, ok := m.rowAt(mm.X, mm.Y)
		if !ok {
			return nil
		}
		m.tunnelCursor = -1
		if row.Header() {
			// Released where it was pressed, it toggles; see drop.
			m.st.SetCursorGroup(row.Group)
			m.focus = focusList
			m.setMode(mode{kind: modeDrag, drag: &drag{group: row.Group, fromY: mm.Y}})
			return nil
		}
		c := row.Conn
		if !m.st.CrossSpace() {
			// A match from another Space has another Space's Groups to drop on.
			m.setMode(mode{kind: modeDrag, drag: &drag{alias: c.Alias, fromY: mm.Y}})
		}
		saved := m.showSpaceOf(c)
		if c.Open() {
			m.st.Activate(c.Alias)
			m.focus = focusPane
			m.stopScroll()
		} else {
			m.st.SetCursor(c.Alias)
			m.focus = focusList
		}
		return saved
	}
	return nil
}

// rowAt returns the list row at screen position x, y.
func (m *Model) rowAt(x, y int) (Row, bool) {
	if x < 0 || x >= m.listWidth() || y >= m.frame().mainEnd() {
		return Row{}, false
	}
	rows, offset, top := m.listRows()
	i := y - top + offset
	if y < top || i < 0 || i >= len(rows) {
		return Row{}, false
	}
	return rows[i], true
}

// dragOver follows a held Connection. Once it leaves its own row the list
// also shows the ungrouped header, so it can be dropped out of its group.
func (m *Model) dragOver(mm tea.Mouse) {
	d := m.mode.drag
	if !d.moving {
		if mm.Y == d.fromY || mm.Button != tea.MouseLeft {
			return
		}
		d.moving = true
		if d.group == "" {
			m.st.ShowUngrouped(true)
		}
	}
	row, ok := m.rowAt(mm.X, mm.Y)
	if d.group != "" {
		ok = ok && row.Header() && row.Group != d.group && m.st.GroupPosition(row.Group) > 0
	}
	d.target, d.ok = row.Group, ok
}

// drop moves the held Connection to the group of the row it is released on,
// or the held Group to the position of the Group header it is released on.
// Released off the list, or without having moved, nothing changes, except
// that a Group header pressed and released in place toggles.
func (m *Model) drop(mm tea.Mouse) tea.Cmd {
	d := m.mode.drag
	// The row is found while a held Connection still shows the ungrouped
	// header, which leaving the drag hides.
	row, ok := m.rowAt(mm.X, mm.Y)
	m.leave()
	if d.group != "" {
		switch {
		case !d.moving:
			return m.setCollapsed(d.group, !m.st.Collapsed(d.group))
		case d.ok:
			return m.moveGroup(d.group, m.st.GroupPosition(d.target))
		}
		return m.setStatus("move cancelled", false)
	}
	if !d.moving {
		return nil
	}
	if !ok {
		return m.setStatus("move cancelled", false)
	}
	return m.moveTo(d.alias, row.Group)
}
