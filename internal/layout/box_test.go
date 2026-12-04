package layout

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/andybalholm/cascadia"
	"golang.org/x/net/html"

	"github.com/invopop/amate/internal/css"
	"github.com/invopop/amate/internal/text"
)

func dumpBoxes(b *Box, depth int, sb *strings.Builder) {
	sb.WriteString(strings.Repeat("  ", depth))
	sb.WriteString(b.Kind.String())
	if t := b.Tag(); t != "" {
		sb.WriteString(":" + t)
		if cls := attr(b.Node, "class"); cls != "" {
			sb.WriteString("." + strings.ReplaceAll(cls, " ", "."))
		}
	}
	if b.Kind == TextBox {
		t := strings.TrimSpace(string(b.Text))
		if len(t) > 30 {
			t = t[:30] + "…"
		}
		sb.WriteString(" " + strings.ReplaceAll(t, "\n", "⏎"))
	}
	sb.WriteString("\n")
	for _, c := range b.Children {
		dumpBoxes(c, depth+1, sb)
	}
}

func buildFor(t *testing.T, path string) (*Box, map[string]*Box) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := html.Parse(strings.NewReader(string(data)))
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
	return BuildTree(doc, res, nil)
}

// TestFlexInlineChildrenAreItems pins the measured flex item formation:
// each inline element child is an item of its own, a text run gets an
// anonymous item, and whitespace between them is dropped.
func TestFlexInlineChildrenAreItems(t *testing.T) {
	r := layoutHTML(t, `<style>body{margin:0;font-family:"Liberation Sans";font-size:10pt;line-height:12pt}
.r{display:flex;justify-content:space-between;width:300pt}</style>`+
		`<div class="r" id="a"><span>L1</span><span id="r1">R1</span></div>`+
		`<div class="r" id="b">T2 text<span id="r2">R2</span></div>`+
		`<div class="r" id="c"><span id="l3">L3</span> <span id="m3">M3</span> <span id="r3">R3</span></div>`)
	for _, c := range []struct {
		id   string
		want float64 // right edge of the item
	}{{"r1", 300}, {"r2", 300}} {
		f := byID(t, r, c.id)
		if !near(f.X+f.W, c.want) {
			t.Errorf("#%s right edge %.2f, want %.2f (space-between)", c.id, f.X+f.W, c.want)
		}
	}
	if len(byID(t, r, "a").Children) != 2 || len(byID(t, r, "b").Children) != 2 || len(byID(t, r, "c").Children) != 3 {
		t.Errorf("item counts: a=%d b=%d c=%d, want 2 2 3", len(byID(t, r, "a").Children), len(byID(t, r, "b").Children), len(byID(t, r, "c").Children))
	}
	l, m, rr := byID(t, r, "l3"), byID(t, r, "m3"), byID(t, r, "r3")
	if gap := (300 - l.W - m.W - rr.W) / 2; !near(m.X, l.W+gap) {
		t.Errorf("middle item at %.2f, want %.2f (equal gaps, whitespace dropped)", m.X, l.W+gap)
	}
}

// TestClearfixPseudo checks that a `::after { display: table; clear:
// both }` clearfix contains the floats like the `display: block` one.
func TestClearfixPseudo(t *testing.T) {
	r := layoutHTML(t, `<style>body{margin:0;font-family:"Liberation Sans";font-size:10pt;line-height:12pt}
.row:after{content:" ";display:table;clear:both} .col{float:left;width:50%;height:40pt}</style>`+
		`<div id="w"><div class="row"><div class="col">A</div><div class="col">B</div></div></div><div id="p">after</div>`)
	if w := byID(t, r, "w"); !near(w.H, 40) {
		t.Errorf("wrapper height %.2f, want 40 (clearfix contains the floats)", w.H)
	}
	if p := byID(t, r, "p"); !near(p.Y, 40) {
		t.Errorf("following paragraph at %.2f, want 40", p.Y)
	}
}

// TestAnonymousBlockBackground checks that the anonymous block around
// inline content after a block child takes none of its parent's
// background or shadow, so a gradient is painted once, by the parent.
func TestAnonymousBlockBackground(t *testing.T) {
	r := layoutHTML(t, `<style>#h{background:linear-gradient(red,blue) url(x.png);box-shadow:2pt 2pt black}</style>`+
		`<div id="h"><h1>Title</h1><button>Go</button></div>`)
	h := byID(t, r, "h")
	anon := h.Children[len(h.Children)-1]
	if !anon.Box.Anonymous {
		t.Fatalf("last child of #h is %s, want the anonymous block", anon.Box.Kind)
	}
	if st := anon.Box.Style; st.BackgroundGradient != nil || st.BackgroundImage != "" || st.BoxShadow != nil {
		t.Errorf("anonymous block has gradient %v, image %q, shadow %v; want none", st.BackgroundGradient, st.BackgroundImage, st.BoxShadow)
	}
}

// TestBuildTreeRunningFooter checks that the position: running(footer)
// element of a gobl.html invoice is lifted out of the flow into the
// running map, which the page margin boxes draw from.
func TestBuildTreeRunningFooter(t *testing.T) {
	root, running := buildFor(t, "../../testdata/arca.html")
	footer := running["footer"]
	if footer == nil {
		t.Fatal("no running footer")
	}
	var contains func(b *Box, pred func(*Box) bool) bool
	contains = func(b *Box, pred func(*Box) bool) bool {
		if pred(b) {
			return true
		}
		for _, c := range b.Children {
			if contains(c, pred) {
				return true
			}
		}
		return false
	}
	if !contains(footer, func(b *Box) bool { return b.Kind == TextBox }) {
		var sb strings.Builder
		dumpBoxes(footer, 0, &sb)
		t.Errorf("running footer has no text:\n%s", sb.String())
	}
	if contains(root, func(b *Box) bool { return b == footer }) {
		t.Error("running footer is still in the box tree")
	}
}

// TestAbsoluteImage checks that an absolutely positioned image leaves
// the flow and sits at its insets in its containing block (the catalogue
// sample's QR code: `img { position: absolute; right: 0.5in; bottom: 0.5in }`).
func TestAbsoluteImage(t *testing.T) {
	src := pngDataURL(40, 20)
	r := layoutHTML(t, `<style>body{margin:0;font-family:"Liberation Sans";font-size:10pt;line-height:12pt}
.c{position:relative;width:300pt;height:200pt} .q{position:absolute;right:20pt;bottom:10pt}</style>`+
		`<div class="c"><p id="p" style="margin:0">text</p><img class="q" id="q" src="`+src+`"></div><p id="n" style="margin:0">next</p>`)
	if q := byID(t, r, "q"); !near(q.X, 250) || !near(q.Y, 175) || !near(q.W, 30) || !near(q.H, 15) {
		t.Errorf("absolute image at (%.2f, %.2f) %.2fx%.2f, want (250, 175) 30x15", q.X, q.Y, q.W, q.H)
	}
	if n := byID(t, r, "n"); !near(n.Y, 200) {
		t.Errorf("block after the container at y=%.2f, want 200: the image must not take flow space", n.Y)
	}
}

// TestFormControls checks the reference's rendering of form controls: a
// text input is size characters wide (1ch, the advance of "0": 0.556em
// in Liberation Sans) and one line high (1lh) showing its value, a submit button shows its value, a checked radio
// button carries a dot, a drop-down shows the selected option and a list
// box its rows aligned on the first.
func TestFormControls(t *testing.T) {
	r := layoutHTML(t, `<style>body{margin:0;font-family:"Liberation Sans";font-size:12pt;line-height:14pt} p{margin:0}</style>`+
		`<p>A <input id="t" type="text" size="20" value="hello"> B <input id="s" type="submit"> C <input id="r" type="radio" checked> D</p>`+
		`<p id="dl"><input id="c" type="checkbox"> E</p>`+
		`<p><select id="dd"><option>One</option><option selected>Two</option></select> <select id="lb" size="2"><option>One</option><option>Two</option><option>Three</option></select> E</p>`)
	tb := byID(t, r, "t")
	if !near(tb.W, 20*0.556*12+2+1.5) || !near(tb.H, 14+1.5) {
		t.Errorf("text input %.1fx%.1f, want 136.9x15.5 (20ch + 1pt padding + 1px border by 1lh + border)", tb.W, tb.H)
	}
	if v := textOf(tb); v == nil || strings.TrimSpace(string(v.Text.Runes)) != "hello" {
		t.Error("text input does not show its value")
	}
	if v := textOf(byID(t, r, "s")); v == nil || strings.TrimSpace(string(v.Text.Runes)) != "Submit" {
		t.Error("submit input without a value should read Submit")
	}
	rb := byID(t, r, "r")
	dot := findFrag(r, func(f *Fragment) bool { return f.Box != nil && f.Box.Pseudo == "before" && f.Box.Node == rb.Box.Node })
	if dot == nil || !near(dot.W, 12-4.8) || !near(dot.H, 12-4.8) {
		t.Errorf("checked radio dot missing or mis-sized: %v", dot)
	}
	dd := byID(t, r, "dd")
	v := textOf(dd)
	if v == nil || string(v.Text.Runes) != "Two \u25bc" {
		t.Fatal("drop-down should show the selected option followed by a space and U+25BC")
	}
	if !near(dd.W, v.W+1.5) {
		t.Errorf("drop-down %.2f wide, want its text and arrow between the borders (%.2f), no padding", dd.W, v.W+1.5)
	}
	// An unchecked box holds a space that forms no line, so the box
	// aligns on its bottom edge (measured); the checked one has a line.
	cb := byID(t, r, "c")
	if l := lines(cb); len(l) != 0 {
		t.Errorf("unchecked check box has %d lines, want none", len(l))
	}
	if l := lines(byID(t, r, "dl"))[0]; !near(cb.Y+cb.H, l.Y+l.Baseline) {
		t.Errorf("unchecked check box bottom at %.2f, want on the line's baseline %.2f", cb.Y+cb.H, l.Y+l.Baseline)
	}
	lb := byID(t, r, "lb")
	if !lb.Box.BaselineFirst || !near(lb.H, 2*14+1.5) {
		t.Errorf("list box: baseline-first=%v height %.1f, want true and 29.5 (two rows)", lb.Box.BaselineFirst, lb.H)
	}
}

// TestFormControlSize checks the stylesheet's width and height win over size, cols and rows.
func TestFormControlSize(t *testing.T) {
	r := layoutHTML(t, `<style>body{margin:0;font-family:"Liberation Sans";font-size:12pt} input, textarea{padding:0;border:0}</style>`+
		`<p><input id="i" size="40" style="width:21pt;height:20pt"> <textarea id="ta" cols="40" rows="5" style="width:80pt;height:30pt"></textarea> <input id="a" size="10"></p>`)
	for id, want := range map[string][2]float64{"i": {21, 20}, "ta": {80, 30}, "a": {10 * 0.556 * 12, 0}} {
		f := byID(t, r, id)
		if !near(f.W, want[0]) || (want[1] > 0 && !near(f.H, want[1])) {
			t.Errorf("#%s %.1fx%.1f, want %.1f wide (and %.1f high when set)", id, f.W, f.H, want[0], want[1])
		}
	}
}

// TestNoScript checks that noscript content shows when the document is
// laid out without scripting (parsed with scripting disabled and the
// resolver told so), as the reference shows it, and stays hidden with
// scripting.
func TestNoScript(t *testing.T) {
	const src = `<style>body{margin:0;font-family:"Liberation Sans";font-size:10pt}</style><noscript><p>needsjs</p></noscript><p>after</p>`
	for _, scripting := range []bool{false, true} {
		doc, err := html.ParseWithOptions(strings.NewReader(src), html.ParseOptionEnableScripting(scripting))
		if err != nil {
			t.Fatal(err)
		}
		var sheets []*css.Stylesheet
		for _, n := range cascadia.QueryAll(doc, cascadia.MustCompile("style")) {
			sh, err := css.Parse([]byte(n.FirstChild.Data), nil)
			if err != nil {
				t.Fatal(err)
			}
			sheets = append(sheets, sh)
		}
		res := css.NewResolver(doc, sheets...)
		if !scripting {
			res.NoScript()
		}
		r, err := Layout(context.Background(), doc, res, text.NewFonts(text.Options{}), testImages, "")
		if err != nil {
			t.Fatal(err)
		}
		shown := findFrag(r, func(f *Fragment) bool { return f.Text != nil && strings.Contains(string(f.Text.Runes), "needsjs") }) != nil
		if shown == scripting {
			t.Errorf("scripting=%v: noscript content shown=%v", scripting, shown)
		}
	}
}

// TestListMarkers checks list markers against the reference: an outside
// marker ends where the item's text starts, numbered lists count from
// `start`, an item starting with a paragraph carries its marker on the
// paragraph's first line, and an inside marker is the line's first text.
func TestListMarkers(t *testing.T) {
	r := layoutHTML(t, `<style>body{margin:0;font-family:"Liberation Sans";font-size:10pt}</style>`+
		`<ul><li id="u">ITEMU</li></ul>`+
		`<ol start="9"><li>NINE</li><li id="ten">TEN</li></ol>`+
		`<ol><li><p id="p">PARA</p></li></ol>`+
		`<ul style="list-style:square inside"><li id="in">INSIDE</li></ul>`)
	word := func(w string) *Fragment {
		f := findFrag(r, func(f *Fragment) bool { return f.Text != nil && strings.TrimSpace(string(f.Text.Runes)) == w })
		if f == nil {
			t.Fatalf("no text fragment %q", w)
		}
		return f
	}
	for _, c := range []struct {
		marker, text string
		gap          float64 // text x minus marker x
	}{
		{"•", "ITEMU", 6.28},
		{"10", "TEN", 16.68},
		{"1", "PARA", 11.12},
		{"▪", "INSIDE", 6.32},
	} {
		m, txt := word(c.marker), word(c.text)
		if !near(txt.X-m.X, c.gap) || !near(txt.Y, m.Y) {
			t.Errorf("%s: marker %q at %.2f,%.2f, text at %.2f,%.2f; want the text %.2f right of it on the same line", c.text, c.marker, m.X, m.Y, txt.X, txt.Y, c.gap)
		}
	}
	if in, u := byID(t, r, "in"), byID(t, r, "u"); !near(word("▪").X-in.X, word("ITEMU").X-u.X) {
		t.Errorf("inside marker at %.2f in its item, want at the item's content edge like the outside item's text", word("▪").X-in.X)
	}
}
