package layout

import (
	"strings"
	"testing"
)

// pageCSS gives 100pt-tall page areas with no margins and 10pt lines.
const pageCSS = `<style>@page { size: 200pt 100pt; margin: 0 } body { margin: 0; font-size: 8pt; line-height: 10pt }</style>`

// TestColumnFlexPages checks that the items of a column flex container
// break across pages as blocks do: no line straddles a page edge, and an
// item whose content was pushed down grows and pushes the next one.
func TestColumnFlexPages(t *testing.T) {
	lines := strings.Repeat("<div>line</div>", 4)
	r := layoutHTML(t, pageCSS+`<div style="display:flex;flex-direction:column">`+
		`<div style="height:75pt"></div><div id="a">`+lines+`</div><div id="b">after</div></div>`)
	var straddle []float64
	findFrag(r, func(f *Fragment) bool {
		if f.IsLine && r.PageIndexOf(f.Y) != r.PageIndexOf(f.Y+f.H-0.01) {
			straddle = append(straddle, f.Y)
		}
		return false
	})
	if len(straddle) > 0 {
		t.Errorf("lines straddle a page edge at %v", straddle)
	}
	// 75pt then two lines fit on page 1; the third starts page 2 at 100.
	a, b := byID(t, r, "a"), byID(t, r, "b")
	if !near(a.Y+a.H, 120) {
		t.Errorf("item a ends at %.2f, want 120 (grown by the 5pt pushed down)", a.Y+a.H)
	}
	if !near(b.Y, 120) {
		t.Errorf("item b at %.2f, want 120", b.Y)
	}
}

// TestFlexForcedBreaks checks break-before on a column item, on an item
// of a row line (the line moves) and on a container's first item (the
// container moves), all with page breaks.
func TestFlexForcedBreaks(t *testing.T) {
	for _, tc := range []struct {
		name, html string
		page       int
	}{
		{"column", `<div style="display:flex;flex-direction:column"><div>a</div><div id="x" style="break-before:page">b</div></div>`, 1},
		{"row line", `<div style="display:flex;flex-wrap:wrap"><div style="width:100%">a</div><div id="x" style="width:50%;break-before:page">b</div><div style="width:50%">c</div></div>`, 1},
		{"first item", `<p style="margin:0">intro</p><div style="display:flex" id="x"><div style="break-before:page">b</div></div>`, 1},
		{"column item", `<div style="display:flex;flex-direction:column"><div>a</div><div id="x" style="break-before:column">b</div></div>`, 0},
	} {
		r := layoutHTML(t, pageCSS+tc.html)
		if p := r.PageIndexOf(byID(t, r, "x").Y); p != tc.page {
			t.Errorf("%s: on page %d, want %d", tc.name, p+1, tc.page+1)
		}
	}
}
