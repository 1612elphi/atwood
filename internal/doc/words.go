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

// CountWords counts the uniseg word segments of s that contain a letter or
// digit.
func CountWords(s string) int {
	n, state := 0, -1
	var w string
	for len(s) > 0 {
		w, s, state = uniseg.FirstWordInString(s, state)
		for _, r := range w {
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				n++
				break
			}
		}
	}
	return n
}
