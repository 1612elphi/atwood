package store

import (
	"os"
	"path/filepath"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/1612elphi/atwood/internal/doc"
)

// FolderWordsMsg carries word counts by base name.
type FolderWordsMsg struct{ Counts map[string]int }

// WordCache caches word counts by path, mtime and size. The zero value is
// ready to use.
type WordCache struct {
	mu sync.Mutex
	m  map[string]wordEntry
}

type wordEntry struct {
	mod   time.Time
	size  int64
	words int
}

// CountFolder counts the words of names in dir off the UI goroutine.
// Unreadable files are left out of the result.
func CountFolder(dir string, names []string, cache *WordCache) tea.Cmd {
	return func() tea.Msg {
		counts := make(map[string]int, len(names))
		for _, n := range names {
			p := filepath.Join(dir, n)
			fi, err := os.Stat(p)
			if err != nil {
				continue
			}
			cache.mu.Lock()
			e, ok := cache.m[p]
			cache.mu.Unlock()
			if ok && e.size == fi.Size() && e.mod.Equal(fi.ModTime()) {
				counts[n] = e.words
				continue
			}
			data, err := os.ReadFile(p)
			if err != nil {
				continue
			}
			counts[n] = doc.Words(doc.Parse(data))
			cache.mu.Lock()
			if cache.m == nil {
				cache.m = map[string]wordEntry{}
			}
			cache.m[p] = wordEntry{fi.ModTime(), fi.Size(), counts[n]}
			cache.mu.Unlock()
		}
		return FolderWordsMsg{counts}
	}
}
