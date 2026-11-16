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
