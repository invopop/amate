package css

import (
	"math"
	"os"
	"strings"
	"testing"

	"github.com/andybalholm/cascadia"
	"golang.org/x/net/html"
)

func loadDoc(t *testing.T, path string) (*html.Node, *Resolver) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := html.Parse(strings.NewReader(string(data)))
	if err != nil {
		t.Fatal(err)
	}
	var sheets []*Stylesheet
	for _, n := range cascadia.QueryAll(doc, cascadia.MustCompile("style")) {
		if n.FirstChild != nil {
			sh, err := Parse([]byte(n.FirstChild.Data), nil)
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			sheets = append(sheets, sh)
		}
	}
	return doc, NewResolver(doc, sheets...)
}

func near(a, b float64) bool { return math.Abs(a-b) < 0.01 }

func TestArcaStyles(t *testing.T) {
	doc, r := loadDoc(t, "../../testdata/arca.html")
	body := cascadia.Query(doc, cascadia.MustCompile("body"))
	bs := r.Style(body)
	if !near(bs.FontSize, 9) {
		t.Errorf("body font-size = %v, want 9pt", bs.FontSize)
	}
	if bs.LineHeight.K != Length || !near(bs.LineHeight.V, 13.5) {
		t.Errorf("body line-height = %v, want 13.5pt", bs.LineHeight)
	}
	if len(bs.FontFamily) == 0 || bs.FontFamily[0] != "Inter" {
		t.Errorf("body font-family = %v", bs.FontFamily)
	}
	if bs.Color.String() != "#030712" {
		t.Errorf("body color = %v", bs.Color)
	}
	if !near(bs.Margin[Top].V, 0) {
		t.Errorf("body margin-top = %v (screen rule must not apply)", bs.Margin[Top])
	}
	footer := cascadia.Query(doc, cascadia.MustCompile("footer.print"))
	fs := r.Style(footer)
	if fs.Position != PositionRunning || fs.Running != "footer" {
		t.Errorf("footer.print position = %v %q, want running(footer)", fs.Position, fs.Running)
	}
	if fs.Display != DisplayBlock {
		t.Errorf("footer.print display = %v", fs.Display)
	}
	screen := cascadia.Query(doc, cascadia.MustCompile("footer.screen"))
	if ss := r.Style(screen); ss.Display != DisplayNone {
		t.Errorf("footer.screen display = %v, want none", ss.Display)
	}
	table := cascadia.Query(doc, cascadia.MustCompile("section.lines table"))
	ts := r.Style(table)
	if ts.Display != DisplayTable {
		t.Errorf("lines table display = %v", ts.Display)
	}
	if !ts.BorderCollapse {
		t.Errorf("lines table border-collapse = %v", ts.BorderCollapse)
	}
	if !near(ts.Width.V, 100) || ts.Width.K != Percent {
		t.Errorf("lines table width = %v", ts.Width)
	}
	th := cascadia.Query(doc, cascadia.MustCompile("section.lines th"))
	hs := r.Style(th)
	if hs.FontWeight < 500 {
		t.Errorf("th weight = %d", hs.FontWeight)
	}
	page := r.Page()
	if !near(page.Width, 595.276) || !near(page.Height, 841.89) {
		t.Errorf("page size = %v x %v", page.Width, page.Height)
	}
	if !near(page.Margin[Top], 10*72/25.4) || !near(page.Margin[Bottom], 20*72/25.4) {
		t.Errorf("page margins = %v", page.Margin)
	}
	bc := page.MarginBoxes["bottom-center"]
	if bc == nil || len(bc.Content) != 1 || bc.Content[0].Kind != ContentElement || bc.Content[0].Text != "footer" {
		t.Errorf("bottom-center = %+v", bc)
	}
	if page.Overlay == nil || len(page.Overlay.Content) != 1 || page.Overlay.Content[0].Text != "watermark" {
		t.Errorf("overlay = %+v", page.Overlay)
	}
	if len(page.Counters) != 1 || page.Counters[0].Name != "page" {
		t.Errorf("page counters = %+v", page.Counters)
	}
	// ::before with counter content on the page number.
	pn := cascadia.Query(doc, cascadia.MustCompile("span.page-number"))
	if pn != nil {
		if ps := r.Pseudo(pn, "before"); ps != nil {
			t.Logf("page-number::before content = %+v", ps.Content)
		}
	}
	// Flex container in the header.
	hdr := cascadia.Query(doc, cascadia.MustCompile("header"))
	if hdr != nil {
		hsty := r.Style(hdr)
		t.Logf("header display=%v flex-flow=%v/%v gap=%v", hsty.Display, hsty.FlexDirection, hsty.FlexWrap, hsty.ColumnGap)
	}
	// Count display:none and running elements.
	none, running := 0, 0
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			st := r.Style(n)
			if st.Display == DisplayNone {
				none++
			}
			if st.Position == PositionRunning {
				running++
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	t.Logf("elements with display:none=%d running=%d", none, running)
}

func TestPrintMedia(t *testing.T) {
	cases := map[string]bool{
		"print": true, "screen": false, "all": true, "not screen": true, "only print": true,
		"screen and (min-width: 600px)": false, "print, screen": true, "(min-width: 600px)": true,
	}
	for q, want := range cases {
		if got := PrintMedia(q); got != want {
			t.Errorf("PrintMedia(%q) = %v, want %v", q, got, want)
		}
	}
}

func TestShorthands(t *testing.T) {
	src := `div { margin: 1pt 2pt 3pt; border: 1px solid #ccc; border-radius: 2pt; flex: 1; padding: 10mm }
	p { font: italic bold 12pt/1.5 "Inter", sans-serif; background: rgb(255, 0, 0); }
	span { --x: 4pt; margin-left: var(--x); flex: 0 0 30%; font-weight: bolder; }`
	sh, err := Parse([]byte(src), nil)
	if err != nil {
		t.Fatal(err)
	}
	doc, _ := html.Parse(strings.NewReader(`<div><p><span>x</span></p></div>`))
	r := NewResolver(doc, sh)
	div := cascadia.Query(doc, cascadia.MustCompile("div"))
	ds := r.Style(div)
	if ds.Margin != [4]Value{Pt(1), Pt(2), Pt(3), Pt(2)} {
		t.Errorf("margin = %v", ds.Margin)
	}
	if ds.Border[Top].Style != BorderSolid || !near(ds.Border[Top].Width, 0.75) || ds.Border[Left].Color.String() != "#cccccc" {
		t.Errorf("border = %+v", ds.Border[Top])
	}
	if !near(ds.Radius[0], 2) {
		t.Errorf("radius = %v", ds.Radius)
	}
	if ds.FlexGrow != 1 || ds.FlexShrink != 1 || ds.FlexBasis.K != Length || ds.FlexBasis.V != 0 {
		t.Errorf("flex: 1 → %v %v %v", ds.FlexGrow, ds.FlexShrink, ds.FlexBasis)
	}
	if !near(ds.Padding[Top].V, 28.3465) {
		t.Errorf("padding = %v", ds.Padding[Top])
	}
	p := cascadia.Query(doc, cascadia.MustCompile("p"))
	ps := r.Style(p)
	if ps.FontStyle != FontItalic || ps.FontWeight != 700 || !near(ps.FontSize, 12) || ps.LineHeight.K != Number || ps.LineHeight.V != 1.5 || ps.FontFamily[0] != "Inter" {
		t.Errorf("font shorthand → %+v", ps)
	}
	if ps.Background.String() != "#ff0000" {
		t.Errorf("background = %v", ps.Background)
	}
	span := cascadia.Query(doc, cascadia.MustCompile("span"))
	ss := r.Style(span)
	if !near(ss.Margin[Left].V, 4) {
		t.Errorf("var() margin-left = %v", ss.Margin[Left])
	}
	if ss.FlexGrow != 0 || ss.FlexShrink != 0 || ss.FlexBasis.K != Percent || ss.FlexBasis.V != 30 {
		t.Errorf("flex: 0 0 30%% → %v %v %v", ss.FlexGrow, ss.FlexShrink, ss.FlexBasis)
	}
	if ss.FontWeight != 900 {
		t.Errorf("bolder from 700 = %d", ss.FontWeight)
	}
	if !near(ss.FontSize, 12) {
		t.Errorf("inherited font-size = %v", ss.FontSize)
	}
}

// TestUserAgentPageRules checks that page rules added to the user
// agent's stylesheet apply, and that the document's override them.
func TestUserAgentPageRules(t *testing.T) {
	for _, tc := range []struct {
		author string
		want   float64
	}{
		{"", 36},
		{"@page { margin: 10pt }", 10},
	} {
		doc, _ := html.Parse(strings.NewReader("<p>x</p>"))
		var sheets []*Stylesheet
		if tc.author != "" {
			sh, _ := Parse([]byte(tc.author), nil)
			sheets = append(sheets, sh)
		}
		r := NewResolver(doc, sheets...)
		ua, _ := Parse([]byte("@page { size: 5in 3in; margin: 0.5in }"), nil)
		r.AddUserAgentSheet(ua)
		ps := r.PageFor(PageSelector{First: true})
		if ps.Width != 360 || ps.Height != 216 || ps.Margin[Top] != tc.want {
			t.Errorf("author %q: page %gx%g, margin %g; want 360x216, margin %g", tc.author, ps.Width, ps.Height, ps.Margin[Top], tc.want)
		}
	}
}
