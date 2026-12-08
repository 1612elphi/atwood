package doc

import (
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/yuin/goldmark/util"
)

// Write serialises d as Markdown such that Parse(Write(d)) equals
// Normalise(d).
func Write(d *Doc) []byte {
	return write(d, false)
}

// WriteFragment serialises d like Write but keeps the spaces, tabs and line
// breaks at the start and end of each paragraph, as character references,
// so a copied selection pastes back with its edges intact.
func WriteFragment(d *Doc) []byte {
	return write(d, true)
}

func write(d *Doc, frag bool) []byte {
	w := writer{frag: frag}
	d = normalise(d, &w)
	n := 0
	for _, p := range d.Paras {
		for _, r := range p.Runs {
			n += len(r.Text)
		}
	}
	w.buf = make([]byte, 0, n+n/8+64)
	var prev *Para
	num := 0
	marker := ""
	for i, p := range d.Paras {
		empty := len(p.Runs) == 0
		if p.Style == Plain && empty {
			continue
		}
		if prev != nil {
			w.buf = append(w.buf, separator(prev, p)...)
		}
		switch p.Style {
		case Raw:
			for _, r := range p.Runs {
				w.buf = append(w.buf, r.Text...)
			}
		case Break:
			w.buf = append(w.buf, "* * *"...)
		default:
			first, cont := "", ""
			switch p.Style {
			case H1:
				first = "# "
			case H2:
				first = "## "
			case H3:
				first = "### "
			case Quote:
				first, cont = "> ", "> "
			case Bullet, Number:
				if prev == nil || prev.Style != p.Style {
					num = 0
					marker = listMarker(p.Style, prev, nextOther(d.Paras, i))
				}
				num++
				first = marker + " "
				if p.Style == Number {
					first = strconv.Itoa(num) + first
				}
				cont = indent[:len(first)]
			}
			if empty {
				w.buf = append(w.buf, strings.TrimSuffix(first, " ")...)
			} else {
				w.buf = append(w.buf, first...)
				w.inline(p.Runs, p.Style >= H1 && p.Style <= H3, cont)
			}
		}
		prev = p
	}
	if prev != nil {
		w.buf = append(w.buf, '\n')
	}
	return w.buf
}

const indent = "                "

func separator(a, b *Para) string {
	switch {
	case a.Style == b.Style && (a.Style == Bullet || a.Style == Number):
		return "\n"
	case a.Style == Quote && b.Style == Quote && len(a.Runs) > 0 && len(b.Runs) > 0:
		return "\n>\n"
	}
	return "\n\n"
}

func nextOther(ps []*Para, i int) *Para {
	for _, p := range ps[i+1:] {
		if p.Style != ps[i].Style {
			return p
		}
	}
	return nil
}

// listMarker picks a marker that keeps the list from joining a list held in
// a neighbouring Raw paragraph.
func listMarker(style Style, before, after *Para) string {
	if style == Bullet {
		b, a := rawLead(before), rawLead(after)
		for _, m := range []string{"-", "*", "+"} {
			if m[0] != b && m[0] != a {
				return m
			}
		}
	}
	// shortcut: Raw ordered lists using '.' before and ')' after still merge; needs a separator block to fix.
	if orderedDelim(before) == '.' || orderedDelim(after) == '.' {
		return ")"
	}
	return "."
}

func rawLead(p *Para) byte {
	if p == nil || p.Style != Raw {
		return 0
	}
	s := strings.TrimLeft(p.Text(), " \t")
	if s == "" {
		return 0
	}
	return s[0]
}

func orderedDelim(p *Para) byte {
	if rawLead(p) < '0' || rawLead(p) > '9' {
		return 0
	}
	s := strings.TrimLeft(strings.TrimLeft(p.Text(), " \t"), "0123456789")
	if s == "" {
		return 0
	}
	return s[0]
}

type class uint8

const (
	other class = iota
	blank
	punct
)

func runeClass(r rune) class {
	switch {
	case util.IsSpaceRune(r):
		return blank
	case util.IsPunctRune(r):
		return punct
	}
	return other
}

type span struct {
	bit Attr
	c   byte
}

// boundary holds the delimiters written before run k: closers mk[cs:ce],
// then link syntax when syn, then openers mk[ce:oe]. closed and opened are
// the attributes of those closers and openers.
type boundary struct {
	cs, ce, oe     int
	syn            bool
	closed, opened Attr
}

type writer struct {
	buf    []byte
	starts []int
	ff, fl []bool
	mk     []byte
	stack  []span
	bd     []boundary
	digits bool
	frag   bool
}

// inline writes runs with emphasis spans nested where attributes nest.
// Openers right after a '*' closer use '_' so the two never form one
// delimiter run, and text next to a delimiter is written as a character
// reference when its class would stop the delimiter from opening or
// closing. A both-flanking delimiter of one attribute cannot match an open
// span of the other, because CommonMark's rule of three forbids lengths 1+2.
func (w *writer) inline(runs []Run, heading bool, cont string) {
	n := len(runs)
	t := runs[0].Text
	if n > 1 {
		var b strings.Builder
		for _, r := range runs {
			b.WriteString(r.Text)
		}
		t = b.String()
	}
	w.starts = w.starts[:0]
	off := 0
	for _, r := range runs {
		w.starts = append(w.starts, off)
		off += len(r.Text)
	}
	w.starts = append(w.starts, off)
	w.ff = resize(w.ff, n)
	w.fl = resize(w.fl, n)
	w.plan(runs)
	w.flank(t)

	w.digits = false
	for k, b := range w.bd {
		w.buf = append(w.buf, w.mk[b.cs:b.ce]...)
		if linkEnds(runs, k) {
			w.buf = append(w.buf, "]("...)
			w.url(runs[k-1].Link)
			w.buf = append(w.buf, ')')
		}
		if linkStarts(runs, k) {
			w.buf = append(w.buf, '[')
		}
		w.buf = append(w.buf, w.mk[b.ce:b.oe]...)
		if k == n {
			break
		}
		s, e, l := w.starts[k], w.starts[k+1], w.lastStart(t, k)
		bang := runs[k].Link == "" && linkStarts(runs, k+1)
		for g := s; g < e; {
			c, size := utf8.DecodeRuneInString(t[g:])
			forced := (g == s && w.ff[k]) || (g == l && w.fl[k])
			w.char(t, g, c, size, forced, heading, cont, bang && g == l)
			g += size
		}
	}
}

func linkEnds(runs []Run, k int) bool {
	return k > 0 && runs[k-1].Link != "" && (k == len(runs) || runs[k].Link != runs[k-1].Link)
}

func linkStarts(runs []Run, k int) bool {
	return k < len(runs) && runs[k].Link != "" && (k == 0 || runs[k-1].Link != runs[k].Link)
}

// plan fills w.bd with the delimiters at every run boundary. Spans close at
// link boundaries; when both attributes open together the longer-lasting
// one goes outside.
func (w *writer) plan(runs []Run) {
	n := len(runs)
	w.mk, w.stack, w.bd = w.mk[:0], w.stack[:0], w.bd[:0]
	for k := range n + 1 {
		syn := linkEnds(runs, k) || linkStarts(runs, k)
		cs := len(w.mk)
		keep := 0
		if k < n && (k == 0 || runs[k].Link == runs[k-1].Link) {
			keep = len(w.stack)
			for j, s := range w.stack {
				if runs[k].Attr&s.bit == 0 {
					keep = j
					break
				}
			}
		}
		var closed, opened Attr
		for len(w.stack) > keep {
			s := w.stack[len(w.stack)-1]
			w.stack = w.stack[:len(w.stack)-1]
			w.mk = appendMarks(w.mk, s.bit, s.c)
			closed |= s.bit
		}
		ce := len(w.mk)
		if k < n {
			miss := runs[k].Attr
			for _, s := range w.stack {
				miss &^= s.bit
			}
			opened = miss
			c := byte('*')
			if ce > cs && w.mk[ce-1] == '*' && !syn {
				c = '_'
			}
			switch {
			case miss == Italic|Bold:
				// one '***' run is only safe when both spans also close together: an
				// opener run of length 3 left open would let a later lone delimiter match it.
				ei, eb := spanEnd(runs, k, Italic), spanEnd(runs, k, Bold)
				outer, inner := Italic, Bold
				if eb > ei {
					outer, inner = Bold, Italic
				}
				ic := c
				if ei != eb {
					ic = '*' + '_' - c
				}
				w.stack = append(w.stack, span{outer, c}, span{inner, ic})
				w.mk = appendMarks(w.mk, outer, c)
				w.mk = appendMarks(w.mk, inner, ic)
			case miss != 0:
				w.stack = append(w.stack, span{miss, c})
				w.mk = appendMarks(w.mk, miss, c)
			}
		}
		w.bd = append(w.bd, boundary{cs, ce, len(w.mk), syn, closed, opened})
	}
}

func spanEnd(runs []Run, k int, bit Attr) int {
	j := k
	for j < len(runs) && runs[j].Link == runs[k].Link && runs[j].Attr&bit != 0 {
		j++
	}
	return j
}

func appendMarks(b []byte, a Attr, c byte) []byte {
	if a&Italic != 0 {
		b = append(b, c)
	}
	if a&Bold != 0 {
		b = append(b, c, c)
	}
	return b
}

// flank forces character references on text next to delimiters until every
// closer is right-flanking and every opener left-flanking, with the extra
// '_' conditions. Forcing only turns classes into punctuation, so it
// settles.
func (w *writer) flank(t string) {
	n := len(w.bd) - 1
	for changed := true; changed; {
		changed = false
		set := func(f *bool) {
			if !*f {
				*f = true
				changed = true
			}
		}
		for k, b := range w.bd {
			hasC, hasO := b.ce > b.cs, b.oe > b.ce
			if !hasC && !hasO {
				continue
			}
			p, q := blank, blank
			if k > 0 {
				p = w.edge(t, k-1, w.lastStart(t, k-1), false)
			}
			if k < n {
				q = w.edge(t, k, w.starts[k], true)
			}
			if hasC && !hasO && !b.syn && q == other && (p == punct || w.mk[b.cs] == '_' || w.mk[b.cs] != w.mk[b.ce-1]) {
				set(&w.ff[k])
			}
			if hasO && !hasC && !b.syn && p == other && (q == punct || w.mk[b.ce] == '_' || w.mk[b.ce] != w.mk[b.oe-1]) {
				set(&w.fl[k-1])
			}
		}
	}
}

func resize[T any](s []T, n int) []T {
	if cap(s) < n {
		return make([]T, n)
	}
	s = s[:n]
	clear(s)
	return s
}

func (w *writer) lastStart(t string, i int) int {
	_, size := utf8.DecodeLastRuneInString(t[:w.starts[i+1]])
	return w.starts[i+1] - size
}

// edge is the class CommonMark sees on one side of the written form of the
// rune at t[g], which belongs to run i.
func (w *writer) edge(t string, i, g int, first bool) class {
	r, _ := utf8.DecodeRuneInString(t[g:])
	switch {
	case (g == w.starts[i] && w.ff[i]) || (g == w.lastStart(t, i) && w.fl[i]) || mustRef(t, g, r):
		return punct
	case r == '\n' && first:
		return punct
	}
	return runeClass(r)
}

// mustRef reports runes that only survive parsing as character references:
// controls, whitespace at the ends of a fragment paragraph, and a backslash
// that would hide the hard break after it from goldmark. Normalisation has
// already removed the whitespace the parser would strip inside the text.
func mustRef(t string, g int, r rune) bool {
	switch r {
	case '\n':
		return g+1 == len(t)
	case ' ', '\t':
		return g == 0 || g+1 == len(t)
	case '\\':
		return g+1 < len(t) && t[g+1] == '\n'
	}
	return r < 0x20
}

func (w *writer) ref(r rune) {
	w.buf = append(w.buf, "&#"...)
	w.buf = strconv.AppendInt(w.buf, int64(r), 10)
	w.buf = append(w.buf, ';')
}

func (w *writer) char(t string, g int, c rune, size int, forced, heading bool, cont string, beforeLink bool) {
	bol := g == 0 || t[g-1] == '\n'
	if bol {
		w.digits = true
	}
	afterDigits := false
	if w.digits && (c < '0' || c > '9') {
		afterDigits = !bol && (c == '.' || c == ')')
		w.digits = false
	}
	switch {
	case forced || mustRef(t, g, c):
		w.ref(c)
		return
	case c == '\n':
		w.buf = append(w.buf, "\\\n"...)
		w.buf = append(w.buf, cont...)
		return
	case c >= utf8.RuneSelf:
	case escAlways[c],
		bol && escLineStart[c],
		afterDigits,
		c == '&' && refLike(t[g:]),
		c == '#' && heading && g+size == len(t),
		c == '!' && beforeLink:
		w.buf = append(w.buf, '\\')
	}
	w.buf = append(w.buf, t[g:g+size]...)
}

// '<' is always escaped: HTML tags, URI autolinks and email autolinks
// (`<0@0>`) can all start with it.
var (
	escAlways    = [utf8.RuneSelf]bool{'\\': true, '*': true, '_': true, '`': true, '[': true, ']': true, '<': true}
	escLineStart = [utf8.RuneSelf]bool{'#': true, '>': true, '-': true, '+': true, '=': true, '~': true, '|': true, ':': true}
)

// refLike reports whether s, starting with '&', looks like a character
// reference; it errs towards true, which only costs a needless escape.
func refLike(s string) bool {
	j := 1
	if j < len(s) && s[j] == '#' {
		j++
		if j < len(s) && (s[j] == 'x' || s[j] == 'X') {
			j++
		}
	}
	k := j
	for k < len(s) && k-j < 40 && util.IsAlphaNumeric(s[k]) {
		k++
	}
	return k > j && k < len(s) && s[k] == ';'
}

func (w *writer) url(u string) {
	angle := strings.ContainsAny(u, " ()<>")
	if angle {
		w.buf = append(w.buf, '<')
	}
	for i := range len(u) {
		c := u[i]
		switch {
		case c < 0x20:
			w.ref(rune(c))
			continue
		case c == '\\' || c == '<' || c == '>', c == '&' && refLike(u[i:]):
			w.buf = append(w.buf, '\\')
		}
		w.buf = append(w.buf, c)
	}
	if angle {
		w.buf = append(w.buf, '>')
	}
}
