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

// TestColumnRule checks that column-rule draws one rule per gap, centred
// in the gap and as tall as the column row.
func TestColumnRule(t *testing.T) {
	r := layoutHTML(t, `<style>
body { margin: 0; font-family: "Liberation Sans"; font-size: 10pt; line-height: 12pt }
div { columns: 3; column-gap: 10pt; column-rule: 2pt solid black; width: 310pt }
p { margin: 0 }
</style><div id="c"><p>a</p><p>b</p><p>c</p><p>d</p><p>e</p><p>f</p></div>`)
	c := byID(t, r, "c")
	var rules []*Fragment
	var walk func(f *Fragment)
	walk = func(f *Fragment) {
		if f.Box != nil && f.Box.Anonymous && f.Box.Style.Border[0+3].Width == 2 && f.Text == nil && !f.IsLine {
			rules = append(rules, f)
		}
		for _, ch := range f.Children {
			walk(ch)
		}
	}
	walk(c)
	if len(rules) != 2 {
		t.Fatalf("got %d rules, want 2", len(rules))
	}
	// Columns are 96.67pt wide; the first gap starts at 96.67 and the rule
	// is centred in it: x = 96.67 + 4; the row is two lines (24pt) high.
	if !near(rules[0].X, 100.67) || !near(rules[0].H, 24) || !near(rules[1].X, 207.33) {
		t.Errorf("rules at x=%.2f/%.2f h=%.2f, want 100.67/207.33 and 24", rules[0].X, rules[1].X, rules[0].H)
	}
}

// TestPageBottomFloatInColumns pins the measured rule for `float: page
// bottom` met inside a column: the float sits at the bottom of the page
// across all the columns and every column of that page stops above it.
func TestPageBottomFloatInColumns(t *testing.T) {
	paras := ""
	for i := 0; i < 60; i++ {
		paras += "<p>text</p>"
	}
	r := layoutHTML(t, `<style>@page { size: 400pt 300pt; margin: 20pt } body { margin: 0; font-family: "Liberation Sans"; font-size: 10pt; line-height: 12pt } p { margin: 0 } .c { columns: 2; column-gap: 20pt }
aside { float: page bottom; height: 40pt; margin: 0 }</style><div class="c"><p>a</p><p>b</p><aside id="f">note</aside>`+paras+`</div>`)
	f := byID(t, r, "f")
	if !f.Pinned || f.Page != 0 || !near(f.X, 0) || !near(f.W, 360) || !near(f.Y, 220) {
		t.Errorf("float at (%.1f, %.1f) %.1fx%.1f pinned=%v page=%d, want (0, 220) 360 wide on page index 0", f.X, f.Y, f.W, f.H, f.Pinned, f.Page)
	}
	low := findFrag(r, func(fr *Fragment) bool { return fr.Text != nil && fr.Y < f.Y-0.01 && fr.Y+fr.H > f.Y+0.01 })
	if low != nil {
		t.Errorf("column text %q at y=%.1f reaches below the float's top (220)", string(low.Text.Runes), low.Y)
	}
}

// TestMulticolPushedChild checks a box that cannot split and fills a
// column, inside a flex item that crosses a column break: it moves to
// the next column, which the content above it already holds, and its
// fragment sits under its parent's piece in that column.
func TestMulticolPushedChild(t *testing.T) {
	r := layoutHTML(t, `<style>body{margin:0}</style><div style="width:100pt;height:100pt;columns:2;column-gap:0;column-fill:auto">
<div style="display:flex;flex-wrap:wrap"><div style="height:20pt;width:50pt"></div>
<div id="item" style="width:50pt;line-height:0"><div style="contain:size;height:20pt"></div><div id="tall" style="contain:size;height:100pt"></div></div></div></div>`)
	tall := byID(t, r, "tall")
	if !near(tall.X, 50) || !near(tall.Y, 0) {
		t.Errorf("monolithic box at %.2f,%.2f, want the top of the second column (50,0)", tall.X, tall.Y)
	}
	var holder *Fragment
	findFrag(r, func(f *Fragment) bool {
		for _, c := range f.Children {
			if c == tall {
				holder = f
			}
		}
		return false
	})
	if holder == nil || holder.Box == nil || attr(holder.Box.Node, "id") != "item" || !near(holder.X, 50) {
		t.Errorf("monolithic box held by %+v, want the item's piece in the second column", holder)
	}
}
