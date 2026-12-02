package text

import "github.com/invopop/amate/internal/css"

// Upright reports whether a character of vertical text stands upright:
// every one with text-orientation: upright, none with sideways, and with
// mixed the scripts and symbols Unicode gives an
// upright vertical orientation (UAX #50, the U, Tu and Tr classes, the
// last two drawn with the font's vertical forms).
func Upright(r rune, o css.TextOrientation) bool {
	switch {
	case o != css.OrientMixed:
		return o == css.OrientUpright
	case r < 0xA7:
		return false
	case r == 0xA7, r == 0xA9, r == 0xAE, r == 0xB1, r >= 0xBC && r <= 0xBE, r == 0xD7, r == 0xF7:
		return true
	case r >= 0x1100 && r <= 0x11FF, // Hangul Jamo
		r >= 0x2460 && r <= 0x24FF, // enclosed alphanumerics
		r >= 0x2500 && r <= 0x27BF, // box drawing, shapes, symbols, dingbats
		r >= 0x2E80 && r <= 0xA4CF, // CJK radicals to Yi
		r >= 0xA960 && r <= 0xA97F, // Hangul Jamo extended A
		r >= 0xAC00 && r <= 0xD7FF, // Hangul syllables, Jamo extended B
		r >= 0xF900 && r <= 0xFAFF, // CJK compatibility ideographs
		r >= 0xFE10 && r <= 0xFE1F, // vertical forms
		r >= 0xFE30 && r <= 0xFE4F, // CJK compatibility forms
		r >= 0xFF00 && r <= 0xFF60, // fullwidth forms
		r >= 0xFFE0 && r <= 0xFFE7,
		r >= 0x1F000 && r <= 0x1FAFF, // emoji and pictographs
		r >= 0x20000 && r <= 0x3FFFD: // ideographs
		return true
	}
	return false
}
