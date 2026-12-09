package editor

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/1612elphi/atwood/internal/doc"
	"github.com/charmbracelet/x/ansi"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func newM(t testing.TB, md string, w, h int) (*Model, *clock) {
	t.Helper()
	m := New(doc.Parse([]byte(md)), Options{Width: w, Height: h, EmDash: true})
	c := &clock{t: time.Unix(1000, 0)}
	m.now = c.now
	return m, c
}

var codes = map[string]rune{
	"enter": tea.KeyEnter, "tab": tea.KeyTab, "backspace": tea.KeyBackspace,
	"delete": tea.KeyDelete, "left": tea.KeyLeft, "right": tea.KeyRight,
	"up": tea.KeyUp, "down": tea.KeyDown, "home": tea.KeyHome, "end": tea.KeyEnd,
	"pgup": tea.KeyPgUp, "pgdown": tea.KeyPgDown,
}

func press(m *Model, keys ...string) {
	for _, s := range keys {
		var k tea.Key
		parts := strings.Split(s, "+")
		for _, p := range parts[:len(parts)-1] {
			k.Mod |= map[string]tea.KeyMod{"ctrl": tea.ModCtrl, "alt": tea.ModAlt, "shift": tea.ModShift}[p]
		}
		name := parts[len(parts)-1]
		if c, ok := codes[name]; ok {
			k.Code = c
		} else {
			k.Code = []rune(name)[0]
		}
		m.Update(tea.KeyPressMsg(k))
	}
}

func typ(m *Model, s string) {
	for _, r := range s {
		k := tea.Key{Code: r, Text: string(r)}
		if r == ' ' {
			k.Code = tea.KeySpace
		}
		m.Update(tea.KeyPressMsg(k))
	}
}

func md(m *Model) string { return string(doc.Write(m.Doc())) }

func styles(m *Model) []doc.Style {
	var s []doc.Style
	for _, p := range m.paras {
		s = append(s, p.Style)
	}
	return s
}

func check(t *testing.T, m *Model, want string) {
	t.Helper()
	if got := md(m); got != want {
		t.Fatalf("doc:\n%q\nwant\n%q", got, want)
	}
}

func checkCursor(t *testing.T, m *Model, p, o int) {
	t.Helper()
	if gp, go_ := m.Cursor(); gp != p || go_ != o {
		t.Fatalf("cursor (%d,%d), want (%d,%d)", gp, go_, p, o)
	}
}

func TestBackspaceDeleteAcrossParagraphs(t *testing.T) {
	m, _ := newM(t, "# Head\n\nbody\n\ntail\n", 40, 10)
	m.SetCursor(1, 0)
	press(m, "backspace")
	check(t, m, "# Headbody\n\ntail\n")
	checkCursor(t, m, 0, 4)
	press(m, "end", "delete")
	check(t, m, "# Headbodytail\n")
	press(m, "ctrl+end", "delete")
	check(t, m, "# Headbodytail\n")
	m.SetCursor(0, 0)
	press(m, "backspace")
	check(t, m, "# Headbodytail\n")
}

func TestGraphemeDeletion(t *testing.T) {
	family := "👨\u200d👩\u200d👧"
	m, _ := newM(t, "x"+family+"e\u0301y\n", 40, 10)
	m.SetCursor(0, len("x"+family+"e\u0301"))
	press(m, "backspace")
	check(t, m, "x"+family+"y\n")
	press(m, "backspace")
	check(t, m, "xy\n")
	m.SetCursor(0, 1)
	typ(m, family)
	m.SetCursor(0, 1)
	press(m, "right")
	checkCursor(t, m, 0, 1+len(family))
	press(m, "left", "delete")
	check(t, m, "xy\n")
	m.SetCursor(0, 2)
	checkCursor(t, m, 0, 2)
}

func TestSetCursorSnapsToGrapheme(t *testing.T) {
	m, _ := newM(t, "e\u0301x\n", 40, 10)
	m.SetCursor(0, 1)
	checkCursor(t, m, 0, 0)
}

func TestEnterSplitsRunsWithAttrs(t *testing.T) {
	m, _ := newM(t, "a **bold** c\n", 40, 10)
	m.SetCursor(0, 4)
	press(m, "enter")
	check(t, m, "a **bo**\n\n**ld** c\n")
	checkCursor(t, m, 1, 0)
	m.SetCursor(0, 0)
	press(m, "enter")
	if got := styles(m); !reflect.DeepEqual(got, []doc.Style{doc.Plain, doc.Plain, doc.Plain}) {
		t.Fatal(got)
	}
}

func TestEnterAfterHeadingIsPlain(t *testing.T) {
	m, _ := newM(t, "## Title\n", 40, 10)
	press(m, "end", "enter")
	typ(m, "x")
	check(t, m, "## Title\n\nx\n")
}

func TestTypingInsideBoldKeepsBold(t *testing.T) {
	m, _ := newM(t, "a **bold** c\n", 40, 10)
	m.SetCursor(0, 4)
	typ(m, "XY")
	check(t, m, "a **boXYld** c\n")
	m.SetCursor(0, 1)
	typ(m, "z")
	check(t, m, "az **boXYld** c\n")
}

func TestInsertAttrResetsOnMove(t *testing.T) {
	m, _ := newM(t, "ab\n", 40, 10)
	press(m, "end", "ctrl+b")
	if m.InsertAttr() != doc.Bold {
		t.Fatal("ctrl+b did not set insert attr")
	}
	typ(m, "C")
	check(t, m, "ab**C**\n")
	press(m, "left")
	if m.InsertAttr() != 0 {
		t.Fatalf("attr after move into plain text = %v", m.InsertAttr())
	}
	press(m, "right")
	if m.InsertAttr() != doc.Bold {
		t.Fatal("attr after bold text not bold")
	}
	press(m, "tab")
	if m.InsertAttr() != doc.Bold|doc.Italic {
		t.Fatal("tab did not toggle italic")
	}
}

func TestToggleAttrPartialSelection(t *testing.T) {
	m, _ := newM(t, "plain **bold**\n", 40, 10)
	m.SetCursor(0, 2)
	press(m, "shift+right", "shift+right", "shift+right", "shift+right", "shift+right", "shift+right")
	m.ToggleAttr(doc.Bold)
	check(t, m, "pl**ain bold**\n")
	m.ToggleAttr(doc.Bold)
	check(t, m, "plain bo**ld**\n")
	if !m.hasSelection() {
		t.Fatal("selection lost")
	}
	m.Undo()
	check(t, m, "pl**ain bold**\n")
}

func TestToggleAttrSkipsRaw(t *testing.T) {
	m, _ := newM(t, "a\n\n    code\n", 40, 10)
	m.SelectAll()
	m.ToggleAttr(doc.Italic)
	check(t, m, "*a*\n\n    code\n")
}

func TestLinkPreservedWhenTypingInside(t *testing.T) {
	m, _ := newM(t, "see [the site](http://x) now\n", 40, 10)
	m.SetCursor(0, 6)
	typ(m, "Z")
	check(t, m, "see [thZe site](http://x) now\n")
	if m.Link() != "http://x" {
		t.Fatalf("link %q", m.Link())
	}
	m.SetCursor(0, 13)
	typ(m, "!")
	check(t, m, "see [thZe site](http://x)! now\n")
	m.SetCursor(0, 6)
	m.SetLink("")
	check(t, m, "see thZe site! now\n")
	m.SetCursor(0, 4)
	press(m, "shift+ctrl+right")
	m.SetLink("u")
	check(t, m, "see [thZe](u) site! now\n")
}

func TestAutoformatAndUndo(t *testing.T) {
	cases := []struct {
		typed string
		style doc.Style
	}{
		{"# ", doc.H1}, {"## ", doc.H2}, {"### ", doc.H3}, {"> ", doc.Quote},
		{"- ", doc.Bullet}, {"* ", doc.Bullet}, {"1. ", doc.Number},
	}
	for _, c := range cases {
		m, _ := newM(t, "", 40, 10)
		typ(m, c.typed)
		if m.Style() != c.style || m.text(0) != "" {
			t.Fatalf("%q: style %v text %q", c.typed, m.Style(), m.text(0))
		}
		typ(m, "x")
		m.Undo()
		m.Undo()
		if m.Style() != doc.Plain || m.text(0) != c.typed {
			t.Fatalf("%q undo: style %v text %q", c.typed, m.Style(), m.text(0))
		}
	}
	m, _ := newM(t, "", 40, 10)
	typ(m, "a# ")
	if m.Style() != doc.Plain {
		t.Fatal("autoformat away from paragraph start")
	}
}

func TestBreakAutoformat(t *testing.T) {
	for _, s := range []string{"***", "---"} {
		m, _ := newM(t, "", 40, 10)
		typ(m, s)
		press(m, "enter")
		if got := styles(m); !reflect.DeepEqual(got, []doc.Style{doc.Break, doc.Plain}) {
			t.Fatalf("%q: %v", s, got)
		}
		checkCursor(t, m, 1, 0)
		m.Undo()
		if len(m.paras) != 1 || m.Style() != doc.Plain {
			t.Fatalf("%q undo: %v", s, styles(m))
		}
	}
}

func TestBreakParagraphEditing(t *testing.T) {
	m, _ := newM(t, "a\n\n***\n\nb\n", 40, 10)
	m.SetCursor(1, 0)
	typ(m, "x")
	check(t, m, "a\n\nx\n\n* * *\n\nb\n")
	checkCursor(t, m, 1, 1)
	m.SetCursor(3, 0)
	press(m, "backspace")
	check(t, m, "a\n\nx\n\nb\n")
	checkCursor(t, m, 2, 0)
	m.SetStyle(doc.Break)
	check(t, m, "a\n\nx\n\nb\n\n* * *\n")
	m.SetCursor(3, 0)
	press(m, "enter")
	checkCursor(t, m, 4, 0)
	if got := styles(m); !reflect.DeepEqual(got, []doc.Style{doc.Plain, doc.Plain, doc.Plain, doc.Plain, doc.Break}) {
		t.Fatal(got)
	}
	press(m, "delete")
	check(t, m, "a\n\nx\n\nb\n")
	m.SetCursor(1, 0)
	press(m, "backspace", "backspace")
	check(t, m, "x\n\nb\n")
}

func TestEmDashAndUndo(t *testing.T) {
	m, _ := newM(t, "", 40, 10)
	typ(m, "a--")
	check(t, m, "a—\n")
	m.Undo()
	check(t, m, "a--\n")
	m.Redo()
	typ(m, "b")
	check(t, m, "a—b\n")

	m.SetOptions(Options{Width: 40, Height: 10})
	typ(m, "--")
	check(t, m, "a—b--\n")
}

func TestNoAutoformatInRaw(t *testing.T) {
	m, _ := newM(t, "    code\n", 40, 10)
	press(m, "end")
	typ(m, "--")
	press(m, "tab")
	check(t, m, "    code--\n")
	press(m, "enter")
	typ(m, "x")
	check(t, m, "    code--\nx\n")
	press(m, "enter", "enter", "enter")
	typ(m, "y")
	check(t, m, "    code--\nx\n\ny\n")
	if got := styles(m); !reflect.DeepEqual(got, []doc.Style{doc.Raw, doc.Plain, doc.Plain}) {
		t.Fatal(got)
	}
}

func TestUndoGrouping(t *testing.T) {
	m, c := newM(t, "", 40, 10)
	typ(m, "hello world")
	m.Undo()
	check(t, m, "hello\n")
	m.Undo()
	check(t, m, "")
	if m.Undo() {
		t.Fatal("undo past start")
	}
	typ(m, "ab")
	c.t = c.t.Add(2 * time.Second)
	typ(m, "cd")
	m.Undo()
	check(t, m, "ab\n")
	typ(m, "x")
	press(m, "left")
	typ(m, "y")
	m.Undo()
	check(t, m, "abx\n")
}

func TestRedo(t *testing.T) {
	m, _ := newM(t, "", 40, 10)
	typ(m, "one two")
	v := m.Version()
	press(m, "ctrl+z")
	if m.Version() == v {
		t.Fatal("undo did not bump version")
	}
	check(t, m, "one\n")
	press(m, "ctrl+shift+z")
	check(t, m, "one two\n")
	press(m, "ctrl+z", "ctrl+y")
	check(t, m, "one two\n")
	press(m, "ctrl+z")
	typ(m, "!")
	if m.Redo() {
		t.Fatal("redo survived a new edit")
	}
}

func TestUndoCap(t *testing.T) {
	m, _ := newM(t, "", 40, 10)
	for range maxUndo + 20 {
		press(m, "enter")
	}
	n := 0
	for m.Undo() {
		n++
	}
	if n != maxUndo {
		t.Fatalf("undo depth %d", n)
	}
}

func TestPasteSingleParagraph(t *testing.T) {
	m, _ := newM(t, "## hello world\n", 40, 10)
	m.SetCursor(0, 6)
	m.Update(tea.PasteMsg{Content: "**big** x"})
	check(t, m, "## hello **big** xworld\n")
	checkCursor(t, m, 0, 11)
	m.Paste("# Title")
	check(t, m, "## hello **big** xTitleworld\n")
	m.Undo()
	check(t, m, "## hello **big** xworld\n")
}

func TestPasteMultiParagraph(t *testing.T) {
	m, _ := newM(t, "AB\n", 40, 10)
	m.SetCursor(0, 1)
	m.Paste("one\n\n- two\n\nthree")
	check(t, m, "Aone\n\n- two\n\nthreeB\n")
	checkCursor(t, m, 2, 5)

	m, _ = newM(t, "x\n\n\n", 40, 10)
	m.Paste("- a\n- b\n")
	check(t, m, "- a\n- bx\n")
}

func TestPasteReplacesSelection(t *testing.T) {
	m, _ := newM(t, "abc\n\ndef\n", 40, 10)
	m.SetCursor(0, 1)
	press(m, "shift+down")
	m.Paste("Z")
	check(t, m, "aZef\n")
}

func TestPasteIntoRaw(t *testing.T) {
	m, _ := newM(t, "```\ncode\n```\n", 40, 10)
	m.SetCursor(0, 4)
	m.Paste("**x**\n\n# y")
	check(t, m, "```\n**x**\n\n# ycode\n```\n")
}

func TestCopyCut(t *testing.T) {
	m, _ := newM(t, "a **bold** c\n\n- item\n", 40, 10)
	m.SetCursor(0, 2)
	press(m, "shift+ctrl+right")
	if got := m.Copy(); got != "**bold**" {
		t.Fatalf("copy %q", got)
	}
	m.SetCursor(0, 1)
	press(m, "shift+ctrl+down", "shift+end")
	cut := m.Cut()
	check(t, m, "a\n")
	m.Paste(cut)
	check(t, m, "a **bold** c\n\n- item\n")
}

func TestHardBreakAndListEscape(t *testing.T) {
	m, _ := newM(t, "- a\n", 40, 10)
	press(m, "end", "shift+enter")
	typ(m, "b")
	press(m, "alt+enter")
	if m.text(0) != "a\nb\n" {
		t.Fatalf("text %q", m.text(0))
	}
	press(m, "backspace", "enter")
	if m.Style() != doc.Bullet {
		t.Fatal("enter in list item lost style")
	}
	press(m, "enter")
	if m.Style() != doc.Plain {
		t.Fatal("enter on empty item did not end the list")
	}
}

func TestFindWrapsAround(t *testing.T) {
	m, _ := newM(t, "alpha one\n\nbeta\n\nthe ALPHA\n", 40, 10)
	m.SetCursor(1, 0)
	if !m.Find("alpha", true) {
		t.Fatal("not found")
	}
	if s, e, _ := m.selRange(); s != (pos{2, 4}) || e != (pos{2, 9}) {
		t.Fatalf("match %v %v", s, e)
	}
	m.Find("alpha", true)
	if s, _, _ := m.selRange(); s != (pos{0, 0}) {
		t.Fatalf("no wrap: %v", s)
	}
	m.Find("alpha", false)
	if s, _, _ := m.selRange(); s != (pos{2, 4}) {
		t.Fatalf("backward wrap: %v", s)
	}
	if m.Find("gamma", true) {
		t.Fatal("found missing text")
	}
}

func TestReplace(t *testing.T) {
	m, _ := newM(t, "a **cat** and a cat\n", 40, 10)
	if !m.Replace("cat", "dog") {
		t.Fatal("no first match")
	}
	check(t, m, "a **cat** and a cat\n")
	m.Replace("CAT", "dog")
	check(t, m, "a **dog** and a cat\n")
	if s, _, _ := m.selRange(); s != (pos{0, 12}) {
		t.Fatalf("next match %v", s)
	}
}

func TestReplaceAllSingleUndo(t *testing.T) {
	m, _ := newM(t, "Cat cat\n\nno\n\nconcat\n", 40, 10)
	if n := m.ReplaceAll("cat", "dog"); n != 3 {
		t.Fatalf("count %d", n)
	}
	check(t, m, "dog dog\n\nno\n\ncondog\n")
	m.Undo()
	check(t, m, "Cat cat\n\nno\n\nconcat\n")
}

func TestSetStyle(t *testing.T) {
	m, _ := newM(t, "a\n\nb\n\nc\n", 40, 10)
	m.SetCursor(0, 0)
	press(m, "shift+down", "shift+end")
	m.SetStyle(doc.Number)
	check(t, m, "1. a\n2. b\n\nc\n")
	m.SetCursor(2, 1)
	m.SetStyle(doc.Break)
	check(t, m, "1. a\n2. b\n\nc\n\n* * *\n")
	m.SetStyle(doc.Raw)
	m.SetStyle(doc.Plain)
	check(t, m, "1. a\n2. b\n\nc\n\n* * *\n")
}

func TestWrap(t *testing.T) {
	cases := []struct {
		s    string
		w    int
		want []string
	}{
		{"aaaa bbbb cccc", 10, []string{"aaaa bbbb ", "cccc"}},
		{"aaaaaaaaaaaa", 5, []string{"aaaaa", "aaaaa", "aa"}},
		{"ab\ncd", 10, []string{"ab", "cd"}},
		{"日本語日本語", 5, []string{"日本", "語日", "本語"}},
		{"ab   ", 2, []string{"ab   "}},
	}
	for _, c := range cases {
		var got []string
		for _, l := range wrap(c.s, c.w) {
			got = append(got, c.s[l.start:l.end])
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("wrap(%q, %d) = %q, want %q", c.s, c.w, got, c.want)
		}
	}
}

func TestWrapCacheInvalidation(t *testing.T) {
	m, _ := newM(t, "aaaa bbbb cccc\n\nxx yy\n", 10, 10)
	l0, l1 := m.lay(0), m.lay(1)
	m.SetCursor(0, 0)
	typ(m, "z")
	if m.lay(1) != l1 {
		t.Fatal("unchanged paragraph rewrapped")
	}
	if n := m.lay(0); n == l0 || n.lines[1].start != 11 {
		t.Fatalf("edited paragraph not rewrapped: %+v", n.lines)
	}
	m.SetOptions(Options{Width: 20, Height: 10})
	if l := m.lay(0); len(l.lines) != 1 {
		t.Fatalf("width change not rewrapped: %+v", l.lines)
	}
}

func TestVerticalMotion(t *testing.T) {
	m, _ := newM(t, "aaaa bbbb cccc ddd\n\nxxxxxxx\n", 7, 10)
	m.SetCursor(0, 2)
	press(m, "down")
	checkCursor(t, m, 0, 7)
	press(m, "end")
	checkCursor(t, m, 0, 9)
	press(m, "down")
	checkCursor(t, m, 0, 14)
	press(m, "down")
	checkCursor(t, m, 0, 18)
	press(m, "down")
	checkCursor(t, m, 1, 4)
	press(m, "up", "up")
	checkCursor(t, m, 0, 14)
	press(m, "home", "right", "right", "up", "down")
	checkCursor(t, m, 0, 12)
	press(m, "shift+up")
	if s, e, _ := m.selRange(); s != (pos{0, 7}) || e != (pos{0, 12}) {
		t.Fatalf("selection %v %v", s, e)
	}
	press(m, "left")
	checkCursor(t, m, 0, 7)
	press(m, "pgdown")
	checkCursor(t, m, 1, 7)
	press(m, "ctrl+end")
	checkCursor(t, m, 1, 7)
	press(m, "ctrl+up")
	checkCursor(t, m, 1, 0)
	press(m, "ctrl+up")
	checkCursor(t, m, 0, 0)
}

func TestWordMotion(t *testing.T) {
	m, _ := newM(t, "one, two three\n\nfour\n", 40, 10)
	press(m, "ctrl+right")
	checkCursor(t, m, 0, 3)
	press(m, "alt+right")
	checkCursor(t, m, 0, 8)
	press(m, "ctrl+right", "ctrl+right")
	checkCursor(t, m, 1, 0)
	press(m, "ctrl+left")
	checkCursor(t, m, 0, 14)
	press(m, "ctrl+left")
	checkCursor(t, m, 0, 9)
}

func viewDocs() []string {
	return []string{
		"# Chapter One\n\nThe house stood at the end of a lane that nobody had paved. *Italic shows as italic.*\n\n* * *\n\n```\n<!-- raw blocks are dimmed -->\n```\n",
		"> quoted text that goes on long enough to wrap around the column\n\n- one\n- two that wraps around the narrow column\n\n1. a\n2. b\n3. c\n4. d\n5. e\n6. f\n7. g\n8. h\n9. i\n10. j that wraps around\n",
		"emoji 👨\u200d👩\u200d👧 family and 日本語のテキスト and e\u0301 combining\\\nhard break [link](u) **bold**",
		"",
	}
}

func TestViewDimensions(t *testing.T) {
	for _, src := range viewDocs() {
		for _, o := range []Options{{Width: 30, Height: 12}, {Width: 7, Height: 5}, {Width: 30, Height: 12, Typewriter: true, Focus: true}, {Width: 1, Height: 3}, {Width: 23, Height: 6, Terminators: true}, {Width: 1, Height: 2, Terminators: true}, {Width: 30, Height: 4, Typewriter: true, Terminators: true}} {
			m := New(doc.Parse([]byte(src)), o)
			m.SelectAll()
			for range 3 {
				lines := strings.Split(m.View(), "\n")
				if len(lines) != o.Height {
					t.Fatalf("%+v: %d lines", o, len(lines))
				}
				for i, l := range lines {
					if w := ansi.StringWidth(l); w != o.Width {
						t.Fatalf("%+v line %d width %d: %q", o, i, w, l)
					}
				}
				press(m, "ctrl+end")
				m.Scroll(2)
			}
		}
	}
}

func cellAt(line string, x int) string {
	s := ansi.Strip(line)
	col := 0
	for i := 0; i < len(s); {
		n, w := cluster(s, i)
		if col == x {
			return s[i : i+n]
		}
		col += w
		i += n
	}
	return ""
}

func TestCursorPosMatchesView(t *testing.T) {
	for _, src := range viewDocs()[:3] {
		for _, o := range []Options{{Width: 30, Height: 8}, {Width: 30, Height: 8, Typewriter: true}, {Width: 12, Height: 4}, {Width: 30, Height: 8, Terminators: true}, {Width: 12, Height: 5, Typewriter: true, Terminators: true}} {
			m := New(doc.Parse([]byte(src)), o)
			for p := range m.paras {
				t0 := m.text(p)
				for off := 0; off < len(t0); {
					n, _ := cluster(t0, off)
					m.SetCursor(p, off)
					lines := strings.Split(m.View(), "\n")
					x, y := m.CursorPos()
					want := t0[off : off+n]
					if want == "\n" || want == " " && x == o.Width-1 {
						off += n
						continue
					}
					if y < 0 || cellAt(lines[y], x) != want {
						t.Fatalf("%+v para %d off %d: cursor (%d,%d) shows %q, want %q\n%s", o, p, off, x, y, cellAt(lines[max(y, 0)], x), want, strings.Join(lines, "\n"))
					}
					off += n
				}
			}
		}
	}
}

func TestCursorPosAfterWrap(t *testing.T) {
	m, _ := newM(t, "> aaaa bbbb cccc\n", 14, 5)
	m.SetCursor(0, 12)
	if x, y := m.CursorPos(); x != 6 || y != 1 {
		t.Fatalf("cursor (%d,%d)", x, y)
	}
}

func TestTypewriterCentres(t *testing.T) {
	m, _ := newM(t, strings.Repeat("para\n\n", 40), 20, 11)
	m.SetOptions(Options{Width: 20, Height: 11, Typewriter: true})
	for _, p := range []int{0, 1, 20, 39} {
		m.SetCursor(p, 0)
		m.View()
		if _, y := m.CursorPos(); y != 5 {
			t.Fatalf("para %d at row %d", p, y)
		}
	}
	m.SetOptions(Options{Width: 20, Height: 11})
	m.SetCursor(0, 0)
	if _, y := m.CursorPos(); y != 0 {
		t.Fatalf("plain scroll row %d", y)
	}
	m.SetCursor(39, 0)
	if _, y := m.CursorPos(); y != 10 {
		t.Fatalf("bottom row %d", y)
	}
	m.Scroll(-3)
	if _, y := m.CursorPos(); y != -1 {
		t.Fatalf("scrolled-out cursor row %d", y)
	}
}

func TestMouse(t *testing.T) {
	m, _ := newM(t, "hello world\n\nsecond line\n", 20, 5)
	m.View()
	m.MouseDown(7, 0, 1)
	checkCursor(t, m, 0, 7)
	m.MouseDrag(3, 2)
	m.MouseUp()
	if s, e, _ := m.selRange(); s != (pos{0, 7}) || e != (pos{1, 3}) {
		t.Fatalf("drag selection %v %v", s, e)
	}
	m.MouseDown(8, 2, 2)
	if s, e, _ := m.selRange(); s != (pos{1, 7}) || e != (pos{1, 11}) {
		t.Fatalf("word selection %v %v", s, e)
	}
}

func clonePara(p *doc.Para) doc.Para {
	return doc.Para{Style: p.Style, Runs: append([]doc.Run(nil), p.Runs...)}
}

func TestEditsNeverMutateParas(t *testing.T) {
	m, _ := newM(t, "a **bold** [l](u) c\n\n- x\n- y\n\n```\nraw\n```\n\nlast *it*\n", 30, 6)
	d := m.Doc()
	ptrs := append([]*doc.Para(nil), d.Paras...)
	var vals []doc.Para
	for _, p := range ptrs {
		vals = append(vals, clonePara(p))
	}
	m.SetCursor(0, 4)
	typ(m, "xy z--# ")
	press(m, "enter", "backspace", "backspace", "delete", "shift+down", "ctrl+b", "tab")
	m.SetLink("v")
	m.Paste("p\n\nq")
	m.SelectAll()
	m.ToggleAttr(doc.Bold)
	m.SetStyle(doc.Quote)
	m.ReplaceAll("a", "b")
	m.Cut()
	m.Undo()
	m.Undo()
	for i, p := range ptrs {
		if !reflect.DeepEqual(clonePara(p), vals[i]) || d.Paras[i] != p {
			t.Fatalf("para %d mutated: %+v, was %+v", i, *p, vals[i])
		}
	}
}

func TestReload(t *testing.T) {
	m, _ := newM(t, "a\n\nb\n\nc\n", 20, 5)
	typ(m, "x")
	m.SetCursor(2, 1)
	m.Reload(doc.Parse([]byte("one\n\ntwo\n")))
	checkCursor(t, m, 1, 1)
	if m.Undo() {
		t.Fatal("undo survived reload")
	}
}

func TestWords(t *testing.T) {
	m, _ := newM(t, "one two\n\n    raw words\n\nthree\n", 20, 5)
	if n := m.Words(); n != 3 {
		t.Fatalf("words %d", n)
	}
	typ(m, "zero ")
	if n := m.Words(); n != 4 {
		t.Fatalf("words after edit %d", n)
	}
}

func benchMarkdown(words int) string {
	vocab := strings.Fields("the house stood at end of a lane that nobody had paved winter came early and snow lay deep on fields")
	var b strings.Builder
	n := 0
	for p := 0; n < words; p++ {
		if p%20 == 0 {
			fmt.Fprintf(&b, "## Part %d\n\n", p/20)
			n += 2
		}
		for i := range 100 {
			w := vocab[(p*7+i)%len(vocab)]
			switch i % 17 {
			case 3:
				w = "*" + w + "*"
			case 9:
				w = "**" + w + "**"
			}
			b.WriteString(w)
			b.WriteByte(' ')
		}
		b.WriteString("end.\n\n")
		n += 101
	}
	return b.String()
}

func BenchmarkKeystroke(b *testing.B) {
	d := doc.Parse([]byte(benchMarkdown(150_000)))
	m := New(d, Options{Width: 72, Height: 50, EmDash: true})
	if w := m.Words(); w < 150_000 {
		b.Fatalf("fixture has %d words", w)
	}
	m.SetCursor(len(m.paras)/2, 200)
	m.View()
	k := tea.KeyPressMsg{Code: 'x', Text: "x"}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		m.Update(k)
		_ = m.View()
	}
}

func plainLines(m *Model) []string {
	lines := strings.Split(m.View(), "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(ansi.Strip(l), " ")
	}
	return lines
}

func TestTerminatorRows(t *testing.T) {
	m, _ := newM(t, "one\n\ntwo\n", 23, 10)
	m.SetOptions(Options{Width: 23, Height: 10, Terminators: true})
	raw := strings.Split(m.View(), "\n")
	if !strings.HasPrefix(raw[0], "\x1b[2m") || !strings.HasPrefix(raw[7], "\x1b[2m") {
		t.Fatalf("markers not faint: %q %q", raw[0], raw[7])
	}
	want := []string{
		"₀         ₁         ₂",
		"◥    ▾    ▼    ▾    ▼ ◤",
		" " + strings.Repeat("▔", 21),
		"one",
		"",
		"two",
		" " + strings.Repeat("▁", 21),
		"◿         △         △ ◺",
		"",
		"",
	}
	if got := plainLines(m); !reflect.DeepEqual(got, want) {
		t.Fatalf("view\n%q\nwant\n%q", got, want)
	}
	if x, y := m.CursorPos(); x != 0 || y != 3 {
		t.Fatalf("cursor (%d,%d)", x, y)
	}

	m.SetOptions(Options{Width: 21, Height: 10, Terminators: true})
	got := plainLines(m)
	if got[1] != "◥    ▾    ▼    ▾    ◤" || got[7] != "◿         △         ◺" {
		t.Fatalf("right margin on a tick column: %q %q", got[1], got[7])
	}
	if got[0] != "₀         ₁         ₂" {
		t.Fatalf("ruler %q", got[0])
	}
}

func TestTerminatorsScroll(t *testing.T) {
	m, _ := newM(t, strings.Repeat("para\n\n", 40), 20, 10)
	top := []string{"₀         ₁", "◥    ▾    ▼    ▾   ◤", " " + strings.Repeat("▔", 18)}
	bottom := []string{" " + strings.Repeat("▁", 18), "◿         △        ◺"}
	m.SetOptions(Options{Width: 20, Height: 10})
	m.View()
	m.SetOptions(Options{Width: 20, Height: 10, Terminators: true})
	if got := plainLines(m); !reflect.DeepEqual(got[:3], top) {
		t.Fatalf("enabling at the top hides markers: %q", got[:3])
	}

	press(m, "ctrl+end")
	got := plainLines(m)
	if !reflect.DeepEqual(got[8:], bottom) || got[7] != "para" {
		t.Fatalf("ctrl+end bottom:\n%q", got)
	}
	if x, y := m.CursorPos(); x != 4 || y != 7 {
		t.Fatalf("cursor at end (%d,%d)", x, y)
	}
	m.Scroll(-1000)
	if got := plainLines(m); !reflect.DeepEqual(got[:3], top) || got[3] != "para" {
		t.Fatalf("wheel to top:\n%q", got)
	}
	m.Scroll(1000)
	if got := plainLines(m); got[0] != "◿         △        ◺" {
		t.Fatalf("wheel to end: %q", got[0])
	}

	press(m, "ctrl+home")
	if got := plainLines(m); !reflect.DeepEqual(got[:3], top) {
		t.Fatalf("ctrl+home:\n%q", got)
	}
	if _, y := m.CursorPos(); y != 3 {
		t.Fatalf("ctrl+home cursor row %d", y)
	}

	m.SetCursor(3, 0)
	m.Scroll(5)
	press(m, "pgup")
	checkCursor(t, m, 0, 0)
	if got := plainLines(m); !reflect.DeepEqual(got[:3], top) {
		t.Fatalf("pgup at top:\n%q", got)
	}

	m.SetOptions(Options{Width: 20, Height: 11, Typewriter: true, Terminators: true})
	if got := plainLines(m); !reflect.DeepEqual(got[2:5], top) || got[5] != "para" {
		t.Fatalf("typewriter top:\n%q", got)
	}
	m.SetOptions(Options{Width: 20, Height: 4, Typewriter: true, Terminators: true})
	m.Scroll(-10)
	if got := plainLines(m); !reflect.DeepEqual(got[:3], top) {
		t.Fatalf("short typewriter wheel to top:\n%q", got)
	}
}

func TestTerminatorClicks(t *testing.T) {
	m, _ := newM(t, "hello world\n\nlast line here\n", 20, 10)
	m.SetOptions(Options{Width: 20, Height: 10, Terminators: true})
	m.View()
	m.MouseDown(7, 1, 1)
	m.MouseUp()
	checkCursor(t, m, 0, 7)
	if m.hasSelection() {
		t.Fatal("click selected text")
	}
	m.MouseDown(5, 7, 1)
	m.MouseUp()
	checkCursor(t, m, 1, 5)
	m.MouseDown(2, 6, 1)
	m.MouseUp()
	checkCursor(t, m, 1, 2)
	if x, y := m.CursorPos(); x != 2 || y != 5 {
		t.Fatalf("cursor (%d,%d)", x, y)
	}
}

func TestJoinEmptyRawKeepsTailStyle(t *testing.T) {
	m, _ := newM(t, "intro\n\n<!-- note -->\n\nShe said *never* and **left**.\n", 40, 10)
	m.SetCursor(1, 0)
	press(m, "shift+down", "shift+home", "delete")
	check(t, m, "intro\n\nShe said *never* and **left**.\n")
	m, _ = newM(t, "<!-- note -->\n\n*a*\n", 40, 10)
	m.SetCursor(0, 0)
	press(m, "shift+end", "delete", "delete")
	check(t, m, "*a*\n")
	m, _ = newM(t, "<!-- note -->\n", 40, 10)
	press(m, "ctrl+a", "delete")
	m.SetStyle(doc.Raw)
	typ(m, "<b>")
	check(t, m, "<b>\n")
}

func TestEnterAtRawStart(t *testing.T) {
	m, _ := newM(t, "---\ntitle: Book\n---\n\nbody\n", 40, 10)
	m.SetCursor(0, 0)
	press(m, "enter")
	typ(m, "x")
	check(t, m, "---\ntitle: Book\n---\n\nx\n\nbody\n")
	m, _ = newM(t, "a\n\n<!-- note -->\n", 40, 10)
	m.SetCursor(1, 0)
	press(m, "enter")
	typ(m, "x")
	check(t, m, "a\n\nx\n\n<!-- note -->\n")
}
