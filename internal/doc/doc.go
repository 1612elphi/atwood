// Package doc holds the document model and its Markdown reader and writer.
package doc

// Style is a paragraph style.
type Style uint8

const (
	Plain Style = iota
	H1
	H2
	H3
	Quote
	Bullet
	Number
	Break
	Raw
)

// Attr is a bitset of character attributes.
type Attr uint8

const (
	Bold Attr = 1 << iota
	Italic
)

// Run is a span of text with uniform attributes. Text may contain '\n'
// for hard line breaks, except in Raw paragraphs.
type Run struct {
	Text string
	Attr Attr
	Link string
}

// Para is immutable once shared: edits build a new Para and replace the
// pointer in Doc.Paras. Break has no runs; Raw has one run with Attr 0
// holding the exact source bytes of the block.
type Para struct {
	Style Style
	Runs  []Run
}

// Doc is an ordered list of paragraphs.
type Doc struct {
	Paras []*Para
}

// Text returns the concatenated run text of p.
func (p *Para) Text() string {
	if len(p.Runs) == 1 {
		return p.Runs[0].Text
	}
	n := 0
	for _, r := range p.Runs {
		n += len(r.Text)
	}
	b := make([]byte, 0, n)
	for _, r := range p.Runs {
		b = append(b, r.Text...)
	}
	return string(b)
}

// NormaliseRuns merges adjacent runs with equal Attr and Link and drops
// empty runs. It never modifies runs, which may be shared with an older Para,
// and returns it unchanged when it is already normal.
func NormaliseRuns(runs []Run) []Run {
	normal := true
	for i, r := range runs {
		if r.Text == "" || i > 0 && r.Attr == runs[i-1].Attr && r.Link == runs[i-1].Link {
			normal = false
			break
		}
	}
	if normal {
		return runs
	}
	var out []Run
	for _, r := range runs {
		switch {
		case r.Text == "":
		case len(out) > 0 && out[len(out)-1].Attr == r.Attr && out[len(out)-1].Link == r.Link:
			out[len(out)-1].Text += r.Text
		default:
			out = append(out, r)
		}
	}
	return out
}
