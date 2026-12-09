package doc

import (
	"unicode"

	"github.com/rivo/uniseg"
)

// Words counts words over the modelled paragraphs of d; Raw is excluded.
func Words(d *Doc) int {
	n := 0
	for _, p := range d.Paras {
		if p.Style == Raw {
			continue
		}
		n += CountWords(p.Text())
	}
	return n
}

// CountWords counts the uniseg word segments of s that are words.
func CountWords(s string) int {
	n, state := 0, -1
	var w string
	for len(s) > 0 {
		w, s, state = uniseg.FirstWordInString(s, state)
		if IsWord(w) {
			n++
		}
	}
	return n
}

// IsWord reports whether the word segment w contains a letter or digit.
func IsWord(w string) bool {
	for _, r := range w {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return true
		}
	}
	return false
}
