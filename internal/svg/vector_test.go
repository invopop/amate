package svg

import (
	"bytes"
	"fmt"
	"math"
	"os"
	"strings"
	"testing"

	"github.com/invopop/merino/internal/pdf"
	"github.com/invopop/merino/internal/text"
)

// recorder is a canvas that keeps what was drawn.
type recorder struct {
	glyphs []pdf.PlacedGlyph
	log    []string
	paths  []recorded
	clips  []recorded
	depth  int
}

type recorded struct {
	ops     []pdf.PathOp
	style   pdf.PathStyle
	evenOdd bool
}

func (r *recorder) Save()    { r.depth++; r.log = append(r.log, "save") }
func (r *recorder) Restore() { r.depth--; r.log = append(r.log, "restore") }
func (r *recorder) ClipRect(x, y, w, h float64) {
	r.log = append(r.log, fmt.Sprintf("cliprect %g %g %g %g", x, y, w, h))
}
func (r *recorder) ClipPathRule(ops []pdf.PathOp, evenOdd bool) {
	r.log = append(r.log, "clip")
	r.clips = append(r.clips, recorded{ops: ops, evenOdd: evenOdd})
}
func (r *recorder) DrawPath(ops []pdf.PathOp, st pdf.PathStyle) {
	r.log = append(r.log, "path")
	r.paths = append(r.paths, recorded{ops: ops, style: st})
}
func (r *recorder) Transform(a, b, c, d, e, f float64) {
	r.log = append(r.log, fmt.Sprintf("transform %g %g %g %g %g %g", a, b, c, d, e, f))
}
func (r *recorder) Glyphs(_ *text.Face, size float64, _ pdf.Color, glyphs []pdf.PlacedGlyph, _ float64) {
	r.log = append(r.log, fmt.Sprintf("glyphs %d at %g", len(glyphs), size))
	r.glyphs = append(r.glyphs, glyphs...)
}

func render(t *testing.T, src string, x, y, w, h float64) *recorder {
	t.Helper()
	im, err := Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	rec := &recorder{}
	if err := im.paint(rec, x, y, w, h); err != nil {
		t.Fatalf("paint: %v", err)
	}
	if rec.depth != 0 {
		t.Fatalf("unbalanced save/restore: %v", rec.log)
	}
	return rec
}

func opsString(ops []pdf.PathOp) string {
	var b strings.Builder
	for _, o := range ops {
		b.WriteByte(o.Op)
		for j := 0; j < opPoints(o.Op); j++ {
			fmt.Fprintf(&b, " %.4g,%.4g", o.Pts[j][0], o.Pts[j][1])
		}
		b.WriteByte(' ')
	}
	return strings.TrimSpace(b.String())
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-6 }

func wantColor(t *testing.T, got *pdf.Color, r, g, b, a float64) {
	t.Helper()
	if got == nil {
		t.Fatalf("no colour, want %g %g %g %g", r, g, b, a)
	}
	if !near(got.R, r) || !near(got.G, g) || !near(got.B, b) || !near(got.A, a) {
		t.Fatalf("colour %+v, want %g %g %g %g", *got, r, g, b, a)
	}
}

func TestParsePath(t *testing.T) {
	cases := []struct{ name, d, want string }{
		{"absolute", "M10 20 L30 40 Z", "M 10,20 L 30,40 Z"},
		{"relative qr module", "M4,4h10v10h-10z", "M 4,4 L 14,4 L 14,14 L 4,14 Z"},
		{"implicit lineto after moveto", "M1 2 3 4 5 6", "M 1,2 L 3,4 L 5,6"},
		{"implicit relative lineto", "m1 2 3 4", "M 1,2 L 4,6"},
		{"compact numbers", "M.5.5-1-1L1e1-2", "M 0.5,0.5 L -1,-1 L 10,-2"},
		{"H and V", "M1 1H5V7h-2v-1", "M 1,1 L 5,1 L 5,7 L 3,7 L 3,6"},
		{"cubic repeats", "M0 0C1 1 2 2 3 3 4 4 5 5 6 6", "M 0,0 C 1,1 2,2 3,3 C 4,4 5,5 6,6"},
		{"smooth cubic reflects", "M0 0C0 1 2 3 4 4S7 8 9 9", "M 0,0 C 0,1 2,3 4,4 C 6,5 7,8 9,9"},
		{"smooth without previous curve", "M1 1S2 2 3 3", "M 1,1 C 1,1 2,2 3,3"},
		{"quadratic to cubic", "M0 0Q3 0 3 3", "M 0,0 C 2,0 3,1 3,3"},
		{"smooth quadratic", "M0 0Q3 0 3 3T6 6", "M 0,0 C 2,0 3,1 3,3 C 3,5 4,6 6,6"},
		{"new subpath after close", "M1 1h2v2zl5 5", "M 1,1 L 3,1 L 3,3 Z M 1,1 L 6,6"},
		{"relative after close uses start", "M1 1h2zm4 0h1", "M 1,1 L 3,1 Z M 5,1 L 6,1"},
		{"error keeps what came before", "M1 1L2 2L3 X 9 9", "M 1,1 L 2,2"},
		{"must start with moveto", "L1 1", ""},
		{"zero radius arc is a line", "M0 0A0 5 0 0 1 4 4", "M 0,0 L 4,4"},
	}
	for _, c := range cases {
		if got := opsString(parsePath(c.d)); got != c.want {
			t.Errorf("%s: %q\n got  %s\n want %s", c.name, c.d, got, c.want)
		}
	}
}

func TestArc(t *testing.T) {
	// Half circle of radius 10 around (10, 0), flags glued to the numbers.
	for _, d := range []string{"M0 0A10 10 0 0 1 20 0", "M0,0a10,10,0,0120,0"} {
		ops := parsePath(d)
		if len(ops) != 3 || ops[1].Op != 'C' || ops[2].Op != 'C' {
			t.Fatalf("%q: got %s", d, opsString(ops))
		}
		// Sweep flag 1 in a y-down space goes through the top: (10, -10).
		if mid := ops[1].Pts[2]; !near(mid[0], 10) || !near(mid[1], -10) {
			t.Errorf("%q: midpoint %v, want (10,-10)", d, mid)
		}
		if end := ops[2].Pts[2]; end != [2]float64{20, 0} {
			t.Errorf("%q: end %v", d, end)
		}
		// Control points of a quarter circle sit kappa·r along the tangent.
		if c1 := ops[1].Pts[0]; !near(c1[0], 0) || math.Abs(c1[1]+10*kappa) > 1e-3 {
			t.Errorf("%q: first control %v", d, c1)
		}
	}
	// Radii too small are scaled up to span the endpoints.
	ops := parsePath("M0 0A1 1 0 0 0 20 0")
	if mid := ops[1].Pts[2]; !near(mid[0], 10) || !near(mid[1], 10) {
		t.Errorf("scaled arc midpoint %v, want (10,10)", mid)
	}
	// Large arc: three quarters of a circle needs three segments.
	if n := len(parsePath("M10 0A10 10 0 1 1 0 -10")); n != 4 {
		t.Errorf("large arc: %d ops, want 4", n)
	}
}

func TestParseTransform(t *testing.T) {
	cases := []struct {
		in   string
		x, y float64 // image of (1, 2)
	}{
		{"translate(10 20)", 11, 22},
		{"translate(10)", 11, 2},
		{"scale(2)", 2, 4},
		{"scale(2,3)", 2, 6},
		{"rotate(90)", -2, 1},
		{"rotate(90, 1, 2)", 1, 2},
		{"matrix(1 0 0 1 5 6)", 6, 8},
		{"skewX(45)", 3, 2},
		{"skewY(45)", 1, 3},
		{"translate(10,0) scale(2)", 12, 4},
		{"scale(2),translate(10,0)", 22, 4},
	}
	for _, c := range cases {
		x, y := parseTransform(c.in).apply(1, 2)
		if !near(x, c.x) || !near(y, c.y) {
			t.Errorf("%s: (%g, %g), want (%g, %g)", c.in, x, y, c.x, c.y)
		}
	}
}

const qr = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE svg PUBLIC "-//W3C//DTD SVG 1.1//EN" "http://www.w3.org/Graphics/SVG/1.1/DTD/svg11.dtd">
<svg xmlns="http://www.w3.org/2000/svg" version="1.1" viewBox="0 0 40 40" stroke="none">
	<rect width="40" height="40" fill="#FFFFFF"/>
	<path d="M4,4h10v10h-10z M24,4h10v10h-10z M14,14h10v10h-10z" fill="#000000"/>
</svg>`

func TestPaintQR(t *testing.T) {
	im, err := Parse([]byte(qr))
	if err != nil {
		t.Fatal(err)
	}
	if im.W != 30 || im.H != 30 {
		t.Errorf("intrinsic size %gx%g, want 30x30 (viewBox px to pt)", im.W, im.H)
	}
	rec := render(t, qr, 100, 200, 80, 80)
	want := []string{"save", "cliprect 100 200 80 80", "path", "path", "restore"}
	if strings.Join(rec.log, "|") != strings.Join(want, "|") {
		t.Fatalf("log %v, want %v", rec.log, want)
	}
	bg, mods := rec.paths[0], rec.paths[1]
	if got := opsString(bg.ops); got != "M 100,200 L 180,200 L 180,280 L 100,280 Z" {
		t.Errorf("background %s", got)
	}
	wantColor(t, bg.style.Fill, 1, 1, 1, 1)
	wantColor(t, mods.style.Fill, 0, 0, 0, 1)
	if bg.style.Stroke != nil || mods.style.Stroke != nil {
		t.Error("stroke=none on the root must not stroke")
	}
	if got := opsString(mods.ops[:5]); got != "M 108,208 L 128,208 L 128,228 L 108,228 Z" {
		t.Errorf("first module %s", got)
	}
	if len(mods.ops) != 15 {
		t.Errorf("%d ops, want 15", len(mods.ops))
	}
}

func TestPreserveAspectRatio(t *testing.T) {
	src := func(par string) string {
		return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="10 10 20 10" ` + par + `><rect x="10" y="10" width="20" height="10"/></svg>`
	}
	cases := []struct{ par, want string }{
		// 20x10 into 100x100: scale 5, centred vertically.
		{``, "M 0,25 L 100,25 L 100,75 L 0,75 Z"},
		{`preserveAspectRatio="xMidYMid meet"`, "M 0,25 L 100,25 L 100,75 L 0,75 Z"},
		{`preserveAspectRatio="xMinYMin"`, "M 0,0 L 100,0 L 100,50 L 0,50 Z"},
		{`preserveAspectRatio="xMaxYMax meet"`, "M 0,50 L 100,50 L 100,100 L 0,100 Z"},
		{`preserveAspectRatio="none"`, "M 0,0 L 100,0 L 100,100 L 0,100 Z"},
		// slice: scale 10, overflowing horizontally (and clipped).
		{`preserveAspectRatio="xMidYMid slice"`, "M -50,0 L 150,0 L 150,100 L -50,100 Z"},
		{`preserveAspectRatio="xMinYMid slice"`, "M 0,0 L 200,0 L 200,100 L 0,100 Z"},
	}
	for _, c := range cases {
		rec := render(t, src(c.par), 0, 0, 100, 100)
		if got := opsString(rec.paths[0].ops); got != c.want {
			t.Errorf("%s:\n got  %s\n want %s", c.par, got, c.want)
		}
	}
}

func TestSizeWithoutViewBox(t *testing.T) {
	src := `<svg xmlns="http://www.w3.org/2000/svg" width="200" height="100"><rect width="100%" height="50%"/></svg>`
	im, err := Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if im.W != 150 || im.H != 75 {
		t.Errorf("size %gx%g, want 150x75", im.W, im.H)
	}
	rec := render(t, src, 0, 0, 150, 75)
	if got := opsString(rec.paths[0].ops); got != "M 0,0 L 150,0 L 150,37.5 L 0,37.5 Z" {
		t.Errorf("got %s", got)
	}
}

func TestShapes(t *testing.T) {
	src := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100">
		<rect x="10" y="10" width="20" height="10" rx="2"/>
		<circle cx="50" cy="50" r="10"/>
		<ellipse cx="50" cy="50" rx="20" ry="5"/>
		<line x1="0" y1="0" x2="10" y2="10" stroke="red"/>
		<polyline points="0,0 10,0 10,10" fill="none" stroke="blue"/>
		<polygon points="0,0 10,0 10,10"/>
		<rect width="0" height="10"/>
		<text x="0" y="10">ignored</text>
	</svg>`
	rec := render(t, src, 0, 0, 100, 100)
	if len(rec.paths) != 6 {
		t.Fatalf("%d paths, want 6", len(rec.paths))
	}
	rr := rec.paths[0].ops
	if rr[0].Pts[0] != [2]float64{12, 10} || rr[1].Pts[0] != [2]float64{28, 10} || rr[2].Op != 'C' || rr[2].Pts[2] != [2]float64{30, 12} {
		t.Errorf("rounded rect %s", opsString(rr))
	}
	if got := opsString(rec.paths[1].ops[:2]); got != "M 60,50 C 60,55.52 55.52,60 50,60" {
		t.Errorf("circle %s", got)
	}
	if x0, y0, x1, y1, _ := bounds(rec.paths[2].ops); x0 != 30 || y0 != 45 || x1 != 70 || y1 != 55 {
		t.Errorf("ellipse bounds %g %g %g %g", x0, y0, x1, y1)
	}
	if got := opsString(rec.paths[3].ops); got != "M 0,0 L 10,10" {
		t.Errorf("line %s", got)
	}
	wantColor(t, rec.paths[3].style.Stroke, 1, 0, 0, 1)
	if got := opsString(rec.paths[4].ops); got != "M 0,0 L 10,0 L 10,10" {
		t.Errorf("polyline %s", got)
	}
	if rec.paths[4].style.Fill != nil {
		t.Error("polyline fill=none filled")
	}
	if got := opsString(rec.paths[5].ops); got != "M 0,0 L 10,0 L 10,10 Z" {
		t.Errorf("polygon %s", got)
	}
	im, _ := Parse([]byte(src))
	if got := strings.Join(im.Unsupported(), ","); got != "text" {
		t.Errorf("unsupported %q, want text (no shaper given)", got)
	}
}

func TestStyles(t *testing.T) {
	src := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10">
		<style>/* c */ .a { fill: #ff0000; } path.b, #c { fill: rgb(0, 0, 255) !important }
			@media print { .a { fill: black } }
			g > .a { fill: black }</style>
		<g fill="green" stroke="#000" stroke-width="2" stroke-linecap="round" stroke-linejoin="bevel"
		   stroke-dasharray="1, 2 3" stroke-dashoffset="1" fill-rule="evenodd" opacity="0.5">
			<path d="M0 0h1"/>
			<path class="a" d="M0 0h1" stroke="none"/>
			<path class="a b" d="M0 0h1" fill-opacity=".5" stroke-opacity="0.2"/>
			<path id="c" fill="white" style="fill:yellow; fill-rule: nonzero; stroke-miterlimit:2" d="M0 0h1" stroke-linejoin="miter" stroke-dasharray="none"/>
			<path d="M0 0h1" fill="currentColor" stroke="none"/>
			<g color="#00f" style="opacity:0.5"><path d="M0 0h1" fill="currentColor" stroke="none"/></g>
			<path d="M0 0h1" display="none"/>
			<path d="M0 0h1" style="display:none"/>
			<path d="M0 0h1" visibility="hidden"/>
			<path d="M0 0h1" fill="none" stroke="none"/>
		</g>
	</svg>`
	rec := render(t, src, 0, 0, 20, 20) // scale 2
	if len(rec.paths) != 6 {
		t.Fatalf("%d paths, want 6", len(rec.paths))
	}
	p := rec.paths[0].style
	wantColor(t, p.Fill, 0, 0.5, 0, 0.5)
	wantColor(t, p.Stroke, 0, 0, 0, 0.5)
	if !p.EvenOdd || p.Width != 4 || p.Cap != pdf.CapRound || p.Join != pdf.JoinBevel || p.MiterLimit != 4 {
		t.Errorf("inherited stroke style %+v", p)
	}
	if fmt.Sprint(p.Dash) != "[2 4 6 2 4 6]" || p.DashPhase != 2 {
		t.Errorf("dash %v phase %g", p.Dash, p.DashPhase)
	}
	p = rec.paths[1].style
	wantColor(t, p.Fill, 1, 0, 0, 0.5)
	if p.Stroke != nil {
		t.Error("stroke=none stroked")
	}
	p = rec.paths[2].style
	wantColor(t, p.Fill, 0, 0, 1, 0.25)
	wantColor(t, p.Stroke, 0, 0, 0, 0.1)
	p = rec.paths[3].style
	wantColor(t, p.Fill, 1, 1, 0, 0.5) // style attribute beats the #c rule and the attribute
	if p.EvenOdd || p.Join != pdf.JoinMiter || p.MiterLimit != 2 || p.Dash != nil {
		t.Errorf("overrides %+v", p)
	}
	wantColor(t, rec.paths[4].style.Fill, 0, 0, 0, 0.5)
	wantColor(t, rec.paths[5].style.Fill, 0, 0, 1, 0.25)
}

func TestUseDefsAndTransforms(t *testing.T) {
	src := `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" viewBox="0 0 100 100">
		<defs>
			<rect id="sq" width="10" height="10"/>
			<g id="pair" fill="red"><use xlink:href="#sq"/><use href="#sq" x="20"/></g>
			<symbol id="sym"><rect width="1" height="1"/></symbol>
			<g id="loop"><use href="#loop"/></g>
		</defs>
		<use xlink:href="#sq" x="5" y="6" fill="blue"/>
		<g transform="translate(50 50) scale(2)"><use href="#pair" transform="rotate(90)"/></g>
		<use href="#sym" x="3" y="4"/>
		<use href="#missing"/>
		<use href="#loop"/>
	</svg>`
	rec := render(t, src, 0, 0, 100, 100)
	if len(rec.paths) != 4 {
		t.Fatalf("%d paths, want 4", len(rec.paths))
	}
	if got := opsString(rec.paths[0].ops); got != "M 5,6 L 15,6 L 15,16 L 5,16 Z" {
		t.Errorf("use with x/y: %s", got)
	}
	wantColor(t, rec.paths[0].style.Fill, 0, 0, 1, 1)
	// translate(50,50)·scale(2)·rotate(90): (x, y) → (50 − 2y, 50 + 2x).
	if got := opsString(rec.paths[1].ops); got != "M 50,50 L 50,70 L 30,70 L 30,50 Z" {
		t.Errorf("nested transforms: %s", got)
	}
	if got := opsString(rec.paths[2].ops); got != "M 50,90 L 50,110 L 30,110 L 30,90 Z" {
		t.Errorf("second use in group: %s", got)
	}
	wantColor(t, rec.paths[2].style.Fill, 1, 0, 0, 1)
	if got := opsString(rec.paths[3].ops); got != "M 3,4 L 4,4 L 4,5 L 3,5 Z" {
		t.Errorf("symbol: %s", got)
	}
}

func TestStrokeWidthScales(t *testing.T) {
	src := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10">
		<g transform="scale(3)"><line x2="1" stroke="black" stroke-width="0.5"/></g></svg>`
	rec := render(t, src, 0, 0, 20, 20)
	if w := rec.paths[0].style.Width; !near(w, 3) {
		t.Errorf("width %g, want 0.5 × 3 × 2", w)
	}
}

func TestGradientFallsBackToFirstStop(t *testing.T) {
	src := `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" viewBox="0 0 10 10">
		<linearGradient id="base"><stop offset="0" stop-color="#ff0000" stop-opacity="0.5"/><stop offset="1" stop-color="blue"/></linearGradient>
		<radialGradient id="ref" xlink:href="#base"/>
		<linearGradient id="styled"><stop style="stop-color:#00ff00"/></linearGradient>
		<rect width="1" height="1" fill="url(#base)"/>
		<rect width="1" height="1" fill="url(#ref)"/>
		<rect width="1" height="1" style="fill:url('#styled')"/>
		<rect width="1" height="1" fill="url(#nope) blue"/>
		<rect width="1" height="1" fill="url(#nope)"/>
	</svg>`
	rec := render(t, src, 0, 0, 10, 10)
	if len(rec.paths) != 4 {
		t.Fatalf("%d paths, want 4 (unresolved reference without fallback paints nothing)", len(rec.paths))
	}
	wantColor(t, rec.paths[0].style.Fill, 1, 0, 0, 0.5)
	wantColor(t, rec.paths[1].style.Fill, 1, 0, 0, 0.5)
	wantColor(t, rec.paths[2].style.Fill, 0, 1, 0, 1)
	wantColor(t, rec.paths[3].style.Fill, 0, 0, 1, 1)
	im, _ := Parse([]byte(src))
	if got := strings.Join(im.Unsupported(), ","); got != "gradient" {
		t.Errorf("unsupported %q", got)
	}
}

func TestClipPath(t *testing.T) {
	src := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100">
		<clipPath id="r"><rect x="10" y="10" width="20" height="20"/></clipPath>
		<clipPath id="p" transform="translate(1,1)"><path d="M0 0h5v5z" clip-rule="evenodd"/><circle r="0"/></clipPath>
		<clipPath id="bb" clipPathUnits="objectBoundingBox"><rect width="0.5" height="1"/></clipPath>
		<g clip-path="url(#r)" transform="translate(100,0)"><rect width="50" height="50"/></g>
		<rect width="50" height="50" style="clip-path:url(#p)"/>
		<rect x="20" y="40" width="40" height="10" clip-path="url(#bb)"/>
		<rect width="1" height="1" clip-path="url(#none)"/>
	</svg>`
	rec := render(t, src, 0, 0, 200, 200) // scale 2
	want := "save|cliprect 0 0 200 200|save|clip|path|restore|save|clip|path|restore|save|clip|path|restore|path|restore"
	if got := strings.Join(rec.log, "|"); got != want {
		t.Fatalf("log\n got  %s\n want %s", got, want)
	}
	// The clip path lives in the user space of the clipped element.
	if got := opsString(rec.clips[0].ops); got != "M 220,20 L 260,20 L 260,60 L 220,60 Z" {
		t.Errorf("rect clip %s", got)
	}
	if rec.clips[0].evenOdd {
		t.Error("rect clip should be nonzero")
	}
	if got := opsString(rec.clips[1].ops); got != "M 2,2 L 12,2 L 12,12 Z" || !rec.clips[1].evenOdd {
		t.Errorf("path clip %s evenodd=%v", got, rec.clips[1].evenOdd)
	}
	if got := opsString(rec.clips[2].ops); got != "M 40,80 L 80,80 L 80,100 L 40,100 Z" {
		t.Errorf("bounding box clip %s", got)
	}
}

func TestNestedSVG(t *testing.T) {
	src := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100">
		<svg x="10" y="20" width="40" height="40" viewBox="0 0 4 4"><rect width="4" height="2"/></svg>
		<svg x="5" y="5"><rect width="1" height="1"/></svg>
	</svg>`
	rec := render(t, src, 0, 0, 100, 100)
	if got := opsString(rec.paths[0].ops); got != "M 10,20 L 50,20 L 50,40 L 10,40 Z" {
		t.Errorf("viewBox viewport: %s", got)
	}
	if got := opsString(rec.paths[1].ops); got != "M 5,5 L 6,5 L 6,6 L 5,6 Z" {
		t.Errorf("offset viewport: %s", got)
	}
}

func TestParseErrors(t *testing.T) {
	for _, src := range []string{``, `not xml at all`, `<html><body/></html>`, `<svg><g></svg`} {
		if im, err := Parse([]byte(src)); err == nil && src != `<svg><g></svg` {
			t.Errorf("%q: parsed as %+v", src, im)
		}
	}
	im, err := Parse([]byte(`<svg viewBox="0 0 1 1"/>`))
	if err != nil {
		t.Fatal(err)
	}
	if err := im.paint(&recorder{}, 0, 0, 0, 10); err == nil {
		t.Error("empty rectangle should be an error")
	}
}

func TestGOBLLogo(t *testing.T) {
	data, err := os.ReadFile("testdata/gobl-logo.svg")
	if err != nil {
		t.Fatal(err)
	}
	im, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	// viewBox 0 0 180.6 218.8, no width/height: px to pt.
	if !near(im.W, 180.6*0.75) || !near(im.H, 218.8*0.75) {
		t.Errorf("size %gx%g", im.W, im.H)
	}
	if u := im.Unsupported(); len(u) != 0 {
		t.Errorf("unsupported features %v", u)
	}
	// Painted into a box wider than the logo: centred, aspect kept.
	const x, y, w, h = 100, 700, 40, 21.88
	rec := &recorder{}
	if err := im.paint(rec, x, y, w, h); err != nil {
		t.Fatal(err)
	}
	// The cube, the letters G, O and B, and the L polygon.
	if len(rec.paths) != 5 {
		t.Fatalf("%d paths, want 5", len(rec.paths))
	}
	scale := h / 218.8
	left := x + (w-180.6*scale)/2
	var x0, y0, x1, y1 float64
	first := true
	curves := 0
	for _, p := range rec.paths {
		wantColor(t, p.style.Fill, 0, 0, 0, 1)
		if p.style.Stroke != nil || p.style.EvenOdd {
			t.Errorf("unexpected style %+v", p.style)
		}
		for _, o := range p.ops {
			if o.Op == 'C' {
				curves++
			}
		}
		a, b, c, d, _ := bounds(p.ops)
		if first {
			x0, y0, x1, y1, first = a, b, c, d, false
			continue
		}
		x0, y0, x1, y1 = math.Min(x0, a), math.Min(y0, b), math.Max(x1, c), math.Max(y1, d)
	}
	if curves != 46 {
		t.Errorf("%d curves, want 46", curves)
	}
	// The artwork touches the viewBox edges on the right and bottom.
	const eps = 0.02
	if x0 < left-eps || y0 < y-eps || math.Abs(x1-(left+180.6*scale)) > eps || math.Abs(y1-(y+h)) > eps {
		t.Errorf("bounds %g,%g – %g,%g outside %g,%g – %g,%g", x0, y0, x1, y1, left, float64(y), left+180.6*scale, float64(y+h))
	}
	// The last element is the "L" polygon.
	last := rec.paths[4].ops
	if len(last) != 7 || last[6].Op != 'Z' {
		t.Errorf("polygon %s", opsString(last))
	}
}

// TestPaintPDF draws through the real page and checks the operators.
func TestPaintPDF(t *testing.T) {
	src := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10">
		<clipPath id="c"><path d="M0 0h10v10h-10z M2 2h6v6h-6z" clip-rule="evenodd"/></clipPath>
		<path d="M0 0h10v10h-10z M2 2h6v6h-6z" fill-rule="evenodd" fill="#f00"/>
		<g clip-path="url(#c)"><circle cx="5" cy="5" r="4" fill="none" stroke="#00f" stroke-width="1"
			stroke-linecap="round" stroke-linejoin="round" stroke-dasharray="2 1" fill-opacity="0.5"/></g>
		<rect width="5" height="5" fill="#0f0" fill-opacity="0.5" stroke="#000" stroke-width="0.1"/>
	</svg>`
	im, err := Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	doc := pdf.New(pdf.Options{})
	page := doc.AddPage(200, 200)
	if err := im.Paint(page, 50, 50, 100, 100); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := doc.Write(&buf); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, want := range []string{
		"50 50 100 100 re W n\n", // clip to the target
		"1 0 0 rg\n",
		"50 50 100 100 re\n70 70 60 60 re\nf*\n", // even-odd fill, rectangles as re
		"70 70 60 60 re\nW* n\n",                 // even-odd clip
		"1 J\n", "1 j\n",                         // round cap and join
		"4 M\n",         // SVG's default miter limit
		"[20 10] 0 d\n", // dashes scaled to the page
		"10 w\n",
		"h\nS\n",
		"/GS50 gs\n", // fill at half opacity, painted apart from the opaque stroke
	} {
		if !strings.Contains(out, want) {
			t.Errorf("content stream lacks %q", want)
		}
	}
	if strings.Contains(out, "/Subtype /Image") {
		t.Error("vector output must not embed a bitmap")
	}
	q, Q := 0, 0
	for _, line := range strings.Split(out, "\n") {
		switch line {
		case "q":
			q++
		case "Q":
			Q++
		}
	}
	if q != Q || q != 4 {
		t.Errorf("q/Q: %d vs %d, want 4 each", q, Q)
	}
	// The half-transparent fill must not leak past the image: the page
	// goes back to opaque for whatever is drawn next.
	page.FillRect(0, 0, 1, 1, pdf.Color{A: 1})
	buf.Reset()
	if err := doc.Write(&buf); err != nil {
		t.Fatal(err)
	}
	out = buf.String()
	if !strings.Contains(out[strings.LastIndex(out, "/GS50 gs"):], "/GS100 gs") {
		t.Error("alpha not reset after a translucent fill")
	}
	if t.Failed() {
		t.Log(out)
	}
}

// fakeShaper gives every rune a 10-unit glyph at the requested size so
// text geometry can be checked without fonts.
type fakeShaper struct{}

func (fakeShaper) Shape(s string, _ []string, _ int, _ bool, size float64) []ShapedRun {
	run := ShapedRun{Face: &text.Face{}}
	for i, r := range []rune(s) {
		run.Glyphs = append(run.Glyphs, pdf.PlacedGlyph{GID: uint32(r), X: float64(i) * size / 2, Text: string(r)})
	}
	run.Advance = float64(len([]rune(s))) * size / 2
	return []ShapedRun{run}
}

// TestText checks <text> placement: the baseline at y, text-anchor
// shifting the start, tspans continuing the line or starting a new one
// at their own x, whitespace collapsed, and the viewBox transform applied.
func TestText(t *testing.T) {
	src := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 50">
		<text x="10" y="20" font-size="10">ab <tspan font-weight="bold">cd</tspan></text>
		<text x="50" y="40" font-size="10" text-anchor="middle">xyz</text>
		<text x="0" y="10" font-size="10"><tspan x="5" y="30">p</tspan></text>
	</svg>`
	im, err := Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	im.Shaper = fakeShaper{}
	rec := &recorder{}
	if err := im.paint(rec, 0, 0, 200, 100); err != nil {
		t.Fatal(err)
	}
	if len(im.Unsupported()) != 0 {
		t.Errorf("unsupported %v with a shaper", im.Unsupported())
	}
	// "ab " then "cd": a, b, space at 10, 15, 20; c, d continue at 25, 30.
	want := []struct{ x, y float64 }{{10, 20}, {15, 20}, {20, 20}, {25, 20}, {30, 20}, {42.5, 40}, {47.5, 40}, {52.5, 40}, {5, 30}}
	if len(rec.glyphs) != len(want) {
		t.Fatalf("%d glyphs, want %d: %v", len(rec.glyphs), len(want), rec.log)
	}
	for i, w := range want {
		if g := rec.glyphs[i]; g.X != w.x || g.Y != w.y {
			t.Errorf("glyph %d at (%g, %g), want (%g, %g)", i, g.X, g.Y, w.x, w.y)
		}
	}
	// The viewBox (100×50 into 200×100) scales by 2.
	found := false
	for _, l := range rec.log {
		if l == "transform 2 0 0 2 0 0" {
			found = true
		}
	}
	if !found {
		t.Errorf("no viewBox transform around the text: %v", rec.log)
	}
}
