package layout

import (
	"testing"
)

const inlineCSS = `<style>
body { margin: 0; font-family: "Liberation Sans"; font-size: 10pt; line-height: 12pt; width: 300pt }
.fl { float: left; width: 20pt; height: 20pt }
</style>`

// TestFloatAfterContentEndsLine pins the measured float placement: a float
// that follows content on a line goes below that line and the content
// after it starts a new line beside the float, while a float before any
// content sits at the top of the line with the text beside it.
func TestFloatAfterContentEndsLine(t *testing.T) {
	r := layoutHTML(t, inlineCSS+`<div id="p"><span>one</span><div class="fl" id="f1"></div><span>two</span></div>`+
		`<div id="q"><div class="fl" id="f2"></div><span>three</span></div>`)

	p := byID(t, r, "p")
	ln := lines(p)
	if len(ln) != 2 {
		t.Fatalf("p: %d lines, want 2 (the float ends the first line)", len(ln))
	}
	f1 := byID(t, r, "f1")
	if !near(f1.Y, ln[0].Y+ln[0].H) {
		t.Errorf("float after content at y=%.2f, want below the first line at %.2f", f1.Y, ln[0].Y+ln[0].H)
	}
	if two := textOf(ln[1]); two == nil || two.X < 20 {
		t.Errorf("second line text should sit beside the 20pt float, got %+v", two)
	}

	q := byID(t, r, "q")
	ln = lines(q)
	if len(ln) != 1 {
		t.Fatalf("q: %d lines, want 1", len(ln))
	}
	f2 := byID(t, r, "f2")
	if !near(f2.Y, ln[0].Y) {
		t.Errorf("float before content at y=%.2f, want the line top %.2f", f2.Y, ln[0].Y)
	}
	if three := textOf(ln[0]); three == nil || three.X < 20 {
		t.Errorf("text after a leading float should sit beside it, got %+v", three)
	}
}

// TestItalicRequestFlagsTextFrag checks that emphasised text records the
// requested style so the painter can slant a face that has no italic.
func TestItalicRequestFlagsTextFrag(t *testing.T) {
	r := layoutHTML(t, inlineCSS+`<div id="p">plain <em>slanted</em></div>`)
	var plain, em *Fragment
	for _, c := range lines(byID(t, r, "p"))[0].Children {
		if tf := textOf(c); tf != nil {
			switch string(tf.Text.Runes) {
			case "slanted":
				em = tf
			case "plain ", "plain":
				plain = tf
			}
		}
	}
	if plain == nil || em == nil {
		t.Fatal("text fragments not found")
	}
	if plain.Text.Italic || !em.Text.Italic {
		t.Errorf("italic flags: plain=%v em=%v", plain.Text.Italic, em.Text.Italic)
	}
}
