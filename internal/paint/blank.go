package paint

import (
	"unicode"

	"github.com/invopop/merino/internal/layout"
)

// blankGlyphs reports whether every glyph of a run stands for whitespace
// only, so drawing it would change nothing.
func blankGlyphs(gs []layout.PlacedGlyph) bool {
	for _, g := range gs {
		for _, r := range g.Text {
			switch r {
			case 0x200B, 0x200C, 0x200D, 0xFEFF:
				continue
			}
			if !unicode.IsSpace(r) {
				return false
			}
		}
	}
	return true
}
