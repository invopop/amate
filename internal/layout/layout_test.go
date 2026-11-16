package layout

import (
	"strings"
	"testing"

	"github.com/andybalholm/cascadia"
	"golang.org/x/net/html"

	"github.com/invopop/merino/internal/css"
	"github.com/invopop/merino/internal/text"
)

// layoutHTML lays out a document given as a string with the bundled
// fonts only, so tests can assert fragment positions in points.
func layoutHTML(t *testing.T, src string) *Result {
	t.Helper()
	doc, err := html.Parse(strings.NewReader(src))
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
	return Layout(doc, res, text.NewFonts(text.Options{}), nil, "")
}

// findFrag returns the first fragment (depth first) satisfying pred,
// looking through the flow and every page's margin boxes.
func findFrag(r *Result, pred func(*Fragment) bool) *Fragment {
	var walk func(f *Fragment) *Fragment
	walk = func(f *Fragment) *Fragment {
		if f == nil {
			return nil
		}
		if pred(f) {
			return f
		}
		for _, c := range f.Children {
			if m := walk(c); m != nil {
				return m
			}
		}
		return nil
	}
	if m := walk(r.Root); m != nil {
		return m
	}
	for _, p := range r.Pages {
		for _, f := range p.MarginBox {
			if m := walk(f); m != nil {
				return m
			}
		}
	}
	return nil
}

// byID finds the fragment of the element with the given id.
func byID(t *testing.T, r *Result, id string) *Fragment {
	t.Helper()
	f := findFrag(r, func(f *Fragment) bool { return f.Box != nil && f.Box.Node != nil && attr(f.Box.Node, "id") == id })
	if f == nil {
		t.Fatalf("no fragment for #%s", id)
	}
	return f
}

// lines returns the line boxes directly inside a block fragment.
func lines(f *Fragment) []*Fragment {
	var out []*Fragment
	for _, c := range f.Children {
		if c.IsLine {
			out = append(out, c)
		}
	}
	return out
}

// textOf finds the first text fragment under f.
func textOf(f *Fragment) *Fragment {
	if f.Text != nil {
		return f
	}
	for _, c := range f.Children {
		if t := textOf(c); t != nil {
			return t
		}
	}
	return nil
}

func near(a, b float64) bool { return a-b < 0.05 && b-a < 0.05 }
