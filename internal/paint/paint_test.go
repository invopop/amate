package paint

import (
	"bytes"
	"regexp"
	"strconv"
	"strings"
	"testing"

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
