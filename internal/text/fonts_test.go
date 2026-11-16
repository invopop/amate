package text

import (
	"testing"

	"github.com/invopop/merino/internal/css"
)

func TestSystemFallback(t *testing.T) {
	f := NewFonts(Options{SystemFonts: true})
	face := f.Match([]string{"sans-serif"}, 400, css.FontNormal)
	if face == nil {
		t.Skip("no system fonts")
	}
	t.Logf("sans-serif → %s %d (%d bytes)", face.Family, face.Weight, len(face.Data))
	if !face.HasGlyph('a') {
		t.Errorf("face has no 'a'")
	}
	fb := f.Fallback('ع', 400, css.FontNormal)
	if fb != nil {
		t.Logf("arabic fallback → %s", fb.Family)
	} else {
		t.Logf("no arabic fallback on this host")
	}
}
