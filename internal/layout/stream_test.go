package layout

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/andybalholm/cascadia"
	"github.com/invopop/merino/internal/css"
	"github.com/invopop/merino/internal/text"
	"golang.org/x/net/html"
)

// pageWords lists the text fragments visible on page n of a result, with
// their positions, from the content and pinned fragments given.
func pageWords(p *Page, content []*Fragment, pinned []*Fragment) []string {
	var out []string
	top, bottom := p.OffsetY, p.OffsetY+p.H-p.Margins[css.Top]-p.Margins[css.Bottom]
	var walk func(f *Fragment, inPinned bool)
	walk = func(f *Fragment, inPinned bool) {
		if f.Pinned && !inPinned {
			return
		}
		if f.Text != nil {
			if inPinned || (f.Y+f.H > top+0.01 && f.Y < bottom-0.01) {
				out = append(out, fmt.Sprintf("%s@%.1f,%.1f", strings.TrimSpace(string(f.Text.Runes)), f.X, f.Y-p.OffsetY))
			}
			return
		}
		for _, c := range f.Children {
			walk(c, inPinned)
		}
	}
	for _, f := range content {
		walk(f, false)
	}
	for _, f := range pinned {
		walk(f, true)
	}
	sort.Strings(out)
	return out
}

// layoutBoth lays src out with and without streaming and returns the
// streamed pages' words (as handed to the sink), the plain result and the
// number of pages the sink received.
func layoutBoth(t *testing.T, src string) (streamed map[int][]string, plain *Result, n int) {
	t.Helper()
	parse := func() (*html.Node, *css.Resolver) {
		doc, err := html.Parse(strings.NewReader(src))
		if err != nil {
			t.Fatal(err)
		}
		var sheets []*css.Stylesheet
		for _, s := range cascadia.QueryAll(doc, cascadia.MustCompile("style")) {
			if s.FirstChild != nil {
				sh, err := css.Parse([]byte(s.FirstChild.Data), nil)
				if err != nil {
					t.Fatal(err)
				}
				sheets = append(sheets, sh)
			}
		}
		return doc, css.NewResolver(doc, sheets...)
	}
	fonts := text.NewFonts(text.Options{})
	doc, res := parse()
	streamed = map[int][]string{}
	r, err := Streaming(context.Background(), doc, res, fonts, testImages, "", func(p *Page, pinned []*Fragment) {
		if !p.Streamed {
			t.Errorf("page %d handed to the sink without Streamed set", p.Index)
		}
		streamed[p.Index] = pageWords(p, p.Content, pinned)
		n++
	})
	if err != nil {
		t.Fatal(err)
	}
	for i, p := range r.Pages {
		if p.Streamed != (i < n) {
			t.Errorf("page %d: Streamed=%v, want %v", i, p.Streamed, i < n)
		}
	}
	doc, res = parse()
	plain, err = Layout(context.Background(), doc, res, fonts, testImages, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Pages) != len(plain.Pages) {
		t.Fatalf("streaming gives %d pages, plain layout %d", len(r.Pages), len(plain.Pages))
	}
	return streamed, plain, n
}

// TestStreamingMatchesLayout checks that a long table streams most of its
// pages and that every streamed page shows exactly the words the plain
// layout puts there, with running headers and page counters intact.
func TestStreamingMatchesLayout(t *testing.T) {
	var sb strings.Builder
	sb.WriteString(`<style>@page { size: 300pt 300pt; margin: 30pt; @top-left { content: "p " counter(page) " of " counter(pages) } @bottom-center { content: string(sec) } }
body { margin: 0; font-family: "Liberation Sans"; font-size: 10pt; line-height: 12pt } h2 { string-set: sec content(); margin: 0 } p { margin: 0 } td { padding: 1pt 4pt } thead { display: table-header-group }</style>`)
	sb.WriteString(`<div style="padding-top:5pt"><h2>Section one</h2><p>intro</p><table><thead><tr><th>n</th><th>item</th></tr></thead><tbody>`)
	for i := 0; i < 120; i++ {
		fmt.Fprintf(&sb, "<tr><td>%d</td><td>row %d text</td></tr>", i, i)
	}
	sb.WriteString(`</tbody></table><h2>Section two</h2>`)
	for i := 0; i < 60; i++ {
		fmt.Fprintf(&sb, "<p>para %d</p>", i)
	}
	sb.WriteString(`</div>`)
	streamed, plain, n := layoutBoth(t, sb.String())
	if len(plain.Pages) < 8 {
		t.Fatalf("%d pages, want a long document", len(plain.Pages))
	}
	if n < len(plain.Pages)-3 {
		t.Errorf("%d of %d pages streamed, want all but the last two or three", n, len(plain.Pages))
	}
	for i := 0; i < n; i++ {
		want := pageWords(plain.Pages[i], plain.Pages[i].Content, plain.PinnedOn(i))
		if got := streamed[i]; strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Errorf("page %d differs:\n streamed: %v\n plain:    %v", i+1, got, want)
		}
	}
	// Margin boxes come at the end with the final page count and strings.
	for i, p := range plain.Pages {
		if mt := strings.Join(strings.Fields(marginText(p)), " "); !strings.Contains(mt, fmt.Sprintf("p %d of %d", i+1, len(plain.Pages))) {
			t.Errorf("page %d margin text %q lacks its page counters", i+1, mt)
		}
	}
}

// TestStreamingOff checks that what can still change an earlier page keeps
// the document from streaming.
func TestStreamingOff(t *testing.T) {
	for _, tc := range []struct{ name, body string }{
		{"footnote", `<p>a<span style="float:footnote">note</span></p>`},
		{"page float", `<div style="float:top">top</div><p>a</p>`},
		{"columns", `<div style="columns:2"><p>a</p></div>`},
		{"relative", `<p style="position:relative;top:2pt">a</p>`},
		{"absolute", `<p style="position:absolute;top:2pt">a</p>`},
		{"side float", `<div style="float:left">f</div><p>a</p>`},
		{"target-counter", `<a href="#x">see page <span class="x"></span></a><p id="x">a</p><style>a::after{content:target-counter(attr(href),page)}</style>`},
	} {
		var sb strings.Builder
		sb.WriteString(`<style>@page { size: 200pt 120pt; margin: 10pt } body { margin: 0; font-family: "Liberation Sans"; font-size: 10pt; line-height: 12pt } p { margin: 0 }</style>`)
		sb.WriteString(tc.body)
		for i := 0; i < 60; i++ {
			sb.WriteString("<p>x</p>")
		}
		_, _, n := layoutBoth(t, sb.String())
		if n != 0 {
			t.Errorf("%s: %d pages streamed, want none", tc.name, n)
		}
	}
	// A side float inside a cell is contained: the document still streams.
	var sb strings.Builder
	sb.WriteString(`<style>@page { size: 200pt 120pt; margin: 10pt } body { margin: 0; font-family: "Liberation Sans"; font-size: 10pt; line-height: 12pt } p { margin: 0 }</style><table><tr><td><span style="float:right">f</span>cell</td></tr></table>`)
	for i := 0; i < 60; i++ {
		sb.WriteString("<p>x</p>")
	}
	if _, _, n := layoutBoth(t, sb.String()); n == 0 {
		t.Error("a float inside a table cell should not stop streaming")
	}
}
