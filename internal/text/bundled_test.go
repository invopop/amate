package text

import (
	"testing"

	"github.com/invopop/merino/internal/css"
)

// TestBundledFallback checks the bundled fallback order: a symbol
// Liberation has keeps it, Arabic goes to Noto Sans Arabic and an emoji
// to Noto Emoji, the last resort.
func TestBundledFallback(t *testing.T) {
	f := NewFonts(Options{})
	for _, c := range []struct {
		r    rune
		want string
	}{
		{'→', "Liberation Sans"},
		{'€', "Liberation Sans"},
		{'ع', "Noto Sans Arabic"},
		{'🎉', "Noto Emoji"},
		{'☕', "Noto Emoji"},
	} {
		fb := f.Fallback(c.r, []string{"Inter", "sans-serif"}, 400, css.FontNormal)
		if fb == nil || fb.Family != c.want {
			t.Errorf("%c: fallback %+v, want %s", c.r, fb, c.want)
		}
	}
	if n := len(loadBundled()); n != 15 {
		t.Errorf("%d bundled faces, want 15", n)
	}
}
