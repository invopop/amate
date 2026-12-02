package paint

import (
	"bytes"
	"regexp"
	"strings"
	"testing"

	"github.com/invopop/amate/internal/css"
	"github.com/invopop/amate/internal/layout"
	"github.com/invopop/amate/internal/pdf"
)

// box is a fragment of a box with a background of the given grey (a
// name for the order the fills come out in) and the style changes.
func box(grey float64, set func(st *css.Style), kids ...*layout.Fragment) *layout.Fragment {
	st := &css.Style{Opacity: 1, Background: css.Color{R: grey, G: grey, B: grey, A: 1}}
	if set != nil {
		set(st)
	}
	b := &layout.Box{Kind: layout.BlockBox, Style: st}
	for _, k := range kids {
		k.Box.Parent = b
	}
	return &layout.Fragment{Box: b, X: 0, Y: 0, W: 10, H: 10, Children: kids}
}

// paintPage paints a page holding root and returns its content stream.
func paintPage(t *testing.T, root *layout.Fragment) string {
	t.Helper()
	doc := pdf.New(pdf.Options{})
	pt := New(doc)
	pt.Body(&layout.Page{W: 100, H: 100, Content: []*layout.Fragment{root}}, nil)
	var buf bytes.Buffer
	if err := doc.Write(&buf); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

// fills lists the greys filled, in painting order, by their tenths.
func fills(content string) string {
	var out []string
	for _, m := range regexp.MustCompile(`([0-9.]+) [0-9.]+ [0-9.]+ rg`).FindAllStringSubmatch(content, -1) {
		out = append(out, strings.TrimPrefix(m[1], "0."))
	}
	return strings.Join(out, " ")
}

func pos(p css.Position, z int, set bool) func(st *css.Style) {
	return func(st *css.Style) { st.Position, st.ZIndex, st.ZIndexSet = p, z, set }
}

// TestPaintOrder checks the layers of a stacking context: negative
// z-index under the in-flow content, positioned boxes (z-index auto or
// 0) over it in tree order, positive z-index on top, and a stacking
// context keeping its descendants' z-indices to itself.
func TestPaintOrder(t *testing.T) {
	root := box(0.1, nil,
		box(0.2, pos(css.PositionRelative, 2, true)),
		box(0.3, pos(css.PositionRelative, 0, false)),
		box(0.4, nil),
		box(0.5, pos(css.PositionAbsolute, -1, true)),
		box(0.6, pos(css.PositionRelative, 1, true),
			box(0.7, pos(css.PositionRelative, -5, true))),
		box(0.8, nil),
	)
	if got, want := fills(paintPage(t, root)), "1 5 4 8 3 6 7 2"; got != want {
		t.Errorf("fills in order %s, want %s", got, want)
	}
}

// TestPaintOpacity checks that a translucent box paints with what is
// inside it as one transparency group, a positioned descendant placed
// by a containing block above the box included.
func TestPaintOpacity(t *testing.T) {
	inner := box(0.3, pos(css.PositionAbsolute, 0, false))
	half := box(0.2, func(st *css.Style) { st.Opacity = 0.5 })
	root := box(0.1, nil, half, inner)
	inner.Box.Parent = half.Box // its containing block is the root
	out := paintPage(t, root)
	for _, want := range []string{"/Subtype /Form", "/Group << /S /Transparency >>", "/ca 0.5 /CA 0.5"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %s", want)
		}
	}
	form := regexp.MustCompile(`(?s)/Subtype /Form.*?stream\n(.*?)endstream`).FindStringSubmatch(out)
	if form == nil || fills(form[1]) != "2 3" {
		t.Errorf("group holds fills %v, want the box and its positioned child", form)
	}
	if strings.Count(out, " Do") != 1 {
		t.Errorf("group drawn %d times", strings.Count(out, " Do"))
	}
}

// TestPaintClipAxes checks the clip of a box clipping one axis: the
// other reaches far beyond the page.
func TestPaintClipAxes(t *testing.T) {
	clipX := box(0.2, func(st *css.Style) {
		st.Overflow, st.OverflowX, st.OverflowY = css.OverflowClip, css.OverflowClip, css.OverflowVisible
	}, box(0.3, nil))
	out := paintPage(t, box(0.1, nil, clipX))
	if !strings.Contains(out, "0 -1000000 10 2000010 re W n") {
		t.Errorf("no clip along x alone in:\n%s", out)
	}
}

// TestPaintPiecesTogether checks that the pieces of a positioned box
// split over columns paint together, before the positioned boxes inside
// it.
func TestPaintPiecesTogether(t *testing.T) {
	rel := box(0.2, pos(css.PositionRelative, 0, false))
	abs := box(0.3, pos(css.PositionAbsolute, 0, false))
	rel.Children = append(rel.Children, abs)
	abs.Box.Parent = rel.Box
	piece := &layout.Fragment{Box: rel.Box, W: 10, H: 10}
	root := box(0.1, nil, rel, piece)
	rel.Box.Parent = root.Box
	// The two pieces share a colour, set once when they paint together
	// (apart, the order would read 1 2 3 2).
	if got, want := fills(paintPage(t, root)), "1 2 3"; got != want {
		t.Errorf("fills in order %s, want %s", got, want)
	}
}

// TestPaintCullsOutsideClip checks that a box wholly outside the clip in
// force draws no background, while one reaching into it does.
func TestPaintCullsOutsideClip(t *testing.T) {
	clipper := box(0.2, func(st *css.Style) {
		st.Overflow, st.OverflowX, st.OverflowY = css.OverflowHidden, css.OverflowHidden, css.OverflowHidden
	})
	outside := box(0.3, nil)
	outside.Y = 10 // starts where the clipper ends
	inside := box(0.4, nil)
	inside.Y = 5
	clipper.Children = []*layout.Fragment{outside, inside}
	if got, want := fills(paintPage(t, box(0.1, nil, clipper))), "1 2 4"; got != want {
		t.Errorf("fills %s, want %s", got, want)
	}
}
