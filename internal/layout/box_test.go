package layout

import (
	"os"
	"strings"
	"testing"

	"github.com/andybalholm/cascadia"
	"golang.org/x/net/html"

	"github.com/invopop/merino/internal/css"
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
