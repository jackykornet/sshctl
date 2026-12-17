package workspace

import (
	"strconv"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// newTestTerm returns a 10×3 emulator that has been sent out.
func newTestTerm(t *testing.T, out string) *vterm {
	t.Helper()
	term := newVterm(10, 3, 100, nil)
	if _, err := term.Write([]byte(strings.ReplaceAll(out, "\n", "\r\n"))); err != nil {
		t.Fatal(err)
	}
	return term
}

func TestTermText(t *testing.T) {
	tests := []struct {
		name     string
		out      string
		scroll   int
		from, to pos
		want     string
	}{
		{
			name: "within one row",
			out:  "hello world",
			from: pos{1, 0}, to: pos{3, 0},
			want: "ell",
		},
		{
			name: "rows run to the edge between the first and last",
			out:  "ab  \ncd\nef",
			from: pos{1, 0}, to: pos{0, 2},
			want: "b\ncd\ne",
		},
		{
			name: "trailing blanks are trimmed on every row",
			out:  "a   \nb",
			from: pos{0, 0}, to: pos{9, 1},
			want: "a\nb",
		},
		{
			name: "a blank selection is empty",
			out:  "a",
			from: pos{3, 0}, to: pos{8, 0},
			want: "",
		},
		{
			name:   "scrolled back, rows come from history then the screen",
			out:    "one\ntwo\nthree\nfour\nfive",
			scroll: 2,
			from:   pos{1, 0}, to: pos{1, 2},
			want: "ne\ntwo\nth",
		},
		{
			name: "a wide character is copied once",
			out:  "a界b",
			from: pos{0, 0}, to: pos{3, 0},
			want: "a界b",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			term := newTestTerm(t, tc.out)
			// The rows are counted from the top of the view; Text takes line numbers.
			top := term.ViewTop(tc.scroll)
			from, to := pos{tc.from.x, top + tc.from.y}, pos{tc.to.x, top + tc.to.y}
			if got := term.Text(from, to); got != tc.want {
				t.Errorf("Text = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestTermWord(t *testing.T) {
	tests := []struct {
		name     string
		out      string
		scroll   int
		at       pos
		from, to pos
		ok       bool
	}{
		{name: "a plain word", out: "ls -la /tmp", at: pos{1, 0}, from: pos{0, 0}, to: pos{1, 0}, ok: true},
		{name: "a path with @ and :", out: "u@h:/v/x y", at: pos{5, 0}, from: pos{0, 0}, to: pos{7, 0}, ok: true},
		{name: "quotes and brackets end a word", out: `say "(hi)"`, at: pos{7, 0}, from: pos{6, 0}, to: pos{7, 0}, ok: true},
		{name: "a blank is no word", out: "a  b", at: pos{1, 0}, ok: false},
		{name: "past the end of a row is no word", out: "ab", at: pos{6, 0}, ok: false},
		{name: "a wide character is part of a word", out: "x 界面 y", at: pos{3, 0}, from: pos{2, 0}, to: pos{5, 0}, ok: true},
		{name: "scrolled back", out: "one\ntwo\nthree\nfour\nfive", scroll: 2, at: pos{1, 1}, from: pos{0, 1}, to: pos{2, 1}, ok: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			term := newTestTerm(t, tc.out)
			// The rows are counted from the top of the view; Word takes line numbers.
			top := term.ViewTop(tc.scroll)
			from, to, ok := term.Word(pos{tc.at.x, top + tc.at.y})
			from.y, to.y = from.y-top, to.y-top
			if ok != tc.ok || ok && (from != tc.from || to != tc.to) {
				t.Errorf("Word = %v, %v, %v; want %v, %v, %v", from, to, ok, tc.from, tc.to, tc.ok)
			}
		})
	}
}

func TestTermViewTopIsTheLineItsViewStartsWith(t *testing.T) {
	// Line k of the output reads k, so a view's first row names its line.
	term := newVterm(20, 5, 100, nil)
	for k := 0; k < 20; k++ {
		term.Write([]byte(strconv.Itoa(k) + "\r\n"))
	}
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for k := 20; ; k++ {
			select {
			case <-stop:
				return
			default:
				term.Write([]byte(strconv.Itoa(k) + "\r\n"))
			}
		}
	}()
	defer func() { close(stop); <-done }()
	for i := 0; i < 2000; i++ {
		lines, top := term.View(3)
		if got := strings.TrimSpace(ansi.Strip(lines[0])); got != strconv.Itoa(top) {
			t.Fatalf("the view starts with line %s, but its top is %d", got, top)
		}
	}
}
