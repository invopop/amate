package paint

import (
	"bytes"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/invopop/amate/internal/css"
	"github.com/invopop/amate/internal/layout"
	"github.com/invopop/amate/internal/pdf"
	"golang.org/x/net/html"
)

// TestCanvasBackground checks that the root element's background, or
// the body's when the root has none, paints the page area (inside the
// page margins) in place of the box's own, and that a body background
// stays on the body when the root has one.
func TestCanvasBackground(t *testing.T) {
	for _, tc := range []struct {
		name           string
		rootBg, bodyBg bool
		want           string
	}{
		{"root", true, false, "1@10,10,80x80"},
		{"body", false, true, "2@10,10,80x80"},
		{"both", true, true, "1@10,10,80x80 2@15,15,10x10"},
		{"neither", false, false, ""},
	} {
		body := box(0.2, nil)
		body.X, body.Y = 5, 5
		body.Box.Node = &html.Node{Type: html.ElementNode, Data: "body"}
		root := box(0.1, nil, body)
		root.W, root.H = 50, 50
		root.Box.Children = []*layout.Box{body.Box}
		if !tc.rootBg {
			root.Box.Style.Background.A = 0
		}
		if !tc.bodyBg {
			body.Box.Style.Background.A = 0
		}
		doc := pdf.New(pdf.Options{})
		New(doc).Body(&layout.Page{W: 100, H: 100, Margins: [4]float64{10, 10, 10, 10}, Content: []*layout.Fragment{root}}, nil)
		var buf bytes.Buffer
		if err := doc.Write(&buf); err != nil {
			t.Fatal(err)
		}
		if got := filledRects(buf.String()); got != tc.want {
			t.Errorf("%s: filled %q, want %q", tc.name, got, tc.want)
		}
	}
}

// filledRects lists the rectangles filled with a grey, as
// "tenths@x,y,wxh" in page coordinates, in painting order.
func filledRects(content string) string {
	var out []string
	grey := ""
	dx, dy := "0", "0"
	re := regexp.MustCompile(`(?m)^([0-9.]+) [0-9.]+ [0-9.]+ rg$|^1 0 0 1 ([0-9.-]+) ([0-9.-]+) cm$|^([0-9.-]+) ([0-9.-]+) ([0-9.]+) ([0-9.]+) re f$`)
	for _, m := range re.FindAllStringSubmatch(content, -1) {
		switch {
		case m[1] != "":
			grey = strings.TrimPrefix(m[1], "0.")
		case m[2] != "":
			dx, dy = m[2], m[3]
		default:
			out = append(out, grey+"@"+add(m[4], dx)+","+add(m[5], dy)+","+m[6]+"x"+m[7])
		}
	}
	return strings.Join(out, " ")
}

// add sums two numbers written in a content stream.
func add(a, b string) string {
	x, _ := strconv.ParseFloat(a, 64)
	y, _ := strconv.ParseFloat(b, 64)
	return strconv.FormatFloat(x+y, 'f', -1, 64)
}

// TestBorderShades checks the reference's 3D border colours: inset and
// outset shade whole sides, the dark side at half the colour and the
// light side halfway to white; groove and ridge shade each half.
func TestBorderShades(t *testing.T) {
	c := css.Color{R: 0.8, G: 0.4, B: 0.2, A: 1}
	dark := pdf.Color{R: 0.4, G: 0.2, B: 0.1, A: 1}
	light := pdf.Color{R: 0.9, G: 0.7, B: 0.6, A: 1}
	for _, tc := range []struct {
		style        css.BorderStyle
		side         int
		outer, inner pdf.Color
	}{
		{css.BorderInset, css.Top, dark, dark},
		{css.BorderInset, css.Right, light, light},
		{css.BorderOutset, css.Left, light, light},
		{css.BorderOutset, css.Bottom, dark, dark},
		{css.BorderGroove, css.Top, dark, light},
		{css.BorderGroove, css.Bottom, light, dark},
		{css.BorderRidge, css.Left, light, dark},
		{css.BorderRidge, css.Right, dark, light},
		{css.BorderSolid, css.Top, col(c), col(c)},
	} {
		o, i := shades(css.Border{Width: 4, Style: tc.style, Color: c}, tc.side)
		if !closeColor(o, tc.outer) || !closeColor(i, tc.inner) {
			t.Errorf("style %d side %d: %v/%v, want %v/%v", tc.style, tc.side, o, i, tc.outer, tc.inner)
		}
	}
}

func closeColor(a, b pdf.Color) bool {
	d := func(x, y float64) bool { return x-y < 1e-9 && y-x < 1e-9 }
	return d(a.R, b.R) && d(a.G, b.G) && d(a.B, b.B) && d(a.A, b.A)
}

// TestCanvasCoversPagePadding checks that the root's background covers
// the page box inside its border, the page padding included.
func TestCanvasCoversPagePadding(t *testing.T) {
	root := box(0.1, nil)
	ps := &css.PageStyle{Margin: [4]float64{10, 10, 10, 10}, Padding: [4]float64{5, 5, 5, 5}, BorderWidth: [4]float64{2, 2, 2, 2}}
	doc := pdf.New(pdf.Options{})
	New(doc).Body(&layout.Page{W: 100, H: 100, Margins: ps.Insets(), PageStyle: ps, Content: []*layout.Fragment{root}}, nil)
	var buf bytes.Buffer
	if err := doc.Write(&buf); err != nil {
		t.Fatal(err)
	}
	if got, want := strings.Fields(filledRects(buf.String()))[0], "1@12,12,76x76"; got != want {
		t.Errorf("canvas filled %q, want %q", got, want)
	}
}
