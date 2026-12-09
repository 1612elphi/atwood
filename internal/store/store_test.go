package store

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"syscall"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

func write(t *testing.T, p, s string) {
	t.Helper()
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func entries(t *testing.T, dir string) []string {
	t.Helper()
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range ents {
		names = append(names, e.Name())
	}
	return names
}

func TestWriteFileKeepsMode(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a.md")
	write(t, p, "old")
	os.Chmod(p, 0o600)
	if err := WriteFile(p, []byte("new")); err != nil {
		t.Fatal(err)
	}
	fi, _ := os.Stat(p)
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, want 0600", fi.Mode().Perm())
	}
	if b, _ := os.ReadFile(p); string(b) != "new" {
		t.Errorf("content %q", b)
	}
	q := filepath.Join(dir, "b.md")
	if err := WriteFile(q, []byte("x")); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(q); fi.Mode().Perm() != 0o644 {
		t.Errorf("new file mode %v, want 0644", fi.Mode().Perm())
	}
	if got := entries(t, dir); !reflect.DeepEqual(got, []string{"a.md", "b.md"}) {
		t.Errorf("dir has %v", got)
	}
}

func TestWriteFileReadOnlyDirKeepsOld(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores permissions")
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "a.md")
	write(t, p, "old")
	os.Chmod(dir, 0o555)
	t.Cleanup(func() { os.Chmod(dir, 0o755) })
	if err := WriteFile(p, []byte("new")); err == nil {
		t.Fatal("want error")
	}
	if b, _ := os.ReadFile(p); string(b) != "old" {
		t.Errorf("content %q, want old", b)
	}
	if got := entries(t, dir); !reflect.DeepEqual(got, []string{"a.md"}) {
		t.Errorf("dir has %v", got)
	}
}

func TestWriteFileRenameFailureRemovesTemp(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "a.md")
	os.Mkdir(target, 0o755)
	write(t, filepath.Join(target, "keep"), "old")
	if err := WriteFile(target, []byte("new")); err == nil {
		t.Fatal("want error")
	}
	if b, _ := os.ReadFile(filepath.Join(target, "keep")); string(b) != "old" {
		t.Errorf("target changed: %q", b)
	}
	if got := entries(t, dir); !reflect.DeepEqual(got, []string{"a.md"}) {
		t.Errorf("dir has %v", got)
	}
}

func TestListMarkdownNaturalSort(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"10-a.md", "2-a.md", "chapter 10.md", "Chapter 9.md", ".hidden.md", "notes.txt", "1-a.md"} {
		write(t, filepath.Join(dir, n), "")
	}
	os.Mkdir(filepath.Join(dir, "sub.md"), 0o755)
	got, err := ListMarkdown(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"1-a.md", "2-a.md", "10-a.md", "Chapter 9.md", "chapter 10.md"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	for _, c := range [][2]string{{"a2", "a10"}, {"x09", "x10"}, {"B", "c"}, {"a", "ab"}} {
		if naturalCmp(c[0], c[1]) >= 0 || naturalCmp(c[1], c[0]) <= 0 {
			t.Errorf("want %q < %q", c[0], c[1])
		}
	}
}

func TestResolve(t *testing.T) {
	dir := t.TempDir()
	dir, _ = filepath.EvalSymlinks(dir)
	write(t, filepath.Join(dir, "2-b.md"), "")
	write(t, filepath.Join(dir, "10-a.md"), "")
	write(t, filepath.Join(dir, "notes.txt"), "")
	empty := filepath.Join(dir, "empty")
	os.Mkdir(empty, 0o755)
	st := &State{LastFile: map[string]string{dir: "10-a.md"}}

	cases := []struct {
		name, arg string
		st        *State
		dir, file string
	}{
		{"dir first", dir, nil, dir, "2-b.md"},
		{"dir last", dir, st, dir, "10-a.md"},
		{"dir stale last", dir, &State{LastFile: map[string]string{dir: "gone.md"}}, dir, "2-b.md"},
		{"file", filepath.Join(dir, "10-a.md"), st, dir, "10-a.md"},
		{"new md", filepath.Join(dir, "new.md"), nil, dir, "new.md"},
		{"relative", filepath.Join(dir, "x", "..", "new.md"), nil, dir, "new.md"},
		{"empty folder", empty, nil, empty, untitled},
	}
	for _, c := range cases {
		d, f, err := Resolve(c.arg, c.st)
		if err != nil || d != c.dir || f != filepath.Join(c.dir, c.file) {
			t.Errorf("%s: got %q %q %v", c.name, d, f, err)
		}
	}

	t.Chdir(dir)
	d, f, err := Resolve("", st)
	if err != nil || filepath.Base(f) != "10-a.md" || !filepath.IsAbs(d) {
		t.Errorf("omitted: got %q %q %v", d, f, err)
	}
	if real, _ := filepath.EvalSymlinks(d); real != dir {
		t.Errorf("omitted dir %q, want %q", d, dir)
	}

	for _, arg := range []string{filepath.Join(dir, "notes.txt"), filepath.Join(dir, "missing.txt")} {
		if _, _, err := Resolve(arg, nil); !errors.Is(err, errNotMarkdown) {
			t.Errorf("%s: err %v, want ErrNotMarkdown", arg, err)
		}
	}
	if _, _, err := Resolve(filepath.Join(dir, "nodir", "a.md"), nil); err == nil {
		t.Error("missing parent: want error")
	}
}

func isolate(t *testing.T) string {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "cfg"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	return home
}

func TestConfig(t *testing.T) {
	home := isolate(t)
	c, err := LoadConfig()
	if err != nil || c != DefaultConfig() {
		t.Fatalf("missing: %+v %v", c, err)
	}
	p := filepath.Join(home, "cfg", "atwood", "config.toml")
	os.MkdirAll(filepath.Dir(p), 0o755)
	write(t, p, "column_width = 500\ntheme = \"neon\"\nautosave_idle_ms = 5\ntypewriter = true\nmystery = 1\n[extra]\nk = 2\n")
	c, err = LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	want := DefaultConfig()
	want.ColumnWidth, want.AutosaveIdleMS, want.Typewriter = 120, 200, true
	if c != want {
		t.Errorf("got %+v, want %+v", c, want)
	}
	write(t, p, "column_width = 3\n")
	if c, _ = LoadConfig(); c.ColumnWidth != 40 {
		t.Errorf("got %+v", c)
	}
	write(t, p, "column_width = \"wide\"\n")
	if c, err = LoadConfig(); err == nil || c != DefaultConfig() {
		t.Errorf("bad type: %+v %v", c, err)
	}

	c = DefaultConfig()
	c.FocusMode, c.ColumnWidth = true, 88
	if err := SaveConfig(c); err != nil {
		t.Fatal(err)
	}
	if got, err := LoadConfig(); err != nil || got != c {
		t.Errorf("round trip: %+v %v", got, err)
	}
}

func TestConfigDefaultPath(t *testing.T) {
	home := isolate(t)
	t.Setenv("XDG_CONFIG_HOME", "")
	if err := SaveConfig(DefaultConfig()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(home, ".config", "atwood", "config.toml")); err != nil {
		t.Error(err)
	}
}

func TestState(t *testing.T) {
	home := isolate(t)
	st, err := LoadState()
	if err != nil || st.LastFile == nil || st.Cursor == nil {
		t.Fatalf("missing: %+v %v", st, err)
	}
	st.LastFile["/a"] = "b.md"
	st.Cursor["/a/b.md"] = Pos{Para: 3, Off: 7}
	if err := st.Save(); err != nil {
		t.Fatal(err)
	}
	got, err := LoadState()
	if err != nil || !reflect.DeepEqual(got, st) {
		t.Errorf("round trip: %+v %v", got, err)
	}
	write(t, filepath.Join(home, "state", "atwood", "state.json"), "{not json")
	got, err = LoadState()
	if err == nil || len(got.LastFile) != 0 || got.Cursor == nil {
		t.Errorf("corrupt: %+v %v", got, err)
	}
}

func watch(t *testing.T, dir string) (*Watcher, chan tea.Msg) {
	w, err := Watch(dir)
	if err != nil {
		t.Fatal(err)
	}
	msgs := make(chan tea.Msg, 16)
	go func() {
		for m := w.Next()(); m != nil; m = w.Next()() {
			msgs <- m
		}
		close(msgs)
	}()
	t.Cleanup(func() { w.Close() })
	return w, msgs
}

func expect(t *testing.T, msgs chan tea.Msg, want tea.Msg) {
	t.Helper()
	select {
	case m := <-msgs:
		if m != want {
			t.Fatalf("got %#v, want %#v", m, want)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("timeout waiting for %#v", want)
	}
}

func TestWatcher(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "a.md"), "one")
	write(t, filepath.Join(dir, "b.md"), "one")
	w, msgs := watch(t, dir)

	write(t, filepath.Join(dir, "a.md"), "two")
	expect(t, msgs, FileChangedMsg{"a.md"})

	data := []byte("mine")
	w.Wrote("b.md", data)
	if err := WriteFile(filepath.Join(dir, "b.md"), data); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "notes.txt"), "x")
	write(t, filepath.Join(dir, ".hidden.md"), "x")
	time.Sleep(3 * debounce)
	write(t, filepath.Join(dir, "a.md"), "three")
	expect(t, msgs, FileChangedMsg{"a.md"})

	write(t, filepath.Join(dir, "c.md"), "new")
	expect(t, msgs, FileChangedMsg{"c.md"})
	expect(t, msgs, ListChangedMsg{})

	if err := os.Rename(filepath.Join(dir, "c.md"), filepath.Join(dir, "d.md")); err != nil {
		t.Fatal(err)
	}
	expect(t, msgs, FileChangedMsg{"d.md"})
	expect(t, msgs, ListChangedMsg{})

	w.Close()
	select {
	case m, ok := <-msgs:
		if ok {
			t.Errorf("unexpected %#v", m)
		}
	case <-time.After(time.Second):
		t.Error("Next did not end after Close")
	}
}

func TestWordCacheReuse(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a.md")
	write(t, p, "one two three")
	write(t, filepath.Join(dir, "b.md"), "four")
	mod := time.Now().Add(-time.Hour).Truncate(time.Second)
	os.Chtimes(p, mod, mod)
	var cache WordCache
	names := []string{"a.md", "b.md", "gone.md"}
	count := func() map[string]int { return CountFolder(dir, names, &cache)().(FolderWordsMsg).Counts }
	if got := count(); !reflect.DeepEqual(got, map[string]int{"a.md": 3, "b.md": 1}) {
		t.Fatalf("got %v", got)
	}
	write(t, p, "x x x x x x x")
	os.Chtimes(p, mod, mod)
	if got := count()["a.md"]; got != 3 {
		t.Errorf("same mtime and size: got %d, want cached 3", got)
	}
	os.Chtimes(p, mod.Add(time.Minute), mod.Add(time.Minute))
	if got := count()["a.md"]; got != 7 {
		t.Errorf("new mtime: got %d, want 7", got)
	}
}

func TestWatcherReappearanceIsChange(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a.md")
	write(t, p, "one")
	_, msgs := watch(t, dir)
	os.Remove(p)
	expect(t, msgs, ListChangedMsg{})
	write(t, p, "two")
	got := map[tea.Msg]bool{}
	for range 2 {
		select {
		case m := <-msgs:
			got[m] = true
		case <-time.After(2 * time.Second):
			t.Fatalf("timeout, got %v", got)
		}
	}
	if !got[FileChangedMsg{"a.md"}] || !got[ListChangedMsg{}] {
		t.Fatalf("got %v", got)
	}
}

func TestWriteFileNewHonoursUmask(t *testing.T) {
	old := syscall.Umask(0o077)
	defer syscall.Umask(old)
	p := filepath.Join(t.TempDir(), "a.md")
	if err := WriteFile(p, []byte("x")); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, want 0600", fi.Mode().Perm())
	}
}

func TestWatcherSelfWriteOrdering(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "a.md"), "one")
	write(t, filepath.Join(dir, "b.md"), "one")
	w, msgs := watch(t, dir)

	w.Wrote("b.md", []byte("v1"))
	if err := WriteFile(filepath.Join(dir, "b.md"), []byte("v1")); err != nil {
		t.Fatal(err)
	}
	w.Wrote("b.md", []byte("v2"))
	time.Sleep(3 * debounce)

	data, _ := os.ReadFile(filepath.Join(dir, "a.md"))
	w.Wrote("c.md", data)
	if err := os.Rename(filepath.Join(dir, "a.md"), filepath.Join(dir, "c.md")); err != nil {
		t.Fatal(err)
	}
	expect(t, msgs, ListChangedMsg{})

	write(t, filepath.Join(dir, "c.md"), "external")
	expect(t, msgs, FileChangedMsg{"c.md"})
}
