package editor

import (
	"slices"
	"unicode"
	"unicode/utf8"

	"github.com/1612elphi/atwood/internal/doc"
	"github.com/charmbracelet/x/ansi"
	"github.com/rivo/uniseg"
)

type pos struct{ p, o int }

func (a pos) less(b pos) bool { return a.p < b.p || a.p == b.p && a.o < b.o }

func textLen(rs []doc.Run) int {
	n := 0
	for _, r := range rs {
		n += len(r.Text)
	}
	return n
}

func slice(rs []doc.Run, a, b int) []doc.Run {
	var out []doc.Run
	off := 0
	for _, r := range rs {
		s, e := off, off+len(r.Text)
		off = e
		if e <= a || s >= b {
			continue
		}
		r.Text = r.Text[max(a, s)-s : min(b, e)-s]
		out = append(out, r)
	}
	return out
}

func cat(parts ...[]doc.Run) []doc.Run {
	n := 0
	for _, p := range parts {
		n += len(p)
	}
	out := make([]doc.Run, 0, n)
	for _, p := range parts {
		out = append(out, p...)
	}
	return doc.NormaliseRuns(out)
}

func runAt(rs []doc.Run, o int) doc.Run {
	if o < 0 {
		return doc.Run{}
	}
	for _, r := range rs {
		if o < len(r.Text) {
			return r
		}
		o -= len(r.Text)
	}
	return doc.Run{}
}

func linkSpan(rs []doc.Run, o int) (a, b int, url string) {
	k, off := -1, 0
	starts := make([]int, len(rs)+1)
	for i, r := range rs {
		starts[i] = off
		if r.Link != "" && off <= o && o <= off+len(r.Text) && (k < 0 || o < off+len(r.Text)) {
			k = i
		}
		off += len(r.Text)
	}
	starts[len(rs)] = off
	if k < 0 {
		return 0, 0, ""
	}
	url = rs[k].Link
	i, j := k, k+1
	for i > 0 && rs[i-1].Link == url {
		i--
	}
	for j < len(rs) && rs[j].Link == url {
		j++
	}
	return starts[i], starts[j], url
}

// Control characters count as one cell because they render as a space.
func cluster(s string, i int) (n, w int) {
	c := s[i]
	if c < 0x20 || c == 0x7f {
		return 1, 1
	}
	if c < utf8.RuneSelf && (i+1 == len(s) || s[i+1] < utf8.RuneSelf) {
		return 1, 1
	}
	cl, _, _, _ := uniseg.FirstGraphemeClusterInString(s[i:], -1)
	// ansi widths match what lipgloss and the Bubble Tea renderer assume.
	return len(cl), ansi.StringWidth(cl)
}

func strWidth(s string) int {
	w := 0
	for i := 0; i < len(s); {
		n, cw := cluster(s, i)
		w += cw
		i += n
	}
	return w
}

func prevBoundary(s string, o int) int {
	if o > 0 && s[o-1] < utf8.RuneSelf {
		return o - 1
	}
	i := 0
	for {
		n, _ := cluster(s, i)
		if i+n >= o {
			return i
		}
		i += n
	}
}

func snap(s string, o int) int {
	o = min(max(o, 0), len(s))
	i := 0
	for i < o {
		n, _ := cluster(s, i)
		if i+n > o {
			break
		}
		i += n
	}
	return i
}

func isWord(w string) bool {
	for _, r := range w {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return true
		}
	}
	return false
}

func wordRight(s string, o int) int {
	i, state := 0, -1
	for rest := s; len(rest) > 0; {
		var w string
		w, rest, state = uniseg.FirstWordInString(rest, state)
		i += len(w)
		if i > o && isWord(w) {
			return i
		}
	}
	return len(s)
}

func wordLeft(s string, o int) int {
	i, best, state := 0, 0, -1
	for rest := s; len(rest) > 0 && i < o; {
		var w string
		w, rest, state = uniseg.FirstWordInString(rest, state)
		if isWord(w) {
			best = i
		}
		i += len(w)
	}
	return best
}

func wordAt(s string, o int) (int, int) {
	i, state := 0, -1
	for rest := s; len(rest) > 0; {
		var w string
		w, rest, state = uniseg.FirstWordInString(rest, state)
		if o < i+len(w) {
			return i, i + len(w)
		}
		i += len(w)
	}
	return o, o
}

type piece struct {
	style doc.Style
	runs  []doc.Run
	none  bool
}

// join merges y onto x. A Break never merges; an empty piece next to a Break
// is dropped. gone reports that x is not in the result.
func join(x, y piece, fromX bool) (out []piece, gone bool) {
	switch {
	case x.none:
		return []piece{y}, true
	case x.style == doc.Break || y.style == doc.Break:
		if len(x.runs) == 0 && x.style != doc.Break {
			return []piece{y}, true
		}
		if len(y.runs) == 0 && y.style != doc.Break {
			return []piece{x}, false
		}
		return []piece{x, y}, false
	}
	st := y.style
	if fromX {
		st = x.style
	}
	runs := cat(x.runs, y.runs)
	if st == doc.Raw && (x.style != doc.Raw || y.style != doc.Raw) {
		runs = flat(runs)
	}
	return []piece{{style: st, runs: runs}}, false
}

func flat(rs []doc.Run) []doc.Run {
	t := (&doc.Para{Runs: rs}).Text()
	if t == "" {
		return nil
	}
	return []doc.Run{{Text: t}}
}

func joinLast(out []piece, y piece, fromX bool) ([]piece, bool) {
	j, gone := join(out[len(out)-1], y, fromX)
	return append(out[:len(out)-1], j...), gone
}

// splice replaces [s, e) with frag. A single fragment paragraph merges into
// the paragraph at s and keeps its style; otherwise the first fragment
// paragraph merges with the head and the last with the tail. The cursor
// lands at the end of the inserted content.
func (m *Model) splice(s, e pos, frag []*doc.Para) {
	ps, pe := m.paras[s.p], m.paras[e.p]
	head := piece{style: ps.Style, runs: slice(ps.Runs, 0, s.o), none: ps.Style == doc.Break}
	tail := piece{style: pe.Style, runs: slice(pe.Runs, e.o, textLen(pe.Runs))}
	out := []piece{head}
	if len(frag) > 0 {
		out, _ = joinLast(out, piece{style: frag[0].Style, runs: frag[0].Runs}, len(frag) == 1 || len(head.runs) > 0)
		for _, f := range frag[1:] {
			out = append(out, piece{style: f.Style, runs: f.Runs})
		}
	}
	idx, off := len(out)-1, textLen(out[len(out)-1].runs)
	out, gone := joinLast(out, tail, true)
	if gone {
		off = 0
	}
	np := make([]*doc.Para, len(out))
	for i, pc := range out {
		np[i] = &doc.Para{Style: pc.style, Runs: pc.runs}
	}
	m.own()
	m.paras = slices.Replace(m.paras, s.p, e.p+1, np...)
	m.cur, m.anchor, m.sel = pos{s.p + idx, off}, pos{s.p + idx, off}, false
	m.changed()
}

func (m *Model) replaceText(s, e pos, t string, a doc.Attr, link string) {
	st := m.paras[s.p].Style
	if st == doc.Break {
		st = doc.Plain
	}
	m.splice(s, e, []*doc.Para{{Style: st, Runs: []doc.Run{{Text: t, Attr: a, Link: link}}}})
}

func (m *Model) removePara(i int) {
	m.own()
	if len(m.paras) == 1 {
		m.paras[0] = &doc.Para{}
	} else {
		m.paras = slices.Delete(m.paras, i, i+1)
	}
	m.sel = false
	m.changed()
}

// mapRuns applies f to the selected runs of modelled paragraphs as one undo
// entry; it reports whether anything changed.
func (m *Model) mapRuns(s, e pos, f func(doc.Run) doc.Run) bool {
	type change struct {
		i int
		p *doc.Para
	}
	var chs []change
	for i := s.p; i <= e.p; i++ {
		p := m.paras[i]
		if p.Style == doc.Raw || p.Style == doc.Break {
			continue
		}
		lo, hi := 0, textLen(p.Runs)
		if i == s.p {
			lo = s.o
		}
		if i == e.p {
			hi = e.o
		}
		if lo >= hi {
			continue
		}
		mid := slice(p.Runs, lo, hi)
		for k := range mid {
			mid[k] = f(mid[k])
		}
		runs := cat(slice(p.Runs, 0, lo), mid, slice(p.Runs, hi, textLen(p.Runs)))
		if !slices.Equal(runs, p.Runs) {
			chs = append(chs, change{i, &doc.Para{Style: p.Style, Runs: runs}})
		}
	}
	if len(chs) == 0 {
		return false
	}
	m.checkpoint()
	m.own()
	for _, c := range chs {
		m.paras[c.i] = c.p
	}
	m.changed()
	return true
}

func foldEq(a, b rune) bool {
	if a == b {
		return true
	}
	if a < utf8.RuneSelf && b < utf8.RuneSelf {
		return 'A' <= a && a <= 'Z' && a+32 == b || 'A' <= b && b <= 'Z' && b+32 == a
	}
	for r := unicode.SimpleFold(a); r != a; r = unicode.SimpleFold(r) {
		if r == b {
			return true
		}
	}
	return false
}

func prefixFold(s, q string) (int, bool) {
	n := 0
	for len(q) > 0 {
		if n >= len(s) {
			return 0, false
		}
		a, an := utf8.DecodeRuneInString(s[n:])
		b, bn := utf8.DecodeRuneInString(q)
		if !foldEq(a, b) {
			return 0, false
		}
		n += an
		q = q[bn:]
	}
	return n, true
}

// findFold returns the first match of q in s starting at or after from.
func findFold(s, q string, from int) (int, int, bool) {
	for i := from; i < len(s); i++ {
		if !utf8.RuneStart(s[i]) {
			continue
		}
		if n, ok := prefixFold(s[i:], q); ok {
			return i, i + n, true
		}
	}
	return 0, 0, false
}

// lastFold returns the last match of q in s starting before to.
func lastFold(s, q string, to int) (int, int, bool) {
	a, b, ok := 0, 0, false
	for i := 0; i < len(s) && i < to; {
		x, y, found := findFold(s, q, i)
		if !found || x >= to {
			break
		}
		a, b, ok = x, y, true
		i = x + 1
	}
	return a, b, ok
}
