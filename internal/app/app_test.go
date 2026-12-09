package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/1612elphi/atwood/internal/store"
	"github.com/charmbracelet/x/ansi"
)

func setup(t *testing.T, files map[string]string, open string) (*Model, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "cfg"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	dir := t.TempDir()
	for name, s := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cfg := store.DefaultConfig()
	cfg.AutosaveIdleMS = 60000
	st, _ := store.LoadState()
	m, err := New(dir, filepath.Join(dir, open), true, cfg, st)
	if err != nil {
		t.Fatal(err)
	}
	m.Close()
	do(m, tea.WindowSizeMsg{Width: 80, Height: 24})
	return m, dir
}

// drops blocking commands
func do(m *Model, msgs ...tea.Msg) []tea.Msg {
	var seen []tea.Msg
	for len(msgs) > 0 {
		msg := msgs[0]
		msgs = msgs[1:]
		seen = append(seen, msg)
		_, cmd := m.Update(msg)
		msgs = append(msgs, run(cmd)...)
	}
	return seen
}

func run(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	ch := make(chan tea.Msg, 1)
	go func() { ch <- cmd() }()
	select {
	case msg := <-ch:
		if b, ok := msg.(tea.BatchMsg); ok {
			var out []tea.Msg
			for _, c := range b {
				out = append(out, run(c)...)
			}
			return out
		}
		if msg == nil {
			return nil
		}
		return []tea.Msg{msg}
	case <-time.After(50 * time.Millisecond):
		return nil
	}
}

func typeText(m *Model, s string) {
	for _, r := range s {
		do(m, tea.KeyPressMsg{Code: r, Text: string(r)})
	}
}

func ctrl(r rune) tea.KeyPressMsg { return tea.KeyPressMsg{Code: r, Mod: tea.ModCtrl} }

func press(code rune) tea.KeyPressMsg { return tea.KeyPressMsg{Code: code} }

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func text(m *Model) string { return m.cur().ed.Doc().Paras[0].Text() }

func quits(msgs []tea.Msg) bool {
	for _, msg := range msgs {
		if _, ok := msg.(tea.QuitMsg); ok {
			return true
		}
	}
	return false
}

func TestAutosaveAfterTyping(t *testing.T) {
	m, dir := setup(t, map[string]string{"a.md": "hello\n"}, "a.md")
	p := filepath.Join(dir, "a.md")
	typeText(m, "x")
	if !m.cur().dirty() || !strings.Contains(m.statusLine(), "edited") {
		t.Fatalf("not dirty after typing: %q", m.statusLine())
	}
	if got := read(t, p); got != "hello\n" {
		t.Fatalf("written before tick: %q", got)
	}
	do(m, autosaveMsg{m.gen})
	if got := read(t, p); got != "xhello\n" {
		t.Errorf("file %q", got)
	}
	if m.cur().dirty() || !strings.Contains(m.statusLine(), "saved") {
		t.Errorf("still dirty: %q", m.statusLine())
	}
}

func TestStaleTickDoesNotSave(t *testing.T) {
	m, dir := setup(t, map[string]string{"a.md": "hello\n"}, "a.md")
	p := filepath.Join(dir, "a.md")
	typeText(m, "x")
	stale := m.gen
	typeText(m, "y")
	do(m, autosaveMsg{stale})
	if got := read(t, p); got != "hello\n" || !m.cur().dirty() {
		t.Errorf("stale tick saved: %q", got)
	}
}

func TestSwitchWithoutEditsKeepsFile(t *testing.T) {
	src := "_a_\n\n\n"
	m, dir := setup(t, map[string]string{"a.md": src, "b.md": "b\n"}, "a.md")
	p := filepath.Join(dir, "a.md")
	old := time.Now().Add(-time.Hour).Truncate(time.Second)
	os.Chtimes(p, old, old)
	do(m, ctrl('o'), press(tea.KeyDown), press(tea.KeyEnter))
	if filepath.Base(m.path) != "b.md" {
		t.Fatalf("on %s", m.path)
	}
	do(m, ctrl('s'), QuitMsg{})
	fi, _ := os.Stat(p)
	if got := read(t, p); got != src || !fi.ModTime().Equal(old) {
		t.Errorf("rewritten: %q %v", got, fi.ModTime())
	}
}

func TestSwitchSavesDirty(t *testing.T) {
	m, dir := setup(t, map[string]string{"a.md": "a\n", "b.md": "b\n"}, "a.md")
	typeText(m, "x")
	do(m, ctrl('o'), press(tea.KeyDown), press(tea.KeyEnter))
	if got := read(t, filepath.Join(dir, "a.md")); got != "xa\n" {
		t.Errorf("a.md %q", got)
	}
	if text(m) != "b" {
		t.Errorf("current %q", text(m))
	}
	do(m, ctrl('o'), press(tea.KeyUp), press(tea.KeyEnter))
	do(m, tea.KeyPressMsg{Code: 'z', Mod: tea.ModCtrl})
	if text(m) != "a" {
		t.Errorf("undo lost across switch: %q", text(m))
	}
}

func TestSaveFailureQuitPrompts(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores permissions")
	}
	m, dir := setup(t, map[string]string{"a.md": "a\n"}, "a.md")
	os.Chmod(dir, 0o555)
	t.Cleanup(func() { os.Chmod(dir, 0o755) })
	typeText(m, "x")
	if quits(do(m, ctrl('q'))) {
		t.Fatal("quit despite failed save")
	}
	if m.dlg == nil || m.dlg.kind != dlgChoice {
		t.Fatal("no dialog")
	}
	if !m.cur().dirty() || !strings.Contains(m.statusLine(), "save failed") {
		t.Errorf("status %q", m.statusLine())
	}
	if quits(do(m, press(tea.KeyEnter))) || m.dlg != nil {
		t.Fatal("cancel quit")
	}
	do(m, ctrl('q'))
	if !quits(do(m, press(tea.KeyLeft), press(tea.KeyEnter))) {
		t.Error("quit choice did not quit")
	}
}

func TestQuitSaves(t *testing.T) {
	m, dir := setup(t, map[string]string{"a.md": "a\n"}, "a.md")
	typeText(m, "x")
	if !quits(do(m, ctrl('q'))) {
		t.Fatal("no quit")
	}
	if got := read(t, filepath.Join(dir, "a.md")); got != "xa\n" {
		t.Errorf("a.md %q", got)
	}
}

func TestExternalChange(t *testing.T) {
	m, dir := setup(t, map[string]string{"a.md": "a\n"}, "a.md")
	p := filepath.Join(dir, "a.md")
	os.WriteFile(p, []byte("disk\n"), 0o644)
	do(m, store.FileChangedMsg{Name: "a.md"})
	if text(m) != "disk" || m.dlg != nil || m.cur().dirty() {
		t.Fatalf("clean reload: %q", text(m))
	}
	typeText(m, "x")
	os.WriteFile(p, []byte("again\n"), 0o644)
	do(m, store.FileChangedMsg{Name: "a.md"})
	if m.dlg == nil || text(m) != "xdisk" {
		t.Fatalf("dirty buffer: dialog %v text %q", m.dlg != nil, text(m))
	}
	do(m, autosaveMsg{m.gen})
	if got := read(t, p); got != "again\n" {
		t.Fatalf("autosave overwrote disk during conflict: %q", got)
	}
	do(m, press(tea.KeyRight), press(tea.KeyEnter))
	if text(m) != "again" || m.cur().dirty() {
		t.Errorf("load disk: %q", text(m))
	}
}

func TestDeletedFileRecreated(t *testing.T) {
	m, dir := setup(t, map[string]string{"a.md": "a\n"}, "a.md")
	p := filepath.Join(dir, "a.md")
	os.Remove(p)
	do(m, store.ListChangedMsg{})
	if !m.cur().dirty() {
		t.Fatal("not dirty")
	}
	do(m, autosaveMsg{m.gen})
	if got := read(t, p); got != "a\n" {
		t.Errorf("recreated %q", got)
	}
}

func TestNewFile(t *testing.T) {
	m, dir := setup(t, map[string]string{"a.md": "a\n"}, "a.md")
	do(m, ctrl('n'))
	typeText(m, "a")
	do(m, press(tea.KeyEnter))
	if m.dlg == nil || m.dlg.err == "" {
		t.Fatal("existing name accepted")
	}
	do(m, press(tea.KeyBackspace))
	typeText(m, "ch2")
	do(m, press(tea.KeyEnter))
	p := filepath.Join(dir, "ch2.md")
	if m.dlg != nil || m.path != p {
		t.Fatalf("on %s", m.path)
	}
	if _, err := os.Stat(p); err == nil {
		t.Fatal("created before first save")
	}
	typeText(m, "hi")
	do(m, ctrl('s'))
	if got := read(t, p); got != "hi\n" {
		t.Errorf("ch2.md %q", got)
	}
}

func TestRenameKeepsBuffer(t *testing.T) {
	m, dir := setup(t, map[string]string{"a.md": "a\n", "c.md": "c\n"}, "a.md")
	typeText(m, "x")
	b := m.cur()
	do(m, press(tea.KeyF2), press(tea.KeyBackspace))
	typeText(m, "c")
	do(m, press(tea.KeyEnter))
	if m.dlg == nil || m.dlg.err == "" {
		t.Fatal("existing name accepted")
	}
	do(m, press(tea.KeyBackspace))
	typeText(m, "b")
	do(m, press(tea.KeyEnter))
	p := filepath.Join(dir, "b.md")
	if m.path != p || m.cur() != b || text(m) != "xa" {
		t.Fatalf("path %s text %q", m.path, text(m))
	}
	if _, err := os.Stat(filepath.Join(dir, "a.md")); err == nil {
		t.Error("a.md still exists")
	}
	do(m, ctrl('s'))
	if got := read(t, p); got != "xa\n" {
		t.Errorf("b.md %q", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "a.md")); err == nil {
		t.Error("save recreated a.md")
	}
}

func checkView(t *testing.T, m *Model, name string) {
	t.Helper()
	lines := strings.Split(m.View().Content, "\n")
	if len(lines) != m.height {
		t.Errorf("%s: %d lines, want %d", name, len(lines), m.height)
	}
	for i, l := range lines {
		if w := ansi.StringWidth(l); w > m.width {
			t.Errorf("%s: line %d width %d > %d", name, i, w, m.width)
		}
	}
}

func TestViewFits(t *testing.T) {
	m, _ := setup(t, map[string]string{"a.md": strings.Repeat("word ", 400) + "\n"}, "a.md")
	for _, sz := range [][2]int{{80, 24}, {30, 10}, {150, 40}, {20, 4}, {24, 4}} {
		do(m, tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		checkView(t, m, "sidebar")
		do(m, ctrl('\\'))
		checkView(t, m, "no sidebar")
		do(m, ctrl('f'))
		checkView(t, m, "find")
		do(m, press(tea.KeyEscape), press(tea.KeyEscape))
		if m.menu < 0 {
			t.Fatal("menu not open")
		}
		checkView(t, m, "menu")
		do(m, press(tea.KeyEscape), ctrl('\\'), ctrl('p'))
		checkView(t, m, "dialog")
		do(m, press(tea.KeyEscape))
	}
}

func TestTerminatorsToggle(t *testing.T) {
	m, _ := setup(t, map[string]string{"a.md": strings.Repeat("word ", 400) + "\n"}, "a.md")
	if strings.Contains(m.View().Content, "◥") {
		t.Fatal("markers shown while off")
	}
	var toggle item
	for _, mn := range menus {
		for _, it := range mn.items {
			if it.label == "Terminators" {
				toggle = it
			}
		}
	}
	toggle.run(m)
	do(m, tea.WindowSizeMsg{Width: 80, Height: 24})
	if c, err := store.LoadConfig(); err != nil || !c.Terminators {
		t.Fatalf("config not written: %+v %v", c, err)
	}
	if !strings.Contains(m.View().Content, "◥") {
		t.Fatal("markers not shown")
	}
	for _, sz := range [][2]int{{80, 24}, {30, 10}, {150, 40}, {30, 5}} {
		do(m, tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		checkView(t, m, "terminators top")
		do(m, tea.KeyPressMsg{Code: tea.KeyEnd, Mod: tea.ModCtrl})
		checkView(t, m, "terminators end")
		do(m, tea.KeyPressMsg{Code: tea.KeyHome, Mod: tea.ModCtrl})
	}
}

func TestSettingsEnterTogglesOnlyBooleans(t *testing.T) {
	m, _ := setup(t, map[string]string{"a.md": "a\n"}, "a.md")
	want := m.cfg
	want.Terminators = true
	m.dlg = &dialog{kind: dlgSettings, title: "Settings"}
	for range len(settingRows) {
		if settingRows[m.dlg.sel] == "Terminators" {
			do(m, press(tea.KeyEnter))
		}
		do(m, press(tea.KeyDown))
	}
	do(m, press(tea.KeyUp), press(tea.KeyEnter))
	if m.cfg != want {
		t.Errorf("cfg %+v, want %+v", m.cfg, want)
	}
}

func TestDeletedFileReappearsPrompts(t *testing.T) {
	m, dir := setup(t, map[string]string{"a.md": "a\n"}, "a.md")
	p := filepath.Join(dir, "a.md")
	os.Remove(p)
	do(m, store.ListChangedMsg{})
	os.WriteFile(p, []byte("restored\n"), 0o644)
	do(m, store.FileChangedMsg{Name: "a.md"}, store.ListChangedMsg{})
	if m.dlg == nil {
		t.Fatal("no conflict dialog")
	}
	do(m, autosaveMsg{m.gen})
	if got := read(t, p); got != "restored\n" {
		t.Errorf("autosave overwrote restored file: %q", got)
	}
}
