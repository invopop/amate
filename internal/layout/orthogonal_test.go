package layout

import "testing"

// TestOrthogonalImage checks that an image in vertical text keeps its
// natural size upright: 100x50 pixels are 75x37.5pt on the page.
func TestOrthogonalImage(t *testing.T) {
	src := pngDataURL(100, 50)
	for _, wm := range []string{"vertical-rl", "vertical-lr"} {
		r := layoutHTML(t, `<style>body{margin:0;width:400pt} div{writing-mode:`+wm+`;height:300pt}</style>`+
			`<div>ab <img id="i" src="`+src+`"> cd</div>`)
		if f := byID(t, r, "i"); !near(f.W, 75) || !near(f.H, 37.5) {
			t.Errorf("%s: image is %.2fx%.2f, want 75x37.5", wm, f.W, f.H)
		}
	}
}

// TestOrthogonalUpright checks that CJK in vertical text stands upright,
// one character an em below the other on one axis, while Latin text is
// turned.
func TestOrthogonalUpright(t *testing.T) {
	r := layoutHTML(t, `<style>body{margin:0} div{writing-mode:vertical-rl;height:300pt;font-size:20pt}</style><div>国水ab</div>`)
	var xs, ys []float64
	turned := 0
	findFrag(r, func(f *Fragment) bool {
		if f.Text == nil {
			return false
		}
		if len(f.Transform) > 0 {
			turned += len(f.Text.Glyphs)
			return false
		}
		for _, g := range f.Text.Glyphs {
			xs, ys = append(xs, f.X+g.X), append(ys, f.Y+f.Text.Baseline+g.Y)
		}
		return false
	})
	if len(ys) != 2 || turned != 2 {
		t.Fatalf("%d upright and %d turned glyphs, want 2 and 2", len(ys), turned)
	}
	if !near(ys[1]-ys[0], 20) {
		t.Errorf("upright glyphs %.2f apart down the line, want 20 (one em)", ys[1]-ys[0])
	}
	if !near(xs[0], xs[1]) {
		t.Errorf("upright glyphs not on one axis: x %.2f and %.2f", xs[0], xs[1])
	}
}
