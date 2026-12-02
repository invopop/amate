package layout

import (
	"testing"

	"golang.org/x/net/html"
)

// TestFootnotes pins the footnote area as measured against the reference:
// the call replaces the element in the text as a superscript counter that
// adds no line height, the body goes to the bottom of the page the call
// lands on behind the @footnotes rule's top edge with its "1. " marker
// hanging left of the text (or starting it, with footnote-style-position:
// inside), and a line whose footnote no longer fits above the area moves
// to the next page with it.
func TestFootnotes(t *testing.T) {
	r := layoutHTML(t, `<style>
@page { size: 200pt 150pt; margin: 20pt; @footnotes { margin-top: 5pt; border-top: 1pt solid } }
body { margin: 0; font-family: "Liberation Sans"; font-size: 10pt; line-height: 20pt }
.fn { float: footnote; line-height: 10pt; counter-increment: footnote }
.in { footnote-style-position: inside }
</style><p id="p">one<br>two<span id="a" class="fn">note A</span><br>three<br>four<br>five<span id="b" class="fn in">note B</span></p>`)
	if len(r.Pages) != 2 {
		t.Fatalf("got %d pages, want 2", len(r.Pages))
	}
	p := byID(t, r, "p")
	ls := lines(p)
	if len(ls) != 5 {
		t.Fatalf("got %d lines, want 5", len(ls))
	}
	// The call: "1" at 83% of the font size, on the second line, which
	// stays 20pt high.
	call := textOf(ls[1].Children[len(ls[1].Children)-1])
	if call == nil || string(call.Text.Runes) != "1" || !near(call.Text.Size, 8.3) {
		t.Fatalf("footnote call on line 2: %+v, want \"1\" at 8.3pt", call)
	}
	if !near(ls[1].H, 20) {
		t.Errorf("line with a call is %.2f high, want 20 (line-height: none)", ls[1].H)
	}
	body := func(id string) *Fragment {
		return findFrag(r, func(f *Fragment) bool {
			return f.Pinned && f.Box != nil && f.Box.Node != nil && attr(f.Box.Node, "id") == id
		})
	}
	a := body("a")
	if a == nil {
		t.Fatal("no pinned body for footnote A")
	}
	// Page content is 110pt high: the 10pt body sits at 100..110 under a
	// 6pt area head (5pt margin, 1pt border).
	if a.Page != 0 || !near(a.Y-r.Pages[0].OffsetY, 100) {
		t.Errorf("footnote A on page %d at %.1f, want page 0 at 100", a.Page, a.Y-r.Pages[0].OffsetY)
	}
	// The marker "1. " (11.12pt with its trailing space) hangs left of the
	// text: its right edge meets the body's left edge, the text starts there.
	if m := markerBox(a); m == nil || !near(m.X, a.X-11.12) || !near(m.X+m.W, a.X) {
		t.Errorf("footnote A marker %+v, want 11.12pt wide ending at the body's left edge %.1f", m, a.X)
	}
	if m := textOf(a); m == nil || string(m.Text.Runes) != "1" {
		t.Errorf("footnote A marker text %+v, want \"1\"", m)
	}
	if w := wordAfterMarker(a); w == nil || !near(w.X, a.X) {
		t.Errorf("footnote A text starts at %v, want the body's left edge %.1f", w, a.X)
	}
	// Line 5 (80..100) no longer fits above the area with its own 10pt
	// footnote (usable bottom 94 - 10): it moves to page 2 with note B.
	if ls[4].Y < r.Pages[1].OffsetY {
		t.Errorf("fifth line at %.1f should be on page 2 (top %.1f)", ls[4].Y, r.Pages[1].OffsetY)
	}
	b := body("b")
	if b == nil {
		t.Fatal("no pinned body for footnote B")
	}
	if b.Page != 1 || !near(b.Y-r.Pages[1].OffsetY, 100) {
		t.Errorf("footnote B on page %d at %.1f, want page 1 at 100", b.Page, b.Y-r.Pages[1].OffsetY)
	}
	// Inside: the marker starts the line; the element's own
	// counter-increment does not number it 4.
	if m := markerBox(b); m == nil || !near(m.X, b.X) || !near(m.W, 11.12) {
		t.Errorf("footnote B marker %+v, want 11.12pt wide at the body's left edge %.1f", m, b.X)
	}
	if m := textOf(b); m == nil || string(m.Text.Runes) != "2" {
		t.Errorf("footnote B marker text %+v, want \"2\"", m)
	}
	if w := wordAfterMarker(b); w == nil || !near(w.X, b.X+11.12) {
		t.Errorf("footnote B text starts at %v, want %.2f", w, b.X+11.12)
	}
}

// markerBox returns the inline box fragment of a footnote body's marker.
func markerBox(f *Fragment) *Fragment {
	return findFrag(&Result{Root: f}, func(f *Fragment) bool {
		return f.Text == nil && !f.IsLine && f.Box != nil && f.Box.Pseudo == "footnote-marker"
	})
}

// wordAfterMarker returns the first fragment of a footnote body's own text
// (the marker's text is generated).
func wordAfterMarker(f *Fragment) *Fragment {
	var out *Fragment
	var walk func(f *Fragment)
	walk = func(f *Fragment) {
		if out != nil {
			return
		}
		if f.Text != nil && f.Box != nil && f.Box.Node != nil && f.Box.Node.Type == html.TextNode {
			out = f
			return
		}
		for _, c := range f.Children {
			walk(c)
		}
	}
	walk(f)
	return out
}
