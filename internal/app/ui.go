package app

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/1612elphi/atwood/internal/doc"
	"github.com/1612elphi/atwood/internal/store"
)

type dialogKind int

const (
	dlgPrompt dialogKind = iota
	dlgChoice
	dlgPicker
	dlgSettings
)

type dialog struct {
	kind   dialogKind
	title  string
	input  textinput.Model
	err    string
	opts   []string
	sel    int
	cancel int
	submit func(m *Model, s string) (string, tea.Cmd)
	choose func(m *Model, i int) tea.Cmd
}

type item struct {
	label, keys string
	run         func(m *Model) tea.Cmd
	on          func(m *Model) bool
}

type menu struct {
	title string
	items []item
}

var styles = []struct {
	name, keys string
	st         doc.Style
}{
	{"Plain", "", doc.Plain},
	{"Heading 1", "#", doc.H1},
	{"Heading 2", "##", doc.H2},
	{"Heading 3", "###", doc.H3},
	{"Quote", ">", doc.Quote},
	{"Bullet", "-", doc.Bullet},
	{"Numbered", "1.", doc.Number},
	{"Scene break", "***", doc.Break},
}

func styleName(st doc.Style) string {
	for _, s := range styles {
		if s.st == st {
			return s.name
		}
	}
	return "Raw"
}

var menus []menu

func init() {
	ed := func(f func(m *Model)) func(m *Model) tea.Cmd {
		return func(m *Model) tea.Cmd { f(m); return nil }
	}
	style := []item{
		{"Bold", "Ctrl+B", ed(func(m *Model) { m.cur().ed.ToggleAttr(doc.Bold) }), nil},
		{"Italic", "Ctrl+I", ed(func(m *Model) { m.cur().ed.ToggleAttr(doc.Italic) }), nil},
		{"Link", "Ctrl+K", ed((*Model).linkPrompt), nil},
	}
	for _, s := range styles {
		style = append(style, item{s.name, s.keys, ed(func(m *Model) { m.cur().ed.SetStyle(s.st) }), nil})
	}
	cfgToggle := func(get func(c *store.Config) *bool) (func(m *Model) tea.Cmd, func(m *Model) bool) {
		return func(m *Model) tea.Cmd {
				p := get(&m.cfg)
				*p = !*p
				m.saveConfig()
				return nil
			}, func(m *Model) bool {
				return *get(&m.cfg)
			}
	}
	sb, sbOn := cfgToggle(func(c *store.Config) *bool { return &c.StatusBar })
	tw, twOn := cfgToggle(func(c *store.Config) *bool { return &c.Typewriter })
	fm, fmOn := cfgToggle(func(c *store.Config) *bool { return &c.FocusMode })
	tm, tmOn := cfgToggle(func(c *store.Config) *bool { return &c.Terminators })
	menus = []menu{
		{"File", []item{
			{"New", "Ctrl+N", ed((*Model).newPrompt), nil},
			{"Rename", "F2", ed(func(m *Model) { m.renamePrompt(m.path) }), nil},
			{"Save", "Ctrl+S", (*Model).saveAll, nil},
			{"Quit", "Ctrl+Q", (*Model).quit, nil},
		}},
		{"Edit", []item{
			{"Undo", "Ctrl+Z", ed(func(m *Model) { m.cur().ed.Undo() }), nil},
			{"Redo", "Ctrl+Y", ed(func(m *Model) { m.cur().ed.Redo() }), nil},
			{"Cut", "Ctrl+X", (*Model).cut, nil},
			{"Copy", "Ctrl+C", (*Model).copy, nil},
			{"Paste", "Ctrl+V", func(*Model) tea.Cmd { return store.Paste() }, nil},
			{"Select all", "Ctrl+A", ed(func(m *Model) { m.cur().ed.SelectAll() }), nil},
			{"Find", "Ctrl+F", ed((*Model).openFind), nil},
		}},
		{"Style", style},
		{"View", []item{
			{"Sidebar", `Ctrl+\`, ed((*Model).toggleSidebar), func(m *Model) bool { return m.sidebar }},
			{"Status bar", "", sb, sbOn},
			{"Typewriter", "", tw, twOn},
			{"Focus mode", "", fm, fmOn},
			{"Terminators", "", tm, tmOn},
		}},
		{"Settings", nil},
	}
}

func (m *Model) saveConfig() {
	if err := store.SaveConfig(m.cfg); err != nil {
		m.note = "config failed"
	}
}

func (m *Model) toggleSidebar() {
	m.sidebar = !m.sidebar
	if !m.sidebar && m.focus == focusSidebar {
		m.focus = focusEditor
	}
}

func (m *Model) copy() tea.Cmd {
	if s := m.cur().ed.Copy(); s != "" {
		return store.Copy(s)
	}
	return nil
}

func (m *Model) cut() tea.Cmd {
	if s := m.cur().ed.Cut(); s != "" {
		return store.Copy(s)
	}
	return nil
}

func (m *Model) prompt(title, value string, submit func(m *Model, s string) (string, tea.Cmd)) {
	in := newInput()
	in.SetValue(value)
	in.CursorEnd()
	in.Focus()
	m.dlg = &dialog{kind: dlgPrompt, title: title, input: in, submit: submit}
}

func (m *Model) newPrompt() { m.prompt("New file", "", (*Model).create) }

func (m *Model) renamePrompt(path string) {
	m.prompt("Rename file", display(filepath.Base(path)), func(m *Model, s string) (string, tea.Cmd) { return m.rename(path, s) })
}

func (m *Model) linkPrompt() {
	m.prompt("Link URL", m.cur().ed.Link(), func(m *Model, s string) (string, tea.Cmd) {
		m.cur().ed.SetLink(strings.TrimSpace(s))
		return "", nil
	})
}

func (m *Model) stylePicker() {
	d := &dialog{kind: dlgPicker, title: "Paragraph style", cancel: -1, choose: func(m *Model, i int) tea.Cmd {
		m.cur().ed.SetStyle(styles[i].st)
		return nil
	}}
	for i, s := range styles {
		d.opts = append(d.opts, s.name)
		if s.st == m.cur().ed.Style() {
			d.sel = i
		}
	}
	m.dlg = d
}

func (m *Model) openFind() {
	m.find.open, m.find.onR, m.find.status = true, false, ""
	m.focus = focusFind
	m.find.q.Focus()
	m.find.r.Blur()
}

func (m *Model) key(msg tea.KeyPressMsg) tea.Cmd {
	if m.dlg != nil {
		return m.dialogKey(msg)
	}
	if m.menu >= 0 {
		return m.menuKey(msg)
	}
	ks := msg.Keystroke()
	switch ks {
	case "ctrl+s":
		return m.saveAll()
	case "ctrl+q":
		return m.quit()
	case "ctrl+n":
		m.newPrompt()
	case "ctrl+o":
		m.sidebar, m.focus = true, focusSidebar
		m.sel = max(slices.Index(m.files, filepath.Base(m.path)), 0)
	case `ctrl+\`:
		m.toggleSidebar()
	case "f2":
		if m.focus == focusSidebar && m.sel < len(m.files) {
			m.renamePrompt(filepath.Join(m.dir, m.files[m.sel]))
		} else {
			m.renamePrompt(m.path)
		}
	case "ctrl+k":
		m.linkPrompt()
	case "ctrl+p":
		m.stylePicker()
	case "ctrl+f":
		m.openFind()
	default:
		switch m.focus {
		case focusSidebar:
			return m.sidebarKey(ks)
		case focusFind:
			return m.findKey(msg)
		}
		switch ks {
		case "esc":
			m.menu, m.item = 0, 0
		case "ctrl+c":
			return m.copy()
		case "ctrl+x":
			return m.cut()
		case "ctrl+v":
			return store.Paste()
		default:
			return m.cur().ed.Update(msg)
		}
	}
	return nil
}

func (m *Model) paste(msg tea.PasteMsg) tea.Cmd {
	var cmd tea.Cmd
	switch {
	case m.dlg != nil:
		if m.dlg.kind == dlgPrompt {
			m.dlg.input, cmd = m.dlg.input.Update(msg)
		}
	case m.menu >= 0:
	case m.focus == focusFind:
		cmd = m.updateFindInput(msg)
	case m.focus == focusEditor:
		cmd = m.cur().ed.Update(msg)
	}
	return cmd
}

func (m *Model) sidebarKey(ks string) tea.Cmd {
	switch ks {
	case "up":
		m.sel = max(m.sel-1, 0)
	case "down":
		m.sel = min(m.sel+1, len(m.files)-1)
	case "enter":
		m.focus = focusEditor
		if m.sel < len(m.files) {
			return m.open(filepath.Join(m.dir, m.files[m.sel]))
		}
	case "esc":
		m.focus = focusEditor
	}
	return nil
}

func (m *Model) updateFindInput(msg tea.Msg) tea.Cmd {
	var cmd tea.Cmd
	if m.find.onR {
		m.find.r, cmd = m.find.r.Update(msg)
	} else {
		m.find.q, cmd = m.find.q.Update(msg)
	}
	return cmd
}

func (m *Model) findKey(msg tea.KeyPressMsg) tea.Cmd {
	f, ed := &m.find, m.cur().ed
	q := f.q.Value()
	found := func(ok bool) {
		f.status = ""
		if !ok {
			f.status = "no match"
		}
	}
	switch ks := msg.Keystroke(); {
	case ks == "esc":
		f.open = false
		f.q.Blur()
		f.r.Blur()
		m.focus = focusEditor
	case ks == "tab" || ks == "shift+tab":
		f.onR = !f.onR
		if f.onR {
			f.q.Blur()
			return f.r.Focus()
		}
		f.r.Blur()
		return f.q.Focus()
	case ks == "ctrl+g" || (!f.onR && ks == "enter"):
		found(ed.Find(q, true))
	case !f.onR && (ks == "shift+enter" || ks == "alt+enter"):
		found(ed.Find(q, false))
	case f.onR && ks == "enter":
		found(ed.Replace(q, f.r.Value()))
	case f.onR && ks == "alt+enter":
		f.status = fmt.Sprintf("%d replaced", ed.ReplaceAll(q, f.r.Value()))
	default:
		return m.updateFindInput(msg)
	}
	return nil
}

func (m *Model) menuKey(msg tea.KeyPressMsg) tea.Cmd {
	items := menus[m.menu].items
	n := len(items)
	switch ks := msg.Keystroke(); ks {
	case "esc":
		m.menu = -1
	case "left":
		m.menu, m.item = (m.menu+len(menus)-1)%len(menus), 0
	case "right":
		m.menu, m.item = (m.menu+1)%len(menus), 0
	case "up":
		if n > 0 {
			m.item = (m.item + n - 1) % n
		}
	case "down":
		if n > 0 {
			m.item = (m.item + 1) % n
		}
	case "enter":
		return m.runItem()
	default:
		if msg.Text == "" {
			return nil
		}
		letter := strings.ToLower(msg.Text)
		var hits []int
		for i, it := range items {
			if strings.HasPrefix(strings.ToLower(it.label), letter) {
				hits = append(hits, i)
			}
		}
		if len(hits) == 1 {
			m.item = hits[0]
			return m.runItem()
		}
		if len(hits) > 1 {
			m.item = hits[0]
			for _, h := range hits {
				if h > m.item {
					m.item = h
					break
				}
			}
			return nil
		}
		for i := 1; i < len(menus); i++ {
			j := (m.menu + i) % len(menus)
			if strings.HasPrefix(strings.ToLower(menus[j].title), letter) {
				m.menu, m.item = j, 0
				break
			}
		}
	}
	return nil
}

func (m *Model) runItem() tea.Cmd {
	mn := menus[m.menu]
	m.menu = -1
	if len(mn.items) == 0 {
		m.dlg = &dialog{kind: dlgSettings, title: "Settings"}
		return nil
	}
	return mn.items[m.item].run(m)
}

func (m *Model) dialogKey(msg tea.KeyPressMsg) tea.Cmd {
	d := m.dlg
	ks := msg.Keystroke()
	switch d.kind {
	case dlgPrompt:
		switch ks {
		case "esc":
			m.dlg = nil
		case "enter":
			m.dlg = nil
			bad, cmd := d.submit(m, d.input.Value())
			if bad != "" {
				d.err, m.dlg = bad, d
			}
			return cmd
		default:
			var cmd tea.Cmd
			d.input, cmd = d.input.Update(msg)
			return cmd
		}
	case dlgChoice, dlgPicker:
		prev, next := "left", "right"
		if d.kind == dlgPicker {
			prev, next = "up", "down"
		}
		switch ks {
		case prev, "shift+tab":
			d.sel = (d.sel + len(d.opts) - 1) % len(d.opts)
		case next, "tab":
			d.sel = (d.sel + 1) % len(d.opts)
		case "enter":
			m.dlg = nil
			return d.choose(m, d.sel)
		case "esc":
			m.dlg = nil
			if d.cancel >= 0 {
				return d.choose(m, d.cancel)
			}
		}
	case dlgSettings:
		switch ks {
		case "esc":
			m.dlg = nil
		case "up":
			d.sel = (d.sel + len(settingRows) - 1) % len(settingRows)
		case "down":
			d.sel = (d.sel + 1) % len(settingRows)
		case "left", "-":
			m.adjust(d.sel, -1)
		case "right", "+", "=":
			m.adjust(d.sel, 1)
		case "enter", "space":
			if d.sel != 0 && d.sel != len(settingRows)-1 {
				m.adjust(d.sel, 1)
			}
		}
	}
	return nil
}

var settingRows = []string{"Column width", "Typewriter", "Focus mode", "Em dash", "Status bar", "Terminators", "Autosave delay"}

func (m *Model) adjust(row, dir int) {
	c := &m.cfg
	switch row {
	case 0:
		c.ColumnWidth = min(max(c.ColumnWidth+2*dir, 40), 120)
	case 1:
		c.Typewriter = !c.Typewriter
	case 2:
		c.FocusMode = !c.FocusMode
	case 3:
		c.EmDash = !c.EmDash
	case 4:
		c.StatusBar = !c.StatusBar
	case 5:
		c.Terminators = !c.Terminators
	case 6:
		c.AutosaveIdleMS = min(max(c.AutosaveIdleMS+500*dir, 200), 60000)
	}
	m.saveConfig()
}

func (m *Model) settingValue(row int) string {
	c := m.cfg
	onOff := func(b bool) string {
		if b {
			return "on"
		}
		return "off"
	}
	switch row {
	case 0:
		return fmt.Sprint(c.ColumnWidth)
	case 1:
		return onOff(c.Typewriter)
	case 2:
		return onOff(c.FocusMode)
	case 3:
		return onOff(c.EmDash)
	case 4:
		return onOff(c.StatusBar)
	case 5:
		return onOff(c.Terminators)
	}
	return fmt.Sprintf("%d ms", c.AutosaveIdleMS)
}

func (m *Model) sideTop(rows int) int {
	hi := m.sel
	if m.focus != focusSidebar {
		hi = max(slices.Index(m.files, filepath.Base(m.path)), 0)
	}
	return max(0, hi-rows+1)
}

func (m *Model) mouse(msg tea.MouseMsg) tea.Cmd {
	if m.dlg != nil {
		return nil
	}
	mo := msg.Mouse()
	sideW, textX, col, edH := m.geom()
	ed := m.cur().ed
	x, y := min(max(mo.X-textX, 0), col-1), min(max(mo.Y, 0), edH-1)
	switch msg.(type) {
	case tea.MouseWheelMsg:
		switch mo.Button {
		case tea.MouseWheelUp:
			ed.Scroll(-3)
		case tea.MouseWheelDown:
			ed.Scroll(3)
		}
	case tea.MouseClickMsg:
		if mo.Button != tea.MouseLeft {
			return nil
		}
		if m.menu >= 0 {
			m.menu = -1
			return nil
		}
		if mo.X < sideW {
			i := mo.Y - 1 + m.sideTop(edH-1)
			if mo.Y >= 1 && mo.Y < edH && i < len(m.files) {
				m.sel = i
				m.focus = focusEditor
				return m.open(filepath.Join(m.dir, m.files[i]))
			}
			return nil
		}
		if mo.Y >= edH {
			return nil
		}
		clicks := 1
		if time.Since(m.lastClick) < 400*time.Millisecond && mo.X == m.lastX && mo.Y == m.lastY {
			clicks = 2
		}
		m.lastClick, m.lastX, m.lastY = time.Now(), mo.X, mo.Y
		m.focus = focusEditor
		ed.MouseDown(x, y, clicks)
	case tea.MouseMotionMsg:
		ed.MouseDrag(x, y)
	case tea.MouseReleaseMsg:
		ed.MouseUp()
	}
	return nil
}
