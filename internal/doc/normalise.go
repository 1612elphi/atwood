package doc

import (
	"bytes"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/yuin/goldmark/util"
)

// Normalise returns d as Write expresses it, so Parse(Write(d)) equals
// Normalise(d). Whitespace at the edges of bold, italic and link spans moves
// outside their markers; U+0000 and invalid UTF-8 become U+FFFD; spaces and tabs at line edges, hard breaks at the
// end of a paragraph and empty Plain paragraphs are dropped; line breaks in
// headings become spaces. Unchanged paragraphs keep their pointers.
func Normalise(d *Doc) *Doc {
	var w writer
	return normalise(d, &w)
}

func normalise(d *Doc, w *writer) *Doc {
	out := make([]*Para, 0, len(d.Paras))
	for _, p := range d.Paras {
		q := normalisePara(p, w)
		if q.Style == Plain && len(q.Runs) == 0 {
			continue
		}
		out = append(out, q)
	}
	if len(out) == 0 {
		out = append(out, &Para{Style: Plain})
	}
	return &Doc{Paras: out}
}

func normalisePara(p *Para, w *writer) *Para {
	switch p.Style {
	case Raw:
		return p
	case Break:
		if p.Runs == nil {
			return p
		}
		return &Para{Style: Break}
	}
	heading := p.Style >= H1 && p.Style <= H3
	runs := NormaliseRuns(p.Runs)
	if len(runs) > 0 && needsWork(runs, heading, w) {
		runs = rework(runs, heading, w)
	}
	if len(runs) == 0 {
		runs = nil
	}
	if (runs == nil) == (p.Runs == nil) && slices.Equal(runs, p.Runs) {
		return p
	}
	return &Para{Style: p.Style, Runs: runs}
}

func isLineSpace(c byte) bool { return c == ' ' || c == '\t' }

func startsSpace(s string) bool {
	r, _ := utf8.DecodeRuneInString(s)
	return util.IsSpaceRune(r)
}

func endsSpace(s string) bool {
	r, _ := utf8.DecodeLastRuneInString(s)
	return util.IsSpaceRune(r)
}

// needsWork is the cheap test for rework; runs are normal and non-empty.
func needsWork(runs []Run, heading bool, w *writer) bool {
	first, last := runs[0].Text, runs[len(runs)-1].Text
	if !w.frag && (isLineSpace(first[0]) || isLineSpace(last[len(last)-1]) || last[len(last)-1] == '\n') {
		return true
	}
	for k, r := range runs {
		s := r.Text
		if strings.IndexByte(s, 0) >= 0 || !utf8.ValidString(s) {
			return true
		}
		for i := strings.IndexByte(s, '\n'); i >= 0; {
			if heading || i == 0 || i == len(s)-1 || isLineSpace(s[i-1]) || isLineSpace(s[i+1]) {
				return true
			}
			j := strings.IndexByte(s[i+1:], '\n')
			if j < 0 {
				break
			}
			i += j + 1
		}
		if linkStarts(runs, k) && startsSpace(s) || linkEnds(runs, k+1) && endsSpace(s) {
			return true
		}
	}
	w.plan(runs)
	for k, b := range w.bd {
		if b.closed != 0 && endsSpace(runs[k-1].Text) || b.opened != 0 && startsSpace(runs[k].Text) {
			return true
		}
	}
	return false
}

type style struct {
	attr Attr
	link string
}

func rework(runs []Run, heading bool, w *writer) []Run {
	var t []byte
	var st []style
	for _, r := range runs {
		for i := 0; i < len(r.Text); {
			c, n := utf8.DecodeRuneInString(r.Text[i:])
			// CommonMark reads U+0000 as U+FFFD, and goldmark misjudges flanking
			// next to invalid UTF-8, so both become U+FFFD.
			if c == 0 || c == utf8.RuneError && n == 1 {
				t = append(t, "\uFFFD"...)
				st = append(st, style{r.Attr, r.Link}, style{r.Attr, r.Link}, style{r.Attr, r.Link})
			} else {
				t = append(t, r.Text[i:i+n]...)
				for range n {
					st = append(st, style{r.Attr, r.Link})
				}
			}
			i += n
		}
	}
	t, st = trimLines(t, st, heading, w.frag)
	trimLinks(t, st)
	runs = runs[:0:0]
	for i := 0; i < len(t); {
		j := i + 1
		for j < len(t) && st[j] == st[i] {
			j++
		}
		runs = append(runs, Run{Text: string(t[i:j]), Attr: st[i].attr, Link: st[i].link})
		i = j
	}
	for {
		next, changed := splitEdges(runs, w)
		runs = NormaliseRuns(next)
		if !changed {
			return runs
		}
	}
}

// trimLines drops spaces and tabs at line edges and line breaks at the end;
// in a heading, lines are joined with a space instead. A fragment keeps the
// spaces, tabs and line breaks at its two ends.
func trimLines(t []byte, st []style, heading, frag bool) ([]byte, []style) {
	ot := make([]byte, 0, len(t))
	os := make([]style, 0, len(t))
	for start := 0; ; {
		end := bytes.IndexByte(t[start:], '\n')
		last := end < 0
		if last {
			end = len(t)
		} else {
			end += start
		}
		lo, hi := start, end
		for lo < hi && isLineSpace(t[lo]) && !(frag && start == 0) {
			lo++
		}
		for hi > lo && isLineSpace(t[hi-1]) && !(frag && last) {
			hi--
		}
		if start > 0 {
			switch {
			case !heading:
				ot, os = append(ot, '\n'), append(os, st[start-1])
			case lo < hi && len(ot) > 0:
				ot, os = append(ot, ' '), append(os, st[start-1])
			}
		}
		ot, os = append(ot, t[lo:hi]...), append(os, st[lo:hi]...)
		if last {
			break
		}
		start = end + 1
	}
	for !frag && len(ot) > 0 && ot[len(ot)-1] == '\n' {
		ot, os = ot[:len(ot)-1], os[:len(os)-1]
	}
	return ot, os
}

// trimLinks moves whitespace at the edges of each link out of the link.
func trimLinks(t []byte, st []style) {
	for i := 0; i < len(t); {
		j := i + 1
		for j < len(t) && st[j].link == st[i].link {
			j++
		}
		if st[i].link != "" {
			lo, hi := i, j
			for lo < hi {
				r, n := utf8.DecodeRune(t[lo:hi])
				if !util.IsSpaceRune(r) {
					break
				}
				lo += n
			}
			for hi > lo {
				r, n := utf8.DecodeLastRune(t[lo:hi])
				if !util.IsSpaceRune(r) {
					break
				}
				hi -= n
			}
			for k := i; k < j; k++ {
				if k < lo || k >= hi {
					st[k].link = ""
				}
			}
		}
		i = j
	}
}

// splitEdges takes the attributes of the delimiters the writer would put
// next to whitespace off that whitespace.
func splitEdges(runs []Run, w *writer) ([]Run, bool) {
	w.plan(runs)
	out := make([]Run, 0, len(runs)+2)
	changed := false
	for k, r := range runs {
		var lead, trail Attr
		if startsSpace(r.Text) {
			lead = w.bd[k].opened
		}
		if endsSpace(r.Text) {
			trail = w.bd[k+1].closed
		}
		if lead|trail == 0 {
			out = append(out, r)
			continue
		}
		changed = true
		s := r.Text
		i, j := 0, len(s)
		if lead != 0 {
			for i < len(s) {
				c, n := utf8.DecodeRuneInString(s[i:])
				if !util.IsSpaceRune(c) {
					break
				}
				i += n
			}
		}
		if trail != 0 {
			for j > 0 {
				c, n := utf8.DecodeLastRuneInString(s[:j])
				if !util.IsSpaceRune(c) {
					break
				}
				j -= n
			}
		}
		if j <= i {
			out = append(out, Run{Text: s, Attr: r.Attr &^ (lead | trail), Link: r.Link})
			continue
		}
		out = append(out,
			Run{Text: s[:i], Attr: r.Attr &^ lead, Link: r.Link},
			Run{Text: s[i:j], Attr: r.Attr, Link: r.Link},
			Run{Text: s[j:], Attr: r.Attr &^ trail, Link: r.Link})
	}
	return out, changed
}
