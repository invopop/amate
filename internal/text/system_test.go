package text

import (
	"bytes"
	"strings"
	"testing"

	ot "github.com/go-text/typesetting/font/opentype"

	"github.com/invopop/merino/internal/css"
)

// TestSansContext checks which family lists fall back through the sans
// chain: the first of serif and sans-serif in the list decides, and a
// list without either takes the serif chain.
func TestSansContext(t *testing.T) {
	for _, c := range []struct {
		families []string
		sans     bool
	}{
		{[]string{"Inter", "sans-serif"}, true},
		{[]string{"ui-sans-serif", "system-ui", "sans-serif"}, true},
		{[]string{"monospace", "Sans-Serif"}, true},
		{[]string{"Inter"}, false},
		{[]string{"Geist Mono", "monospace"}, false},
		{[]string{"system-ui"}, false},
		{[]string{"serif", "sans-serif"}, false},
		{nil, false},
	} {
		if got := sansContext(c.families); got != c.sans {
			t.Errorf("%v: sans %v, want %v", c.families, got, c.sans)
		}
	}
}

// TestSystemChain checks the installed faces the chains reach for, as
// measured on the production image. It needs that image's fonts: skip
// when Noto Sans Thai is not installed (README, Fonts, says how to point
// fontconfig at a copy).
func TestSystemChain(t *testing.T) {
	f := NewFonts(Options{SystemFonts: true})
	if f.systemFamily("Noto Sans Thai", -1, 400, css.FontNormal) == nil {
		t.Skip("the production image's fonts are not installed")
	}
	sans := []string{"Inter", "sans-serif"}
	serif := []string{"Inter"}
	mono := []string{"Geist Mono", "monospace"}
	for _, c := range []struct {
		r        rune
		families []string
		weight   int
		want     string // family, or alternatives separated by |
	}{
		{'ส', sans, 400, "Noto Sans Thai"},
		{'ส', sans, 700, "Noto Sans Thai"},
		{'ส', serif, 400, "Garuda"},
		{'ส', mono, 700, "Garuda"},
		{'न', sans, 400, "Noto Sans Devanagari"},
		{'न', serif, 400, "Lohit Devanagari"},
		{'ব', sans, 400, "Noto Sans Bengali"},
		{'த', serif, 400, "Lohit Tamil"},
		{'ක', sans, 400, "Noto Sans Sinhala"},
		{'ක', serif, 400, "LKLUG"},
		{'ខ', sans, 400, "Noto Sans Khmer"},
		{'ខ', serif, 400, "Khmer OS"},
		{'ລ', serif, 400, "Noto Serif Lao"},
		{'中', sans, 400, "Baekmuk Gulim|AR PL UMing CN"},
		{'中', serif, 400, "AR PL UMing CN"},
		{'한', sans, 400, "Baekmuk Gulim"},
		{'한', serif, 400, "Baekmuk Batang"},
		{'あ', serif, 400, "AR PL UMing CN"},
		{'ع', sans, 400, "Noto Sans Arabic"},
		{'ع', serif, 400, "Noto Naskh Arabic"},
		{'ع', serif, 700, "Noto Naskh Arabic"},
		{'א', sans, 400, "Liberation Sans"},
		{'א', serif, 400, "Liberation Serif"},
		{'✓', sans, 400, "OpenSymbol"},
		{'✓', serif, 400, "OpenSymbol"},
		{'→', serif, 400, "Liberation Serif"},
		{'🎉', serif, 400, "Noto Emoji"},
	} {
		st := css.FontNormal
		fb := f.Fallback(c.r, c.families, c.weight, st)
		if fb == nil {
			t.Errorf("%c in %v: no fallback", c.r, c.families)
			continue
		}
		ok := false
		for _, w := range strings.Split(c.want, "|") {
			if strings.EqualFold(fb.Family, w) {
				ok = true
			}
		}
		if !ok {
			t.Errorf("%c in %v: fallback %s, want %s", c.r, c.families, fb.Family, c.want)
		}
		if !fb.HasGlyph(c.r) {
			t.Errorf("%c in %v: %s has no glyph for it", c.r, c.families, fb.Family)
		}
		if c.weight == 700 && fb.Weight != 700 {
			t.Errorf("%c in %v at 700: got weight %d", c.r, c.families, fb.Weight)
		}
	}
	// A script the reference has no font for still gets any installed
	// face that covers it, rather than a missing-glyph box.
	if fb := f.Fallback('ქ', sans, 400, css.FontNormal); fb == nil || !fb.HasGlyph('ქ') {
		t.Errorf("georgian: fallback %+v, want an installed face with the glyph", fb)
	}
}

// TestPostScriptName reads a font's own PostScript name, which names
// the embedded font in the PDF as the reference does; the installed
// fonts whose names differ from their family (Baekmuk-Gulim, UMingCN)
// need the production image's fonts.
func TestPostScriptName(t *testing.T) {
	data, err := BundledFont("LiberationSans-Bold.ttf")
	if err != nil {
		t.Fatal(err)
	}
	ld, err := ot.NewLoader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if got := postScriptName(ld); got != "LiberationSans-Bold" {
		t.Errorf("bundled: got %q, want LiberationSans-Bold", got)
	}
	f := NewFonts(Options{SystemFonts: true})
	if f.systemFamily("Baekmuk Gulim", -1, 400, css.FontNormal) == nil {
		t.Skip("the production image's fonts are not installed")
	}
	for _, c := range []struct {
		family string
		weight int
		want   string
	}{
		{"Baekmuk Gulim", 400, "Baekmuk-Gulim"},
		{"AR PL UMing CN", 400, "UMingCN"},
		{"Garuda", 700, "Garuda-Bold"},
		{"Lohit Devanagari", 400, "Lohit-Devanagari"},
		{"OpenSymbol", 400, "OpenSymbol"},
	} {
		face := f.systemFamily(c.family, -1, c.weight, css.FontNormal)
		if face == nil {
			t.Errorf("%s: not found", c.family)
			continue
		}
		if face.PostScriptName() != c.want {
			t.Errorf("%s: PostScript name %q, want %q", c.family, face.PostScriptName(), c.want)
		}
	}
}
