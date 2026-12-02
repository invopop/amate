package text

import (
	"testing"

	"github.com/invopop/amate/internal/css"
)

func TestUpright(t *testing.T) {
	for _, tc := range []struct {
		r    rune
		o    css.TextOrientation
		want bool
	}{
		{'国', css.OrientMixed, true},
		{'か', css.OrientMixed, true},
		{'한', css.OrientMixed, true},
		{'「', css.OrientMixed, true},
		{'（', css.OrientMixed, true},
		{'A', css.OrientMixed, false},
		{'1', css.OrientMixed, false},
		{'ｱ', css.OrientMixed, false}, // halfwidth katakana is turned
		{'A', css.OrientUpright, true},
		{'国', css.OrientSideways, false},
	} {
		if got := Upright(tc.r, tc.o); got != tc.want {
			t.Errorf("Upright(%q, %d) = %v, want %v", tc.r, tc.o, got, tc.want)
		}
	}
}

// TestShapeVerticalUpright checks that an upright glyph of vertical text
// advances a full em while a turned one keeps its own advance.
func TestShapeVerticalUpright(t *testing.T) {
	f := NewFonts(Options{})
	shape := func(o css.TextOrientation) float64 {
		var adv float64
		for _, r := range f.Shape(Item{Text: []rune("i"), Families: []string{"sans-serif"}, Weight: 400, Size: 10, Vertical: true, Orientation: o}) {
			adv += r.Advance
		}
		return adv
	}
	if a := shape(css.OrientUpright); a != 10 {
		t.Errorf("upright i advances %.2f, want 10", a)
	}
	if a := shape(css.OrientMixed); a >= 5 {
		t.Errorf("turned i advances %.2f, want its own narrow advance", a)
	}
}
