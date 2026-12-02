package layout

import (
	"fmt"
	"testing"

	"github.com/invopop/amate/internal/css"
	"github.com/invopop/amate/internal/text"
)

// TestOrthogonalImage checks that an image in vertical text keeps its
// natural size upright (100x50 pixels are 75x37.5pt on the page) and sits
// inside its box, after the text before it down the line.
func TestOrthogonalImage(t *testing.T) {
	src := pngDataURL(100, 50)
	for _, wm := range []string{"vertical-rl", "vertical-lr"} {
		r := layoutHTML(t, `<style>body{margin:0;width:400pt} div{writing-mode:`+wm+`;height:300pt}</style>`+
			`<div id="d">ab <img id="i" src="`+src+`"> cd</div>`)
		d, f := byID(t, r, "d"), byID(t, r, "i")
		if !near(f.W, 75) || !near(f.H, 37.5) {
			t.Errorf("%s: image is %.2fx%.2f, want 75x37.5", wm, f.W, f.H)
		}
		if f.X < d.X-0.05 || f.X+f.W > d.X+d.W+0.05 || f.Y <= d.Y || f.Y+f.H > d.Y+d.H+0.05 {
			t.Errorf("%s: image at %.2f,%.2f %.2fx%.2f, outside its box %.2f,%.2f %.2fx%.2f or at the line's start",
				wm, f.X, f.Y, f.W, f.H, d.X, d.Y, d.W, d.H)
		}
	}
}

// vglyph is a glyph of vertical text as it lands on the page.
type vglyph struct {
	text    string
	gid     uint32
	x, y    float64 // pen position of an upright glyph
	upright bool
}

// verticalGlyphs lists the glyphs of the text under r in layout order.
func verticalGlyphs(r *Result) []vglyph {
	var out []vglyph
	findFrag(r, func(f *Fragment) bool {
		if f.Text == nil {
			return false
		}
		for _, g := range f.Text.Glyphs {
			v := vglyph{text: g.Text, gid: g.GID, upright: len(f.Transform) == 0}
			v.x, v.y = f.X+g.X, f.Y+f.Text.Baseline+g.Y
			out = append(out, v)
		}
		return false
	})
	return out
}

// TestOrthogonalUpright checks which characters of vertical text stand
// upright, for each text-orientation and the sideways writing modes, and
// that the upright ones stand one em below the other on one axis.
func TestOrthogonalUpright(t *testing.T) {
	for _, tc := range []struct {
		wm, orient string
		want       string // u for each upright glyph of 国水ab, t for each turned one
	}{
		{"vertical-rl", "mixed", "uutt"},
		{"vertical-lr", "mixed", "uutt"},
		{"vertical-rl", "upright", "uuuu"},
		{"vertical-rl", "sideways", "tttt"},
		{"sideways-rl", "mixed", "tttt"},
		{"sideways-lr", "mixed", "tttt"},
	} {
		name := tc.wm + "/" + tc.orient
		r := layoutHTML(t, `<style>body{margin:0} div{writing-mode:`+tc.wm+`;text-orientation:`+tc.orient+
			`;height:300pt;font-size:20pt}</style><div>国水ab</div>`)
		gs := verticalGlyphs(r)
		got := ""
		var up []vglyph
		for _, g := range gs {
			if g.upright {
				got += "u"
				up = append(up, g)
			} else {
				got += "t"
			}
		}
		if got != tc.want {
			t.Errorf("%s: glyphs %q, want %q", name, got, tc.want)
			continue
		}
		for i := 1; i < len(up); i++ {
			if dy := up[i].y - up[i-1].y; !near(dy, 20) {
				t.Errorf("%s: %s is %.2f below %s, want 20 (one em)", name, up[i].text, dy, up[i-1].text)
			}
		}
		// The ideographs are as wide as an em, so their pens share the axis.
		if len(up) >= 2 && !near(up[0].x, up[1].x) {
			t.Errorf("%s: 国 and 水 not on one axis: x %.2f and %.2f", name, up[0].x, up[1].x)
		}
	}
}

// TestOrthogonalVerticalForms checks that punctuation set upright takes
// the font's vertical forms: the corner bracket and the full stop draw
// other glyphs down a vertical line than across a horizontal one. The
// bundled fonts have no CJK, so it needs one installed on the machine.
func TestOrthogonalVerticalForms(t *testing.T) {
	fonts := text.NewFonts(text.Options{SystemFonts: true})
	gids := func(wm string) map[string]uint32 {
		r := layoutWith(t, `<style>body{margin:0} div{writing-mode:`+wm+`;height:300pt}</style><div>「国」。</div>`, fonts)
		out := map[string]uint32{}
		for _, g := range verticalGlyphs(r) {
			out[g.text] = g.gid
		}
		return out
	}
	h, v := gids("horizontal-tb"), gids("vertical-rl")
	for _, c := range []string{"「", "国", "」", "。"} {
		if h[c] == 0 || v[c] == 0 {
			t.Skipf("no CJK font installed: %s has no glyph", c)
		}
	}
	for _, c := range []string{"「", "」", "。"} {
		if h[c] == v[c] {
			t.Errorf("%s draws glyph %d in both directions, want its vertical form", c, h[c])
		}
	}
	if h["国"] != v["国"] {
		t.Errorf("国 changed glyph (%d, %d): it has no vertical form", h["国"], v["国"])
	}
}

// TestTurnedStyle checks the style the rotated layout sees: sides turned
// a quarter for each vertical writing mode, width and height exchanged,
// the vertical forms asked of the font, and the original left as it was.
func TestTurnedStyle(t *testing.T) {
	pt := css.Pt
	for _, tc := range []struct {
		wm                       css.WritingMode
		top, right, bottom, left float64 // the original sides the turned ones take
	}{
		{css.WritingVerticalRL, 2, 3, 4, 1},
		{css.WritingVerticalLR, 4, 3, 2, 1},
	} {
		st := &css.Style{WritingMode: tc.wm, Width: pt(10), Height: pt(20), MinWidth: pt(5), MaxHeight: pt(30),
			FontFeatures: []css.FontFeature{{Tag: "liga", Value: 0}}}
		st.Margin = [4]css.Value{pt(1), pt(2), pt(3), pt(4)}
		tt := turnedStyle(st)
		sides := []float64{tt.Margin[css.Top].V, tt.Margin[css.Right].V, tt.Margin[css.Bottom].V, tt.Margin[css.Left].V}
		if want := []float64{tc.top, tc.right, tc.bottom, tc.left}; fmt.Sprint(sides) != fmt.Sprint(want) {
			t.Errorf("wm %d: margins %v, want %v", tc.wm, sides, want)
		}
		if tt.Width.V != 20 || tt.Height.V != 10 || tt.MinHeight.V != 5 || tt.MaxWidth.V != 30 {
			t.Errorf("wm %d: sizes not exchanged: %+v %+v %+v %+v", tc.wm, tt.Width, tt.Height, tt.MinHeight, tt.MaxWidth)
		}
		if tt.WritingMode != css.WritingHorizontal {
			t.Errorf("wm %d: turned style still vertical", tc.wm)
		}
		if fmt.Sprint(tt.FontFeatures) != fmt.Sprint([]css.FontFeature{{Tag: "liga", Value: 0}, {Tag: "vert", Value: 1}}) {
			t.Errorf("wm %d: features %v, want liga off and vert on", tc.wm, tt.FontFeatures)
		}
		if len(st.FontFeatures) != 1 || st.Width.V != 10 || st.Margin[css.Top].V != 1 {
			t.Errorf("wm %d: original style changed", tc.wm)
		}
	}
}
