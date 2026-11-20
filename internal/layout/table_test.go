package layout

import (
	"fmt"
	"math"
	"strings"
	"testing"
)

const tableCSS = `<style>
body { margin: 0; font-family: "Liberation Sans"; font-size: 10pt }
table { border-collapse: collapse } td { padding: 0 }
.w { width: 400pt }
</style>`

// cellText returns the width of the first text fragment in the cell with
// the given id.
func cellText(t *testing.T, r *Result, id string) float64 {
	t.Helper()
	tf := textOf(byID(t, r, id))
	if tf == nil {
		t.Fatalf("#%s has no text", id)
	}
	return tf.Text.Width
}

// TestSecondHeaderGroupStaysInPlace checks that only the first <thead> is
// hoisted to the top: a second one (a totals row after the body) keeps
// its place.
func TestSecondHeaderGroupStaysInPlace(t *testing.T) {
	r := layoutHTML(t, tableCSS+`<table><thead><tr><td id="h">Head</td></tr></thead><tbody><tr><td id="b">Body</td></tr></tbody><thead><tr><td id="t">Total</td></tr></thead></table>`)
	h, b, tt := byID(t, r, "h"), byID(t, r, "b"), byID(t, r, "t")
	if !(h.Y < b.Y && b.Y < tt.Y) {
		t.Errorf("rows at head=%.1f body=%.1f total=%.1f, want head < body < total", h.Y, b.Y, tt.Y)
	}
}

// TestPercentColumnsStretchTable pins the measured handling of percentage
// column widths in auto-width tables: a `width: 1%` column makes the table
// fill its containing block, a 30% column sizes the table so the column
// gets 30% of it, and neither applies inside a shrink-to-fit container.
func TestPercentColumnsStretchTable(t *testing.T) {
	r := layoutHTML(t, tableCSS+
		`<div class="w"><table id="a" style="margin-left:auto;margin-right:0"><tr><td id="a1">Total</td><td style="width:1%">€1</td></tr></table></div>`+
		`<div class="w"><table id="b"><tr><td id="b1">AAAA</td><td id="b2" style="width:30%">BB</td></tr></table></div>`+
		`<div class="w"><span style="display:inline-block"><table id="c"><tr><td id="c1">Total</td><td id="c2" style="width:1%">€1</td></tr></table></span></div>`)

	a := byID(t, r, "a")
	if !near(a.W, 400) || !near(a.X, 0) {
		t.Errorf("1%% column: table x=%.2f w=%.2f, want the full 400pt container", a.X, a.W)
	}

	b := byID(t, r, "b")
	wA, wB := cellText(t, r, "b1"), cellText(t, r, "b2")
	want := wA * 100 / 70
	if alt := wB * 100 / 30; alt > want {
		want = alt
	}
	if !near(b.W, want) {
		t.Errorf("30%% column: table w=%.2f, want %.2f (max of %.2f/0.7 and %.2f/0.3)", b.W, want, wA, wB)
	}

	c := byID(t, r, "c")
	if want := cellText(t, r, "c1") + cellText(t, r, "c2"); !near(c.W, want) {
		t.Errorf("inline-block: table w=%.2f, want its content width %.2f", c.W, want)
	}
}

// TestTallRowBreaksLines checks a row taller than a page: its cells'
// lines break at the page break instead of being cut by it, and the
// header row repeats at the top of the next pages above them.
func TestTallRowBreaksLines(t *testing.T) {
	r := layoutHTML(t, `<style>@page{size:200pt 100pt;margin:0} body{margin:0;font:10pt/15pt "Liberation Sans"} table{border-spacing:0} td,th{padding:0}</style>
<table><thead><tr><th id="h">Head</th></tr></thead><tbody><tr><td id="c">`+strings.Repeat("x<br>", 11)+`x</td></tr></tbody></table>`)
	if len(r.Pages) != 3 {
		t.Fatalf("%d pages, want 3", len(r.Pages))
	}
	top := r.Pages[1].OffsetY
	var heads []float64
	firstLine := math.Inf(1)
	findFrag(r, func(f *Fragment) bool {
		if !f.IsLine && f.Box != nil && f.Box.Kind == TableCellBox && f.Box.Node != nil && attr(f.Box.Node, "id") == "h" {
			heads = append(heads, f.Y)
		}
		if f.IsLine && f.Box != nil && f.Box.Node != nil && attr(f.Box.Node, "id") == "c" {
			if f.Y < top-0.01 && f.Y+f.H > top+0.01 {
				t.Errorf("line at %.2f-%.2f cut by the page break at %.2f", f.Y, f.Y+f.H, top)
			}
			if f.Y >= top-0.01 {
				firstLine = math.Min(firstLine, f.Y)
			}
		}
		return false
	})
	if len(heads) != len(r.Pages) || !near(heads[1], top) {
		t.Fatalf("header rows at %v, want one at the top of each of the %d pages", heads, len(r.Pages))
	}
	if !near(firstLine, top+15) {
		t.Errorf("first line of page 2 at %.2f, want %.2f, below the repeated header", firstLine, top+15)
	}
}

// TestFooterRepeats checks that footer rows close every page a table
// breaks out of, right under the last row placed there, and that the
// rows keep the footer's height free: a row that would reach into it
// moves on.
func TestFooterRepeats(t *testing.T) {
	var rows string
	for i := 0; i < 9; i++ {
		rows += `<tr><td class="b">x</td></tr>`
	}
	r := layoutHTML(t, `<style>@page{size:200pt 100pt;margin:0} body{margin:0;font:10pt/20pt "Liberation Sans"} table{border-spacing:0} td{padding:0}</style>
<table><tfoot><tr><td id="f">Foot</td></tr></tfoot><tbody>`+rows+`</tbody></table>`)
	// Pages of 100pt: four 20pt rows and the footer fill one, and the
	// ninth row and the footer close the table on the third.
	if len(r.Pages) != 3 {
		t.Fatalf("%d pages, want 3", len(r.Pages))
	}
	var foots []float64
	findFrag(r, func(f *Fragment) bool {
		if !f.IsLine && f.Box != nil && f.Box.Kind == TableCellBox && f.Box.Node != nil && attr(f.Box.Node, "id") == "f" {
			foots = append(foots, f.Y)
		}
		return false
	})
	if want := []float64{80, 180, 220}; fmt.Sprint(foots) != fmt.Sprint(want) {
		t.Errorf("footers at %v, want %v: under the fourth row of each page and after the last", foots, want)
	}
}

// TestSpacingAtPageBreak checks the border spacing at a page break, as
// measured: a row must fit with the spacing below it, and the next page
// starts with the spacing above the repeated header.
func TestSpacingAtPageBreak(t *testing.T) {
	var rows string
	for i := 0; i < 6; i++ {
		rows += `<tr><td class="b">x</td></tr>`
	}
	r := layoutHTML(t, `<style>@page{size:200pt 112pt;margin:0} body{margin:0;font:10pt/12pt "Liberation Sans"} table{border-spacing:0 10pt} td,th{padding:0}</style>
<table><thead><tr><th id="h">H</th></tr></thead><tbody>`+rows+`</tbody></table>`)
	// Pages of 112pt: spacing, header and three rows, 12pt each and
	// 10pt apart, end at 98pt. A fourth row would fit by 110pt, but not
	// the spacing under it, so it starts the next page.
	var heads, cells []float64
	findFrag(r, func(f *Fragment) bool {
		if !f.IsLine && f.Box != nil && f.Box.Kind == TableCellBox && f.Box.Node != nil {
			if attr(f.Box.Node, "id") == "h" {
				heads = append(heads, f.Y)
			} else {
				cells = append(cells, f.Y)
			}
		}
		return false
	})
	if want := []float64{10, 122}; fmt.Sprint(heads) != fmt.Sprint(want) {
		t.Errorf("headers at %v, want %v: below the spacing at each page top", heads, want)
	}
	if want := []float64{32, 54, 76, 144, 166, 188}; fmt.Sprint(cells) != fmt.Sprint(want) {
		t.Errorf("rows at %v, want %v", cells, want)
	}
}
