package layout

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/png"
	"strings"
	"testing"

	"github.com/andybalholm/cascadia"
	"golang.org/x/net/html"

	"github.com/invopop/amate/internal/css"
	"github.com/invopop/amate/internal/text"
)

// layoutHTML lays out a document given as a string with the bundled
// fonts only, so tests can assert fragment positions in points.
func layoutHTML(t *testing.T, src string) *Result {
	t.Helper()
	return layoutWith(t, src, text.NewFonts(text.Options{}))
}

// layoutWith lays out a document given as a string with the given fonts.
func layoutWith(t *testing.T, src string, fonts *text.Fonts) *Result {
	t.Helper()
	doc, err := html.Parse(strings.NewReader(src))
	if err != nil {
		t.Fatal(err)
	}
	var sheets []*css.Stylesheet
	for _, n := range cascadia.QueryAll(doc, cascadia.MustCompile("style")) {
		if n.FirstChild != nil {
			sh, err := css.Parse([]byte(n.FirstChild.Data), nil)
			if err != nil {
				t.Fatal(err)
			}
			sheets = append(sheets, sh)
		}
	}
	res := css.NewResolver(doc, sheets...)
	r, err := Layout(context.Background(), doc, res, fonts, testImages, "")
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// testImages decodes base64 data: URLs, enough for tests that need an
// image with a natural size.
func testImages(src string) *Image {
	i := strings.IndexByte(src, ',')
	if !strings.HasPrefix(src, "data:") || i < 0 {
		return nil
	}
	data, err := base64.StdEncoding.DecodeString(src[i+1:])
	if err != nil {
		return nil
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	return &Image{Data: data, MIME: "image/png", W: float64(cfg.Width) * 0.75, H: float64(cfg.Height) * 0.75}
}

// findFrag returns the first fragment (depth first) satisfying pred,
// looking through the flow and every page's margin boxes.
func findFrag(r *Result, pred func(*Fragment) bool) *Fragment {
	var walk func(f *Fragment) *Fragment
	walk = func(f *Fragment) *Fragment {
		if f == nil {
			return nil
		}
		if pred(f) {
			return f
		}
		for _, c := range f.Children {
			if m := walk(c); m != nil {
				return m
			}
		}
		return nil
	}
	if m := walk(r.Root); m != nil {
		return m
	}
	for _, p := range r.Pages {
		for _, f := range p.MarginBox {
			if m := walk(f); m != nil {
				return m
			}
		}
	}
	return nil
}

// byID finds the fragment of the element with the given id.
func byID(t *testing.T, r *Result, id string) *Fragment {
	t.Helper()
	f := findFrag(r, func(f *Fragment) bool { return f.Box != nil && f.Box.Node != nil && attr(f.Box.Node, "id") == id })
	if f == nil {
		t.Fatalf("no fragment for #%s", id)
	}
	return f
}

// lines returns the line boxes directly inside a block fragment.
func lines(f *Fragment) []*Fragment {
	var out []*Fragment
	for _, c := range f.Children {
		if c.IsLine {
			out = append(out, c)
		}
	}
	return out
}

// textOf finds the first text fragment under f.
func textOf(f *Fragment) *Fragment {
	if f.Text != nil {
		return f
	}
	for _, c := range f.Children {
		if t := textOf(c); t != nil {
			return t
		}
	}
	return nil
}

func near(a, b float64) bool { return a-b < 0.05 && b-a < 0.05 }

// TestReplacedPercentIntrinsic pins the intrinsic contributions of images
// with percentage sizes: zero min-content, natural width under a fixed
// max-width for max-content. A 40×20 image is given inline.
func TestReplacedPercentIntrinsic(t *testing.T) {
	src := pngDataURL(40, 20)
	r := layoutHTML(t, `<style>body{margin:0;font-family:"Liberation Sans";font-size:10pt} table{border-collapse:collapse} td{padding:0}</style>`+
		`<div style="width:400pt"><table><tr><td><img id="a" src="`+src+`" style="width:100%;max-width:20px"></td><td id="t1">Invoice</td></tr></table></div>`+
		`<div style="width:400pt;display:flex"><div id="f" style="flex:1"><img id="g" src="`+src+`" style="max-width:100%"></div><div style="flex:1">x</div></div>`+
		`<div style="width:400pt;display:flex"><div id="h" style="flex:1"><img src="`+src+`" style="width:600px"></div><div style="flex:1">x</div></div>`)
	a := byID(t, r, "a")
	if !near(a.W, 15) {
		t.Errorf("percentage-width image in an auto column: w=%.2f, want 15 (the 20px max-width)", a.W)
	}
	if g := byID(t, r, "g"); !near(g.W, 30) {
		t.Errorf("image natural width %.2f, want 30 (40px): the test image did not load", g.W)
	}
	if f := byID(t, r, "f"); !near(f.W, 200) {
		t.Errorf("flex column with a max-width:100%% image: w=%.2f, want 200 (image adds no minimum)", f.W)
	}
	if h := byID(t, r, "h"); !near(h.W, 450) {
		t.Errorf("flex column with a 600px image: w=%.2f, want 450 (a fixed width is a minimum)", h.W)
	}
}

// TestPercentWidthShrinkToFit pins the measured rule for a percentage
// width image inside a shrink-to-fit box: the image's max-content
// contribution is the percentage of the box's available width (the
// containing block less the insets for an absolute box), and the image
// then resolves against the box's width. A 100×50 image at width: 50%
// in an absolute box with left: 20pt in a 400pt block gives a 190pt
// box and a 95pt image; in a float, 200 and 100; an inline-block in
// the absolute box compounds to 95 and 47.5.
func TestPercentWidthShrinkToFit(t *testing.T) {
	src := pngDataURL(100, 50)
	r := layoutHTML(t, `<style>body{margin:0;width:400pt;position:relative;height:600pt;font:10pt "Liberation Sans"} img{display:block}
.a{position:absolute;left:20pt;top:0} .a img{width:50%}
.f{float:left;margin-top:150pt} .f img{width:50%}
.i{display:inline-block} .i img{width:50%}</style>`+
		`<div class="a" id="a"><img id="ai" src="`+src+`"></div>`+
		`<div class="f" id="f"><img id="fi" src="`+src+`"></div>`+
		`<div style="position:absolute;top:300pt;left:20pt" id="o"><span class="i" id="i"><img id="ii" src="`+src+`"></span></div>`)
	want := map[string]float64{"a": 190, "ai": 95, "f": 200, "fi": 100, "o": 190, "i": 95, "ii": 47.5}
	for id, w := range want {
		if f := byID(t, r, id); !near(f.W, w) {
			t.Errorf("#%s w=%.2f, want %.2f", id, f.W, w)
		}
	}
}

// pngDataURL encodes a blank PNG of the given pixel size as a data: URL.
func pngDataURL(w, h int) string {
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
		panic(err)
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
}

// TestFontUnits pins the ch and ex units to the font (measured on the
// reference): 1ch is the advance of "0" (0.556em in Liberation Sans,
// 0.5em in Liberation Serif, 0.6em in Liberation Mono) and 1ex the
// x-height (0.528em in Liberation Sans, 0.459em in Liberation Serif).
func TestFontUnits(t *testing.T) {
	r := layoutHTML(t, `<style>body{margin:0;font-size:10pt} div{height:1pt}</style>`+
		`<div id="cs" style="width:10ch;font-family:'Liberation Sans'"></div>`+
		`<div id="cf" style="width:10ch;font-family:'Liberation Serif'"></div>`+
		`<div id="cm" style="width:10ch;font-family:'Liberation Mono'"></div>`+
		`<div id="xs" style="width:10ex;font-family:'Liberation Sans'"></div>`+
		`<div id="xf" style="width:10ex;font-family:'Liberation Serif'"></div>`+
		`<div id="late" style="width:10ch;font-family:'Liberation Mono';font-size:20pt"></div>`)
	for id, w := range map[string]float64{"cs": 55.6, "cf": 50, "cm": 60, "xs": 52.8, "xf": 45.9, "late": 120} {
		if f := byID(t, r, id); f.W-w > 0.1 || w-f.W > 0.1 {
			t.Errorf("#%s w=%.2f, want %.1f", id, f.W, w)
		}
	}
}

// TestCalcMixedUnits lays out calc(), min() and clamp() values that
// mix percentages and lengths: they resolve against the containing
// block like percentages, and count as percentages for intrinsic
// sizes.
func TestCalcMixedUnits(t *testing.T) {
	r := layoutHTML(t, `<style>body{margin:0;font-family:"Liberation Sans";font-size:10pt} div{margin:0}</style>`+
		`<div style="width:400pt">`+
		`<div id="a" style="width:calc(100% - 20px)">x</div>`+
		`<div id="b" style="margin-left:min(50%, 100pt);width:10%">x</div>`+
		`<div style="height:100pt"><div id="c" style="padding-left:clamp(10pt, 50%, calc(100% - 300pt));height:calc(10pt + 5%)">x</div></div>`+
		`<div style="display:flex;width:400pt"><div id="f" style="flex:0 0 calc(50% - 50pt)">x</div><div style="flex:1">x</div></div>`+
		`</div>`)
	if a := byID(t, r, "a"); !near(a.W, 385) {
		t.Errorf("width calc(100%% - 20px) in 400pt: w=%.2f, want 385", a.W)
	}
	if b := byID(t, r, "b"); !near(b.X, 100) || !near(b.W, 40) {
		t.Errorf("margin-left min(50%%, 100pt): x=%.2f w=%.2f, want 100 and 40", b.X, b.W)
	}
	c := byID(t, r, "c")
	if len(lines(c)) == 0 || !near(lines(c)[0].X, 100) {
		t.Errorf("padding-left clamp(10pt, 50%%, calc(100%% - 300pt)) in 400pt: content x=%.2f, want 100", lines(c)[0].X)
	}
	if !near(c.H, 15) {
		t.Errorf("height calc(10pt + 5%%) under a 100pt block: h=%.2f, want 15", c.H)
	}
	if f := byID(t, r, "f"); !near(f.W, 150) {
		t.Errorf("flex-basis calc(50%% - 50pt) in 400pt: w=%.2f, want 150", f.W)
	}
}
