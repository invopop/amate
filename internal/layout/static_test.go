package layout

import "testing"

// TestStaticPosition checks where an absolutely positioned box with
// auto insets goes: a block-level one below the box before it (or at
// the start of its parent's content), an inline-level one right after
// the text before it on its line, and only along the axes whose insets
// are both auto.
func TestStaticPosition(t *testing.T) {
	r := layoutHTML(t, `<style>body{margin:0;font:10pt/20pt "Liberation Sans"} .a{position:absolute;width:5pt;height:5pt}
#wrap{position:relative;margin:30pt 0 0 40pt;padding:7pt}</style>
<div id="wrap"><div class="a" id="first"></div><p style="margin:0 0 6pt;height:10pt">x</p><div class="a" id="block"></div>
<p style="margin:0">ab<span class="a" id="inline"></span>cd</p><div class="a" id="left" style="left:3pt"></div></div>`)
	wrap := byID(t, r, "wrap")
	cx, cy := wrap.X+7, wrap.Y+7
	for _, c := range []struct {
		id   string
		x, y float64
	}{
		{"first", cx, cy},
		{"block", cx, cy + 10 + 6},
		{"left", wrap.X + 3, cy + 16 + 20},
	} {
		if f := byID(t, r, c.id); !near(f.X, c.x) || !near(f.Y, c.y) {
			t.Errorf("#%s at %.2f,%.2f, want %.2f,%.2f", c.id, f.X, f.Y, c.x, c.y)
		}
	}
	in := byID(t, r, "inline")
	var ab *Fragment
	findFrag(r, func(f *Fragment) bool {
		if f.Text != nil && string(f.Text.Runes) == "ab" {
			ab = f
		}
		return false
	})
	if ab == nil || !near(in.X, ab.X+ab.W) || !near(in.Y, cy+16) {
		t.Errorf("inline box at %.2f,%.2f, want right after %+v on its line at y %.2f", in.X, in.Y, ab, cy+16)
	}
}

// TestStaticPositionContainers checks the static position of the
// absolutely positioned child of a flex container (the start of its
// content, as the only item would stand), of a grid container (the
// start of its padding box), and of a block after white space.
func TestStaticPositionContainers(t *testing.T) {
	r := layoutHTML(t, `<style>body{margin:0} .a{position:absolute;width:5pt;height:5pt}
.c{padding:4pt;margin-bottom:10pt}</style>
<div class="c" id="flex" style="display:flex"><div style="width:20pt;height:20pt"></div><div class="a" id="fa"></div></div>
<div class="c" id="grid" style="display:grid"><div style="height:20pt"></div><div class="a" id="ga"></div></div>
<div class="c" id="block"><div style="height:20pt"></div>
  <div class="a" id="ba"></div>
</div>`)
	for _, c := range []struct {
		id, in string
		dx, dy float64
	}{
		{"fa", "flex", 4, 4},
		{"ga", "grid", 0, 0},
		{"ba", "block", 4, 24},
	} {
		box, a := byID(t, r, c.in), byID(t, r, c.id)
		if !near(a.X, box.X+c.dx) || !near(a.Y, box.Y+c.dy) {
			t.Errorf("#%s at %.2f,%.2f, want %.2f,%.2f", c.id, a.X, a.Y, box.X+c.dx, box.Y+c.dy)
		}
	}
}
