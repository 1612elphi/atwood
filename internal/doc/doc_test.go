package doc

import (
	"bytes"
	"flag"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "rewrite golden files")

func goldenInputs(t testing.TB) []string {
	files, err := filepath.Glob("testdata/*.md")
	if err != nil || len(files) == 0 {
		t.Fatalf("no golden inputs: %v", err)
	}
	return files
}

func TestGolden(t *testing.T) {
	for _, in := range goldenInputs(t) {
		t.Run(filepath.Base(in), func(t *testing.T) {
			src, err := os.ReadFile(in)
			if err != nil {
				t.Fatal(err)
			}
			got := Write(Parse(src))
			path := strings.TrimSuffix(in, ".md") + ".golden"
			if *update {
				if err := os.WriteFile(path, got, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, want) {
				t.Errorf("written output differs from %s\ngot:\n%s", path, got)
			}
		})
	}
}

func TestGoldenRoundTrip(t *testing.T) {
	for _, in := range goldenInputs(t) {
		src, err := os.ReadFile(in)
		if err != nil {
			t.Fatal(err)
		}
		d := Parse(src)
		checkRoundTrip(t, in, d)
		once := Write(d)
		if twice := Write(Parse(once)); !bytes.Equal(once, twice) {
			t.Errorf("%s: writer not idempotent\nonce:\n%s\ntwice:\n%s", in, once, twice)
		}
	}
}

func TestRawBytesUnchanged(t *testing.T) {
	for _, in := range goldenInputs(t) {
		src, err := os.ReadFile(in)
		if err != nil {
			t.Fatal(err)
		}
		out := Write(Parse(src))
		for _, p := range Parse(src).Paras {
			if p.Style != Raw {
				continue
			}
			raw := []byte(p.Runs[0].Text)
			if !bytes.Contains(src, raw) || !bytes.Contains(out, raw) {
				t.Errorf("%s: raw block not preserved byte for byte: %q", in, raw)
			}
		}
	}
}

func checkRoundTrip(t *testing.T, name string, d *Doc) {
	t.Helper()
	md := Write(d)
	n := Normalise(d)
	if got := Parse(md); !reflect.DeepEqual(got, n) {
		t.Errorf("%s: Parse(Write(d)) != Normalise(d)\nmarkdown:\n%s\nwant: %s\ngot:  %s", name, md, dump(n), dump(got))
	}
	if again := Write(n); !bytes.Equal(again, md) {
		t.Errorf("%s: Write(Normalise(d)) != Write(d)\nWrite(d):\n%s\nWrite(Normalise(d)):\n%s", name, md, again)
	}
	frag := WriteFragment(d)
	fn := normalise(d, &writer{frag: true})
	if got := Parse(frag); !reflect.DeepEqual(got, fn) {
		t.Errorf("%s: fragment does not round-trip\nmarkdown:\n%s\nwant: %s\ngot:  %s", name, frag, dump(fn), dump(got))
	}
}

func dump(d *Doc) string {
	var b strings.Builder
	for _, p := range d.Paras {
		fmt.Fprintf(&b, "\n  %d %q", p.Style, p.Runs)
	}
	return b.String()
}

func para(s Style, runs ...Run) *Para { return &Para{Style: s, Runs: runs} }

func TestParseModel(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want []*Para
	}{
		{"empty", "", []*Para{para(Plain)}},
		{"blank lines", "\n\n  \n", []*Para{para(Plain)}},
		{"soft break is a space", "a\nb", []*Para{para(Plain, Run{Text: "a b"})}},
		{"hard breaks", "a  \nb\\\nc", []*Para{para(Plain, Run{Text: "a\nb\nc"})}},
		{"bold inside italic", "*a **b** c*", []*Para{para(Plain,
			Run{Text: "a ", Attr: Italic}, Run{Text: "b", Attr: Italic | Bold}, Run{Text: " c", Attr: Italic})}},
		{"adjacent text nodes merge", "a [b] c", []*Para{para(Plain, Run{Text: "a [b] c"})}},
		{"escapes and references decode", `\*x\* &amp; &#65; &#x42; &copy;`, []*Para{para(Plain, Run{Text: "*x* & A B ©"})}},
		{"link destination decodes", `[t](<a\>b&amp;c d>)`, []*Para{para(Plain, Run{Text: "t", Link: "a>b&c d"})}},
		{"setext", "A\n===\n\nB\n---", []*Para{para(H1, Run{Text: "A"}), para(H2, Run{Text: "B"})}},
		{"quote group", "> a\n>\n> b", []*Para{para(Quote, Run{Text: "a"}), para(Quote, Run{Text: "b"})}},
		{"empty items", "-\n- a\n\n1.", []*Para{para(Bullet), para(Bullet, Run{Text: "a"}), para(Number)}},
		{"h4 is raw", "#### four\n", []*Para{para(Raw, Run{Text: "#### four"})}},
		{"inline code is raw", "a `b`\nc\n\n\nd", []*Para{para(Raw, Run{Text: "a `b`\nc"}), para(Plain, Run{Text: "d"})}},
		{"reference definition kept between blocks", "# T\n[r]: /u\n\nx", []*Para{
			para(H1, Run{Text: "T"}), para(Raw, Run{Text: "[r]: /u"}), para(Plain, Run{Text: "x"})}},
		{"reference definition before paragraph", "[r]: /u\nx", []*Para{para(Raw, Run{Text: "[r]: /u"}), para(Plain, Run{Text: "x"})}},
		{"definition in quote makes it raw", "> [r]: /u\n> x", []*Para{para(Raw, Run{Text: "> [r]: /u\n> x"})}},
		{"front matter", "---\na: 1\n---\nx", []*Para{para(Raw, Run{Text: "---\na: 1\n---"}), para(Plain, Run{Text: "x"})}},
		{"unclosed front matter is a break", "---\nx", []*Para{para(Break), para(Plain, Run{Text: "x"})}},
		{"crlf raw", "#### a\r\n\r\nb\r\n", []*Para{para(Raw, Run{Text: "#### a"}), para(Plain, Run{Text: "b"})}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := Parse([]byte(c.src))
			if !reflect.DeepEqual(got.Paras, c.want) {
				t.Errorf("got %s\nwant %s", dump(got), dump(&Doc{Paras: c.want}))
			}
		})
	}
}

func TestWriteShape(t *testing.T) {
	d := &Doc{Paras: []*Para{
		para(H1, Run{Text: "T"}),
		para(Bullet, Run{Text: "a"}),
		para(Bullet, Run{Text: "b"}),
		para(Number, Run{Text: "c"}),
		para(Number, Run{Text: "d"}),
		para(Plain),
		para(Quote, Run{Text: "e"}),
		para(Quote, Run{Text: "f"}),
		para(Break),
		para(Plain, Run{Text: "g\nh"}),
	}}
	want := "# T\n\n- a\n- b\n\n1. c\n2. d\n\n> e\n>\n> f\n\n* * *\n\ng\\\nh\n"
	if got := string(Write(d)); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestWriteNormalForm(t *testing.T) {
	cases := []struct {
		name  string
		paras []*Para
		want  string
	}{
		{"trailing space", []*Para{para(Plain, Run{Text: "Hello "})}, "Hello\n"},
		{"space typed inside italic", []*Para{para(Plain, Run{Text: "word ", Attr: Italic}, Run{Text: "after"})}, "*word* after\n"},
		{"space typed inside bold at start", []*Para{para(Plain, Run{Text: "a"}, Run{Text: " b", Attr: Bold})}, "a **b**\n"},
		{"space between styles", []*Para{para(Plain, Run{Text: "a ", Attr: Bold}, Run{Text: "b", Attr: Italic})}, "**a** *b*\n"},
		{"inner space stays nested", []*Para{para(Plain,
			Run{Text: "a ", Attr: Italic}, Run{Text: "b", Attr: Italic | Bold}, Run{Text: " c", Attr: Italic})}, "*a **b** c*\n"},
		{"crossing spans", []*Para{para(Plain,
			Run{Text: "x", Attr: Italic}, Run{Text: "y", Attr: Italic | Bold}, Run{Text: " z", Attr: Bold})}, "*x**y*** **z**\n"},
		{"space at link edges", []*Para{para(Plain, Run{Text: "see"}, Run{Text: " x ", Link: "u"}, Run{Text: "now"})}, "see [x](u) now\n"},
		{"bold space leaves link", []*Para{para(Plain, Run{Text: "x ", Attr: Bold, Link: "u"}, Run{Text: "y", Attr: Bold})}, "[**x**](u) **y**\n"},
		{"trailing hard break", []*Para{para(Plain, Run{Text: "line\n"})}, "line\n"},
		{"spaces around hard break", []*Para{para(Quote, Run{Text: " a \n  b \n\n"})}, "> a\\\n> b\n"},
		{"break at end of italic", []*Para{para(Plain, Run{Text: "a\n", Attr: Italic}, Run{Text: "b"})}, "*a*\\\nb\n"},
		{"heading break", []*Para{para(H2, Run{Text: "Title \n\n more"})}, "## Title more\n"},
		{"blank quote", []*Para{para(Quote, Run{Text: "  "}), para(Quote, Run{Text: "x"})}, ">\n\n> x\n"},
		{"blank item", []*Para{para(Bullet, Run{Text: " \n"})}, "-\n"},
		{"blank document", []*Para{para(Plain, Run{Text: " \t"})}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := &Doc{Paras: c.paras}
			if got := string(Write(d)); got != c.want {
				t.Errorf("got:\n%q\nwant:\n%q", got, c.want)
			}
			checkRoundTrip(t, c.name, d)
		})
	}
}

func TestWriteFragmentKeepsEdges(t *testing.T) {
	d := &Doc{Paras: []*Para{
		para(Plain, Run{Text: " a "}, Run{Text: "b", Attr: Bold}, Run{Text: " c\n"}),
		para(Bullet, Run{Text: "\titem "}),
	}}
	if got, want := string(Write(d)), "a **b** c\n\n- item\n"; got != want {
		t.Errorf("Write = %q, want %q", got, want)
	}
	frag := WriteFragment(d)
	if got, want := string(frag), "&#32;a **b** c&#10;\n\n- &#9;item&#32;\n"; got != want {
		t.Errorf("WriteFragment = %q, want %q", got, want)
	}
	if got := Parse(frag); !reflect.DeepEqual(got, d) {
		t.Errorf("fragment lost its edges: %s", dump(got))
	}
}

func TestNormaliseKeepsUnchangedParas(t *testing.T) {
	keep := para(Plain, Run{Text: "a "}, Run{Text: "b", Attr: Italic})
	d := &Doc{Paras: []*Para{keep, para(Plain, Run{Text: "c "})}}
	n := Normalise(d)
	if n.Paras[0] != keep {
		t.Error("normal paragraph was copied")
	}
	if d.Paras[1].Runs[0].Text != "c " {
		t.Error("input paragraph modified")
	}
}

func TestListMarkerAvoidsRawList(t *testing.T) {
	d := &Doc{Paras: []*Para{
		para(Raw, Run{Text: "- a\n  - nested"}),
		para(Bullet, Run{Text: "b"}),
		para(Raw, Run{Text: "* c\n  * nested"}),
		para(Raw, Run{Text: "1. x\n   1. nested"}),
		para(Number, Run{Text: "y"}),
	}}
	checkRoundTrip(t, "raw lists", d)
}

var rawPool = []string{
	"#### four",
	"```\ncode *x*\n```",
	"<div>\nhtml\n</div>",
	"| a | b |\n|---|---|\n| 1 | 2 |",
	"[ref]: http://example.com",
	"Text with `code`.",
	"- outer\n  - nested",
	"> # quoted heading",
}

var textPool = []string{
	"a", "b", "word", "Zed", "é", "—", "9", "1.", "2)", " ", "  ", "\t", "\u00a0", "\n",
	"*", "**", "_", "\\", "[", "]", "(", ")", "<", "<b>", ">", "&", "&amp;", "&#42;", "#", "-", "+", "=",
	"===", "---", "~~~", "`", "!", "|", ":", "\"", "'", ".", ",", "http://x.y", "<http://a.b>",
	"\r", "\x01", "“", "😀", "e\u0301", "&#10;", "&copy;", "    ",
}

var linkPool = []string{"", "", "", "http://example.com/a", "a b", "p(q)", "x&amp;y", `\z<>`, "/n_m*"}

func randomText(r *rand.Rand) string {
	var b strings.Builder
	for range 1 + r.IntN(6) {
		b.WriteString(textPool[r.IntN(len(textPool))])
	}
	return b.String()
}

func randomDoc(r *rand.Rand) *Doc {
	d := &Doc{}
	for range 1 + r.IntN(8) {
		s := Style(r.IntN(int(Raw) + 1))
		switch s {
		case Raw:
			// two adjacent Raw lists with one marker merge; the writer has no separator for them.
			if n := len(d.Paras); n == 0 || d.Paras[n-1].Style != Raw {
				d.Paras = append(d.Paras, para(Raw, Run{Text: rawPool[r.IntN(len(rawPool))]}))
			}
			continue
		case Break:
			d.Paras = append(d.Paras, para(Break))
			continue
		}
		var runs []Run
		for range 1 + r.IntN(5) {
			runs = append(runs, Run{Text: randomText(r), Attr: Attr(r.IntN(4)), Link: linkPool[r.IntN(len(linkPool))]})
		}
		if s == Bullet && r.IntN(8) == 0 {
			runs = nil
		}
		d.Paras = append(d.Paras, para(s, NormaliseRuns(runs)...))
	}
	return d
}

func TestRandomRoundTrip(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for i := range 3000 {
		d := randomDoc(r)
		checkRoundTrip(t, fmt.Sprintf("doc %d", i), d)
		if t.Failed() {
			return
		}
	}
}

// TestDenseEmphasisRoundTrip packs many short runs into one paragraph so
// delimiters of neighbouring runs touch, which is where CommonMark's
// flanking and rule-of-three rules bite.
func TestDenseEmphasisRoundTrip(t *testing.T) {
	short := []string{"a", "b", " ", ".", "\"", "*", "_", "\n", "é", "(", ")", "!", "1", "\u00a0", "-", "#"}
	styles := []Style{Plain, H1, Quote, Bullet}
	r := rand.New(rand.NewPCG(3, 4))
	for i := range 20000 {
		var runs []Run
		for range 1 + r.IntN(10) {
			text := short[r.IntN(len(short))]
			if r.IntN(2) == 0 {
				text += short[r.IntN(len(short))]
			}
			link := ""
			if r.IntN(5) == 0 {
				link = linkPool[r.IntN(len(linkPool))]
			}
			runs = append(runs, Run{Text: text, Attr: Attr(r.IntN(4)), Link: link})
		}
		d := &Doc{Paras: []*Para{para(styles[r.IntN(len(styles))], NormaliseRuns(runs)...)}}
		checkRoundTrip(t, fmt.Sprintf("paragraph %d", i), d)
		if t.Failed() {
			return
		}
	}
}

func TestWords(t *testing.T) {
	cases := []struct {
		s    string
		want int
	}{
		{"", 0},
		{"one two  three", 3},
		{"don't stop — 42 times!", 4},
		{"*** -- ...", 0},
		{"naïve café 東京", 4},
	}
	for _, c := range cases {
		if got := CountWords(c.s); got != c.want {
			t.Errorf("CountWords(%q) = %d, want %d", c.s, got, c.want)
		}
	}
	d := Parse([]byte("# Two words\n\nsplit*ting* across runs\n\n#### raw words here\n\n```\nmore raw\n```"))
	if got := Words(d); got != 5 {
		t.Errorf("Words = %d, want 5", got)
	}
}

func TestNormaliseRuns(t *testing.T) {
	in := []Run{{Text: "a"}, {Text: ""}, {Text: "b"}, {Text: "c", Attr: Bold}, {Text: "d", Attr: Bold, Link: "u"}}
	orig := append([]Run(nil), in...)
	got := NormaliseRuns(in)
	want := []Run{{Text: "ab"}, {Text: "c", Attr: Bold}, {Text: "d", Attr: Bold, Link: "u"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if !reflect.DeepEqual(in, orig) {
		t.Errorf("input modified: %q", in)
	}
	if got := NormaliseRuns([]Run{{Text: ""}}); len(got) != 0 {
		t.Errorf("empty run kept: %q", got)
	}
}

func benchDoc() []byte {
	r := rand.New(rand.NewPCG(7, 7))
	words := []string{"the", "house", "stood", "at", "end", "of", "a", "lane", "that", "nobody", "had", "paved", "winter", "light", "fell", "across"}
	var b bytes.Buffer
	n := 0
	for n < 150_000 {
		switch r.IntN(20) {
		case 0:
			b.WriteString("## Heading words here\n\n")
			n += 3
			continue
		case 1:
			b.WriteString("* * *\n\n")
			continue
		case 2:
			b.WriteString("> ")
		}
		for i := range 60 + r.IntN(60) {
			if i > 0 {
				b.WriteByte(' ')
			}
			w := words[r.IntN(len(words))]
			switch r.IntN(25) {
			case 0:
				fmt.Fprintf(&b, "*%s*", w)
			case 1:
				fmt.Fprintf(&b, "**%s**", w)
			default:
				b.WriteString(w)
			}
			n++
		}
		b.WriteString(".\n\n")
	}
	return b.Bytes()
}

func BenchmarkParse(b *testing.B) {
	src := benchDoc()
	if w := Words(Parse(src)); w < 150_000 {
		b.Fatalf("fixture has %d words", w)
	}
	b.SetBytes(int64(len(src)))
	for b.Loop() {
		Parse(src)
	}
}

func BenchmarkWrite(b *testing.B) {
	d := Parse(benchDoc())
	for b.Loop() {
		Write(d)
	}
}

// FuzzRoundTrip checks the round-trip property for arbitrary run text,
// attributes and links. bits holds four bits per run: two for Attr, two
// picking a link; style picks the paragraph style, and its bit 3 splits the
// runs over two paragraphs of that style.
func FuzzRoundTrip(f *testing.F) {
	f.Add(uint8(0), uint16(0x0001), "word ", "after", "", "")
	f.Add(uint8(0), uint16(0x0231), "x", "y", " z", "")
	f.Add(uint8(4), uint16(0x0040), "see", " x ", "now", "")
	f.Add(uint8(12), uint16(0x3210), "a\n", " b ", "**c**", "[d]")
	f.Add(uint8(1), uint16(0x0303), "# t \n", "1. x", "&amp;", "\\")
	f.Add(uint8(5), uint16(0x1122), "\u00a0", "\t", "_a_", "\"q\"")
	links := []string{"", "u", "a b", "p(q)"}
	f.Fuzz(func(t *testing.T, style uint8, bits uint16, a, b, c, d string) {
		var runs []Run
		for i, s := range []string{a, b, c, d} {
			v := bits >> (4 * i)
			runs = append(runs, Run{Text: s, Attr: Attr(v & 3), Link: links[v>>2&3]})
		}
		st := Style(style & 7 % 7)
		doc := &Doc{Paras: []*Para{para(st, NormaliseRuns(runs)...)}}
		if style&8 != 0 {
			doc.Paras = []*Para{para(st, NormaliseRuns(runs[:2])...), para(st, NormaliseRuns(runs[2:])...)}
		}
		checkRoundTrip(t, "fuzz", doc)
	})
}
