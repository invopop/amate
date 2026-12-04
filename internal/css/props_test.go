package css

import (
	"math"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

// styleOf computes the style of the first <p> of a document with the
// given stylesheet.
func styleOf(t *testing.T, sheet, body string) *Style { return styleOfTag(t, sheet, body, "p") }

func styleOfTag(t *testing.T, sheet, body, tag string) *Style {
	t.Helper()
	doc, err := html.Parse(strings.NewReader("<style>" + sheet + "</style>" + body))
	if err != nil {
		t.Fatal(err)
	}
	sh, err := Parse([]byte(sheet), nil)
	if err != nil {
		t.Fatal(err)
	}
	res := NewResolver(doc, sh)
	var p *html.Node
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		if p == nil && n.Type == html.ElementNode && n.Data == tag {
			p = n
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	if p == nil {
		t.Fatalf("no <%s>", tag)
	}
	return res.Style(p)
}

// TestFontShorthandWeight checks numeric weights in the font shorthand.
func TestFontShorthandWeight(t *testing.T) {
	for _, c := range []struct {
		font string
		want int
	}{
		{"100 20pt serif", 100},
		{"500 20pt/1 serif", 500},
		{"bold 20pt serif", 700},
		{"italic 300 20pt serif", 300},
		{"20pt serif", 400},
	} {
		st := styleOf(t, "p { font: "+c.font+" }", "<p>x</p>")
		if st.FontWeight != c.want {
			t.Errorf("font: %s → weight %d, want %d", c.font, st.FontWeight, c.want)
		}
	}
}

// TestShorthandBeatsUserAgentLonghand checks that an author font shorthand
// overrides the user agent's longhands (h1 is bold in the UA sheet).
func TestShorthandBeatsUserAgentLonghand(t *testing.T) {
	st := styleOfTag(t, "h1 { font: 100 20pt serif }", "<h1>x</h1>", "h1")
	if st.FontWeight != 100 || st.FontSize != 20 {
		t.Errorf("h1 weight %d size %.0f, want 100 and 20", st.FontWeight, st.FontSize)
	}
	st = styleOfTag(t, "h1 { font: 100 20pt serif }", "<h1 style=\"font: 300 10pt serif\">x</h1>", "h1")
	if st.FontWeight != 300 || st.FontSize != 10 {
		t.Errorf("inline h1 weight %d size %.0f, want 300 and 10", st.FontWeight, st.FontSize)
	}
}

// TestEmAfterFontShorthand checks that an em margin declared next to a
// font shorthand resolves against the element's final font size, even
// when a later rule changes that size.
func TestEmAfterFontShorthand(t *testing.T) {
	st := styleOfTag(t, "h1, h3 { font: 2.5em serif; margin: 1.2em 0 } h3 { font-size: 1.2em } body { font-size: 10pt }", "<h3>x</h3>", "h3")
	if !near(st.FontSize, 12) || !near(st.Margin[Top].V, 14.4) {
		t.Errorf("h3 font-size %.2f margin-top %.2f, want 12 and 14.4", st.FontSize, st.Margin[Top].V)
	}
}

// TestBreakRectoVerso checks that the CSS Fragmentation 3 keywords recto
// and verso break to a right and a left page like right and left (the
// reference honours them).
func TestBreakRectoVerso(t *testing.T) {
	st := styleOf(t, `p { break-before: recto; break-after: verso }`, `<p>x</p>`)
	if st.BreakBefore != BreakRight || st.BreakAfter != BreakLeft {
		t.Errorf("recto/verso parsed as %v/%v, want right/left", st.BreakBefore, st.BreakAfter)
	}
}

// TestStyleSharing checks that elements which compute the same style
// share it, and that a differing attribute or parent keeps them apart.
func TestStyleSharing(t *testing.T) {
	doc, err := html.Parse(strings.NewReader(`<style>td{padding:2pt}</style><table><tr><td id="a">1</td><td id="b">2</td><td id="c" align="right">3</td></tr></table><p><b id="d">x</b></p>`))
	if err != nil {
		t.Fatal(err)
	}
	sh, err := Parse([]byte(`td{padding:2pt}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	r := NewResolver(doc, sh)
	find := func(id string) *html.Node {
		var out *html.Node
		var walk func(n *html.Node)
		walk = func(n *html.Node) {
			for _, a := range n.Attr {
				if a.Key == "id" && a.Val == id {
					out = n
				}
			}
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				walk(c)
			}
		}
		walk(doc)
		return out
	}
	a, b, c, d := r.Style(find("a")), r.Style(find("b")), r.Style(find("c")), r.Style(find("d"))
	if a != b {
		t.Error("two plain cells should share their style")
	}
	if a == c || c.TextAlign != AlignRight {
		t.Error("a cell with align=right must not share the plain cells' style")
	}
	if d == a {
		t.Error("elements under different parents must not share")
	}
}

// TestFontUnitsHook checks that ch and ex come from the resolver's font
// metrics when set, measured on the element's own font even when the
// family is declared after the length, and are half the font size
// without them.
func TestFontUnitsHook(t *testing.T) {
	parse := func() (*html.Node, *Stylesheet) {
		doc, err := html.Parse(strings.NewReader(`<p id="a">x</p>`))
		if err != nil {
			t.Fatal(err)
		}
		sh, err := Parse([]byte(`p { width: 10ch; height: 10ex; font-size: 12pt; font-family: Wide }`), nil)
		if err != nil {
			t.Fatal(err)
		}
		return doc, sh
	}
	find := func(doc *html.Node) *html.Node {
		var out *html.Node
		var walk func(n *html.Node)
		walk = func(n *html.Node) {
			if n.Type == html.ElementNode && n.Data == "p" {
				out = n
			}
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				walk(c)
			}
		}
		walk(doc)
		return out
	}
	doc, sh := parse()
	r := NewResolver(doc, sh)
	r.Metrics = func(st *Style) (float64, float64) {
		if len(st.FontFamily) > 0 && st.FontFamily[0] == "Wide" {
			return st.FontSize * 0.7, st.FontSize * 0.45
		}
		return st.FontSize * 0.5, st.FontSize * 0.5
	}
	st := r.Style(find(doc))
	near := func(a, b float64) bool { return a-b < 0.01 && b-a < 0.01 }
	if w, h := st.Width.Resolve(0, 0), st.Height.Resolve(0, 0); !near(w, 84) || !near(h, 54) {
		t.Errorf("with metrics: width %.1f height %.1f, want 84 (10ch at 0.7em) and 54 (10ex at 0.45em)", w, h)
	}
	doc, sh = parse()
	st = NewResolver(doc, sh).Style(find(doc))
	if w, h := st.Width.Resolve(0, 0), st.Height.Resolve(0, 0); !near(w, 60) || !near(h, 60) {
		t.Errorf("without metrics: width %.1f height %.1f, want 60 and 60", w, h)
	}
}

// TestVendorPrefix checks that the paged-media names the templates write
// with their renderer's vendor prefix are read like the bare names, with
// or without the leading dash, for properties, values, content functions
// and at-rules.
func TestVendorPrefix(t *testing.T) {
	v := vendorPrefix
	doc, err := html.Parse(strings.NewReader(`<p id="a">x</p>`))
	if err != nil {
		t.Fatal(err)
	}
	sh, err := Parse([]byte(`p { -`+v+`float-defer-page: 2; `+v+`page-group: start; `+v+`text-replace: "a" "b"; -`+v+`pdf-form: enable }
@page { @`+v+`overlay { content: element(mark) } }
@`+v+`quirks line-height-12;`), nil)
	if err != nil {
		t.Fatal(err)
	}
	r := NewResolver(doc, sh)
	find := func(tag string) *html.Node {
		var out *html.Node
		var walk func(n *html.Node)
		walk = func(n *html.Node) {
			if n.Type == html.ElementNode && n.Data == tag {
				out = n
			}
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				walk(c)
			}
		}
		walk(doc)
		return out
	}
	st := r.Style(find("p"))
	if st.FloatDeferPage != 2 || !st.PageGroupStart || len(st.TextReplace) != 2 || !st.PDFForm {
		t.Errorf("prefixed properties: defer page %d, group start %v, text-replace %v, pdf form %v", st.FloatDeferPage, st.PageGroupStart, st.TextReplace, st.PDFForm)
	}
	if got := StripVendor(v + "pdf-signature"); got != "pdf-signature" {
		t.Errorf("prefixed input type read as %q", got)
	}
	if ps := r.Page(); ps == nil || ps.Overlay == nil {
		t.Error("prefixed overlay at-rule not read")
	}
	if !r.Quirk("line-height-12") {
		t.Error("prefixed quirks at-rule not read")
	}
	if got := StripVendor("-moz-foo"); got != "-moz-foo" {
		t.Errorf("another vendor's prefix changed: %q", got)
	}
}

func TestFontFeatureParsing(t *testing.T) {
	st := styleOfTag(t, `div { font-variant-numeric: tabular-nums slashed-zero; font-feature-settings: "liga" 0, "kern" off, "ss01" 2 }`,
		`<div><p>x</p></div>`, "p")
	got := map[string]uint32{}
	for _, f := range st.FontFeatures {
		got[f.Tag] = f.Value
	}
	// font-feature-settings came last and replaced the variant settings.
	want := map[string]uint32{"liga": 0, "kern": 0, "ss01": 2}
	if len(got) != len(want) {
		t.Errorf("features %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %d, want %d", k, got[k], v)
		}
	}
	st = styleOf(t, `p { font-variant: small-caps tabular-nums; font-kerning: none; font-variant-ligatures: none }`, "<p>x</p>")
	got = map[string]uint32{}
	for _, f := range st.FontFeatures {
		got[f.Tag] = f.Value
	}
	if !st.FontVariantCaps || got["tnum"] != 1 || got["kern"] != 0 || got["liga"] != 0 || got["calt"] != 0 {
		t.Errorf("shorthand and keywords: caps=%v features=%v", st.FontVariantCaps, got)
	}
	// The child's own setting does not leak back into the parent.
	parent := styleOfTag(t, `div { font-variant-numeric: tabular-nums } p { font-kerning: none }`, `<div><p>x</p></div>`, "div")
	if len(parent.FontFeatures) != 1 || parent.FontFeatures[0].Tag != "tnum" {
		t.Errorf("parent features %v", parent.FontFeatures)
	}
}

// TestMinMaxClamp checks min(), max() and clamp() over operands of one
// kind, a calc() among them, and that operands of mixed kinds (the
// percentage of min(100%, 25rem) has no base yet) leave the property as
// it was, like a calc() of mixed units.
func TestMinMaxClamp(t *testing.T) {
	st := styleOf(t, `p { margin: min(10px, 2em) max(1%, 2%) clamp(1rem, 2vw, 3rem) min(calc(1px + 1px), 5px); padding: 3px; padding-top: min(100%, 25rem); width: clamp(5em, 1em, 2em); font-size: clamp(10pt, 50pt, 20pt) }`, `<p>x</p>`)
	for i, want := range [4]Value{Pt(7.5), Pct(2), Pt(12), Pt(1.5)} {
		if got := st.Margin[i]; got.K != want.K || math.Abs(got.V-want.V) > 1e-9 {
			t.Errorf("margin %d: got %+v, want %+v", i, got, want)
		}
	}
	if pt := st.Padding[0]; pt.K != Calc || pt.Resolve(100, -1) != 100 || pt.Resolve(400, -1) != 300 {
		t.Errorf("a min() of mixed kinds is kept for layout, got padding-top %v", pt)
	}
	if st.Width != Pt(5*20) { // 5em at the clamped font size
		t.Errorf("clamp with its minimum above its maximum: got %+v, want the minimum", st.Width)
	}
	if st.FontSize != 20 {
		t.Errorf("font-size clamp: got %v, want 20", st.FontSize)
	}
}

func TestViewportUnits(t *testing.T) {
	st := styleOfTag(t, `@page { size: 400pt 300pt; margin: 50pt } div { width: 50vw; height: 10vh; min-width: 10vmin; max-width: 10vmax }`, `<div>x</div>`, "div")
	if st.Width != Pt(150) || st.Height != Pt(20) || st.MinWidth != Pt(20) || st.MaxWidth != Pt(30) {
		t.Errorf("viewport units against a 300×200pt page area: width %v height %v min %v max %v", st.Width, st.Height, st.MinWidth, st.MaxWidth)
	}
}

// TestContainAndBreaks checks contain keywords, text-orientation (and
// the orientation sideways writing modes impose) and column breaks.
func TestContainAndBreaks(t *testing.T) {
	for _, c := range []struct {
		css   string
		check func(st *Style) bool
	}{
		{"contain: strict", func(st *Style) bool { return st.Contain == ContainSize|ContainLayout|ContainPaint }},
		{"contain: content", func(st *Style) bool { return st.Contain == ContainLayout|ContainPaint }},
		{"contain: inline-size layout", func(st *Style) bool { return st.Contain == ContainInlineSize|ContainLayout }},
		{"contain: size; contain: none", func(st *Style) bool { return st.Contain == 0 }},
		{"text-orientation: upright", func(st *Style) bool { return st.TextOrientation == OrientUpright }},
		{"writing-mode: sideways-rl", func(st *Style) bool {
			return st.WritingMode == WritingVerticalRL && st.Orientation() == OrientSideways
		}},
		{"writing-mode: sideways-lr; text-orientation: upright", func(st *Style) bool {
			return st.WritingMode == WritingVerticalLR && st.Orientation() == OrientSideways
		}},
		{"writing-mode: sideways-rl; writing-mode: vertical-rl", func(st *Style) bool { return st.Orientation() == OrientMixed }},
		{"break-before: column; break-after: avoid-column", func(st *Style) bool {
			return st.BreakBefore == BreakColumn && st.BreakAfter == BreakAvoid
		}},
	} {
		if st := styleOfTag(t, "", `<div style="`+c.css+`">x</div>`, "div"); !c.check(st) {
			t.Errorf("%s: not applied", c.css)
		}
	}
	// text-orientation inherits; contain does not.
	st := styleOfTag(t, "div { text-orientation: upright; contain: paint }", `<div><p>x</p></div>`, "p")
	if st.TextOrientation != OrientUpright || st.Contain != 0 {
		t.Errorf("child: orientation %d, contain %d; want inherited upright and no containment", st.TextOrientation, st.Contain)
	}
	// A sideways writing mode inherits with the writing mode, past a
	// child's own text-orientation.
	st = styleOfTag(t, "div { writing-mode: sideways-rl } p { text-orientation: mixed }", `<div><p>x</p></div>`, "p")
	if st.Orientation() != OrientSideways {
		t.Errorf("child of sideways-rl: orientation %d, want sideways", st.Orientation())
	}
}

// TestOverflowAxes checks overflow per axis: the shorthand's one or two
// values, the longhands, and the overflow of the box as a whole.
func TestOverflowAxes(t *testing.T) {
	for _, c := range []struct {
		css     string
		x, y, o Overflow
	}{
		{"overflow: hidden", OverflowHidden, OverflowHidden, OverflowHidden},
		{"overflow: clip visible", OverflowClip, OverflowVisible, OverflowClip},
		{"overflow-x: clip", OverflowClip, OverflowVisible, OverflowClip},
		{"overflow-y: auto", OverflowVisible, OverflowAuto, OverflowAuto},
		{"overflow: clip; overflow-y: hidden", OverflowClip, OverflowHidden, OverflowHidden},
	} {
		st := styleOfTag(t, "", `<div style="`+c.css+`">x</div>`, "div")
		if st.OverflowX != c.x || st.OverflowY != c.y || st.Overflow != c.o {
			t.Errorf("%s: x %d y %d overflow %d, want %d %d %d", c.css, st.OverflowX, st.OverflowY, st.Overflow, c.x, c.y, c.o)
		}
	}
}

// TestBorderStyleWithoutWidth checks that a border given a style but no
// width is as wide as `medium`, whichever property sets the style.
func TestBorderStyleWithoutWidth(t *testing.T) {
	for _, decl := range []string{"border: solid", "border-top: solid red", "border-style: solid", "border-top-style: solid", "border: medium solid"} {
		st := styleOf(t, "p { "+decl+" }", "<p>x</p>")
		if w := st.BorderWidth(Top); w != 1.6875 {
			t.Errorf("%s: top border %.4f, want 1.6875", decl, w)
		}
	}
}

// TestListStylePosition checks that the marker position is read from
// list-style-position and from the list-style shorthand in any order,
// and that it is inherited.
func TestListStylePosition(t *testing.T) {
	for _, c := range []struct {
		decl     string
		inside   bool
		typeWant string
	}{
		{"list-style-position: inside", true, "disc"},
		{"list-style: disc inside", true, "disc"},
		{"list-style: inside square", true, "square"},
		{"list-style: square", false, "square"},
		{"list-style: none outside", false, "none"},
	} {
		st := styleOfTag(t, "li { "+c.decl+" }", "<ul><li>x</li></ul>", "li")
		if st.ListStyleInside != c.inside || st.ListStyleType != c.typeWant {
			t.Errorf("%s: inside %v type %q, want %v %q", c.decl, st.ListStyleInside, st.ListStyleType, c.inside, c.typeWant)
		}
	}
	if st := styleOfTag(t, "ul { list-style-position: inside }", "<ul><li>x</li></ul>", "li"); !st.ListStyleInside {
		t.Error("list-style-position not inherited by the item")
	}
}
