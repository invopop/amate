package pdf

import (
	"bytes"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/go-text/typesetting/font"
	ot "github.com/go-text/typesetting/font/opentype"

	"github.com/invopop/merino/internal/css"
	"github.com/invopop/merino/internal/text"
)

const sample = "Invoice Nº 2024-001 — Total: €1.620,00 (ÄÖÜ ñ ç) fi @#%&"

func bundledFace(t *testing.T, family string, weight int) *text.Face {
	t.Helper()
	face := text.NewFonts(text.Options{}).Match([]string{family}, weight, css.FontNormal)
	if face == nil {
		t.Fatalf("no face for %s", family)
	}
	return face
}

// usedGlyphs maps the sample's characters through the face's cmap, in
// the order they are first used.
func usedGlyphs(t *testing.T, face *text.Face, s string) ([]uint32, map[uint32]string) {
	t.Helper()
	var used []uint32
	seen, runes := map[uint32]bool{}, map[uint32]string{}
	for _, r := range s {
		gid, ok := face.GoFace().NominalGlyph(r)
		if !ok || seen[uint32(gid)] {
			continue
		}
		seen[uint32(gid)] = true
		used = append(used, uint32(gid))
		runes[uint32(gid)] = string(r)
	}
	if len(used) < 10 {
		t.Fatalf("only %d glyphs found", len(used))
	}
	return used, runes
}

func parseProgram(t *testing.T, program []byte) *font.Face {
	t.Helper()
	ld, err := ot.NewLoader(bytes.NewReader(program))
	if err != nil {
		t.Fatalf("loader: %v", err)
	}
	ft, err := font.NewFont(ld)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return font.NewFace(ft)
}

// flatten samples an outline into closed polylines, leaving out the
// single-point contours some fonts carry (the subsetter drops them: they
// have no area).
func flatten(segs []text.Segment, steps int) [][][2]float64 {
	var all, out [][][2]float64
	var cur [][2]float64
	var p [2]float64
	for _, s := range segs {
		switch s.Op {
		case 0:
			if len(cur) > 0 {
				out = append(out, cur)
			}
			p = s.Pts[0]
			cur = [][2]float64{p}
		case 1:
			p = s.Pts[0]
			cur = append(cur, p)
		case 2:
			for i := 1; i <= steps; i++ {
				u := float64(i) / float64(steps)
				a, b, c := (1-u)*(1-u), 2*u*(1-u), u*u
				cur = append(cur, [2]float64{a*p[0] + b*s.Pts[0][0] + c*s.Pts[1][0], a*p[1] + b*s.Pts[0][1] + c*s.Pts[1][1]})
			}
			p = s.Pts[1]
		case 3:
			for i := 1; i <= steps; i++ {
				u := float64(i) / float64(steps)
				a, b, c, d := (1-u)*(1-u)*(1-u), 3*u*(1-u)*(1-u), 3*u*u*(1-u), u*u*u
				cur = append(cur, [2]float64{a*p[0] + b*s.Pts[0][0] + c*s.Pts[1][0] + d*s.Pts[2][0],
					a*p[1] + b*s.Pts[0][1] + c*s.Pts[1][1] + d*s.Pts[2][1]})
			}
			p = s.Pts[2]
		}
	}
	if len(cur) > 0 {
		out = append(out, cur)
	}
	for _, l := range out {
		for _, q := range l {
			if q != l[0] {
				all = append(all, l)
				break
			}
		}
	}
	return all
}

func distToPolylines(pt [2]float64, lines [][][2]float64) float64 {
	best := math.Inf(1)
	for _, l := range lines {
		for i := range l {
			a, b := l[i], l[(i+1)%len(l)]
			dx, dy := b[0]-a[0], b[1]-a[1]
			u := 0.0
			if l2 := dx*dx + dy*dy; l2 > 0 {
				u = math.Max(0, math.Min(1, ((pt[0]-a[0])*dx+(pt[1]-a[1])*dy)/l2))
			}
			best = math.Min(best, math.Hypot(pt[0]-a[0]-u*dx, pt[1]-a[1]-u*dy))
		}
	}
	return best
}

// outlineDistance is the symmetric distance between two outlines.
func outlineDistance(a, b []text.Segment, steps int) float64 {
	fa, fb := flatten(a, steps), flatten(b, steps)
	if len(fa) == 0 && len(fb) == 0 {
		return 0
	}
	if len(fa) == 0 || len(fb) == 0 {
		return math.Inf(1)
	}
	worst := 0.0
	for _, l := range fa {
		for _, p := range l {
			worst = math.Max(worst, distToPolylines(p, fb))
		}
	}
	for _, l := range fb {
		for _, p := range l {
			worst = math.Max(worst, distToPolylines(p, fa))
		}
	}
	return worst
}

func goOutline(f *font.Face, gid uint16) []text.Segment {
	out, ok := f.GlyphData(font.GID(gid)).(font.GlyphOutline)
	if !ok {
		return nil
	}
	segs := make([]text.Segment, len(out.Segments))
	for i, s := range out.Segments {
		segs[i].Op = uint8(s.Op)
		for j := 0; j < 3; j++ {
			segs[i].Pts[j] = [2]float64{float64(s.Args[j].X), float64(s.Args[j].Y)}
		}
	}
	return segs
}

// checkRoundTrip parses the synthesised program and compares it with the
// source face glyph by glyph. tol is the allowed outline distance in font
// units (rounding to the grid moves points by up to 0.5 on each axis).
func checkRoundTrip(t *testing.T, face *text.Face, used []uint32, runes map[uint32]string, tol float64) *subset {
	t.Helper()
	sub := buildSubset(face, used, runes)
	parsed := parseProgram(t, sub.Program)
	if got := int(parsed.Upem()); got != int(face.Upem()) {
		t.Errorf("upem %d, want %d", got, int(face.Upem()))
	}
	if len(sub.Order) != len(used)+1 || sub.Order[0] != 0 {
		t.Fatalf("order has %d glyphs for %d used", len(sub.Order), len(used))
	}
	for _, g := range used {
		id, ok := sub.GID[g]
		if !ok || sub.Order[id] != g {
			t.Fatalf("glyph %d not mapped consistently", g)
		}
		want := math.Round(face.Advance(g))
		if got := float64(parsed.HorizontalAdvance(font.GID(id))); got != want {
			t.Errorf("glyph %d (%q): advance %v, want %v", g, runes[g], got, want)
		}
		if float64(sub.Advances[id]) != want {
			t.Errorf("glyph %d: subset advance %d, want %v", g, sub.Advances[id], want)
		}
		if d := outlineDistance(face.Outline(g), goOutline(parsed, id), 12); d > tol {
			t.Errorf("glyph %d (%q): outline differs by %.2f units", g, runes[g], d)
		}
		if r := []rune(runes[g]); len(r) == 1 {
			if got, ok := parsed.NominalGlyph(r[0]); !ok || uint16(got) != id {
				t.Errorf("cmap %q → %d (%v), want %d", r[0], got, ok, id)
			}
		}
	}
	return sub
}

func TestSubsetRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		family string
		weight int
	}{{"Liberation Sans", 400}, {"Liberation Serif", 700}, {"Liberation Mono", 400}} {
		face := bundledFace(t, tc.family, tc.weight)
		used, runes := usedGlyphs(t, face, sample)
		sub := checkRoundTrip(t, face, used, runes, 1)
		if len(sub.Program) > len(face.Data)/8 {
			t.Errorf("%s: subset is %d bytes of a %d byte font", tc.family, len(sub.Program), len(face.Data))
		}
		t.Logf("%s %d: %d glyphs, %d bytes (font file %d)", tc.family, tc.weight, len(sub.Order), len(sub.Program), len(face.Data))
	}
}

func TestSubsetDeterministic(t *testing.T) {
	face := bundledFace(t, "Liberation Sans", 400)
	used, runes := usedGlyphs(t, face, sample)
	a, b := buildSubset(face, used, runes), buildSubset(face, used, runes)
	if !bytes.Equal(a.Program, b.Program) {
		t.Error("two builds of the same subset differ")
	}
	if subsetTag(face, a) != subsetTag(face, b) || len(subsetTag(face, a)) != 6 {
		t.Error("subset tag not stable")
	}
}

func TestSubsetEmpty(t *testing.T) {
	face := bundledFace(t, "Liberation Sans", 400)
	sub := buildSubset(face, nil, nil)
	parseProgram(t, sub.Program)
	if len(sub.Order) != 1 {
		t.Errorf("want only .notdef, got %d glyphs", len(sub.Order))
	}
}

// TestSubsetVariable checks that a variable font is embedded at the
// requested instance. It needs a variable font: MERINO_VAR_FONT, or one
// in the font cache that rendering Inter-based documents fills.
func TestSubsetVariable(t *testing.T) {
	var data []byte
	if p := os.Getenv("MERINO_VAR_FONT"); p != "" {
		data, _ = os.ReadFile(p)
	} else if dir, err := os.UserCacheDir(); err == nil {
		files, _ := filepath.Glob(filepath.Join(dir, "merino", "fonts", "*"))
		for _, f := range files {
			b, _ := os.ReadFile(f)
			fs := text.NewFonts(text.Options{})
			if fs.AddFontData("probe", 400, css.FontNormal, b) != nil {
				continue
			}
			if face := fs.Match([]string{"probe"}, 400, css.FontNormal); face != nil && face.Variable && face.HasGlyph('a') {
				data = b
				break
			}
		}
	}
	if data == nil {
		t.Skip("no variable font available")
	}
	instance := func(weight int) *text.Face {
		fs := text.NewFonts(text.Options{})
		if err := fs.AddFontData("V", weight, css.FontNormal, data); err != nil {
			t.Fatal(err)
		}
		return fs.Match([]string{"V"}, weight, css.FontNormal)
	}
	regular, bold := instance(400), instance(700)
	if !bold.Variable {
		t.Skip("font is not variable")
	}
	used, runes := usedGlyphs(t, bold, sample)
	subBold := checkRoundTrip(t, bold, used, runes, 1)
	subRegular := checkRoundTrip(t, regular, used, runes, 1)
	if bytes.Equal(subBold.Program, subRegular.Program) {
		t.Error("bold and regular instances produced the same program")
	}
	t.Logf("variable font of %d bytes → %d (regular) and %d (bold) bytes", len(data), len(subRegular.Program), len(subBold.Program))
}

func TestCubicToQuads(t *testing.T) {
	// A quarter circle of radius 1000 as a cubic.
	const k = 552.2847498
	segs := []text.Segment{
		{Op: 0, Pts: [3][2]float64{{1000, 0}}},
		{Op: 3, Pts: [3][2]float64{{1000, k}, {k, 1000}, {0, 1000}}},
		{Op: 1, Pts: [3][2]float64{{0, 0}}},
	}
	g := makeGlyph(segs, 0.5)
	if len(g.contours) != 1 {
		t.Fatalf("contours: %d", len(g.contours))
	}
	// Rebuild segments from the contour and compare with the cubic.
	c := g.contours[0]
	var quad []text.Segment
	quad = append(quad, text.Segment{Op: 0, Pts: [3][2]float64{{float64(c[0].x), float64(c[0].y)}}})
	for i := 1; i < len(c); i++ {
		if c[i].on {
			quad = append(quad, text.Segment{Op: 1, Pts: [3][2]float64{{float64(c[i].x), float64(c[i].y)}}})
			continue
		}
		next := c[(i+1)%len(c)]
		ex, ey := float64(next.x), float64(next.y)
		if !next.on {
			ex, ey = (float64(c[i].x)+ex)/2, (float64(c[i].y)+ey)/2
		} else {
			i++
		}
		quad = append(quad, text.Segment{Op: 2, Pts: [3][2]float64{{float64(c[i-btoi(next.on)].x), float64(c[i-btoi(next.on)].y)}, {ex, ey}}})
	}
	if d := outlineDistance(segs, quad, 64); d > 1.5 {
		t.Errorf("quadratic approximation is off by %.2f units", d)
	}
	off := 0
	for _, p := range c {
		if !p.on {
			off++
		}
	}
	if off < 2 {
		t.Errorf("expected the cubic to be split, got %d control points", off)
	}
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}
