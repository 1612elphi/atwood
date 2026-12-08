// Package store holds atwood's file system side: atomic writes, folder
// listing, path resolution, config, session state, watching and clipboard.
package store

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ErrNotMarkdown is returned by Resolve for a path that is not a .md file.
var ErrNotMarkdown = errors.New("not markdown")

// Untitled is the file name used for a folder with no .md files.
const Untitled = "untitled.md"

// WriteFile replaces path with data atomically: temp file in the same
// directory, fsync, rename. The existing mode is kept (0644 for new files).
// On failure the original file is untouched.
func WriteFile(path string, data []byte) (err error) {
	if p, e := filepath.EvalSymlinks(path); e == nil {
		path = p
	}
	mode := fs.FileMode(0o644)
	if fi, e := os.Stat(path); e == nil {
		mode = fi.Mode().Perm()
	} else if !errors.Is(e, fs.ErrNotExist) {
		return e
	}
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer func() {
		if err != nil {
			f.Close()
			os.Remove(tmp)
		}
	}()
	if _, err = f.Write(data); err != nil {
		return err
	}
	if err = f.Chmod(mode); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = os.Rename(tmp, path); err != nil {
		return err
	}
	if d, e := os.Open(dir); e == nil {
		d.Sync()
		d.Close()
	}
	return nil
}

func isMarkdown(name string) bool {
	return strings.HasSuffix(name, ".md") && !strings.HasPrefix(name, ".")
}

// ListMarkdown returns the base names of the non-hidden regular .md files in
// dir, in natural order.
func ListMarkdown(dir string) ([]string, error) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range ents {
		if e.Type().IsRegular() && isMarkdown(e.Name()) {
			names = append(names, e.Name())
		}
	}
	slices.SortFunc(names, func(a, b string) int {
		if c := naturalCmp(a, b); c != 0 {
			return c
		}
		return strings.Compare(a, b)
	})
	return names, nil
}

// naturalCmp compares digit runs numerically and everything else
// case-insensitively.
func naturalCmp(a, b string) int {
	for a != "" && b != "" {
		if isDigit(a[0]) && isDigit(b[0]) {
			var da, db string
			da, a = digitRun(a)
			db, b = digitRun(b)
			da, db = strings.TrimLeft(da, "0"), strings.TrimLeft(db, "0")
			if c := cmp.Compare(len(da), len(db)); c != 0 {
				return c
			}
			if c := strings.Compare(da, db); c != 0 {
				return c
			}
			continue
		}
		ra, na := utf8.DecodeRuneInString(a)
		rb, nb := utf8.DecodeRuneInString(b)
		if c := cmp.Compare(unicode.ToLower(ra), unicode.ToLower(rb)); c != 0 {
			return c
		}
		a, b = a[na:], b[nb:]
	}
	return cmp.Compare(len(a), len(b))
}

func isDigit(c byte) bool { return '0' <= c && c <= '9' }

func digitRun(s string) (run, rest string) {
	i := 0
	for i < len(s) && isDigit(s[i]) {
		i++
	}
	return s[:i], s[i:]
}

// Resolve maps the `atwood [path]` argument to an absolute folder and file.
// The file may not exist yet. st may be nil.
func Resolve(arg string, st *State) (dir, file string, err error) {
	if arg == "" {
		arg = "."
	}
	abs, err := filepath.Abs(arg)
	if err != nil {
		return "", "", err
	}
	fi, err := os.Stat(abs)
	switch {
	case err == nil && fi.IsDir():
		dir = abs
	case err == nil:
		if !isMarkdown(filepath.Base(abs)) || !fi.Mode().IsRegular() {
			return "", "", fmt.Errorf("%s: %w", abs, ErrNotMarkdown)
		}
		return filepath.Dir(abs), abs, nil
	case errors.Is(err, fs.ErrNotExist):
		if !isMarkdown(filepath.Base(abs)) {
			return "", "", fmt.Errorf("%s: %w", abs, ErrNotMarkdown)
		}
		dir = filepath.Dir(abs)
		if di, err := os.Stat(dir); err != nil {
			return "", "", err
		} else if !di.IsDir() {
			return "", "", &fs.PathError{Op: "open", Path: dir, Err: fs.ErrNotExist}
		}
		return dir, abs, nil
	default:
		return "", "", err
	}
	names, err := ListMarkdown(dir)
	if err != nil {
		return "", "", err
	}
	if st != nil {
		if last, ok := st.LastFile[dir]; ok && slices.Contains(names, filepath.Base(last)) {
			return dir, filepath.Join(dir, filepath.Base(last)), nil
		}
	}
	if len(names) > 0 {
		return dir, filepath.Join(dir, names[0]), nil
	}
	return dir, filepath.Join(dir, Untitled), nil
}
