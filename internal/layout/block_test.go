package layout

import (
	"testing"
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
