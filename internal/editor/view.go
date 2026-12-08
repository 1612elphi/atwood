package editor

import (
	"sort"
	"strconv"
	"strings"

	"github.com/1612elphi/atwood/internal/doc"
)

type line struct{ start, end, x int }

type layout struct {
	width, indent int
	lines         []line
}

func (l *layout) lineOf(o int) int {
	return max(sort.Search(len(l.lines), func(i int) bool { return l.lines[i].start > o })-1, 0)
}

// wrap breaks s into lines of at most w cells, after spaces where possible.
// Spaces never wrap, so a line may overflow by trailing spaces.
func wrap(s string, w int) []line {
	var lines []line
	start, col, brk, brkCol := 0, 0, -1, 0
	for i := 0; i < len(s); {
		c := s[i]
		if c == '\n' {
			lines = append(lines, line{start: start, end: i})
			i++
			start, col, brk = i, 0, -1
			continue
		}
		n, cw := cluster(s, i)
		if c == ' ' {
			i += n
			col += cw
			brk, brkCol = i, col
			continue
		}
		if col+cw > w && col > 0 {
			if brk > start {
				lines = append(lines, line{start: start, end: brk})
				start, col = brk, col-brkCol
			}
			if col+cw > w && col > 0 {
				lines = append(lines, line{start: start, end: i})
				start, col = i, 0
			}
			brk = -1
		}
		col += cw
		i += n
	}
	return append(lines, line{start: start, end: len(s)})
}

func (m *Model) numberAt(i int) int {
	n := 1
	for j := i - 1; j >= 0 && m.paras[j].Style == doc.Number; j-- {
		n++
	}
	return n
}

func (m *Model) label(i int) string { return strconv.Itoa(m.numberAt(i)) + ". " }

func (m *Model) indent(i int) int {
	switch m.paras[i].Style {
	case doc.Quote:
		return 4
	case doc.Bullet:
		return 2
	case doc.Number:
		return len(m.label(i))
	case doc.Raw:
		return 1
	}
	return 0
}

func (m *Model) lay(i int) *layout {
	p := m.paras[i]
	w, ind := m.opt.Width, m.indent(i)
	if l, ok := m.layouts[p]; ok && l.width == w && l.indent == ind {
		return l
	}
	if len(m.layouts) > 2*len(m.paras)+256 {
		m.layouts = prune(m.layouts, m.paras)
	}
	l := &layout{width: w, indent: ind}
	switch p.Style {
	case doc.Break:
		l.lines = []line{{x: max((w-5)/2, 0)}}
	case doc.H1:
		t := p.Text()
		l.lines = wrap(t, max(w, 1))
		for k, ln := range l.lines {
			l.lines[k].x = max((w-strWidth(strings.TrimRight(t[ln.start:ln.end], " ")))/2, 0)
		}
	default:
		l.lines = wrap(p.Text(), max(w-ind, 1))
		for k := range l.lines {
			l.lines[k].x = ind
		}
	}
	m.layouts[p] = l
	return l
}

func (m *Model) gap(i int) int {
	list := func(s doc.Style) bool { return s == doc.Bullet || s == doc.Number }
	if i == 0 || list(m.paras[i-1].Style) && list(m.paras[i].Style) {
		return 0
	}
	return 1
}

func (m *Model) rows(i int) int {
	n := m.gap(i) + len(m.lay(i).lines)
	if m.opt.Terminators && i == len(m.paras)-1 {
		n += 2
	}
	return n
}

// head is the first row of the content: the top terminator rows sit at
// negative offsets of paragraph 0.
func (m *Model) head() int {
	if m.opt.Terminators {
		return -3
	}
	return 0
}

// move returns the row n rows after r (before, when negative). It stops at
// the last row; above the first paragraph r.o goes negative.
func (m *Model) move(r pos, n int) pos {
	for n > 0 {
		rows := m.rows(r.p)
		if r.o+n < rows {
			r.o += n
			return r
		}
		if r.p == len(m.paras)-1 {
			r.o = rows - 1
			return r
		}
		n -= rows - r.o
		r = pos{r.p + 1, 0}
	}
	for n < 0 {
		if r.o+n >= 0 || r.p == 0 {
			r.o += n
			return r
		}
		n += r.o + 1
		r.p--
		r.o = m.rows(r.p) - 1
	}
	return r
}

// dist returns the number of rows from a down to b, at least limit+1 when
// that is exceeded, and -1 when b is above a.
func (m *Model) dist(a, b pos, limit int) int {
	if b.less(a) {
		return -1
	}
	if a.p == b.p {
		return b.o - a.o
	}
	n := m.rows(a.p) - a.o
	for p := a.p + 1; p < b.p; p++ {
		if n > limit {
			return n
		}
		n += m.rows(p)
	}
	return n + b.o
}

func (m *Model) cursorXY() (x int, r pos) {
	c := m.cur
	l := m.lay(c.p)
	li := l.lineOf(c.o)
	ln := l.lines[li]
	x = ln.x
	if m.paras[c.p].Style != doc.Break {
		x += strWidth(m.text(c.p)[ln.start:c.o])
	}
	return x, pos{c.p, m.gap(c.p) + li}
}

func (m *Model) offsetAt(p, li, x int) int {
	if m.paras[p].Style == doc.Break {
		return 0
	}
	l := m.lay(p)
	ln := l.lines[li]
	t := m.text(p)
	soft := li+1 < len(l.lines) && l.lines[li+1].start == ln.end
	col, o := ln.x, ln.start
	for o < ln.end {
		n, w := cluster(t, o)
		if x < col+(w+1)/2 || soft && o+n == ln.end {
			break
		}
		col += w
		o += n
	}
	return o
}

func (m *Model) minTop() int {
	if m.opt.Typewriter {
		return min(-(m.opt.Height / 2), m.head())
	}
	return m.head()
}

func (m *Model) scroll(n int) {
	m.top = m.move(m.top, n)
	if m.top.p == 0 {
		m.top.o = max(m.top.o, m.minTop())
	}
}

func (m *Model) fix() {
	if !m.follow {
		return
	}
	m.follow = false
	h := max(m.opt.Height, 1)
	_, c := m.cursorXY()
	if m.opt.Typewriter {
		m.top = m.move(c, -(h / 2))
		return
	}
	m.top = m.clampTop(m.top)
	tail := 0
	if m.opt.Terminators && c.p == len(m.paras)-1 && c.o == m.rows(c.p)-3 {
		tail = min(2, h-1)
	}
	if c.less(m.top) {
		m.top = c
	} else if m.dist(m.top, c, h)+tail >= h {
		m.top = m.move(c, 1-h+tail)
	}
	if m.top.p == 0 {
		m.top.o = max(m.top.o, m.head())
		if m.top.o <= 0 && m.dist(pos{0, m.head()}, c, h) < h {
			m.top.o = m.head()
		}
	}
}

func (m *Model) clampTop(t pos) pos {
	if t.p >= len(m.paras) {
		return m.move(pos{len(m.paras) - 1, 0}, 1<<30)
	}
	if t.o >= m.rows(t.p) {
		t.o = m.rows(t.p) - 1
	}
	if t.p == 0 {
		t.o = max(t.o, m.minTop())
	}
	return t
}

// Scroll moves the view by n rows without moving the cursor.
func (m *Model) Scroll(n int) {
	m.fix()
	m.top = m.clampTop(m.top)
	m.scroll(n)
}

// CursorPos returns the cursor cell within View, or (-1, -1) when the cursor
// is scrolled out of view.
func (m *Model) CursorPos() (x, y int) {
	m.fix()
	x, c := m.cursorXY()
	y = m.dist(m.clampTop(m.top), c, m.opt.Height)
	if y < 0 || y >= m.opt.Height || m.opt.Width <= 0 {
		return -1, -1
	}
	return min(x, m.opt.Width-1), y
}

func (m *Model) posAt(x, y int) pos {
	m.fix()
	r := m.move(m.clampTop(m.top), y)
	if r.o < 0 {
		return pos{0, m.offsetAt(0, 0, x)}
	}
	li := min(max(r.o-m.gap(r.p), 0), len(m.lay(r.p).lines)-1)
	return pos{r.p, m.offsetAt(r.p, li, x)}
}

// MouseDown places the cursor at view cell (x, y); clicks == 2 selects the
// word there.
func (m *Model) MouseDown(x, y, clicks int) {
	c := m.posAt(x, y)
	m.cur = c
	m.moveTo(c, true)
	if clicks == 2 {
		a, b := wordAt(m.text(c.p), c.o)
		m.selectRange(c.p, a, b)
	}
	m.dragging = true
}

// MouseDrag extends the selection to view cell (x, y) during a drag.
func (m *Model) MouseDrag(x, y int) {
	if m.dragging {
		m.moveTo(m.posAt(x, y), true)
	}
}

// MouseUp ends a drag.
func (m *Model) MouseUp() { m.dragging = false }

const (
	sBold = 1 << iota
	sFaint
	sItalic
	sUnder
	sRev
)

var sgr = func() (t [32]string) {
	codes := []string{"1", "2", "3", "4", "7"}
	for mask := 1; mask < 32; mask++ {
		var ps []string
		for i, c := range codes {
			if mask&(1<<i) != 0 {
				ps = append(ps, c)
			}
		}
		t[mask] = "\x1b[" + strings.Join(ps, ";") + "m"
	}
	return
}()

type liner struct {
	b      *strings.Builder
	col, w int
}

func (l *liner) text(s string, mask int) {
	if s == "" || l.col >= l.w {
		return
	}
	if mask != 0 {
		l.b.WriteString(sgr[mask])
	}
	for i := 0; i < len(s); {
		n, cw := cluster(s, i)
		if l.col+cw > l.w {
			break
		}
		if c := s[i]; c < 0x20 || c == 0x7f {
			l.b.WriteByte(' ')
		} else {
			l.b.WriteString(s[i : i+n])
		}
		l.col += cw
		i += n
	}
	if mask != 0 {
		l.b.WriteString("\x1b[m")
	}
}

func (l *liner) pad(to int) {
	for ; l.col < min(to, l.w); l.col++ {
		l.b.WriteByte(' ')
	}
}

// View renders exactly Height lines, each Width cells wide.
func (m *Model) View() string {
	h, w := m.opt.Height, m.opt.Width
	if h <= 0 || w <= 0 {
		return ""
	}
	m.fix()
	var b strings.Builder
	b.Grow(h * (w + 16))
	s, e, sel := m.selRange()
	r := m.clampTop(m.top)
	for y := range h {
		if y > 0 {
			b.WriteByte('\n')
		}
		l := liner{b: &b, w: w}
		switch {
		case r.p >= len(m.paras):
		case r.o < 0:
			if r.o >= -3 && m.opt.Terminators {
				l.text(terminator(r.o+3, w), sFaint)
			}
		case r.o >= m.gap(r.p):
			if li := r.o - m.gap(r.p); li < len(m.lay(r.p).lines) {
				m.renderLine(&l, r.p, li, s, e, sel)
			} else {
				l.text(terminator(3+li-len(m.lay(r.p).lines), w), sFaint)
			}
		}
		l.pad(w)
		if r.o++; r.p < len(m.paras) && r.o >= m.rows(r.p) {
			r = pos{r.p + 1, 0}
		}
	}
	return b.String()
}

// terminator returns WordGrinder's page-edge marker row k of width w: rows
// 0–2 sit above the document, 3–4 below it.
func terminator(k, w int) string {
	var b strings.Builder
	for x := range w {
		c := " "
		switch k {
		case 0:
			if x%10 == 0 {
				c = string(rune('₀' + x/10%10))
			}
		case 1:
			switch {
			case x == w-1:
				c = "◤"
			case x == 0:
				c = "◥"
			case x%10 == 0:
				c = "▼"
			case x%10 == 5:
				c = "▾"
			}
		case 2:
			if x > 0 && x < w-1 {
				c = "▔"
			}
		case 3:
			if x > 0 && x < w-1 {
				c = "▁"
			}
		case 4:
			switch {
			case x == w-1:
				c = "◺"
			case x == 0:
				c = "◿"
			case x%10 == 0:
				c = "△"
			}
		}
		b.WriteString(c)
	}
	return b.String()
}

func (m *Model) renderLine(l *liner, p, li int, s, e pos, sel bool) {
	para := m.paras[p]
	ln := m.lay(p).lines[li]
	base := 0
	if m.opt.Focus && p != m.cur.p {
		base = sFaint
	}
	switch para.Style {
	case doc.H1, doc.H2:
		base |= sBold
	case doc.H3:
		base |= sBold | sFaint
	case doc.Raw:
		base |= sFaint
	}
	inSel := sel && s.p <= p && p <= e.p
	switch para.Style {
	case doc.Quote:
		l.text("  │ ", base&sFaint)
	case doc.Bullet, doc.Number:
		lab := "• "
		if para.Style == doc.Number {
			lab = m.label(p)
		}
		if li > 0 {
			lab = strings.Repeat(" ", strWidth(lab))
		}
		l.text(lab, base&sFaint)
	case doc.Raw:
		l.text("▏", sFaint)
	case doc.Break:
		l.pad(ln.x)
		mask := base
		if inSel && p < e.p {
			mask |= sRev
		}
		l.text("* * *", mask)
		return
	}
	l.pad(ln.x)
	selA, selB := -1, -1
	if inSel {
		selA, selB = 0, textLen(para.Runs)+1
		if p == s.p {
			selA = s.o
		}
		if p == e.p {
			selB = e.o
		}
	}
	off := 0
	for _, r := range para.Runs {
		rs := off
		off += len(r.Text)
		lo, hi := max(rs, ln.start), min(off, ln.end)
		mask := base
		if r.Attr&doc.Bold != 0 {
			mask |= sBold
		}
		if r.Attr&doc.Italic != 0 {
			mask |= sItalic
		}
		if r.Link != "" {
			mask |= sUnder
		}
		for lo < hi {
			end := hi
			if selA > lo && selA < end {
				end = selA
			}
			if selB > lo && selB < end {
				end = selB
			}
			mk := mask
			if lo >= selA && lo < selB {
				mk |= sRev
			}
			l.text(r.Text[lo-rs:end-rs], mk)
			lo = end
		}
	}
	if inSel && p < e.p && li == len(m.lay(p).lines)-1 {
		l.text(" ", sRev)
	}
}
