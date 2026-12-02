package layout

import "testing"

// TestGridTracks pins grid layout against positions measured in the
// reference: fixed, auto (stretched) and fixed columns with gaps; a
// 1fr repeat with a full-width span and a two-row span; auto with
// minmax(max-content, 100px) under justify-items: center; named
// areas; and justify-content: center packing the tracks.
func TestGridTracks(t *testing.T) {
	r := layoutHTML(t, `<style>
body { margin: 0; font-family: "Liberation Sans"; font-size: 10pt; line-height: 12pt; width: 360pt }
.g1 { display: grid; grid-template-columns: 60pt auto 40pt; column-gap: 10pt; row-gap: 5pt; margin-bottom: 10pt }
.g2 { display: grid; grid-template-columns: repeat(3, 1fr); gap: 4pt; margin-bottom: 10pt }
.g2 .wide { grid-column: 1 / -1 } .g2 .tall { grid-row: span 2 }
.g3 { display: grid; grid-template-columns: auto minmax(max-content, 100px); justify-items: center; align-items: center; margin-bottom: 10pt; width: 300pt }
.g3 .big { line-height: 36pt }
.g4 { display: grid; grid-template-areas: "h h" "s m"; grid-template-columns: 50pt 1fr; margin-bottom: 10pt }
.g4 .h { grid-area: h } .g4 .s { grid-area: s } .g4 .m { grid-area: m }
.g5 { display: grid; grid-template-columns: 1fr 2fr; justify-content: center; grid-auto-flow: dense }
.g5 .c2 { grid-column: 2 }
</style>
<div class="g1"><div id="a1">a1</div><div id="a2">a2 a2 a2</div><div id="a3">a3</div><div id="a4">a4</div><div id="a5">a5</div><div id="a6">a6</div></div>
<div class="g2"><div class="wide" id="b1">b1 wide</div><div class="tall" id="b2">b2 tall</div><div id="b3">b3</div><div id="b4">b4</div><div id="b5">b5</div><div id="b6">b6</div></div>
<div class="g3"><div id="c1">c1</div><div id="c2">c2</div><div class="big" id="c3">c3</div><div id="c4">c4 c4 c4 c4</div></div>
<div class="g4"><div class="h" id="d1">d head</div><div class="s" id="d2">d side</div><div class="m" id="d3">d main</div></div>
<div class="g5"><div class="c2" id="e1">e1</div><div id="e2">e2</div><div id="e3">e3</div><div class="c2" id="e4">e4</div></div>`)
	want := map[string][2]float64{
		"a1": {0, 0}, "a2": {70, 0}, "a3": {320, 0}, "a4": {0, 17}, "a5": {70, 17}, "a6": {320, 17},
		"b1": {0, 39}, "b2": {0, 55}, "b3": {121.33, 55}, "b4": {242.67, 55}, "b5": {121.33, 71}, "b6": {242.67, 71},
		"c1": {107.22, 93}, "c2": {257.22, 93}, "c3": {107.22, 105}, "c4": {237.21, 117},
		"d1": {0, 151}, "d2": {0, 163}, "d3": {50, 163},
		"e1": {120, 185}, "e2": {0, 185}, "e3": {0, 197}, "e4": {120, 197},
	}
	for id, w := range want {
		f := textOf(byID(t, r, id))
		if f == nil {
			t.Fatalf("#%s has no text", id)
		}
		if !near(f.X, w[0]) || !near(f.Y, w[1]) {
			t.Errorf("#%s at (%.2f, %.2f), want (%.2f, %.2f)", id, f.X, f.Y, w[0], w[1])
		}
	}
}

// TestDisplayContents checks that a display: contents element's children
// are items of its parent grid.
func TestDisplayContents(t *testing.T) {
	r := layoutHTML(t, `<style>
body { margin: 0; font-family: "Liberation Sans"; font-size: 10pt; line-height: 12pt; width: 300pt }
.g { display: grid; grid-template-columns: 100pt 100pt 100pt }
.c { display: contents }
</style><div class="g"><div class="c"><p id="x" style="margin:0">x</p><p id="y" style="margin:0">y</p></div><p id="z" style="margin:0">z</p></div>`)
	if f := textOf(byID(t, r, "y")); !near(f.X, 100) || !near(f.Y, 0) {
		t.Errorf("y at (%.1f, %.1f), want (100, 0)", f.X, f.Y)
	}
	if f := textOf(byID(t, r, "z")); !near(f.X, 200) || !near(f.Y, 0) {
		t.Errorf("z at (%.1f, %.1f), want (200, 0)", f.X, f.Y)
	}
}

// TestGridForcedBreak checks that break-before on an item moves its row
// to the next page.
func TestGridForcedBreak(t *testing.T) {
	r := layoutHTML(t, pageCSS+`<div style="display:grid;grid-template-columns:1fr 1fr"><div>a</div><div>b</div><div id="x" style="break-before:page">c</div><div id="y">d</div></div>`)
	for _, id := range []string{"x", "y"} {
		if p := r.PageIndexOf(byID(t, r, id).Y); p != 1 {
			t.Errorf("#%s on page %d, want 2", id, p+1)
		}
	}
}
