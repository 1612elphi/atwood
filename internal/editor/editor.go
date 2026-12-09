// Package editor is the document editing component: cursor, selection,
// edit operations, undo, wrapping and rendering of a doc.Doc.
package editor

import (
	"math"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/1612elphi/atwood/internal/doc"
)

const maxUndo = 500

// Options configures geometry and behaviour.
type Options struct {
	Width, Height int // text column width and visible rows
	Typewriter    bool
	Focus         bool
	EmDash        bool
	Terminators   bool // page-edge markers above and below the document
}

type state struct {
	paras       []*doc.Para
	cur, anchor pos
	sel         bool
}

// Model is the editor state. Methods are not safe for concurrent use; the
// Doc it returns is safe to read from other goroutines.
type Model struct {
	paras  []*doc.Para
	shared bool

	opt         Options
	cur, anchor pos
	sel         bool
	ins         doc.Attr
	prefX       int
	top         pos
	follow      bool
	dragging    bool

	version    uint64
	undo, redo []state
	typing     bool
	typedAt    time.Time
	typedSpace bool
	now        func() time.Time

	layouts map[*doc.Para]*layout
	words   map[*doc.Para]int
}

// New returns an editor for d with the cursor at the start.
func New(d *doc.Doc, o Options) *Model {
	m := &Model{
		opt:     o,
		prefX:   -1,
		follow:  true,
		now:     time.Now,
		layouts: map[*doc.Para]*layout{},
		words:   map[*doc.Para]int{},
	}
	m.setParas(d)
	return m
}

func (m *Model) setParas(d *doc.Doc) {
	m.paras, m.shared = d.Paras, true
	if len(m.paras) == 0 {
		m.paras, m.shared = []*doc.Para{{}}, false
	}
}

// SetOptions changes geometry and behaviour.
func (m *Model) SetOptions(o Options) {
	m.opt = o
	m.follow = true
}

// Doc returns the current document. Its paragraphs are never modified later.
func (m *Model) Doc() *doc.Doc {
	m.shared = true
	return &doc.Doc{Paras: m.paras}
}

// Version increments on every content change.
func (m *Model) Version() uint64 { return m.version }

// Reload replaces the content, clears undo and keeps the cursor paragraph
// index, clamped.
func (m *Model) Reload(d *doc.Doc) {
	m.setParas(d)
	m.undo, m.redo = nil, nil
	m.moveTo(m.clamp(m.cur), false)
	m.changed()
}

// Cursor returns the cursor paragraph index and byte offset into its text.
func (m *Model) Cursor() (para, off int) { return m.cur.p, m.cur.o }

// SetCursor moves the cursor, clamped to the document and snapped to a
// grapheme boundary, and clears the selection.
func (m *Model) SetCursor(para, off int) { m.moveTo(m.clamp(pos{para, off}), false) }

// Style returns the style of the cursor paragraph.
func (m *Model) Style() doc.Style { return m.paras[m.cur.p].Style }

// InsertAttr returns the attributes applied to typed text.
func (m *Model) InsertAttr() doc.Attr { return m.ins }

// Link returns the URL of the link at the cursor, or "".
func (m *Model) Link() string {
	_, _, url := linkSpan(m.paras[m.cur.p].Runs, m.cur.o)
	return url
}

// Words counts the words of the document, Raw paragraphs excluded.
func (m *Model) Words() int {
	if len(m.words) > 2*len(m.paras)+256 {
		m.words = prune(m.words, m.paras)
	}
	n := 0
	for _, p := range m.paras {
		if p.Style == doc.Raw {
			continue
		}
		c, ok := m.words[p]
		if !ok {
			c = doc.CountWords(p.Text())
			m.words[p] = c
		}
		n += c
	}
	return n
}

func prune[V any](cache map[*doc.Para]V, paras []*doc.Para) map[*doc.Para]V {
	out := make(map[*doc.Para]V, len(paras))
	for _, p := range paras {
		if v, ok := cache[p]; ok {
			out[p] = v
		}
	}
	return out
}

func (m *Model) hasSelection() bool { return m.sel && m.anchor != m.cur }

func (m *Model) selRange() (s, e pos, ok bool) {
	if !m.hasSelection() {
		return m.cur, m.cur, false
	}
	s, e = m.anchor, m.cur
	if e.less(s) {
		s, e = e, s
	}
	return s, e, true
}

func (m *Model) own() {
	if m.shared {
		m.paras = slices.Clone(m.paras)
		m.shared = false
	}
}

func (m *Model) changed() {
	m.version++
	m.follow = true
	m.prefX = -1
}

func (m *Model) text(p int) string { return m.paras[p].Text() }

func (m *Model) end() pos {
	n := len(m.paras) - 1
	return pos{n, textLen(m.paras[n].Runs)}
}

func (m *Model) clamp(c pos) pos {
	c.p = min(max(c.p, 0), len(m.paras)-1)
	c.o = snap(m.text(c.p), c.o)
	return c
}

func (m *Model) moveTo(c pos, extend bool) {
	if extend {
		if !m.hasSelection() {
			m.anchor = m.cur
		}
		m.sel = true
	} else {
		m.sel = false
	}
	m.cur = c
	m.follow = true
	m.typing = false
	m.prefX = -1
	m.resetIns()
}

func (m *Model) resetIns() {
	p := m.paras[m.cur.p]
	if p.Style == doc.Raw {
		m.ins = 0
		return
	}
	m.ins = runAt(p.Runs, max(m.cur.o-1, 0)).Attr
}

func (m *Model) snapshot() state {
	m.shared = true
	return state{m.paras, m.cur, m.anchor, m.sel}
}

func (m *Model) checkpoint() {
	m.undo = append(m.undo, m.snapshot())
	if len(m.undo) > maxUndo {
		m.undo = slices.Delete(m.undo, 0, 1)
	}
	m.redo = nil
	m.typing = false
}

func (m *Model) restore(s state) {
	m.paras, m.cur, m.anchor, m.sel = s.paras, s.cur, s.anchor, s.sel
	m.shared = true
	m.typing = false
	m.changed()
	m.resetIns()
}

// Undo reverts the last edit; it reports whether there was one.
func (m *Model) Undo() bool {
	if len(m.undo) == 0 {
		return false
	}
	m.redo = append(m.redo, m.snapshot())
	s := m.undo[len(m.undo)-1]
	m.undo = m.undo[:len(m.undo)-1]
	m.restore(s)
	return true
}

// Redo reapplies the last undone edit; it reports whether there was one.
func (m *Model) Redo() bool {
	if len(m.redo) == 0 {
		return false
	}
	m.undo = append(m.undo, m.snapshot())
	s := m.redo[len(m.redo)-1]
	m.redo = m.redo[:len(m.redo)-1]
	m.restore(s)
	return true
}

// Update handles editing, motion and selection keys and bracketed paste.
func (m *Model) Update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tea.PasteMsg:
		m.Paste(msg.Content)
	case tea.KeyPressMsg:
		m.key(msg.Key())
	}
	return nil
}

func (m *Model) key(k tea.Key) {
	ks := k.Keystroke()
	switch ks {
	case "ctrl+z":
		m.Undo()
	case "ctrl+shift+z", "ctrl+y":
		m.Redo()
	case "ctrl+a":
		m.SelectAll()
	case "ctrl+b":
		m.ToggleAttr(doc.Bold)
	case "ctrl+i", "tab":
		m.ToggleAttr(doc.Italic)
	case "enter":
		m.enter()
	case "shift+enter", "alt+enter":
		m.insert("\n")
	case "backspace", "shift+backspace":
		m.backspace()
	case "delete", "shift+delete":
		m.del()
	default:
		if m.motion(strings.Replace(ks, "shift+", "", 1), k.Mod&tea.ModShift != 0) {
			return
		}
		if k.Text != "" && k.Mod&(tea.ModCtrl|tea.ModAlt|tea.ModMeta|tea.ModSuper|tea.ModHyper) == 0 {
			m.typeText(k.Text)
		}
	}
}

func (m *Model) motion(k string, extend bool) bool {
	c := m.cur
	if s, e, ok := m.selRange(); ok && !extend && (k == "left" || k == "right") {
		if k == "left" {
			m.moveTo(s, false)
		} else {
			m.moveTo(e, false)
		}
		return true
	}
	var t pos
	switch k {
	case "left":
		t = m.prev(c)
	case "right":
		t = m.next(c)
	case "up", "down", "pgup", "pgdown":
		var n int
		switch k {
		case "up":
			n = -1
		case "down":
			n = 1
		default:
			n = m.opt.Height - 1
			if k == "pgup" {
				n = -n
			}
			if n == 0 {
				n = 1
			}
			m.scroll(n)
		}
		x := m.prefX
		if x < 0 {
			x, _ = m.cursorXY()
		}
		m.moveTo(m.vert(n, x), extend)
		m.prefX = x
		return true
	case "home", "end":
		li := m.lay(c.p).lineOf(c.o)
		x := -1
		if k == "end" {
			x = math.MaxInt
		}
		t = pos{c.p, m.offsetAt(c.p, li, x)}
	case "ctrl+home":
		t = pos{}
	case "ctrl+end":
		t = m.end()
	case "ctrl+left", "alt+left":
		switch {
		case c.o > 0:
			t = pos{c.p, wordLeft(m.text(c.p), c.o)}
		case c.p > 0:
			t = pos{c.p - 1, textLen(m.paras[c.p-1].Runs)}
		}
	case "ctrl+right", "alt+right":
		switch n := textLen(m.paras[c.p].Runs); {
		case c.o < n:
			t = pos{c.p, wordRight(m.text(c.p), c.o)}
		case c.p+1 < len(m.paras):
			t = pos{c.p + 1, 0}
		default:
			t = c
		}
	case "ctrl+up", "alt+up":
		t = pos{max(c.p-1, 0), 0}
		if c.o > 0 {
			t.p = c.p
		}
	case "ctrl+down", "alt+down":
		t = m.end()
		if c.p+1 < len(m.paras) {
			t = pos{c.p + 1, 0}
		}
	default:
		return false
	}
	m.moveTo(t, extend)
	return true
}

func (m *Model) prev(c pos) pos {
	switch {
	case c.o > 0:
		return pos{c.p, prevBoundary(m.text(c.p), c.o)}
	case c.p > 0:
		return pos{c.p - 1, textLen(m.paras[c.p-1].Runs)}
	}
	return c
}

func (m *Model) next(c pos) pos {
	t := m.text(c.p)
	switch {
	case c.o < len(t):
		n, _ := cluster(t, c.o)
		return pos{c.p, c.o + n}
	case c.p+1 < len(m.paras):
		return pos{c.p + 1, 0}
	}
	return c
}

func (m *Model) vert(n, x int) pos {
	p := m.cur.p
	li := m.lay(p).lineOf(m.cur.o)
	for ; n < 0; n++ {
		switch {
		case li > 0:
			li--
		case p > 0:
			p--
			li = len(m.lay(p).lines) - 1
		default:
			return pos{}
		}
	}
	for ; n > 0; n-- {
		switch {
		case li+1 < len(m.lay(p).lines):
			li++
		case p+1 < len(m.paras):
			p, li = p+1, 0
		default:
			return m.end()
		}
	}
	return pos{p, m.offsetAt(p, li, x)}
}

func isSpace(s string) bool {
	r, _ := utf8.DecodeLastRuneInString(s)
	return r == ' ' || r == '\n'
}

var markers = map[string]doc.Style{
	"# ": doc.H1, "## ": doc.H2, "### ": doc.H3, "> ": doc.Quote,
	"- ": doc.Bullet, "* ": doc.Bullet, "1. ": doc.Number,
}

func (m *Model) typeText(t string) {
	now := m.now()
	if m.hasSelection() || !m.typing || now.Sub(m.typedAt) >= time.Second || m.typedSpace && !isSpace(t) {
		m.checkpoint()
	}
	m.put(t)
	m.typing, m.typedAt, m.typedSpace = true, now, isSpace(t)
	p := m.paras[m.cur.p]
	if p.Style == doc.Raw {
		return
	}
	c := m.cur
	switch {
	case t == " " && p.Style == doc.Plain && c.o <= 4:
		if st, ok := markers[m.text(c.p)[:c.o]]; ok {
			m.checkpoint()
			m.own()
			m.paras[c.p] = &doc.Para{Style: st, Runs: slice(p.Runs, c.o, textLen(p.Runs))}
			m.cur.o = 0
			m.changed()
			m.resetIns()
		}
	case t == "-" && m.opt.EmDash && c.o >= 2 && m.text(c.p)[c.o-2:c.o] == "--":
		m.checkpoint()
		r := runAt(p.Runs, c.o-2)
		m.replaceText(pos{c.p, c.o - 2}, c, "—", r.Attr, r.Link)
	}
}

func (m *Model) insert(t string) {
	m.checkpoint()
	m.put(t)
	m.resetIns()
}

func (m *Model) put(t string) {
	s, e, _ := m.selRange()
	attr, link := m.ins, ""
	ps, pe := m.paras[s.p], m.paras[e.p]
	if l := runAt(ps.Runs, s.o-1).Link; l != "" && l == runAt(pe.Runs, e.o).Link {
		link = l
	}
	if ps.Style == doc.Raw {
		attr, link = 0, ""
	}
	m.replaceText(s, e, t, attr, link)
}

func (m *Model) enter() {
	s, e, sel := m.selRange()
	p := m.paras[s.p]
	t := p.Text()
	switch {
	case !sel && p.Style == doc.Raw:
		if s.o == len(t) && strings.HasSuffix(t, "\n") {
			m.checkpoint()
			m.splice(pos{s.p, s.o - 1}, s, []*doc.Para{{Style: doc.Raw}, {Style: doc.Plain}})
			m.resetIns()
			return
		}
		if s.o == 0 {
			m.checkpoint()
			if s.p == 0 && strings.HasPrefix(t, "---\n") {
				m.splice(pos{0, len(t)}, pos{0, len(t)}, []*doc.Para{{Style: doc.Raw}, {Style: doc.Plain}})
			} else {
				m.splice(s, s, []*doc.Para{{Style: doc.Plain}, {Style: doc.Raw}})
				m.cur, m.anchor = pos{s.p, 0}, pos{s.p, 0}
			}
			m.resetIns()
			return
		}
		m.insert("\n")
	case !sel && p.Style == doc.Plain && (t == "***" || t == "---" || t == "—-"):
		m.checkpoint()
		m.splice(pos{s.p, 0}, pos{s.p, len(t)}, []*doc.Para{{Style: doc.Break}, {Style: doc.Plain}})
		m.resetIns()
	case !sel && t == "" && (p.Style == doc.Bullet || p.Style == doc.Number || p.Style == doc.Quote):
		m.SetStyle(doc.Plain)
	default:
		st := p.Style
		if st == doc.Break {
			st = doc.Plain
		}
		next := st
		if (st == doc.H1 || st == doc.H2 || st == doc.H3) && e.o == textLen(m.paras[e.p].Runs) {
			next = doc.Plain
		}
		m.checkpoint()
		m.splice(s, e, []*doc.Para{{Style: st}, {Style: next}})
		m.resetIns()
	}
}

func (m *Model) backspace() {
	c := m.cur
	switch {
	case m.hasSelection():
		s, e, _ := m.selRange()
		m.checkpoint()
		m.splice(s, e, nil)
	case m.paras[c.p].Style == doc.Break:
		m.checkpoint()
		m.removePara(c.p)
		m.cur = pos{}
		if c.p > 0 {
			m.cur = pos{c.p - 1, textLen(m.paras[c.p-1].Runs)}
		}
	case c.o > 0:
		m.checkpoint()
		m.splice(m.prev(c), c, nil)
	case c.p > 0 && m.paras[c.p-1].Style == doc.Break:
		m.checkpoint()
		m.removePara(c.p - 1)
		m.cur = pos{c.p - 1, 0}
	case c.p > 0:
		m.checkpoint()
		m.splice(m.prev(c), c, nil)
	default:
		return
	}
	m.anchor = m.cur
	m.resetIns()
}

func (m *Model) del() {
	c := m.cur
	switch {
	case m.hasSelection():
		m.backspace()
		return
	case m.paras[c.p].Style == doc.Break:
		m.checkpoint()
		m.removePara(c.p)
		m.cur = pos{min(c.p, len(m.paras)-1), 0}
	case c.o < textLen(m.paras[c.p].Runs):
		m.checkpoint()
		m.splice(c, m.next(c), nil)
	case c.p+1 < len(m.paras) && m.paras[c.p+1].Style == doc.Break:
		m.checkpoint()
		m.removePara(c.p + 1)
	case c.p+1 < len(m.paras):
		m.checkpoint()
		m.splice(c, m.next(c), nil)
	default:
		return
	}
	m.anchor = m.cur
	m.resetIns()
}

// ToggleAttr sets a on the selection if any part lacks it, else clears it.
// Without a selection it toggles the attribute for typed text.
func (m *Model) ToggleAttr(a doc.Attr) {
	s, e, ok := m.selRange()
	if !ok {
		if m.paras[m.cur.p].Style != doc.Raw {
			m.ins ^= a
		}
		return
	}
	has := true
	for i := s.p; i <= e.p && has; i++ {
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
		for _, r := range slice(p.Runs, lo, hi) {
			if r.Attr&a == 0 {
				has = false
			}
		}
	}
	m.mapRuns(s, e, func(r doc.Run) doc.Run {
		if has {
			r.Attr &^= a
		} else {
			r.Attr |= a
		}
		return r
	})
}

// SetLink sets the link URL on the selection, or on the link at the cursor
// when nothing is selected. An empty url removes the link.
func (m *Model) SetLink(url string) {
	s, e, ok := m.selRange()
	if !ok {
		a, b, cur := linkSpan(m.paras[m.cur.p].Runs, m.cur.o)
		if cur == "" {
			return
		}
		s, e = pos{m.cur.p, a}, pos{m.cur.p, b}
	}
	m.mapRuns(s, e, func(r doc.Run) doc.Run {
		r.Link = url
		return r
	})
}

// SetStyle sets the style of the selected paragraphs, or the cursor's.
// Break converts an empty paragraph, otherwise inserts a break after it.
func (m *Model) SetStyle(st doc.Style) {
	s, e, _ := m.selRange()
	if st == doc.Break {
		p := m.paras[m.cur.p]
		if p.Style == doc.Break {
			return
		}
		m.checkpoint()
		m.own()
		if len(p.Runs) == 0 {
			m.paras[m.cur.p] = &doc.Para{Style: doc.Break}
			m.cur.o = 0
		} else {
			m.paras = slices.Insert(m.paras, m.cur.p+1, &doc.Para{Style: doc.Break})
		}
		m.sel = false
		m.changed()
		m.resetIns()
		return
	}
	last := e.p
	if e.o == 0 && e.p > s.p {
		last--
	}
	np := make([]*doc.Para, 0, last-s.p+1)
	same := true
	for _, p := range m.paras[s.p : last+1] {
		q := restyle(p, st)
		same = same && q == p
		np = append(np, q)
	}
	if same {
		return
	}
	m.checkpoint()
	m.own()
	copy(m.paras[s.p:], np)
	m.cur, m.anchor = m.clamp(m.cur), m.clamp(m.anchor)
	m.changed()
	m.resetIns()
}

func restyle(p *doc.Para, st doc.Style) *doc.Para {
	switch {
	case p.Style == st:
		return p
	case st == doc.Raw:
		src := strings.TrimSuffix(string(doc.Write(&doc.Doc{Paras: []*doc.Para{p}})), "\n")
		return &doc.Para{Style: doc.Raw, Runs: flat([]doc.Run{{Text: src}})}
	}
	return &doc.Para{Style: st, Runs: p.Runs}
}

// SelectAll selects the whole document.
func (m *Model) SelectAll() { m.selectSpan(pos{}, m.end()) }

// markdown loses edge whitespace
var clip struct {
	text  string
	paras []*doc.Para
}

// Copy returns the selection as Markdown, or "" without a selection.
func (m *Model) Copy() string {
	s, e, ok := m.selRange()
	if !ok {
		return ""
	}
	var ps []*doc.Para
	for i := s.p; i <= e.p; i++ {
		if i == e.p && e.o == 0 && i > s.p {
			break
		}
		p := m.paras[i]
		lo, hi := 0, textLen(p.Runs)
		if i == s.p {
			lo = s.o
		}
		if i == e.p {
			hi = e.o
		}
		ps = append(ps, &doc.Para{Style: p.Style, Runs: slice(p.Runs, lo, hi)})
	}
	clip.text = strings.TrimSuffix(string(doc.Write(&doc.Doc{Paras: ps})), "\n")
	clip.paras = ps
	return clip.text
}

// Cut deletes the selection and returns it as Markdown.
func (m *Model) Cut() string {
	t := m.Copy()
	if m.hasSelection() {
		m.backspace()
	}
	return t
}

// Paste inserts Markdown text, replacing the selection. In a Raw paragraph
// the text is inserted unparsed.
func (m *Model) Paste(text string) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if text == "" {
		return
	}
	s, e, _ := m.selRange()
	frag := []*doc.Para{{Style: doc.Raw, Runs: []doc.Run{{Text: text}}}}
	if m.paras[s.p].Style != doc.Raw {
		frag = clip.paras
		if text != clip.text {
			frag = doc.Parse([]byte(text)).Paras
		}
		if len(frag) == 0 {
			return
		}
	}
	m.checkpoint()
	m.splice(s, e, frag)
	m.resetIns()
}

func (m *Model) selectRange(p, a, b int) { m.selectSpan(pos{p, a}, pos{p, b}) }

func (m *Model) selectSpan(a, b pos) {
	m.cur, m.sel = a, false
	m.moveTo(b, true)
}

// Find selects the next (or previous) case-insensitive match of q, wrapping
// around the document; it reports whether one was found.
func (m *Model) Find(q string, forward bool) bool {
	if q == "" {
		return false
	}
	s, e, _ := m.selRange()
	n := len(m.paras)
	for k := 0; k <= n; k++ {
		var i, a, b int
		var ok bool
		if forward {
			i = (e.p + k) % n
			from := 0
			if k == 0 {
				from = e.o
			}
			a, b, ok = findFold(m.text(i), q, from)
		} else {
			i = ((s.p-k)%n + n) % n
			to := len(m.text(i)) + 1
			if k == 0 {
				to = s.o
			}
			a, b, ok = lastFold(m.text(i), q, to)
		}
		if ok {
			m.selectRange(i, a, b)
			return true
		}
	}
	return false
}

// Replace replaces the selection with r if it matches q, then selects the
// next match; it reports whether a match is selected afterwards.
func (m *Model) Replace(q, r string) bool {
	if s, e, ok := m.selRange(); ok && s.p == e.p && q != "" {
		p := m.paras[s.p]
		if n, ok := prefixFold(p.Text()[s.o:e.o], q); ok && n == e.o-s.o {
			run := runAt(p.Runs, s.o)
			m.checkpoint()
			m.replaceText(s, e, r, run.Attr, run.Link)
			m.resetIns()
		}
	}
	return m.Find(q, true)
}

// ReplaceAll replaces every match of q with r as one undo entry and returns
// the number of replacements.
func (m *Model) ReplaceAll(q, r string) int {
	if q == "" {
		return 0
	}
	count := 0
	for i, p := range m.paras {
		text := p.Text()
		var out []doc.Run
		last, n := 0, 0
		for from := 0; ; n++ {
			a, b, ok := findFold(text, q, from)
			if !ok {
				break
			}
			ru := runAt(p.Runs, a)
			out = append(out, slice(p.Runs, last, a)...)
			out = append(out, doc.Run{Text: r, Attr: ru.Attr, Link: ru.Link})
			last, from = b, b
		}
		if n == 0 {
			continue
		}
		if count == 0 {
			m.checkpoint()
			m.own()
		}
		count += n
		m.paras[i] = &doc.Para{Style: p.Style, Runs: cat(out, slice(p.Runs, last, len(text)))}
	}
	if count == 0 {
		return 0
	}
	m.sel = false
	m.cur = m.clamp(m.cur)
	m.anchor = m.cur
	m.changed()
	m.resetIns()
	return count
}
