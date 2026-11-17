package css

import (
	"math"
	"testing"
)

func TestGradientParsing(t *testing.T) {
	st := styleOf(t, `p { background: linear-gradient(to right, red, blue 80%) }`, "<p>x</p>")
	g := st.BackgroundGradient
	if g == nil || g.Radial || g.Angle != 90 || len(g.Stops) != 2 {
		t.Fatalf("linear-gradient: %+v", g)
	}
	if g.Stops[0].HasPos || !g.Stops[1].HasPos || g.Stops[1].Pos != Pct(80) || g.Stops[1].Color != (Color{0, 0, 1, 1}) {
		t.Errorf("stops: %+v", g.Stops)
	}

	st = styleOf(t, `p { background-image: linear-gradient(45deg, #fff, rgba(0,0,0,.5), #000) }`, "<p>x</p>")
	if g = st.BackgroundGradient; g == nil || g.Angle != 45 || len(g.Stops) != 3 || g.Stops[1].Color.A != 0.5 {
		t.Errorf("angled: %+v", g)
	}

	st = styleOf(t, `p { background: linear-gradient(to top right, red, blue) }`, "<p>x</p>")
	if g = st.BackgroundGradient; g == nil || g.Corner != [2]int{1, -1} {
		t.Errorf("corner: %+v", g)
	}

	st = styleOf(t, `p { background: url(x.png), radial-gradient(circle closest-side at 10% 20%, red, blue) }`, "<p>x</p>")
	if g = st.BackgroundGradient; g == nil || !g.Radial || !g.Circle || g.Size != "closest-side" || g.Position != [2]Value{Pct(10), Pct(20)} {
		t.Errorf("radial: %+v", g)
	}

	// A later plain background drops the gradient; a lone colour keeps it off.
	st = styleOf(t, `p { background: linear-gradient(red, blue); background: #eee }`, "<p>x</p>")
	if st.BackgroundGradient != nil || st.Background != (Color{R: 238.0 / 255, G: 238.0 / 255, B: 238.0 / 255, A: 1}) {
		t.Errorf("reset: %+v %v", st.BackgroundGradient, st.Background)
	}
	// Turns are degrees too.
	st = styleOf(t, `p { background: linear-gradient(0.25turn, red, blue) }`, "<p>x</p>")
	if g = st.BackgroundGradient; g == nil || math.Abs(g.Angle-90) > 1e-9 {
		t.Errorf("turn: %+v", g)
	}
}

func TestShadowParsing(t *testing.T) {
	st := styleOf(t, `p { box-shadow: 2pt 3pt 4pt 1pt rgba(0,0,0,.5), inset 0 0 2pt red }`, "<p>shadowed</p>")
	sh := st.BoxShadow
	if len(sh) != 2 {
		t.Fatalf("shadows: %+v", sh)
	}
	if sh[0] != (Shadow{X: 2, Y: 3, Blur: 4, Spread: 1, Color: Color{0, 0, 0, 0.5}}) {
		t.Errorf("first: %+v", sh[0])
	}
	if !sh[1].Inset || sh[1].Blur != 2 || sh[1].Color != (Color{1, 0, 0, 1}) {
		t.Errorf("second: %+v", sh[1])
	}
	// Without a colour the shadow takes the text colour; none clears.
	st = styleOf(t, `p { color: blue; box-shadow: 1pt 1pt }`, "<p>x</p>")
	if len(st.BoxShadow) != 1 || st.BoxShadow[0].Color != (Color{0, 0, 1, 1}) {
		t.Errorf("colour default: %+v", st.BoxShadow)
	}
	st = styleOf(t, `p { box-shadow: 1pt 1pt; box-shadow: none }`, "<p>x</p>")
	if st.BoxShadow != nil {
		t.Errorf("none: %+v", st.BoxShadow)
	}
}
