package app

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/1612elphi/atwood/internal/doc"
	"github.com/charmbracelet/x/ansi"
)

var (
	faint   = lipgloss.NewStyle().Faint(true)
	bold    = lipgloss.NewStyle().Bold(true)
	reverse = lipgloss.NewStyle().Reverse(true)
	box     = lipgloss.NewStyle().Border(lipgloss.NormalBorder()).Padding(0, 1)
)

func fit(s string, w int) string {
	if w <= 0 {
		return ""
	}
	s = ansi.Truncate(s, w, "")
	return s + strings.Repeat(" ", w-ansi.StringWidth(s))
}

func thousands(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func (m *Model) View() tea.View {
	v := tea.NewView("")
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	v.WindowTitle = filepath.Base(m.path)
	if m.width <= 0 || m.height <= 0 {
		return v
	}
	sideW, textX, col, edH := m.geom()
	ed := m.cur().ed
	edLines := strings.Split(ed.View(), "\n")
	side := m.sideLines(sideW, edH)
	lines := make([]string, 0, m.height)
	gap, rest := strings.Repeat(" ", textX-sideW), m.width-textX-col
	for y := range edH {
		l := ""
		if y < len(edLines) {
			l = edLines[y]
		}
		lines = append(lines, side[y]+gap+fit(l, col)+strings.Repeat(" ", max(rest, 0)))
	}
	var cur *tea.Cursor
	if m.find.open {
		l, c := m.findLine()
		if c != nil {
			c.Y += len(lines)
		}
		if m.focus == focusFind {
			cur = c
		}
		lines = append(lines, l)
	}
	if m.cfg.StatusBar {
		lines = append(lines, m.statusLine())
	}
	lines = lines[:min(len(lines), m.height)]
	content := strings.Join(lines, "\n")
	if m.focus == focusEditor {
		if x, y := ed.CursorPos(); x >= 0 && y >= 0 {
			cur = tea.NewCursor(textX+x, y)
			cur.Shape = tea.CursorBar
		}
	}

	var layers []*lipgloss.Layer
	if m.menu >= 0 {
		layers = append(layers, m.menuLayers()...)
		cur = nil
	}
	if m.dlg != nil {
		l, c := m.dialogLayer()
		layers = append(layers, l)
		cur = c
	}
	if layers != nil {
		layers = append(layers, lipgloss.NewLayer(content))
		content = lipgloss.NewCanvas(m.width, m.height).Compose(lipgloss.NewCompositor(layers...)).Render()
	}
	v.SetContent(content)
	v.Cursor = cur
	return v
}

func (m *Model) sideLines(w, h int) []string {
	lines := make([]string, h)
	if w == 0 {
		return lines
	}
	rule := faint.Render("│")
	lines[0] = fit(" "+bold.Render(filepath.Base(m.dir)), w-1) + rule
	top, base := m.sideTop(h-1), filepath.Base(m.path)
	for y := 1; y < h; y++ {
		s := ""
		if i := top + y - 1; i < len(m.files) {
			mark := " "
			if m.files[i] == base {
				mark = ">"
			}
			s = fit(mark+display(m.files[i]), w-1)
			if m.focus == focusSidebar && i == m.sel {
				s = reverse.Render(s)
			}
		}
		lines[y] = fit(s, w-1) + rule
	}
	return lines
}

func (m *Model) findLine() (string, *tea.Cursor) {
	f := &m.find
	iw := min(max((m.width-30)/2, 5), 30)
	f.q.SetWidth(iw)
	f.r.SetWidth(iw)
	pre, mid := " Find ", "  Replace "
	l := pre + fit(f.q.View(), iw+1) + mid + fit(f.r.View(), iw+1) + "  " + f.status
	var c *tea.Cursor
	if f.onR {
		if c = f.r.Cursor(); c != nil {
			c.X += len(pre) + iw + 1 + len(mid)
		}
	} else if c = f.q.Cursor(); c != nil {
		c.X += len(pre)
	}
	return fit(l, m.width), c
}

func (m *Model) statusLine() string {
	b := m.cur()
	ed := b.ed
	state := "saved"
	switch {
	case b.dirty() && b.failed:
		state = "save failed"
	case b.dirty():
		state = "edited"
	}
	n, base := ed.Words(), filepath.Base(m.path)
	total := n
	for name, c := range m.counts {
		if name != base {
			total += c
		}
	}
	parts := []string{display(base), state, thousands(n) + " / " + thousands(total) + " words", styleName(ed.Style())}
	if a := ed.InsertAttr(); a != 0 {
		s := ""
		if a&doc.Bold != 0 {
			s += "B"
		}
		if a&doc.Italic != 0 {
			s += " I"
		}
		parts = append(parts, strings.TrimSpace(s))
	}
	if url := ed.Link(); url != "" {
		parts = append(parts, url)
	}
	if m.note != "" {
		parts = append(parts, m.note)
	}
	return fit(" "+strings.Join(parts, "  "), m.width)
}

func (m *Model) menuLayers() []*lipgloss.Layer {
	var bar strings.Builder
	x := 0
	for i, mn := range menus {
		t := " " + mn.title + " "
		if i == m.menu {
			x = ansi.StringWidth(bar.String())
			bar.WriteString(bold.Render(t))
		} else {
			bar.WriteString(reverse.Render(t))
		}
	}
	line := ansi.Truncate(bar.String(), m.width, "")
	line += reverse.Render(strings.Repeat(" ", max(m.width-ansi.StringWidth(line), 0)))
	layers := []*lipgloss.Layer{lipgloss.NewLayer(line).Z(1)}
	items := menus[m.menu].items
	if len(items) == 0 {
		return layers
	}
	lw, kw := 0, 0
	for _, it := range items {
		lw, kw = max(lw, ansi.StringWidth(it.label)), max(kw, ansi.StringWidth(it.keys))
	}
	rows := make([]string, len(items))
	for i, it := range items {
		mark := "  "
		if it.on != nil && it.on(m) {
			mark = "✓ "
		}
		r := mark + fit(it.label, lw) + "  " + fmt.Sprintf("%*s", kw, it.keys)
		if i == m.item {
			r = reverse.Render(r)
		}
		rows[i] = r
	}
	dd := box.Render(strings.Join(rows, "\n"))
	x = max(min(x, m.width-lipgloss.Width(dd)), 0)
	return append(layers, lipgloss.NewLayer(dd).X(x).Y(1).Z(2))
}

func (m *Model) dialogLayer() (*lipgloss.Layer, *tea.Cursor) {
	d := m.dlg
	inner := max(min(50, m.width-4), 1)
	rows := []string{bold.Render(d.title)}
	var cur *tea.Cursor
	switch d.kind {
	case dlgPrompt:
		rows[0] = bold.Render(ansi.Truncate(d.title, inner, ""))
		d.input.SetWidth(inner - 1)
		rows = append(rows, fit(d.input.View(), inner))
		if c := d.input.Cursor(); c != nil {
			cur = c
			cur.Y = 1
		}
		if d.err != "" {
			rows = append(rows, faint.Render(d.err))
		}
	case dlgChoice:
		rows[0] = lipgloss.NewStyle().Width(inner).Render(d.title)
		var btns []string
		for i, o := range d.opts {
			b := "[ " + o + " ]"
			if i == d.sel {
				b = reverse.Render(b)
			}
			btns = append(btns, b)
		}
		rows = append(rows, "", strings.Join(btns, "  "))
	case dlgPicker:
		for i, o := range d.opts {
			r := fit(" "+o, 20)
			if i == d.sel {
				r = reverse.Render(r)
			}
			rows = append(rows, r)
		}
	case dlgSettings:
		for i, label := range settingRows {
			r := fit(" "+label, 18) + fmt.Sprintf("%10s ", m.settingValue(i))
			if i == d.sel {
				r = reverse.Render(r)
			}
			rows = append(rows, r)
		}
	}
	body := strings.Join(rows, "\n")
	b := box.Render(body)
	bw, bh := lipgloss.Width(b), lipgloss.Height(b)
	x, y := max((m.width-bw)/2, 0), max((m.height-bh)/2, 0)
	if cur != nil {
		cur.X += x + 2
		cur.Y += y + 1
	}
	return lipgloss.NewLayer(b).X(x).Y(y).Z(3), cur
}
