package doc

import (
	"bytes"
	"strconv"
	"unicode/utf8"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// tables are enabled only so they stay Raw instead of collapsing into a Plain paragraph.
var mdParser = goldmark.New(goldmark.WithExtensions(extension.Table)).Parser()

// Parse reads Markdown into a Doc. It never fails: anything outside the
// modelled subset becomes a Raw paragraph holding its exact source bytes.
func Parse(src []byte) *Doc {
	d := &Doc{}
	if end, rest := frontMatter(src); end > 0 {
		d.Paras = append(d.Paras, rawPara(src[:end]))
		src = src[rest:]
	}
	root := mdParser.Parse(text.NewReader(src))
	for n := root.FirstChild(); n != nil; {
		next := n.NextSibling()
		start := lineStart(src, n.Pos())
		end := len(src)
		if next != nil {
			end = lineStart(src, next.Pos())
		}
		if ps, ok := convert(n, src); ok {
			d.Paras = append(d.Paras, ps...)
		} else if raw := trimBlankTail(src[start:end]); len(raw) > 0 {
			d.Paras = append(d.Paras, rawPara(raw))
		}
		n = next
	}
	if len(d.Paras) == 0 {
		d.Paras = []*Para{{Style: Plain}}
	}
	return d
}

func rawPara(b []byte) *Para {
	return &Para{Style: Raw, Runs: []Run{{Text: string(b)}}}
}

// frontMatter returns the end of the closing "---" line and the offset of
// the byte after its newline, or 0, 0 when src has no front matter.
func frontMatter(src []byte) (end, rest int) {
	line, i := nextLine(src, 0)
	if string(line) != "---" {
		return 0, 0
	}
	for i < len(src) {
		start := i
		line, i = nextLine(src, i)
		if string(line) == "---" {
			return start + 3, i
		}
	}
	return 0, 0
}

// nextLine returns the line at off without its line ending and the offset
// of the following line.
func nextLine(src []byte, off int) ([]byte, int) {
	j := bytes.IndexByte(src[off:], '\n')
	next := len(src)
	if j >= 0 {
		next = off + j + 1
		j += off
	} else {
		j = len(src)
	}
	return bytes.TrimSuffix(src[off:j], []byte{'\r'}), next
}

func lineStart(src []byte, pos int) int {
	if pos < 0 {
		return 0
	}
	return bytes.LastIndexByte(src[:pos], '\n') + 1
}

func trimBlankTail(b []byte) []byte {
	for len(b) > 0 {
		i := bytes.LastIndexByte(b[:len(b)-1], '\n') + 1
		if len(bytes.Trim(b[i:], " \t\r\n")) > 0 {
			break
		}
		b = b[:i]
	}
	b = bytes.TrimSuffix(b, []byte{'\n'})
	return bytes.TrimSuffix(b, []byte{'\r'})
}

func convert(n ast.Node, src []byte) ([]*Para, bool) {
	switch n := n.(type) {
	case *ast.Paragraph:
		p, ok := textPara(n, Plain, src)
		return []*Para{p}, ok
	case *ast.Heading:
		if n.Level > 3 {
			return nil, false
		}
		p, ok := textPara(n, H1+Style(n.Level-1), src)
		return []*Para{p}, ok
	case *ast.ThematicBreak:
		return []*Para{{Style: Break}}, true
	case *ast.Blockquote:
		if n.FirstChild() == nil {
			return []*Para{{Style: Quote}}, true
		}
		var ps []*Para
		for c := n.FirstChild(); c != nil; c = c.NextSibling() {
			if c.Kind() != ast.KindParagraph {
				return nil, false
			}
			p, ok := textPara(c, Quote, src)
			if !ok {
				return nil, false
			}
			ps = append(ps, p)
		}
		return ps, true
	case *ast.List:
		style := Bullet
		if n.IsOrdered() {
			style = Number
		}
		var ps []*Para
		for item := n.FirstChild(); item != nil; item = item.NextSibling() {
			c := item.FirstChild()
			if c == nil {
				ps = append(ps, &Para{Style: style})
				continue
			}
			if c.NextSibling() != nil || (c.Kind() != ast.KindParagraph && c.Kind() != ast.KindTextBlock) {
				return nil, false
			}
			p, ok := textPara(c, style, src)
			if !ok {
				return nil, false
			}
			ps = append(ps, p)
		}
		return ps, true
	}
	return nil, false
}

type inlineBuilder struct {
	src  []byte
	runs []Run
	cur  []byte
	attr Attr
	link string
}

func textPara(n ast.Node, style Style, src []byte) (*Para, bool) {
	b := inlineBuilder{src: src}
	if !b.walk(n, 0, "") {
		return nil, false
	}
	b.flush()
	return &Para{Style: style, Runs: b.runs}, true
}

func (b *inlineBuilder) add(s []byte, a Attr, link string) {
	if len(s) == 0 {
		return
	}
	if a != b.attr || link != b.link {
		b.flush()
		b.attr, b.link = a, link
	}
	b.cur = append(b.cur, s...)
}

func (b *inlineBuilder) flush() {
	if len(b.cur) > 0 {
		b.runs = append(b.runs, Run{Text: string(b.cur), Attr: b.attr, Link: b.link})
		b.cur = b.cur[:0]
	}
}

var (
	newline = []byte{'\n'}
	space   = []byte{' '}
)

func (b *inlineBuilder) walk(n ast.Node, a Attr, link string) bool {
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		switch c := c.(type) {
		case *ast.Text:
			if c.IsRaw() {
				return false
			}
			b.add(decode(c.Segment.Value(b.src)), a, link)
			if c.HardLineBreak() {
				b.add(newline, a, link)
			} else if c.SoftLineBreak() {
				b.add(space, a, link)
			}
		case *ast.Emphasis:
			bit := Italic
			if c.Level == 2 {
				bit = Bold
			}
			if !b.walk(c, a|bit, link) {
				return false
			}
		case *ast.Link:
			if link != "" || c.Reference != nil || len(c.Title) > 0 || len(c.Destination) == 0 || c.FirstChild() == nil {
				return false
			}
			if !b.walk(c, a, string(decode(c.Destination))) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// decode resolves backslash escapes and character references in one pass,
// as CommonMark does; the result may alias s.
func decode(s []byte) []byte {
	i := bytes.IndexAny(s, "\\&")
	if i < 0 {
		return s
	}
	out := append(make([]byte, 0, len(s)), s[:i]...)
	for ; i < len(s); i++ {
		c := s[i]
		if c == '\\' && i+1 < len(s) && util.IsPunct(s[i+1]) {
			out = append(out, s[i+1])
			i++
			continue
		}
		if c == '&' {
			if r, n := charRef(s[i:]); n > 0 {
				out = append(out, r...)
				i += n - 1
				continue
			}
		}
		out = append(out, c)
	}
	return out
}

// charRef decodes a character reference at the start of s, returning the
// bytes and the length consumed, or 0 when s does not start with one.
func charRef(s []byte) ([]byte, int) {
	semi := bytes.IndexByte(s[:min(len(s), 40)], ';')
	if semi < 2 {
		return nil, 0
	}
	body := s[1:semi]
	if body[0] == '#' {
		digits, base, limit := body[1:], 10, 7
		if len(digits) > 0 && (digits[0] == 'x' || digits[0] == 'X') {
			digits, base, limit = digits[1:], 16, 6
		}
		if len(digits) == 0 || len(digits) > limit {
			return nil, 0
		}
		v, err := strconv.ParseUint(string(digits), base, 32)
		if err != nil {
			return nil, 0
		}
		return utf8.AppendRune(nil, util.ToValidRune(rune(v))), semi + 1
	}
	for _, c := range body {
		if !util.IsAlphaNumeric(c) {
			return nil, 0
		}
	}
	if e, ok := util.LookUpHTML5EntityByName(string(body)); ok {
		return e.Characters, semi + 1
	}
	return nil, 0
}
