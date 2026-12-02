package layout

import (
	"strings"
	"testing"
)

// marginText returns the text of the first margin box fragment of a page
// whose box carries the given margin box name in its content, by
// concatenating the text fragments under it.
func marginText(p *Page) string {
	var sb strings.Builder
	var walk func(f *Fragment)
	walk = func(f *Fragment) {
		if f.Text != nil {
			sb.WriteString(string(f.Text.Runes))
			sb.WriteString(" ")
		}
		for _, c := range f.Children {
			walk(c)
		}
	}
	for _, f := range p.MarginBox {
		walk(f)
	}
	return strings.TrimSpace(sb.String())
}

const pagedCSS = `<style>
@page { size: 200pt 150pt; margin: 20pt; @top-left { content: string(chapter) } @top-right { content: counter(page) } }
@page :first { margin-top: 60pt; @top-left { content: normal } }
@page :left { @top-right { content: "L" counter(page) } }
@page body:first { @top-right { content: "B" counter(page) } }
body { margin: 0; font-family: "Liberation Sans"; font-size: 10pt; line-height: 20pt }
h1 { margin: 0; string-set: chapter content() }
</style>`

// TestPageSequence pins :first, :left/:right, named pages, blank pages
// from a break to a right page, running strings and page-number resets.
func TestPageSequence(t *testing.T) {
	r := layoutHTML(t, pagedCSS+
		`<div id="a">one<br>two<br>three<br>four</div>`+ // 80pt of lines on a 70pt-high first page: the last wraps to page 2
		`<div id="b" style="page: body; counter-reset: page 1; page-group: start"><h1>Intro</h1>line<br>line</div>`+
		`<div id="c" style="page-break-before: right"><h1>Next</h1>x</div>`)
	if len(r.Pages) < 5 {
		t.Fatalf("got %d pages, want at least 5", len(r.Pages))
	}
	if m := r.Pages[0].Margins; !near(m[0], 60) {
		t.Errorf("first page top margin %.1f, want 60 (:first)", m[0])
	}
	if m := r.Pages[1].Margins; !near(m[0], 20) {
		t.Errorf("second page top margin %.1f, want 20", m[0])
	}
	a := byID(t, r, "a")
	if lines(a)[3].Y < r.Pages[1].OffsetY {
		t.Errorf("fourth line at %.1f should have moved to page 2 (top %.1f)", lines(a)[3].Y, r.Pages[1].OffsetY)
	}
	// Page texts: page 1 (first, right): no top-left, "1"; page 2 (left): "L2".
	if got := marginText(r.Pages[0]); got != "1" {
		t.Errorf("page 1 margin text %q, want %q", got, "1")
	}
	if got := marginText(r.Pages[1]); got != "L 2" && got != "L2" {
		t.Errorf("page 2 margin text %q, want L2", got)
	}
	// The body group starts a new page: named page "body" with the page
	// counter reset to 1. It does not match :first (measured: only the
	// document's first page does), so the top-left box keeps the chapter
	// string and the top margin stays 20pt.
	b := byID(t, r, "b")
	bp := -1
	for i, p := range r.Pages {
		if near(p.OffsetY, b.Y) {
			bp = i
		}
	}
	if bp < 0 {
		t.Fatalf("body group does not start a page (y=%.1f)", b.Y)
	}
	if got := marginText(r.Pages[bp]); !strings.Contains(got, "Intro") || !strings.Contains(got, "1") || strings.Contains(got, "B") {
		t.Errorf("body first page margin text %q, want the chapter string and page 1 without the :first box", got)
	}
	if bp != 2 || !near(r.Pages[bp].Margins[0], 20) {
		t.Errorf("body group starts on page index %d with top margin %.1f, want 2 and 20", bp, r.Pages[bp].Margins[0])
	}
	// The next chapter breaks to a right page: the page after the body's
	// first page is blank if needed, and the chapter page shows "Next".
	c := byID(t, r, "c")
	cp := -1
	for i, p := range r.Pages {
		if near(p.OffsetY, c.Y) {
			cp = i
		}
	}
	if cp < 0 || cp%2 != 0 {
		t.Errorf("chapter page index %d, want a right page (even index)", cp)
	}
	if got := marginText(r.Pages[cp]); !strings.Contains(got, "Next") || !strings.Contains(got, "3") {
		t.Errorf("chapter page margin text %q, want the running string Next and page number 3", got)
	}
	if cp != 4 || !strings.Contains(marginText(r.Pages[3]), "Intro") {
		t.Errorf("blank page expected at index 3 carrying the string Intro (chapter page index %d, text %q)", cp, marginText(r.Pages[3]))
	}
}

// TestTargetCounterPage checks cross-references to page numbers and to
// element counters.
func TestTargetCounterPage(t *testing.T) {
	r := layoutHTML(t, `<style>
@page { size: 200pt 120pt; margin: 20pt }
body { margin: 0; font-family: "Liberation Sans"; font-size: 10pt; line-height: 20pt; counter-reset: ch }
h1 { margin: 0; counter-increment: ch }
a::after { content: " p" target-counter(attr(href), page) " c" target-counter(attr(href), ch) }
</style>`+
		`<p id="toc"><a href="#two">two</a></p>`+
		`<div style="page-break-before: page"><h1 id="one">One</h1></div>`+
		`<div style="page-break-before: page"><h1 id="two">Two</h1></div>`)
	toc := byID(t, r, "toc")
	var got []string
	for _, ln := range lines(toc) {
		var walk func(f *Fragment)
		walk = func(f *Fragment) {
			if f.Text != nil {
				got = append(got, string(f.Text.Runes))
			}
			for _, c := range f.Children {
				walk(c)
			}
		}
		walk(ln)
	}
	text := strings.Join(got, "")
	if !strings.Contains(text, "p3") || !strings.Contains(text, "c2") {
		t.Errorf("cross-reference text %q, want page 3 and chapter 2", text)
	}
}

// TestRelativePosition checks that position: relative moves a block with
// its content and an inline on its line, that nested offsets add up, that
// a percentage top against an auto-height containing block is ignored,
// and that the flow is unaffected.
func TestRelativePosition(t *testing.T) {
	r := layoutHTML(t, `<style>body{margin:0;width:300pt;font-family:"Liberation Sans";font-size:10pt;line-height:12pt} p{margin:0}
#a{position:relative;left:20pt;top:-5pt} #b{position:relative;right:10pt;bottom:4pt} #h{height:40pt;position:relative;top:10%} #c{position:relative;left:50%}</style>
<p id="a">a<span id="b">b</span></p><p id="n">n</p><div id="h"><p id="c">c</p></div>`)
	a := textOf(byID(t, r, "a"))
	if !near(a.X, 20) || !near(a.Y, -5) {
		t.Errorf("relative block text at (%.2f, %.2f), want (20, -5)", a.X, a.Y)
	}
	b := findFrag(r, func(f *Fragment) bool {
		return f.Text != nil && f.Box != nil && f.Box.Parent != nil && f.Box.Parent.Node != nil && attr(f.Box.Parent.Node, "id") == "b"
	})
	if b == nil {
		t.Fatal("no text for #b")
	}
	if !near(b.X, a.X+a.W-10) || !near(b.Y, -9) {
		t.Errorf("relative inline text at (%.2f, %.2f), want (%.2f, -9)", b.X, b.Y, a.X+a.W-10)
	}
	if n := textOf(byID(t, r, "n")); !near(n.X, 0) || !near(n.Y, 12) {
		t.Errorf("following block at (%.2f, %.2f), want (0, 12): relative offsets must not move the flow", n.X, n.Y)
	}
	if h := byID(t, r, "h"); !near(h.Y, 24) {
		t.Errorf("percentage top against an auto-height containing block moved the box to y=%.2f, want 24", h.Y)
	}
	if c := textOf(byID(t, r, "c")); !near(c.X, 150) || !near(c.Y, 24) {
		t.Errorf("nested relative at (%.2f, %.2f), want (150, 24)", c.X, c.Y)
	}
}

// TestMarginBoxCounters pins the measured rule for an element counter in
// a page margin box: the value from the first reset or increment on the
// page, else the one carried from the pages before.
func TestMarginBoxCounters(t *testing.T) {
	r := layoutHTML(t, `<style>@page { size: 300pt 200pt; margin: 30pt; @top-left { content: "ch" counter(chapter) } }
body { margin: 0; font-family: "Liberation Sans"; font-size: 10pt; line-height: 12pt } h1 { counter-increment: chapter; margin: 0; font-size: 10pt } .b { page-break-before: always }</style>
<h1>A</h1><h1>B</h1><p class="b">two</p><p class="b">three</p><h1>C</h1><p class="b">four</p><p>x</p><h1>D</h1>`)
	want := []string{"ch1", "ch2", "ch3", "ch4"}
	if len(r.Pages) != len(want) {
		t.Fatalf("%d pages, want %d", len(r.Pages), len(want))
	}
	for i, w := range want {
		if got := strings.ReplaceAll(marginText(r.Pages[i]), " ", ""); got != w {
			t.Errorf("page %d margin text %q, want %q", i+1, got, w)
		}
	}
}

// TestPagePaddingAndBorder checks that a page box's padding and border
// shrink the page area (measured: `margin: 54pt; border: 4pt solid;
// padding: 10pt` on a 400×300pt page starts content at 68pt and fits
// twelve 13pt lines).
func TestPagePaddingAndBorder(t *testing.T) {
	lines := ""
	for i := 0; i < 40; i++ {
		lines += "<p>line</p>"
	}
	r := layoutHTML(t, `<style>@page { size: 400pt 300pt; margin: 54pt; border: 4pt solid red; padding: 10pt } body { margin: 0; font-family: "Liberation Sans"; font-size: 11pt; line-height: 13pt } p { margin: 0 }</style>`+lines)
	if m := r.Pages[0].Margins; !near(m[0], 68) || !near(m[1], 68) || !near(m[2], 68) || !near(m[3], 68) {
		t.Errorf("page insets %v, want 68 on every side", m)
	}
	if len(r.Pages) != 4 {
		t.Errorf("%d pages, want 4 (twelve lines per page)", len(r.Pages))
	}
	if ps := r.Pages[0].PageStyle; !near(ps.BorderWidth[0], 4) || !near(ps.AreaWidth(), 264) {
		t.Errorf("border %.2f area width %.2f, want 4 and 264", ps.BorderWidth[0], ps.AreaWidth())
	}
}

// TestMarginBoxWidths pins the measured distribution of a top edge among
// its boxes: a centre box takes its own width in the middle with the
// side boxes sharing the rest, and two side boxes share the edge in
// proportion to their content.
func TestMarginBoxWidths(t *testing.T) {
	r := layoutHTML(t, `<style>@page { size: 400pt 300pt; margin: 54pt; @top-left { content: "Left header text here that is long" } @top-center { content: "Mid" } @top-right { content: "Right" } }
body { margin: 0; font-family: "Liberation Sans"; font-size: 11pt }</style><p>body</p>`)
	words := map[string]*Fragment{}
	var walk func(f *Fragment)
	walk = func(f *Fragment) {
		if f.Text != nil {
			words[strings.TrimSpace(string(f.Text.Runes))] = f
		}
		for _, c := range f.Children {
			walk(c)
		}
	}
	for _, mb := range r.Pages[0].MarginBox {
		walk(mb)
	}
	mid, right, long, left := words["Mid"], words["Right"], words["long"], words["Left"]
	if mid == nil || right == nil || long == nil || left == nil {
		t.Fatalf("margin box words missing: %v", words)
	}
	if c := mid.X + mid.W/2; !near(c, 200) {
		t.Errorf("centre box text centred at %.1f, want 200", c)
	}
	if e := right.X + right.W; !near(e, 346) {
		t.Errorf("right box text ends at %.1f, want 346", e)
	}
	if long.Y <= left.Y+1 {
		t.Errorf("the left box should wrap its last word onto a second line (y %.1f vs %.1f)", long.Y, left.Y)
	}
}

// TestMarginBoxShares pins how an edge shares its length among its
// margin boxes, as measured on the reference: in proportion to
// max-content sizes, a centre box against twice the larger of its
// neighbours; a side box's width fixing its share along the top; the
// left and right edges sharing by content height, heights and padding
// aside. Each box is found by its background's red component and given
// as start and length along its edge.
func TestMarginBoxShares(t *testing.T) {
	const page = `@page { size: 400pt 400pt; margin: 50pt 60pt 40pt 70pt; font: 10pt/10pt "Liberation Mono"; `
	for _, tc := range []struct {
		name, rules string
		want        map[float64][2]float64
	}{
		{"top with centre", `@top-left { content: "aaa"; background: rgb(10,0,0) }
			@top-center { content: "b"; background: rgb(20,0,0) }
			@top-right { content: "cc"; background: rgb(30,0,0) }`,
			map[float64][2]float64{10: {70, 115.714}, 20: {185.714, 38.571}, 30: {224.286, 115.714}}},
		{"top with a fixed side", `@top-left { content: "aaa"; width: 100pt; background: rgb(10,0,0) }
			@top-center { content: "b"; background: rgb(20,0,0) }
			@top-right { content: "cc"; background: rgb(30,0,0) }`,
			map[float64][2]float64{10: {70, 100}, 20: {170, 70}, 30: {240, 100}}},
		{"top with padding", `@top-left { content: "a"; padding-left: 40pt; background: rgb(10,0,0) }
			@top-right { content: "a"; background: rgb(30,0,0) }`,
			map[float64][2]float64{10: {70, 238.846}, 30: {308.846, 31.154}}},
		{"right with middle", `@right-top { content: "1\A 2\A 3"; white-space: pre; background: rgb(10,0,0) }
			@right-middle { content: "1"; background: rgb(20,0,0) }
			@right-bottom { content: "1\A 2"; white-space: pre; background: rgb(30,0,0) }`,
			map[float64][2]float64{10: {50, 132.857}, 20: {182.857, 44.286}, 30: {227.143, 132.857}}},
		{"left ignores height and padding", `@left-top { content: "1"; height: 60pt; padding-top: 40pt; background: rgb(10,0,0) }
			@left-bottom { content: "1"; background: rgb(30,0,0) }`,
			map[float64][2]float64{10: {50, 155}, 30: {205, 155}}},
	} {
		r := layoutHTML(t, `<style>`+page+tc.rules+` } body { margin: 0 }</style><p>x</p>`)
		got := map[float64][2]float64{}
		for _, mb := range r.Pages[0].MarginBox {
			red := float64(int(mb.Box.Style.Background.R*255 + 0.5))
			if mb.X < 70 || mb.X >= 340 {
				got[red] = [2]float64{mb.Y, mb.H}
			} else {
				got[red] = [2]float64{mb.X, mb.W}
			}
		}
		for red, want := range tc.want {
			if g, ok := got[red]; !ok || !near(g[0], want[0]) || !near(g[1], want[1]) {
				t.Errorf("%s: box %v at %v, want %v", tc.name, red, g, want)
			}
		}
	}
}

// TestMarginBoxOrder checks that the margin boxes come out in their
// painting order, clockwise from the top left corner, whatever order the
// style sheet gives them in, so overlapping boxes paint the same way on
// every render.
func TestMarginBoxOrder(t *testing.T) {
	names := []string{"top-left-corner", "top-left", "top-center", "top-right", "top-right-corner",
		"right-top", "right-middle", "right-bottom",
		"bottom-right-corner", "bottom-right", "bottom-center", "bottom-left", "bottom-left-corner",
		"left-bottom", "left-middle", "left-top"}
	var rules []string
	for i := len(names) - 1; i >= 0; i-- {
		rules = append(rules, "@"+names[i]+` { content: "`+string(rune('A'+i))+`" }`)
	}
	src := `<style>@page { size: 400pt 300pt; margin: 54pt; ` + strings.Join(rules, " ") + ` } body { margin: 0 }</style><p>body</p>`
	for run := 0; run < 5; run++ {
		r := layoutHTML(t, src)
		got := ""
		for _, mb := range r.Pages[0].MarginBox {
			if tf := textOf(mb); tf != nil {
				got += strings.TrimSpace(string(tf.Text.Runes))
			}
		}
		if want := "ABCDEFGHIJKLMNOP"; got != want {
			t.Fatalf("margin boxes in order %s, want %s", got, want)
		}
	}
}

// TestAbsoluteBoxPageArea checks that an absolutely positioned box
// whose containing block is the initial one is placed against the page
// area of the page it lands on: a cover page with margin 0 and a later
// page with margins give different areas (measured on the CSS book's cover).
func TestAbsoluteBoxPageArea(t *testing.T) {
	r := layoutHTML(t, `<style>@page { size: 300pt 300pt; margin: 54pt } @page cover { margin: 0 } body { margin: 0; font-family: "Liberation Sans"; font-size: 10pt; line-height: 12pt }
.c { page: cover } .d { page-break-before: always } .abs { position: absolute; left: 0; bottom: 0; margin: 0; height: 20pt; width: 50pt }</style>
<section class="c"><p>cover</p><div id="a" class="abs">a</div></section><section class="d"><p>two</p><div id="b" class="abs">b</div></section>`)
	if len(r.Pages) != 2 {
		t.Fatalf("%d pages, want 2", len(r.Pages))
	}
	a, b := byID(t, r, "a"), byID(t, r, "b")
	if !near(a.Y, 300-20) || !near(a.X, 0) {
		t.Errorf("cover box at (%.1f, %.1f), want (0, 280): the cover page's area is the whole page", a.X, a.Y)
	}
	if want := r.Pages[1].OffsetY + 192 - 20; !near(b.Y, want) {
		t.Errorf("second page's box at y=%.1f, want %.1f (its page area is 192pt tall)", b.Y, want)
	}
}

// TestPositionedBoxPage checks that boxes positioned against the
// initial containing block, fixed ones included, go once on the page
// their static position falls on, pinned there, not on their parent's
// first page and not on every page (measured).
func TestPositionedBoxPage(t *testing.T) {
	r := layoutHTML(t, `<style>@page { size: 225pt 150pt; margin: 15pt } body { margin: 0 }</style>
<div id="r" style="position: fixed; top: 0; width: 15pt; height: 15pt"></div>
<div style="height: 300pt"></div>
<div id="a" style="position: absolute; bottom: 0; width: 15pt; height: 15pt"></div>
<div id="f" style="position: fixed; bottom: 0; width: 15pt; height: 15pt"></div>`)
	if len(r.Pages) != 3 {
		t.Fatalf("%d pages, want 3", len(r.Pages))
	}
	for id, page := range map[string]int{"r": 0, "a": 2, "f": 2} {
		f := byID(t, r, id)
		if !f.Pinned || f.Page != page {
			t.Errorf("#%s pinned %v to page %d, want pinned to page %d", id, f.Pinned, f.Page+1, page+1)
		}
	}
	for _, p := range r.Pages {
		if len(p.MarginBox) > 0 {
			t.Errorf("page %d repeats %d fixed boxes, want none", p.Index+1, len(p.MarginBox))
		}
	}
}

// TestPageContextCounters checks the page counter's increment from @page
// and the counters the page context keeps apart from the document's: a
// counter incremented in @page counts pages from 0 whatever the document
// sets, and a margin box's own counter-reset nests inside it.
func TestPageContextCounters(t *testing.T) {
	r := layoutHTML(t, `<style>html { counter-reset: foo 10 }
@page { size: 300pt 200pt; margin: 30pt; counter-increment: page 2 foo;
  @top-left { content: counter(page) "/" counter(foo) }
  @top-right { counter-reset: foo 2; counter-increment: foo; content: counters(foo, ".") } }
body { margin: 0; font-family: "Liberation Sans"; font-size: 10pt } .b { break-before: page }</style>
<p>one</p><p class="b">two</p><p class="b">three</p>`)
	if len(r.Pages) != 3 {
		t.Fatalf("%d pages, want 3", len(r.Pages))
	}
	for i, want := range []string{"2 / 1 1.3", "4 / 2 2.3", "6 / 3 3.3"} {
		if got := marginText(r.Pages[i]); got != want {
			t.Errorf("page %d margin text %q, want %q", i+1, got, want)
		}
	}
}

// TestNamedPageStart checks that a box starts on the named page of its
// first child block (the start page value): no break where an outer
// name gives way to the same name inside, and the document's first page
// is the one its content starts on, sizing the flow.
func TestNamedPageStart(t *testing.T) {
	r := layoutHTML(t, `<style>@page a { size: 200pt 300pt; margin: 10pt } @page b { size: 400pt 300pt; margin: 10pt }
body { margin: 0; font-family: "Liberation Sans"; font-size: 10pt }</style>
<div style="page: a">a</div><div style="page: b"><div style="page: a">b</div><div>c</div></div>`)
	if len(r.Pages) != 2 {
		t.Fatalf("%d pages, want 2 (a and b together, then c)", len(r.Pages))
	}
	if w := r.Pages[0].W; w != 200 {
		t.Errorf("first page %gpt wide, want 200 (named page a)", w)
	}
	if w := r.Root.W; w != 180 {
		t.Errorf("flow %gpt wide, want 180 (page a's area)", w)
	}
}

// TestBoxAfterForcedBreakMakesPage checks which content after a forced
// break earns a page of its own (measured): any block, even empty or
// zero-height, does; nothing, whitespace or an empty inline does not. A
// float before a change of named page holds its page too.
func TestBoxAfterForcedBreakMakesPage(t *testing.T) {
	for _, tc := range []struct {
		body  string
		pages int
	}{
		{`<div style="break-after: page">A</div><div></div>`, 2},
		{`<div style="break-after: page">A</div><div style="height: 0"></div>`, 2},
		{`<div>A</div><div style="break-before: page"></div>`, 2},
		{`<div style="break-after: page">A</div>`, 1},
		{`<div style="break-after: page">A</div> `, 1},
		{`<div style="break-after: page">A</div><span></span>`, 1},
		{`<div style="page: a; float: left">a</div> <div style="page: b">b</div>`, 2},
	} {
		r := layoutHTML(t, `<style>@page { size: 150pt 150pt; margin: 10pt } body { margin: 0; font-family: "Liberation Sans"; font-size: 10pt }</style>`+tc.body)
		if len(r.Pages) != tc.pages {
			t.Errorf("%s: %d pages, want %d", tc.body, len(r.Pages), tc.pages)
		}
	}
}
