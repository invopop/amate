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
