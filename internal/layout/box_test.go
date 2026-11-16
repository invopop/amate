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
