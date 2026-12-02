//go:build !noscript

package amate

import (
	"context"
	"io"
	"strings"

	"github.com/invopop/amate/internal/css"
	"github.com/invopop/amate/internal/layout"
	"github.com/invopop/amate/internal/script"
	"github.com/invopop/amate/internal/text"
	"golang.org/x/net/html"
)

// runScripts executes the document's scripts and their post-layout
// functions, laying the document out again after each round that changed
// it or registered more work, and returns the final layout.
func runScripts(ctx context.Context, doc *html.Node, sheets []*css.Stylesheet, fonts *text.Fonts, images layout.ImageLoader, lang string, load func(string) ([]byte, error), debug io.Writer, lay *layout.Result) (*layout.Result, error) {
	var srcs []string
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == "script" {
			typ := strings.ToLower(attr(n, "type"))
			if typ == "" || strings.Contains(typ, "javascript") || typ == "module" {
				if src := attr(n, "src"); src != "" {
					if b, err := load(src); err == nil {
						srcs = append(srcs, string(b))
					}
				} else {
					var sb strings.Builder
					for c := n.FirstChild; c != nil; c = c.NextSibling {
						sb.WriteString(c.Data)
					}
					srcs = append(srcs, sb.String())
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	if len(srcs) == 0 {
		return lay, nil
	}
	eng := script.New(doc, debug)
	for _, src := range srcs {
		_ = eng.Run(src)
	}
	eng.Settle()
	if eng.Dirty() {
		// The layout made before the scripts ran shows a document
		// they changed.
		res := css.NewResolver(doc, sheets...)
		var err error
		if lay, err = layout.Layout(ctx, doc, res, fonts, images, lang); err != nil {
			return nil, err
		}
	}
	for round := 0; round < 10; round++ {
		fns := eng.TakePostLayout()
		if len(fns) == 0 {
			break
		}
		eng.SetBoxes(elementBoxes(lay))
		for _, fn := range fns {
			eng.Call(fn)
		}
		if !eng.Dirty() && len(eng.TakePostLayoutPeek()) == 0 {
			break
		}
		res := css.NewResolver(doc, sheets...)
		var err error
		if lay, err = layout.Layout(ctx, doc, res, fonts, images, lang); err != nil {
			return nil, err
		}
	}
	return lay, nil
}

// elementBoxes maps every element to the page-relative boxes of its
// fragments, as the scripting API reports them.
func elementBoxes(lay *layout.Result) map[*html.Node][]script.Box {
	out := map[*html.Node][]script.Box{}
	var walk func(f *layout.Fragment)
	walk = func(f *layout.Fragment) {
		if f.Box != nil && f.Box.Node != nil && f.Box.Node.Type == html.ElementNode && f.Text == nil && !f.IsLine {
			i := lay.PageIndexOf(f.Y)
			pg := lay.Pages[i]
			out[f.Box.Node] = append(out[f.Box.Node], script.Box{PageNum: i + 1,
				X: f.X + pg.Margins[css.Left], Y: f.Y - pg.OffsetY + pg.Margins[css.Top], W: f.W, H: f.H})
		}
		for _, c := range f.Children {
			walk(c)
		}
	}
	walk(lay.Root)
	return out
}
