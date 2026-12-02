package pdf

import (
	"regexp"
	"testing"
)

// TestGlyphsSkew checks that a synthetic oblique run is drawn with a
// sheared text matrix and an upright one is not.
func TestGlyphsSkew(t *testing.T) {
	face := bundledFace(t, "Liberation Sans", 400)
	gid, _ := face.GoFace().NominalGlyph('x')
	for _, c := range []struct {
		skew float64
		want string
	}{
		{0, `1 0 0 -1 50 100 Tm`},
		{0.2, `1 0 0\.2 -1 50 100 Tm`},
	} {
		out := writeDoc(t, Options{CreationDate: testDate}, func(d *Document) {
			p := d.AddPage(595, 842)
			p.Glyphs(face, 10, Color{A: 1}, []PlacedGlyph{{GID: uint32(gid), X: 50, Y: 100, Text: "x"}}, c.skew)
		})
		if !regexp.MustCompile(c.want).MatchString(out) {
			t.Errorf("skew %v: text matrix %q not found in the content", c.skew, c.want)
		}
	}
}
