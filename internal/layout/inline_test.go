package layout

import (
	"fmt"
	"strings"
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

// TestVerticalAlignShifts pins super and sub against the reference: the
// baseline moves by half the parent font's ascent (4.525pt for Liberation
// Sans at 10pt) or descent (1.06pt), the raised box grows the line as
// CSS says, and `line-height: none` keeps a box out of the line's height.
func TestVerticalAlignShifts(t *testing.T) {
	r := layoutHTML(t, `<style>
body { margin: 0; font-family: "Liberation Sans"; font-size: 10pt; line-height: 30pt }
p { margin: 0 }
.n { vertical-align: super; font-size: 2em; line-height: none }
</style><p id="a">aaa<sup id="up">up</sup></p><p id="b">aaa<sub id="dn">dn</sub></p><p id="c">aaa<span id="nn" class="n">NN</span></p>`)
	shift := func(p, id string) (float64, float64) {
		ln := lines(byID(t, r, p))[0]
		tf := findFrag(r, func(f *Fragment) bool {
			return f.Text != nil && f.Box != nil && f.Box.Node != nil && f.Box.Node.Parent != nil && attr(f.Box.Node.Parent, "id") == id
		})
		if tf == nil {
			t.Fatalf("no text fragment under #%s", id)
		}
		return ln.Y + ln.Baseline - (tf.Y + tf.Text.Baseline), ln.H
	}
	if s, h := shift("a", "up"); !near(s, 4.525) || !near(h, 33.94) {
		t.Errorf("super: shift %.3f line %.2f, want 4.525 and 33.94", s, h)
	}
	if s, h := shift("b", "dn"); !near(s, -1.06) || !near(h, 31.65) {
		t.Errorf("sub: shift %.3f line %.2f, want -1.06 and 31.65", s, h)
	}
	if s, h := shift("c", "nn"); !near(s, 4.525) || !near(h, 30) {
		t.Errorf("line-height none: shift %.3f line %.2f, want 4.525 and 30", s, h)
	}
}

// TestTallInlineImageClipped pins the measured rule for an inline image
// taller than its page: its line shows what fits of the image down to
// the page edge and the flow resumes at the top of the next page.
func TestTallInlineImageClipped(t *testing.T) {
	src := pngDataURL(100, 50)
	r := layoutHTML(t, `<style>@page { size: 300pt 300pt; margin: 20pt } body { margin: 0; font-family: "Liberation Sans"; font-size: 11pt; line-height: 13pt } p { margin: 0 }</style>`+
		`<div><img id="i" src="`+src+`" style="width:200pt;height:400pt"></div><p id="a">after</p>`)
	if len(r.Pages) != 2 {
		t.Fatalf("%d pages, want 2", len(r.Pages))
	}
	i := byID(t, r, "i")
	if !near(i.Y, 0) || !near(i.FullH, 400) || !i.Pinned || i.Page != 0 {
		t.Errorf("image at y=%.1f full=%.1f pinned=%v page=%d, want the first page top, 400, pinned to page index 0", i.Y, i.FullH, i.Pinned, i.Page)
	}
	if a := textOf(byID(t, r, "a")); !near(a.Y, r.Pages[1].OffsetY) {
		t.Errorf("text after the image at y=%.1f, want page 2 top (%.1f)", a.Y, r.Pages[1].OffsetY)
	}
}

// TestNoBreakAtInlineBoundary pins the measured rule that an inline
// element boundary without whitespace is not a break opportunity: the
// joined word stays on one line and overflows, and the next real
// opportunity starts the next line.
func TestNoBreakAtInlineBoundary(t *testing.T) {
	r := layoutHTML(t, `<style>body{margin:0;font-family:"Liberation Sans";font-size:20pt;line-height:24pt} p{margin:0;width:100pt}</style>`+
		`<p><b>Supercalifragilistic</b>expialidocious <span>end</span></p>`)
	word := func(w string) *Fragment {
		f := findFrag(r, func(f *Fragment) bool { return f.Text != nil && strings.TrimSpace(string(f.Text.Runes)) == w })
		if f == nil {
			t.Fatalf("no text for %q", w)
		}
		return f
	}
	a, rest, e := word("Supercalifragilistic"), word("expialidocious"), word("end")
	if !near(rest.Y, a.Y) || !near(rest.X, a.X+a.W) {
		t.Errorf("expialidocious at (%.1f, %.1f), want right after the bold run at (%.1f, %.1f)", rest.X, rest.Y, a.X+a.W, a.Y)
	}
	if !near(e.Y, a.Y+24) {
		t.Errorf("end at y=%.1f, want the next line (%.1f)", e.Y, a.Y+24)
	}
}

// TestFloatOnLine pins where a float met after content on a line goes
// (measured): an inline-level float (a floated span) stays on the line
// when it fits beside the content so far, shifting it right; a
// block-level float (a div) goes under the line and the content after it
// starts the next line beside the float, without the space before it; an
// inline-level float too wide for what is left of the line goes under it
// while the content after it carries on along the line.
func TestFloatOnLine(t *testing.T) {
	r := layoutHTML(t, `<style>body{margin:0;width:300pt;font-family:"Liberation Sans";font-size:10pt;line-height:12pt} div{margin:0}</style>`+
		`<div>textA <span id="fa" style="float:left;width:30pt">f</span> afterA</div>`+
		`<div style="margin-top:20pt">textB <div id="fb" style="float:left;width:30pt;height:12pt">f</div> afterB</div>`+
		`<div style="margin-top:40pt">textC <span id="fc" style="float:right;width:280pt">f</span> afterC</div>`)
	word := func(w string) *Fragment {
		f := findFrag(r, func(f *Fragment) bool { return f.Text != nil && strings.TrimSpace(string(f.Text.Runes)) == w })
		if f == nil {
			t.Fatalf("no text for %q", w)
		}
		return f
	}
	fa, ta, aa := byID(t, r, "fa"), word("textA"), word("afterA")
	if !near(fa.X, 0) || !near(fa.Y, 0) || !near(ta.X, 30) || !near(aa.Y, 0) {
		t.Errorf("inline-level float at (%.1f, %.1f), textA at x=%.1f, afterA at y=%.1f; want the float at (0, 0) on the line, the text shifted to 30 and afterA on the line", fa.X, fa.Y, ta.X, aa.Y)
	}
	fb, tb, ab := byID(t, r, "fb"), word("textB"), word("afterB")
	if !near(tb.X, 0) || !near(fb.Y, tb.Y+12) || !near(fb.X, 0) || !near(ab.Y, tb.Y+12) || !near(ab.X, 30) {
		t.Errorf("block-level float at (%.1f, %.1f), textB at (%.1f, %.1f), afterB at (%.1f, %.1f); want the float under the line at (0, %.1f) and afterB beside it at (30, %.1f)", fb.X, fb.Y, tb.X, tb.Y, ab.X, ab.Y, tb.Y+12, tb.Y+12)
	}
	fc, tc, ac := byID(t, r, "fc"), word("textC"), word("afterC")
	if !near(fc.Y, tc.Y+12) || !near(fc.X, 20) || !near(ac.Y, tc.Y) || !near(ac.X, 26.12) {
		t.Errorf("wide inline-level float at (%.1f, %.1f), afterC at (%.1f, %.1f); want the float under the line at (20, %.1f) and afterC on the line after textC", fc.X, fc.Y, ac.X, ac.Y, tc.Y+12)
	}
}

// TestInlinePercentMargins checks that percentage margins on inline-level
// boxes resolve against the containing block: an inline-block with
// margin-left: 35% in a 400pt block starts at 140pt, and an inline box
// with margin-left: 10% at 40pt (measured: the menu sample's inputs).
func TestInlinePercentMargins(t *testing.T) {
	r := layoutHTML(t, `<style>body{margin:0;font-family:"Liberation Sans";font-size:10pt} div{width:400pt}</style>`+
		`<div><span id="i" style="display:inline-block;margin-left:35%">x</span></div>`+
		`<div><span id="j" style="margin-left:10%">y</span></div>`)
	if i := byID(t, r, "i"); !near(i.X, 140) {
		t.Errorf("inline-block with margin-left: 35%% at x=%.1f, want 140", i.X)
	}
	if j := byID(t, r, "j"); !near(j.X, 40) {
		t.Errorf("inline box with margin-left: 10%% at x=%.1f, want 40", j.X)
	}
}

// TestVisualOrder checks the reordering of a line by bidi levels (UAX #9
// rule L2): each sequence at a level or above is reversed, from the
// highest level down to the lowest odd one, and edges follow the text
// they wrap.
func TestVisualOrder(t *testing.T) {
	txt, open := &item{kind: itemText}, &item{kind: itemOpen}
	for _, tc := range []struct {
		levels []uint8 // 9 is an inline box's opening edge
		rtl    bool
		want   string
	}{
		{[]uint8{0, 0, 0}, false, "012"},
		{[]uint8{0, 1, 2}, false, "021"},         // Sum, currency, number
		{[]uint8{0, 1, 2, 1, 0}, false, "03214"}, // a number inside Arabic inside Latin
		{[]uint8{1, 1, 1}, true, "210"},
		{[]uint8{1, 2, 2, 1}, true, "3120"},  // Latin words inside Arabic keep their order
		{[]uint8{0, 9, 1, 1}, false, "0321"}, // the edge opening Arabic text lands at its right
	} {
		var pcs []piece
		for _, l := range tc.levels {
			if l == 9 {
				pcs = append(pcs, piece{it: open})
				continue
			}
			pcs = append(pcs, piece{it: txt, level: l, rtl: l%2 == 1})
		}
		got := ""
		for _, i := range visualOrder(pcs, tc.rtl) {
			got += fmt.Sprint(i)
		}
		if got != tc.want {
			t.Errorf("levels %v rtl=%v: order %s, want %s", tc.levels, tc.rtl, got, tc.want)
		}
	}
}

// TestBidiAmount checks a price in Arabic currency on a left-to-right
// line: the digits after the Arabic letters are an Arabic number, so the
// amount reads left of the currency symbol, after the Latin label.
func TestBidiAmount(t *testing.T) {
	r := layoutHTML(t, `<style>body{margin:0;font-family:"Noto Sans Arabic","Liberation Sans"}</style><p>Sum ر.س1,534.72</p>`)
	x := map[string]float64{}
	findFrag(r, func(f *Fragment) bool {
		if f.Text != nil {
			x[strings.TrimSpace(string(f.Text.Runes))] = f.X
		}
		return false
	})
	sum, num, cur := x["Sum"], x["1,534.72"], x["ر.س"]
	if len(x) != 3 || !(sum < num && num < cur) {
		t.Errorf("fragments %v, want Sum, then 1,534.72, then ر.س from left to right", x)
	}
}

// TestWidowsOrphans checks the lines a page break leaves on each side,
// with 15 lines to a page: a paragraph of 16 lines keeps two on the next
// page (widows: 2), and one whose first line is the page's last goes to
// the next page whole (orphans: 2), unless the paragraph allows one line.
func TestWidowsOrphans(t *testing.T) {
	text := func(n int) string { return strings.Repeat("x<br>", n-1) + "x" }
	for _, tc := range []struct {
		name, before, css string
		n                 int
		want              string
	}{
		{"widows", "", "", 16, "[14 2]"},
		{"widows 1", "", "widows:1", 16, "[15 1]"},
		{"orphans", text(14), "", 3, "[0 3]"},
		{"orphans 1", text(14), "orphans:1", 3, "[1 2]"},
	} {
		r := layoutHTML(t, `<style>@page{size:200pt 300pt;margin:0} body{margin:0;font:10pt/20pt "Liberation Sans"} p{margin:0}</style>`+
			`<p>`+tc.before+`</p><p id="p" style="`+tc.css+`">`+text(tc.n)+`</p>`)
		counts := make([]int, len(r.Pages))
		findFrag(r, func(f *Fragment) bool {
			if f.IsLine && f.Box != nil && f.Box.Node != nil && attr(f.Box.Node, "id") == "p" {
				for i := len(r.Pages) - 1; i >= 0; i-- {
					if f.Y >= r.Pages[i].OffsetY-0.01 {
						counts[i]++
						break
					}
				}
			}
			return false
		})
		if got := fmt.Sprint(counts); got != tc.want {
			t.Errorf("%s: lines per page %s, want %s", tc.name, got, tc.want)
		}
	}
}

// TestLineBelowFloats checks that a line with no room beside the floats
// moves down past their edges until its first word or inline-block fits
// (CSS 2.1 §9.5), keeping an open inline's edge with it.
func TestLineBelowFloats(t *testing.T) {
	r := layoutHTML(t, `<style>body{margin:0;width:150pt;font-family:"Liberation Sans";font-size:10pt}
.f{float:left;width:37.5pt;height:60pt}</style>`+
		`<div><div class="f"></div><div class="f"></div><div class="f"></div><div class="f"></div><div class="f"></div> <span style="padding-left:2pt">second</span></div>`+
		`<div style="clear:both"><div class="f" style="width:75pt"></div><div class="f" style="width:75pt"></div><div class="f" style="width:75pt"></div><span id="ib" style="display:inline-block;width:45pt;height:15pt"></span></div>`)
	w := findFrag(r, func(f *Fragment) bool { return f.Text != nil && strings.TrimSpace(string(f.Text.Runes)) == "second" })
	if w == nil {
		t.Fatal("no text for second")
	}
	if !near(w.X, 39.5) || !near(w.Y, 60) {
		t.Errorf("second at %.2f,%.2f, want beside the fifth float at 39.5,60 (its span's 2pt padding kept)", w.X, w.Y)
	}
	if ib := byID(t, r, "ib"); !near(ib.X, 75) || ib.Y < 179.9 {
		t.Errorf("inline-block at %.2f,%.2f, want beside the third float at 75,180", ib.X, ib.Y)
	}
}
