package layout

import (
	"fmt"
	"strings"
	"testing"

	"github.com/invopop/amate/internal/css"
)

// TestFirstPageTopMarginTruncated pins the measured rule that the collapsed
// margin at the top of the first page is dropped, like one at a page
// break, while later margins are kept.
func TestFirstPageTopMarginTruncated(t *testing.T) {
	r := layoutHTML(t, `<style>body { margin: 0; font-family: "Liberation Sans"; font-size: 10pt; line-height: 12pt }</style>`+
		`<div id="a" style="margin-top:20pt">x</div><div id="b" style="margin-top:20pt">y</div>`)
	a, b := byID(t, r, "a"), byID(t, r, "b")
	if !near(a.Y, 0) {
		t.Errorf("first box at y=%.2f, want 0 (top margin truncated)", a.Y)
	}
	if !near(b.Y, a.Y+a.H+20) {
		t.Errorf("second box at y=%.2f, want %.2f (margin kept)", b.Y, a.Y+a.H+20)
	}

	// A border stops the collapse, so a margin inside it is not at the
	// page top and stays.
	r = layoutHTML(t, `<style>body { margin: 0; font-family: "Liberation Sans"; font-size: 10pt; line-height: 12pt }</style>`+
		`<div style="border-top:1pt solid #000"><div id="c" style="margin-top:20pt">x</div></div>`)
	if c := byID(t, r, "c"); !near(c.Y, 21) {
		t.Errorf("box under a border at y=%.2f, want 21", c.Y)
	}
}

// TestWidthKeywords checks the content-based width keywords and that auto
// margins then position the box like a specified width would.
func TestWidthKeywords(t *testing.T) {
	r := layoutHTML(t, `<style>body{margin:0;font-family:"Liberation Sans";font-size:10pt;line-height:12pt;width:300pt}</style>`+
		`<div id="a" style="width:max-content;margin-left:auto">Total</div>`+
		`<div id="b" style="width:fit-content">Total</div>`+
		`<div id="c" style="height:fit-content">Total</div>`)
	a, b, c := byID(t, r, "a"), byID(t, r, "b"), byID(t, r, "c")
	w := textOf(a).Text.Width
	if !near(a.W, w) || !near(a.X+a.W, 300) {
		t.Errorf("max-content: x=%.2f w=%.2f, want w=%.2f against the right edge", a.X, a.W, w)
	}
	if !near(b.W, w) {
		t.Errorf("fit-content: w=%.2f, want %.2f", b.W, w)
	}
	if !near(c.H, 12) {
		t.Errorf("height: fit-content gives %.2f, want the content height 12", c.H)
	}
}

// TestAbsoluteAndPageFloat checks absolute positioning against the first
// page area and a bottom page float keeping the page's bottom free.
func TestAbsoluteAndPageFloat(t *testing.T) {
	r := layoutHTML(t, `<style>
@page { size: 300pt 200pt; margin: 20pt }
body { margin: 0; font-family: "Liberation Sans"; font-size: 10pt; line-height: 20pt }
</style><div id="f" style="position: absolute; bottom: 0; left: 0; right: 0">foot</div>`+
		`<div id="r" style="position: relative; margin-top: 40pt"><div id="in" style="position: absolute; right: 10pt; top: 5pt; width: 50pt">in</div>text</div>`+
		`<div id="pf" style="float: bottom">bottom float</div><div id="t">a<br>b<br>c<br>d<br>e<br>f<br>g</div>`)
	f := byID(t, r, "f")
	if !near(f.Y+f.H, 160) || !near(f.W, 260) {
		t.Errorf("absolute footer bottom %.0f w %.0f, want 160 (page area bottom) and 260", f.Y+f.H, f.W)
	}
	in := byID(t, r, "in")
	rel := byID(t, r, "r")
	if !near(in.X+in.W, rel.X+rel.W-10) || !near(in.Y, rel.Y+5) {
		t.Errorf("inner absolute at x=%.0f y=%.0f, want right edge %.0f and top %.0f", in.X, in.Y, rel.X+rel.W-10, rel.Y+5)
	}
	pf := byID(t, r, "pf")
	if !near(pf.Y+pf.H, 160) {
		t.Errorf("bottom float bottom %.0f, want 160", pf.Y+pf.H)
	}
	tl := lines(byID(t, r, "t"))
	for _, l := range tl {
		if l.Y < 160 && l.Y+l.H > pf.Y+0.01 {
			t.Errorf("line at y=%.0f overlaps the bottom float at %.0f", l.Y, pf.Y)
		}
	}
}

// TestRunningElementFloatsOverflow pins the measured rule that floats do
// not extend a running element's auto height: the footer keeps the height
// of its lines and padding, and the float hangs out of it.
func TestRunningElementFloatsOverflow(t *testing.T) {
	css := `<style>
@page { size: A4; margin: 20mm; @bottom-center { content: element(f) } }
body { margin: 0; font-family: "Liberation Sans"; font-size: 10pt; line-height: 12pt }
footer { position: running(f); padding: 10pt 0; text-align: right }
.fl { float: left; width: 10pt; height: 30pt; margin-top: -5pt }
</style><p>body</p>`
	r := layoutHTML(t, css+`<footer id="f"><span>Powered</span><div class="fl" id="fl"></div></footer>`)
	f, fl := byID(t, r, "f"), byID(t, r, "fl")
	if !near(f.H, 12+20) {
		t.Errorf("footer height %.2f, want 32 (one line plus padding, float not counted)", f.H)
	}
	if !near(fl.Y-f.Y, 10+12-5) {
		t.Errorf("float at %.2f below the footer top, want 17 (line bottom minus 5pt)", fl.Y-f.Y)
	}
}

// TestInlineImagePercentHeight checks that an inline image resolves a
// percentage height against its block container's definite height (the
// catalogue sample's banners: `div { height: 2.7in } img { height: 100% }`)
// and keeps its natural size under an auto-height container.
func TestInlineImagePercentHeight(t *testing.T) {
	src := pngDataURL(100, 50)
	r := layoutHTML(t, `<style>body{margin:0;width:400pt} .b{height:100pt;overflow:hidden} .b img{height:100%}</style>`+
		`<div class="b"><img id="i" src="`+src+`"></div><div><img id="j" src="`+src+`" style="height:50%"></div>`)
	if f := byID(t, r, "i"); !near(f.W, 200) || !near(f.H, 100) {
		t.Errorf("image at height: 100%% of a 100pt box is %.2fx%.2f, want 200x100", f.W, f.H)
	}
	if f := byID(t, r, "j"); !near(f.W, 75) || !near(f.H, 37.5) {
		t.Errorf("image at height: 50%% of an auto-height box is %.2fx%.2f, want 75x37.5 (natural)", f.W, f.H)
	}
}

// TestPageTopMarginCollapse pins the measured rule that a margin at the
// top of a page collapses with the page's top margin: the box sits at the
// larger of the two from the page edge, on the first page and after a
// forced break alike, and a page with a top margin box keeps the margin
// whole.
func TestPageTopMarginCollapse(t *testing.T) {
	for _, tc := range []struct {
		page string
		want float64 // y of the first box in the page area
	}{
		{"margin: 0", 50},
		{"margin: 20pt", 30},
		{"margin: 54pt", 0},
		{"margin: 54pt; @top-center { content: 'h' }", 50},
	} {
		r := layoutHTML(t, `<style>@page { size: 500pt 700pt; `+tc.page+` } body { margin: 0; font-family: "Liberation Sans"; font-size: 10pt; line-height: 12pt }</style>`+
			`<div id="a" style="margin-top:50pt">x</div><div id="b" style="page-break-before:always;margin-top:50pt">y</div>`)
		a, b := byID(t, r, "a"), byID(t, r, "b")
		if !near(a.Y, tc.want) {
			t.Errorf("@page { %s }: first box at y=%.2f, want %.2f", tc.page, a.Y, tc.want)
		}
		if page2 := r.Pages[1].OffsetY; !near(b.Y-page2, tc.want) {
			t.Errorf("@page { %s }: box after a forced break at y=%.2f on its page, want %.2f", tc.page, b.Y-page2, tc.want)
		}
	}
}

// TestForcedBreakAfterBox pins the measured rule for a forced break on a
// page that holds no content: an empty block or an absolutely positioned
// sibling placed before it counts as content and the break is honoured,
// while only ancestors' top edges let it take effect in place.
func TestForcedBreakAfterBox(t *testing.T) {
	for _, tc := range []struct {
		body  string
		pages int
	}{
		{`<div></div><div style="page-break-before:always">X</div>`, 2},
		{`<div style="height:0"></div><div style="page-break-before:always">X</div>`, 2},
		{`<div><p style="position:absolute;left:0;top:0">A</p></div><div style="page-break-before:always">X</div>`, 2},
		{`<p style="position:absolute;left:0;top:0">A</p><div style="page-break-before:always">X</div>`, 2},
		{`<div><div style="page-break-before:always">X</div></div>`, 1},
		{`<div style="page-break-before:always">X</div>`, 1},
	} {
		r := layoutHTML(t, `<style>body{margin:0;font-family:"Liberation Sans";font-size:10pt}</style>`+tc.body)
		if len(r.Pages) != tc.pages {
			t.Errorf("%s: %d pages, want %d", tc.body, len(r.Pages), tc.pages)
		}
	}
}

// TestForcedBreakRepeatsTopEdges pins the measured rule that the open
// ancestors' top padding and border are repeated at the top of the page
// after a forced break (not after a natural one), and that a margin
// below a repeated edge stays whole.
func TestForcedBreakRepeatsTopEdges(t *testing.T) {
	css := `<style>@page { size: 400pt 300pt; margin: 54pt } body { margin: 0; padding-top: %s; font-family: "Liberation Sans"; font-size: 11pt; line-height: 13pt } p, h1 { margin: 0; font-size: 11pt }</style>`
	lines := ""
	for i := 0; i < 20; i++ {
		lines += "<p>line</p>"
	}
	for _, tc := range []struct {
		pad, body string
		want      float64 // y of the first content on page 2, from the page top
		pages     int
	}{
		{"50pt", lines, 0, 2}, // natural break: nothing repeated
		{"50pt", `<p>one</p><h1 id="x" style="page-break-before:always">X</h1>`, 50, 2},                                                          // body padding repeated
		{"0", `<p>one</p><div style="padding-top:30pt;margin-top:40pt"><p>two</p><p id="x" style="page-break-before:always">X</p></div>`, 30, 2}, // div padding, not its margin
		{"0", `<div style="padding-top:30pt"><p>one</p><p id="x" style="page-break-before:always;margin-top:40pt">X</p></div>`, 70, 2},           // margin kept under the edge
		{"50pt", `<p>one</p><div style="padding-top:30pt"><h1 id="x" style="page-break-before:always">X</h1></div>`, 80, 2},                      // both edges; the div moves with its child
	} {
		r := layoutHTML(t, fmt.Sprintf(css, tc.pad)+tc.body)
		if len(r.Pages) != tc.pages {
			t.Errorf("%s: %d pages, want %d", tc.body[:40], len(r.Pages), tc.pages)
			continue
		}
		var f *Fragment
		if strings.Contains(tc.body, `id="x"`) {
			f = textOf(byID(t, r, "x"))
		} else {
			f = findFrag(r, func(fr *Fragment) bool { return fr.Text != nil && fr.Y >= r.Pages[1].OffsetY })
		}
		if f == nil {
			t.Fatalf("%s: no content on page 2", tc.body[:40])
		}
		if got := f.Y - r.Pages[1].OffsetY; !near(got, tc.want) {
			t.Errorf("%s: first content on page 2 at %.2f from its top, want %.2f", tc.body[:40], got, tc.want)
		}
	}
}

// TestSplitBoxEdgesRepeat pins the measured rule that a box split by a
// forced break repeats its top edge on every later page, while natural
// breaks before the forced one repeat nothing, and that a box starting
// on the page of the break does not count as split.
func TestSplitBoxEdgesRepeat(t *testing.T) {
	lines := ""
	for i := 0; i < 20; i++ {
		lines += "<p>line</p>"
	}
	css := `<style>@page { size: 400pt 300pt; margin: 54pt } body { margin: 0; padding-top: 50pt; font-family: "Liberation Sans"; font-size: 11pt; line-height: 13pt } p, h1 { margin: 0; font-size: 11pt }</style>`
	r := layoutHTML(t, css+lines+`<h1 id="h" style="page-break-before:always">H</h1>`+lines)
	firstOn := func(page int) float64 {
		f := findFrag(r, func(fr *Fragment) bool {
			return fr.Text != nil && fr.Y >= r.Pages[page].OffsetY && (page+1 >= len(r.Pages) || fr.Y < r.Pages[page+1].OffsetY)
		})
		if f == nil {
			t.Fatalf("no text on page %d", page+1)
		}
		return f.Y - r.Pages[page].OffsetY
	}
	if len(r.Pages) < 4 {
		t.Fatalf("%d pages, want at least 4", len(r.Pages))
	}
	if got := firstOn(1); !near(got, 0) {
		t.Errorf("natural break before the forced one: page 2 starts at %.2f, want 0", got)
	}
	hp := r.PageIndexOf(textOf(byID(t, r, "h")).Y)
	if got := firstOn(hp); !near(got, 50) {
		t.Errorf("forced break: page %d starts at %.2f, want 50", hp+1, got)
	}
	if got := firstOn(hp + 1); !near(got, 50) {
		t.Errorf("natural break after the forced one: page %d starts at %.2f, want 50 (the split body repeats its padding)", hp+2, got)
	}
	// A padded div starting on the page of the break repeats nothing later.
	r = layoutHTML(t, css+`<p>intro</p><div style="padding-top:30pt"><h1 style="page-break-before:always">H</h1>`+lines+`</div>`)
	if got := firstOn(1); !near(got, 80) {
		t.Errorf("break on the first child of a padded div: page 2 starts at %.2f, want 80", got)
	}
	if got := firstOn(2); !near(got, 50) {
		t.Errorf("next page after that: starts at %.2f, want 50 (only the body's edge repeats)", got)
	}
}

// TestTallImageClipped pins the measured rule for an image taller than
// its page: it moves to a page of its own, shows what fits there, and the
// flow resumes at the top of the next page without the rest of it.
func TestTallImageClipped(t *testing.T) {
	src := pngDataURL(100, 50)
	r := layoutHTML(t, `<style>@page { size: 300pt 300pt; margin: 20pt } body { margin: 0; font-family: "Liberation Sans"; font-size: 11pt; line-height: 13pt } p { margin: 0 }</style>`+
		`<p>before</p><img id="i" src="`+src+`" style="display:block;width:200pt;height:400pt"><p id="a">after</p>`)
	if len(r.Pages) != 3 {
		t.Fatalf("%d pages, want 3", len(r.Pages))
	}
	i := byID(t, r, "i")
	if !near(i.Y, r.Pages[1].OffsetY) || !near(i.H, 260) || !near(i.FullH, 400) || !i.Pinned || i.Page != 1 {
		t.Errorf("image at y=%.1f h=%.1f full=%.1f pinned=%v page=%d, want page 2 top (%.1f), 260, 400, pinned to page index 1", i.Y, i.H, i.FullH, i.Pinned, i.Page, r.Pages[1].OffsetY)
	}
	if a := textOf(byID(t, r, "a")); !near(a.Y, r.Pages[2].OffsetY) {
		t.Errorf("text after the image at y=%.1f, want page 3 top (%.1f)", a.Y, r.Pages[2].OffsetY)
	}
}

// TestEmptyListTopMargin pins the measured quirk that a list whose items
// are all empty loses its top margin, while one with an item that has
// text keeps it.
func TestEmptyListTopMargin(t *testing.T) {
	css := `<style>body{margin:0;font-family:"Liberation Sans";font-size:12pt;line-height:14pt} p{margin:0} ul{margin:12pt 0}</style>`
	r := layoutHTML(t, css+`<p>a</p><ul><li></li><li> </li></ul><p id="b">b</p>`)
	if b := textOf(byID(t, r, "b")); !near(b.Y, 14+28+12) {
		t.Errorf("after an all-empty list b is at y=%.1f, want 54 (no top margin, two item lines, bottom margin)", b.Y)
	}
	r = layoutHTML(t, css+`<p>a</p><ul><li></li><li>x</li></ul><p id="b">b</p>`)
	if b := textOf(byID(t, r, "b")); !near(b.Y, 14+12+28+12) {
		t.Errorf("after a list with text b is at y=%.1f, want 66 (both margins kept)", b.Y)
	}
}

// TestContainSize checks that a size-contained box is as tall as an
// empty one and moves to the next page whole, taking its parent along
// when nothing else of the parent is on the page.
func TestContainSize(t *testing.T) {
	r := layoutHTML(t, pageCSS+`<div id="e" style="contain:size">text</div>`+
		`<div style="height:60pt"></div><div id="p" style="background:red"><div id="c" style="contain:size;height:50pt"></div></div>`)
	if f := byID(t, r, "e"); f.H != 0 {
		t.Errorf("contained box with text is %.2f tall, want 0", f.H)
	}
	if c := byID(t, r, "c"); !near(c.Y, 100) {
		t.Errorf("monolithic box at %.2f, want 100 (next page)", c.Y)
	}
	if p := byID(t, r, "p"); !near(p.Y, 100) {
		t.Errorf("its parent at %.2f, want 100 (with it)", p.Y)
	}
}

// TestSpansColumns checks which children of a multi-column box span its
// columns: one with column-span: all, or a block holding nothing but
// such boxes; a block holding only white space (and absolutely
// positioned boxes, which are not its children) stays in the columns.
func TestSpansColumns(t *testing.T) {
	ws := &Box{Kind: TextBox, Text: []rune("\n  "), Style: &css.Style{}}
	span := &Box{Kind: BlockBox, Style: &css.Style{ColumnSpan: true}}
	plain := &Box{Kind: BlockBox, Style: &css.Style{}}
	for name, tc := range map[string]struct {
		b    *Box
		want bool
	}{
		"spanner":           {span, true},
		"block of spanners": {&Box{Kind: BlockBox, Style: &css.Style{}, Children: []*Box{ws, span, ws}}, true},
		"block of white":    {&Box{Kind: BlockBox, Style: &css.Style{}, Children: []*Box{ws}}, false},
		"mixed block":       {&Box{Kind: BlockBox, Style: &css.Style{}, Children: []*Box{span, plain}}, false},
		"empty block":       {&Box{Kind: BlockBox, Style: &css.Style{}}, false},
	} {
		if got := spansColumns(tc.b); got != tc.want {
			t.Errorf("%s: spansColumns = %v, want %v", name, got, tc.want)
		}
	}
}

// TestMulticolIntrinsic checks the width a shrink-to-fit multi-column
// box takes: its columns side by side with the gaps, each as wide as
// its content, while a spanning box counts once, at the full width.
func TestMulticolIntrinsic(t *testing.T) {
	for _, tc := range []struct {
		content string
		want    float64
	}{
		{`<div style="width:30pt;height:10pt"></div>`, 3*30 + 2*6},
		{`<div style="width:30pt;height:10pt"></div><div style="column-span:all;width:200pt"></div>`, 200},
		{`<div><div style="column-span:all;width:50pt"></div></div><div style="width:30pt"></div>`, 3*30 + 2*6},
	} {
		r := layoutHTML(t, `<style>body{margin:0}</style><div id="m" style="width:fit-content;columns:3;column-gap:6pt">`+tc.content+`</div>`)
		if f := byID(t, r, "m"); !near(f.W, tc.want) {
			t.Errorf("%s: width %.2f, want %.2f", tc.content, f.W, tc.want)
		}
	}
}

// TestCloneEdgeRepeats checks that a box cloning its decorations
// repeats its top padding and border at a natural page break: the first
// line on the next page starts below them, where a sliced box's starts
// at the page top.
func TestCloneEdgeRepeats(t *testing.T) {
	for _, tc := range []struct {
		deco string
		want float64
	}{
		{"clone", 4 + 10},
		{"slice", 0},
	} {
		r := layoutHTML(t, `<style>@page{size:200pt 100pt;margin:0} body{margin:0;font:10pt/20pt "Liberation Sans"}
div{border-top:4pt solid;padding-top:10pt;box-decoration-break:`+tc.deco+`}</style><div>`+strings.Repeat("x<br>", 8)+`x</div>`)
		var first *Fragment
		findFrag(r, func(f *Fragment) bool {
			if f.IsLine && first == nil && f.Y >= r.Pages[1].OffsetY-0.01 {
				first = f
			}
			return false
		})
		if first == nil || !near(first.Y-r.Pages[1].OffsetY, tc.want) {
			t.Errorf("%s: first line of page 2 at %+v, want %.1f below its top", tc.deco, first, tc.want)
		}
	}
}

// TestPagerSpan checks how far content of a fixed height reaches on the
// strip: past the cloned edges reserved at each break, over a sliced
// box's reserve, and past a cloned box's edges only until that box ends.
func TestPagerSpan(t *testing.T) {
	ended := &pager{ch: 100, reserve: 15, hardReserve: 15, cloneEdge: 15,
		clones: []*cloneEntry{{top: 15, bottom: 15, end: 85}}}
	for name, tc := range map[string]struct {
		pg      *pager
		y, h    float64
		want    float64
		wantGap [][2]float64 // gaps of a fragment from y to want
	}{
		"fits":        {&pager{ch: 100}, 10, 50, 60, nil},
		"clone":       {&pager{ch: 100, reserve: 15, hardReserve: 15, cloneEdge: 15}, 15, 140, 185, [][2]float64{{85, 115}}},
		"slice":       {&pager{ch: 100, reserve: 15}, 15, 140, 155, nil},
		"clone ended": {ended, 15, 185, 200, nil},
		"two breaks":  {&pager{ch: 100, reserve: 10, hardReserve: 10, cloneEdge: 10}, 10, 240, 290, [][2]float64{{90, 110}, {190, 210}}},
	} {
		if got := tc.pg.span(tc.y, tc.h); !near(got, tc.want) {
			t.Errorf("%s: span ends at %.2f, want %.2f", name, got, tc.want)
		}
		gaps := tc.pg.gapsOf(&Fragment{Y: tc.y, H: tc.want - tc.y})
		if fmt.Sprint(gaps) != fmt.Sprint(tc.wantGap) {
			t.Errorf("%s: gaps %v, want %v", name, gaps, tc.wantGap)
		}
	}
}

// piecesOf lists the fragments of the element with the given id, one
// per column it runs through.
func piecesOf(r *Result, id string) []*Fragment {
	var out []*Fragment
	findFrag(r, func(f *Fragment) bool {
		if f.Box != nil && f.Box.Node != nil && attr(f.Box.Node, "id") == id {
			out = append(out, f)
		}
		return false
	})
	return out
}

// TestFixedHeightAcrossColumns checks a block of a fixed height inside a
// box cloning its decorations across two columns: the block stops above
// the cloned bottom edge in the first column and goes on below the
// cloned top edge in the second, and the box's own height spans the
// columns the same way.
func TestFixedHeightAcrossColumns(t *testing.T) {
	r := layoutHTML(t, `<style>body{margin:0}
#m{columns:2;column-gap:0;column-fill:auto;width:100pt;height:100pt}
.c{border-block:10pt solid;padding:5pt 0;box-decoration-break:clone}</style>
<div id="m"><div class="c" id="c"><div id="k" style="height:140pt"></div></div><div class="c" id="h" style="height:20pt"></div></div>`)
	type rect struct{ x, y, h float64 }
	for id, want := range map[string][]rect{
		// 70pt of content per column between the cloned edges.
		"k": {{0, 15, 70}, {50, 15, 70}},
		"c": {{0, 0, 100}, {50, 0, 100}},
	} {
		ps := piecesOf(r, id)
		var got []rect
		for _, p := range ps {
			got = append(got, rect{p.X, p.Y, p.H})
		}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("#%s pieces %v, want %v", id, got, want)
		}
	}
}

// TestFlowRootKeepsMargins checks that display: flow-root and a
// one-column box start a formatting context: their first child's top
// margin stays inside them, also at the top of the page.
func TestFlowRootKeepsMargins(t *testing.T) {
	for _, st := range []string{"display:flow-root", "columns:1"} {
		r := layoutHTML(t, `<style>body{margin:0} p{margin:10pt 0}</style><div style="`+st+`"><p id="p">x</p></div>`)
		if p := byID(t, r, "p"); !near(p.Y, 10) {
			t.Errorf("%s: paragraph at %.2f, want 10 (its margin inside the box)", st, p.Y)
		}
	}
}

// TestHeaderGapAcrossColumns checks a block running through four columns
// under a table header repeated at the top of each: its pieces start
// below the header in every column after the first, and the table and
// its parts go on as pieces of their own.
func TestHeaderGapAcrossColumns(t *testing.T) {
	r := layoutHTML(t, `<style>body{margin:0}
#m{columns:4;column-gap:0;column-fill:auto;width:100pt;height:100pt}</style>
<div id="m"><div id="t" style="display:table"><div style="display:table-header-group"><div style="height:20pt"></div></div>
<div id="k" style="width:25pt;height:320pt"></div></div></div>`)
	var got []string
	for _, p := range piecesOf(r, "k") {
		got = append(got, fmt.Sprintf("%g,%g %gx%g", p.X, p.Y, p.W, p.H))
	}
	if want := []string{"0,20 25x80", "25,20 25x80", "50,20 25x80", "75,20 25x80"}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("pieces %v, want %v", got, want)
	}
	if n := len(piecesOf(r, "t")); n != 4 {
		t.Errorf("table in %d pieces, want 4", n)
	}
}

// TestAbsInColumns checks an absolutely positioned box inside columns:
// its content breaks across them as flow content does (a block that
// avoids breaks moves to the next column whole), and the columns before
// a spanner are balanced with the box in them.
func TestAbsInColumns(t *testing.T) {
	r := layoutHTML(t, `<style>body{margin:0}
#m{columns:2;column-gap:0;column-fill:auto;width:100pt;height:100pt}</style>
<div id="m"><div style="position:relative;height:190pt"><div style="position:absolute;width:50pt;bottom:0">
<div style="height:90pt"></div><div id="a" style="height:50pt;break-inside:avoid"></div><div style="height:50pt"></div></div></div></div>`)
	if a := byID(t, r, "a"); !near(a.X, 50) || !near(a.Y, 0) {
		t.Errorf("avoiding block at %.2f,%.2f, want 50,0: at the top of the second column", a.X, a.Y)
	}
	r = layoutHTML(t, `<style>body{margin:0}
#m{columns:2;column-gap:0;column-fill:auto;width:100pt;height:100pt}</style>
<div id="m"><div style="position:relative;height:100pt"><div id="a" style="position:absolute;width:50pt;top:0;height:160pt"></div></div>
<div id="s" style="column-span:all;height:20pt"></div></div>`)
	if s := byID(t, r, "s"); !near(s.Y, 80) {
		t.Errorf("spanner at %.2f, want 80: under columns balanced to hold the positioned box", s.Y)
	}
	var got []string
	for _, p := range piecesOf(r, "a") {
		got = append(got, fmt.Sprintf("%g,%g %gx%g", p.X, p.Y, p.W, p.H))
	}
	if want := []string{"0,0 50x80", "50,0 50x80"}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("positioned box pieces %v, want %v", got, want)
	}
}
