package store

import (
	"crypto/sha256"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/fsnotify/fsnotify"
)

// FileChangedMsg reports a content change to an existing .md file (base name).
type FileChangedMsg struct{ Name string }

// ListChangedMsg reports .md files added, removed or renamed.
type ListChangedMsg struct{}

// WatchErrMsg reports a watcher error.
type WatchErrMsg struct{ Err error }

const debounce = 100 * time.Millisecond

// Watcher watches one folder for .md changes.
type Watcher struct {
	dir string
	fw  *fsnotify.Watcher
	out chan tea.Msg

	mu     sync.Mutex
	hashes map[string][2][sha256.Size]byte

	known map[string]bool // owned by run
}

// Watch starts watching dir.
func Watch(dir string) (*Watcher, error) {
	names, err := ListMarkdown(dir)
	if err != nil {
		return nil, err
	}
	fw, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}
	if err := fw.Add(dir); err != nil {
		fw.Close()
		return nil, err
	}
	w := &Watcher{dir: dir, fw: fw, out: make(chan tea.Msg), hashes: map[string][2][sha256.Size]byte{}, known: map[string]bool{}}
	for _, n := range names {
		w.known[n] = true
	}
	go w.run()
	return w, nil
}

// Next returns a Cmd that blocks until the next change. It yields nil once
// the watcher is closed.
func (w *Watcher) Next() tea.Cmd {
	return func() tea.Msg { return <-w.out }
}

// Close stops the watcher.
func (w *Watcher) Close() error { return w.fw.Close() }

// Wrote records data as atwood's write to name (base name), so the
// resulting events are not reported as external changes. Call it before
// writing; the previous write stays recorded until the next call.
func (w *Watcher) Wrote(name string, data []byte) {
	w.mu.Lock()
	w.hashes[name] = [2][sha256.Size]byte{sha256.Sum256(data), w.hashes[name][0]}
	w.mu.Unlock()
}

func (w *Watcher) selfWrite(name string) bool {
	w.mu.Lock()
	h, ok := w.hashes[name]
	w.mu.Unlock()
	if !ok {
		return false
	}
	data, err := os.ReadFile(filepath.Join(w.dir, name))
	if err != nil {
		return false
	}
	s := sha256.Sum256(data)
	return s == h[0] || s == h[1]
}

func (w *Watcher) run() {
	defer close(w.out)
	timer := time.NewTimer(debounce)
	timer.Stop()
	defer timer.Stop()
	pending := map[string]bool{}
	var queue []tea.Msg
	errs := w.fw.Errors
	for {
		var out chan tea.Msg
		var head tea.Msg
		if len(queue) > 0 {
			out, head = w.out, queue[0]
		}
		select {
		case ev, ok := <-w.fw.Events:
			if !ok {
				return
			}
			name := filepath.Base(ev.Name)
			if ev.Op == fsnotify.Chmod || !isMarkdown(name) {
				continue
			}
			pending[name] = true
			timer.Reset(debounce)
		case err, ok := <-errs:
			if !ok {
				errs = nil
				continue
			}
			queue = append(queue, WatchErrMsg{err})
		case <-timer.C:
			queue = w.flush(pending, queue)
			clear(pending)
		case out <- head:
			queue = queue[1:]
		}
	}
}

// atomic saves: remove+create
func (w *Watcher) flush(pending map[string]bool, queue []tea.Msg) []tea.Msg {
	list := false
	for name := range pending {
		fi, err := os.Stat(filepath.Join(w.dir, name))
		now := err == nil && fi.Mode().IsRegular()
		switch {
		case now != w.known[name]:
			list = true
			if now {
				w.known[name] = true
				if !w.selfWrite(name) {
					queue = appendOnce(queue, FileChangedMsg{name})
				}
			} else {
				delete(w.known, name)
			}
		case now && !w.selfWrite(name):
			queue = appendOnce(queue, FileChangedMsg{name})
		}
	}
	if list {
		queue = appendOnce(queue, ListChangedMsg{})
	}
	return queue
}

func appendOnce(q []tea.Msg, m tea.Msg) []tea.Msg {
	if slices.Contains(q, m) {
		return q
	}
	return append(q, m)
}
