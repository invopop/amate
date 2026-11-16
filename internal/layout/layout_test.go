package layout

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"strings"
	"testing"

	"github.com/andybalholm/cascadia"
	"golang.org/x/net/html"

	"github.com/invopop/merino/internal/css"
	"github.com/invopop/merino/internal/text"
)

// layoutHTML lays out a document given as a string with the bundled
// fonts only, so tests can assert fragment positions in points.
func layoutHTML(t *testing.T, src string) *Result {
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
	return Layout(doc, res, text.NewFonts(text.Options{}), testImages, "")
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

// pngDataURL encodes a blank PNG of the given pixel size as a data: URL.
func pngDataURL(w, h int) string {
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
		panic(err)
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
}
