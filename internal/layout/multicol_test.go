package layout

import (
	"testing"
)

// TestMulticolBalances checks that a two-column block spreads its lines
// over both columns, balanced when everything fits on the page, and that
// a column-span: all child sits between the column segments at full width.
func TestMulticolBalances(t *testing.T) {
	r := layoutHTML(t, `<style>
@page { size: 300pt 400pt; margin: 20pt }
body { margin: 0; font-family: "Liberation Sans"; font-size: 10pt; line-height: 20pt }
#m { columns: 2; column-gap: 20pt }
h1 { column-span: all; margin: 0; font-size: 10pt; line-height: 20pt }
</style><div id="m"><div id="a">a<br>b<br>c<br>d</div><h1 id="h">Span</h1><div id="e">e<br>f</div></div>`)
	m := byID(t, r, "m")
	if !near(m.W, 260) {
		t.Fatalf("container width %.1f, want 260", m.W)
	}
	a := byID(t, r, "a")
	ln := lines(a)
	if len(ln) != 4 {
		t.Fatalf("%d lines, want 4", len(ln))
	}
	// Four 20pt lines balanced over two 120pt columns: two per column.
	if !near(ln[0].X, 0) || !near(ln[1].X, 0) || !near(ln[2].X, 140) || !near(ln[3].X, 140) {
		t.Errorf("line x positions %.0f %.0f %.0f %.0f, want 0 0 140 140 (second column at 120+20)", ln[0].X, ln[1].X, ln[2].X, ln[3].X)
	}
	if !near(ln[2].Y, 0) || !near(ln[3].Y, 20) {
		t.Errorf("second column lines at y %.0f %.0f, want 0 20", ln[2].Y, ln[3].Y)
	}
	h := byID(t, r, "h")
	if !near(h.W, 260) || !near(h.Y, 40) {
		t.Errorf("spanner x=%.0f y=%.0f w=%.0f, want full width 260 below the first segment at y=40", h.X, h.Y, h.W)
	}
	e := byID(t, r, "e")
	el := lines(e)
	if len(el) != 2 || !near(el[0].Y, 60) || !near(el[1].X, 140) {
		t.Errorf("second segment lines: %d, first at y=%.0f, second at x=%.0f; want 2, 60, 140", len(el), el[0].Y, el[1].X)
	}
	if len(r.Pages) != 1 {
		t.Errorf("%d pages, want 1", len(r.Pages))
	}
}

// TestMulticolAcrossPages checks that column content continues on the
// next page's columns and that the page count follows the columns, not
// the strip.
func TestMulticolAcrossPages(t *testing.T) {
	var body string
	for i := 0; i < 30; i++ {
		body += "x<br>"
	}
	r := layoutHTML(t, `<style>
@page { size: 300pt 120pt; margin: 20pt }
body { margin: 0; font-family: "Liberation Sans"; font-size: 10pt; line-height: 20pt }
#m { columns: 2; column-gap: 20pt; column-fill: auto }
</style><div id="m">`+body+`</div>`)
	// 30 lines of 20pt in columns of 80pt (4 lines): 8 lines per page.
	if got := len(r.Pages); got != 4 {
		t.Errorf("%d pages, want 4 (30 lines, 8 per page)", got)
	}
	m := byID(t, r, "m")
	last := lines(m.Children[0])
	if len(last) != 30 {
		t.Fatalf("%d lines, want 30", len(last))
	}
	if !near(last[8].Y, r.Pages[1].OffsetY) || !near(last[8].X, 0) {
		t.Errorf("ninth line at x=%.0f y=%.0f, want the top of page 2's first column (y=%.0f)", last[8].X, last[8].Y, r.Pages[1].OffsetY)
	}
}
