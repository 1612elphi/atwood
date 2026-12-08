// Package app is atwood's root Bubble Tea model: buffers, autosave, menus,
// sidebar, status bar, dialogs and the find bar around the editor.
package app

import (
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/1612elphi/atwood/internal/doc"
	"github.com/1612elphi/atwood/internal/editor"
	"github.com/1612elphi/atwood/internal/store"
)

// QuitMsg asks the app to save and quit, as Ctrl+Q does.
type QuitMsg struct{}

type autosaveMsg struct{ gen int }

type savedMsg struct {
	path string
	ver  uint64
	err  error
}

const (
	sideWidth  = 24
	maxUnsaved = 30 * time.Second
	// gone is a saved version no editor reaches, so a deleted file stays dirty.
	gone = math.MaxUint64
)

type buffer struct {
	ed     *editor.Model
	saved  uint64
	first  time.Time
	onDisk bool
	saving bool
	again  bool
	failed bool
	// unresolved external change; autosave would overwrite the disk version
	conflict bool
}

func (b *buffer) dirty() bool { return b.ed.Version() != b.saved }

type focus int

const (
	focusEditor focus = iota
	focusSidebar
	focusFind
)

type findBar struct {
	open   bool
	onR    bool
	q, r   textinput.Model
	status string
}

// Model is the root model. Its methods use pointer receivers, so the program
// and main share one instance.
type Model struct {
	dir    string
	path   string
	bufs   map[string]*buffer
	cfg    store.Config
	st     *store.State
	w      *store.Watcher
	wc     *store.WordCache
	files  []string
	counts map[string]int

	width, height int
	sidebar       bool
	focus         focus
	sel           int
	menu, item    int
	dlg           *dialog
	find          findBar
	note          string
	gen           int
	quitting      bool
	opt           editor.Options

	lastClick    time.Time
	lastX, lastY int
}

// New opens path (which may not exist yet) in folder dir.
func New(dir, path string, sidebar bool, cfg store.Config, st *store.State) (*Model, error) {
	m := &Model{dir: dir, bufs: map[string]*buffer{}, cfg: cfg, st: st, wc: &store.WordCache{}, sidebar: sidebar, menu: -1}
	m.find.q, m.find.r = newInput(), newInput()
	if err := m.load(path); err != nil {
		return nil, err
	}
	m.path = path
	m.relist()
	w, err := store.Watch(dir)
	if err != nil {
		m.note = "watch failed"
	} else {
		m.w = w
	}
	return m, nil
}

func newInput() textinput.Model {
	ti := textinput.New()
	ti.Prompt = ""
	ti.SetVirtualCursor(false)
	ti.SetStyles(textinput.Styles{Cursor: textinput.CursorStyle{Shape: tea.CursorBar}})
	return ti
}

// Close stops the folder watcher.
func (m *Model) Close() {
	if m.w != nil {
		m.w.Close()
	}
}

// Flush synchronously writes every dirty buffer and the session state.
func (m *Model) Flush() error {
	var errs []error
	for path, b := range m.bufs {
		if !b.dirty() {
			continue
		}
		v := b.ed.Version()
		if err := writeDoc(m.w, path, b.ed.Doc()); err != nil {
			errs = append(errs, err)
		} else {
			b.saved = v
		}
	}
	m.recordState()
	return errors.Join(append(errs, m.st.Save())...)
}

func writeDoc(w *store.Watcher, path string, d *doc.Doc) error {
	data := doc.Write(d)
	if w != nil {
		w.Wrote(filepath.Base(path), data)
	}
	return store.WriteFile(path, data)
}

func (m *Model) Init() tea.Cmd { return tea.Batch(m.next(), m.relist()) }

func (m *Model) next() tea.Cmd {
	if m.w == nil {
		return nil
	}
	return m.w.Next()
}

func (m *Model) cur() *buffer { return m.bufs[m.path] }

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	b := m.cur()
	ver := b.ed.Version()
	cmd := m.update(msg)
	if m.cur() == b && b.ed.Version() != ver {
		cmd = tea.Batch(cmd, m.edited())
	}
	m.syncOpts()
	return m, cmd
}

func (m *Model) update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case tea.KeyPressMsg:
		m.note = ""
		return m.key(msg)
	case tea.PasteMsg:
		return m.paste(msg)
	case tea.MouseMsg:
		return m.mouse(msg)
	case autosaveMsg:
		if msg.gen == m.gen {
			return m.saveAll()
		}
	case savedMsg:
		return m.saved(msg)
	case store.FolderWordsMsg:
		m.counts = msg.Counts
	case store.FileChangedMsg:
		return tea.Batch(m.changed(msg.Name), m.next())
	case store.ListChangedMsg:
		return tea.Batch(m.listChanged(), m.next())
	case store.WatchErrMsg:
		m.note = "watch failed"
		return m.next()
	case store.PasteTextMsg:
		if msg.Text != "" {
			m.cur().ed.Paste(msg.Text)
		}
	case QuitMsg:
		return m.quit()
	}
	return nil
}

func (m *Model) geom() (sideW, textX, col, edH int) {
	if m.sidebar {
		sideW = max(min(sideWidth, m.width-1), 0)
	}
	avail := max(m.width-sideW, 1)
	col = min(m.cfg.ColumnWidth, avail)
	textX = sideW + (avail-col)/2
	edH = m.height
	if m.cfg.StatusBar {
		edH--
	}
	if m.find.open {
		edH--
	}
	return sideW, textX, col, max(edH, 1)
}

func (m *Model) syncOpts() {
	_, _, col, edH := m.geom()
	o := editor.Options{Width: col, Height: edH, Typewriter: m.cfg.Typewriter, Focus: m.cfg.FocusMode, EmDash: m.cfg.EmDash, Terminators: m.cfg.Terminators}
	if o != m.opt {
		m.opt = o
		m.cur().ed.SetOptions(o)
	}
}

func (m *Model) edited() tea.Cmd {
	b := m.cur()
	if !b.dirty() {
		return nil
	}
	now := time.Now()
	if b.first.IsZero() {
		b.first = now
	}
	m.gen++
	gen := m.gen
	d := min(time.Duration(m.cfg.AutosaveIdleMS)*time.Millisecond, b.first.Add(maxUnsaved).Sub(now))
	return tea.Tick(max(d, 0), func(time.Time) tea.Msg { return autosaveMsg{gen} })
}

func (m *Model) save(path string) tea.Cmd {
	b := m.bufs[path]
	if b == nil || !b.dirty() || b.conflict && !m.quitting {
		return nil
	}
	if b.saving {
		b.again = true
		return nil
	}
	b.saving = true
	d, v, w := b.ed.Doc(), b.ed.Version(), m.w
	return func() tea.Msg { return savedMsg{path, v, writeDoc(w, path, d)} }
}

func (m *Model) saveAll() tea.Cmd {
	var cmds []tea.Cmd
	for path := range m.bufs {
		cmds = append(cmds, m.save(path))
	}
	return tea.Batch(cmds...)
}

func (m *Model) saved(msg savedMsg) tea.Cmd {
	b := m.bufs[msg.path]
	if b == nil {
		return nil
	}
	b.saving = false
	var cmds []tea.Cmd
	if msg.err != nil {
		b.failed = true
	} else {
		b.failed, b.onDisk = false, true
		if b.ed.Version() == msg.ver {
			b.saved, b.first = msg.ver, time.Time{}
		}
		cmds = append(cmds, m.relist())
	}
	if b.again {
		b.again = false
		cmds = append(cmds, m.save(msg.path))
	}
	if m.quitting {
		switch {
		case msg.err != nil:
			m.quitting = false
			m.quitDialog()
		case m.allSaved():
			return tea.Quit
		}
	}
	return tea.Batch(cmds...)
}

func (m *Model) allSaved() bool {
	for _, b := range m.bufs {
		if b.dirty() || b.saving {
			return false
		}
	}
	return true
}

func (m *Model) quit() tea.Cmd {
	m.recordState()
	m.st.Save()
	if m.allSaved() {
		return tea.Quit
	}
	m.quitting = true
	return m.saveAll()
}

func (m *Model) quitDialog() {
	// ∑CG: quit dialog shown when saving failed while quitting
	//   spec: ask whether to quit anyway although unsaved changes would be lost; max 60 chars; plain, calm
	//   sample: "Saving failed. Quit and lose unsaved changes?"
	q := "∑CG"
	m.dlg = &dialog{kind: dlgChoice, title: q, opts: []string{"Quit", "Cancel"}, sel: 1, cancel: 1,
		choose: func(m *Model, i int) tea.Cmd {
			if i == 0 {
				return tea.Quit
			}
			return nil
		}}
}

func (m *Model) recordState() {
	m.st.LastFile[m.dir] = filepath.Base(m.path)
	p, o := m.cur().ed.Cursor()
	m.st.Cursor[m.path] = store.Pos{Para: p, Off: o}
}

func (m *Model) load(path string) error {
	if _, ok := m.bufs[path]; ok {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	ed := editor.New(doc.Parse(data), m.opt)
	if p, ok := m.st.Cursor[path]; ok {
		ed.SetCursor(p.Para, p.Off)
	}
	m.bufs[path] = &buffer{ed: ed, saved: ed.Version(), onDisk: err == nil}
	return nil
}

func (m *Model) open(path string) tea.Cmd {
	if path == m.path {
		return nil
	}
	if err := m.load(path); err != nil {
		m.note = "open failed"
		return nil
	}
	cmd := m.save(m.path)
	m.recordState()
	m.path = path
	m.recordState()
	m.st.Save()
	m.opt = editor.Options{}
	m.relist()
	return cmd
}

func (m *Model) relist() tea.Cmd {
	names, err := store.ListMarkdown(m.dir)
	if err != nil {
		m.note = "list failed"
	}
	m.files = names
	if base := filepath.Base(m.path); !slices.Contains(names, base) {
		m.files = append(names, base)
	}
	m.sel = min(m.sel, len(m.files)-1)
	return store.CountFolder(m.dir, names, m.wc)
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func (m *Model) changed(name string) tea.Cmd {
	path := filepath.Join(m.dir, name)
	b := m.bufs[path]
	switch {
	case b == nil:
	case path != m.path:
		if !b.dirty() && !b.saving {
			delete(m.bufs, path)
		}
	case !b.dirty():
		m.reload(path)
	default:
		// ∑CG: dialog when the open file changed on disk while it has unsaved edits
		//   spec: say the file %s (display name, no .md) changed on disk and ask which version to keep; max 60 chars; neutral
		//   sample: "%s changed on disk. Keep your version or load the disk one?"
		q := "∑CG"
		b.conflict = true
		m.dlg = &dialog{kind: dlgChoice, title: fmt.Sprintf(q, display(name)), opts: []string{"Keep mine", "Load disk"}, cancel: 0,
			choose: func(m *Model, i int) tea.Cmd {
				b.conflict = false
				if i == 1 {
					m.reload(path)
					return nil
				}
				return m.edited()
			}}
	}
	return store.CountFolder(m.dir, m.files, m.wc)
}

func (m *Model) reload(path string) {
	b := m.bufs[path]
	if b == nil {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		m.note = "reload failed"
		return
	}
	b.ed.Reload(doc.Parse(data))
	b.saved, b.first, b.failed, b.onDisk = b.ed.Version(), time.Time{}, false, true
}

func (m *Model) listChanged() tea.Cmd {
	cmds := []tea.Cmd{m.relist()}
	for path, b := range m.bufs {
		if exists(path) {
			continue
		}
		switch {
		case path == m.path:
			if b.onDisk {
				b.onDisk, b.saved = false, gone
				cmds = append(cmds, m.edited())
			}
		case !b.dirty() && !b.saving:
			delete(m.bufs, path)
		}
	}
	return tea.Batch(cmds...)
}

func display(name string) string { return strings.TrimSuffix(name, ".md") }

func (m *Model) fileName(input string) (string, string) {
	name := strings.TrimSpace(input)
	if name == "" || strings.ContainsAny(name, `/\`) || strings.HasPrefix(name, ".") {
		return "", "invalid name"
	}
	if !strings.HasSuffix(name, ".md") {
		name += ".md"
	}
	return filepath.Join(m.dir, name), ""
}

func (m *Model) taken(path string) bool {
	_, ok := m.bufs[path]
	return ok || exists(path)
}

func (m *Model) create(input string) (string, tea.Cmd) {
	path, bad := m.fileName(input)
	if bad != "" {
		return bad, nil
	}
	if m.taken(path) {
		return "name taken", nil
	}
	if err := m.load(path); err != nil {
		return "open failed", nil
	}
	return "", m.open(path)
}

func (m *Model) rename(old, input string) (string, tea.Cmd) {
	path, bad := m.fileName(input)
	if bad != "" {
		return bad, nil
	}
	if path == old {
		return "", nil
	}
	if m.taken(path) {
		return "name taken", nil
	}
	b := m.bufs[old]
	// shortcut: refuses while a save of the file is in flight, as that save would recreate the old name; queue the rename if it ever bites.
	if b != nil && b.saving {
		return "saving", nil
	}
	if exists(old) {
		if err := os.Rename(old, path); err != nil {
			return "rename failed", nil
		}
	}
	if b != nil {
		delete(m.bufs, old)
		m.bufs[path] = b
	}
	if p, ok := m.st.Cursor[old]; ok {
		delete(m.st.Cursor, old)
		m.st.Cursor[path] = p
	}
	if m.st.LastFile[m.dir] == filepath.Base(old) {
		m.st.LastFile[m.dir] = filepath.Base(path)
	}
	if m.path == old {
		m.path = path
	}
	m.st.Save()
	return "", m.relist()
}
