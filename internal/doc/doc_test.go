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
	if got := Parse(md); !reflect.DeepEqual(got, d) {
		t.Errorf("%s: Parse(Write(d)) != d\nmarkdown:\n%s\nwant: %s\ngot:  %s", name, md, dump(d), dump(got))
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
