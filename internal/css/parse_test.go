package css

import (
	"strings"
	"testing"

	"golang.org/x/net/html"
)

// TestPageSelectorList checks that an @page rule with several selectors
// yields one page rule per selector sharing the declarations, and that
// recto and verso read as right and left.
func TestPageSelectorList(t *testing.T) {
	sh, err := Parse([]byte(`@page chapter1, chapter2:left, :recto { margin: 10pt; @top-left { content: "x" } }`), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := [][2]string{{"chapter1", ""}, {"chapter2", "left"}, {"", "right"}}
	if len(sh.Pages) != len(want) {
		t.Fatalf("%d page rules, want %d", len(sh.Pages), len(want))
	}
	for i, w := range want {
		pg := sh.Pages[i]
		if pg.Name != w[0] || pg.Pseudo != w[1] || len(pg.Decls) != 1 || len(pg.MarginBoxes["top-left"]) != 1 {
			t.Errorf("rule %d: %q:%q with %d decls and %d top-left decls, want %q:%q, 1 and 1", i, pg.Name, pg.Pseudo, len(pg.Decls), len(pg.MarginBoxes["top-left"]), w[0], w[1])
		}
	}
}

// FuzzParse feeds the stylesheet parser arbitrary text and cascades the
// result over a small document, so the parser, the selectors, the
// property handlers and the computed values all see it; a panic
// anywhere fails the target.
func FuzzParse(f *testing.F) {
	for _, s := range []string{
		`p { color: red; margin: 1em 2% auto; font: italic bold 12px/1.5 "A", serif }`,
		`@media print and (min-width: 10cm) { .a > b ~ i + u, [x~="y" i], :not(:first-child)::before { content: "q" counter(c) attr(x); counter-increment: c 2 } }`,
		`@page :first { size: A4 landscape; margin: 1in; @top-left { content: string(h) } } h1 { string-set: h content(); bookmark-level: 2 }`,
		`@font-face { font-family: F; src: url(a.woff2) format("woff2"), local(x); unicode-range: U+00-FF, U+2??; font-weight: 100 900 }`,
		`.g { display: grid; grid-template-columns: repeat(auto-fill, minmax(10em, 1fr)); grid-template-areas: "a b" "c ." } .f { flex: 1 0 calc(100% - 2em) }`,
		`a { background: linear-gradient(45deg, red 0%, rgb(0 0 255 / 50%) 100%), url("x.png") no-repeat center / cover; box-shadow: 0 0 3px #000 inset, 1px 1px red }`,
		`.n { & .m { color: red } &:hover { x: y } @media (x) { z: w } } :root { --v: 1px; --w: calc(var(--v) * 2) } p { width: var(--w, 3px) }`,
		`-prince-pdf-page-labels: 1; p { break-after: page; orphans: 3; float: top; column-span: all; -webkit-text-stroke: 1px }`,
		`@import url(x.css) print; @charset "utf-8"; @supports (display: grid) { p { x: y } } @namespace svg url(http://www.w3.org/2000/svg);`,
		`p { margin: calc(1px + 2em - 3%); width: min(10px, 2em); height: max(1%, 2%); font-size: clamp(1rem, 2vw, 3rem) }`,
		`p { color: #zz; margin: ; } } { q { r: s`,
	} {
		f.Add(s)
	}
	doc, err := html.Parse(strings.NewReader(`<div class="a" id="x"><p class="m n" style="color: red"><span lang="de">x</span><b>y</b></p><table><tr><td>z</td></tr></table><ul><li>w</li></ul></div>`))
	if err != nil {
		f.Fatal(err)
	}
	f.Fuzz(func(t *testing.T, src string) {
		_ = ParseInline(src)
		sh, err := Parse([]byte(src), nil)
		if err != nil {
			return
		}
		if sh == nil {
			t.Fatal("no stylesheet and no error")
		}
		res := NewResolver(doc, sh)
		var walk func(n *html.Node)
		walk = func(n *html.Node) {
			if n.Type == html.ElementNode {
				res.Style(n)
			}
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				walk(c)
			}
		}
		walk(doc)
	})
}
