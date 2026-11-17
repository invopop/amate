package paint

import (
	"fmt"
	"strings"

	"golang.org/x/net/html"

	"github.com/invopop/merino/internal/css"
	"github.com/invopop/merino/internal/layout"
	"github.com/invopop/merino/internal/pdf"
)

// Structure tagging (PDF/A-3a). The painter tells the writer which
// logical element each piece of content belongs to, derived from the
// HTML element behind each box: headings, paragraphs, lists with their
// labels and bodies, tables with their rows and cells, figures with
// their alternate text, links with their annotations, footnotes. Text in
// a grouping element (the document, a div, a list item, a table row)
// goes into a paragraph of its own, as the anonymous block that holds
// it would suggest. Elements are declared complete, and written out,
// once their box has been painted to its bottom. Decoration is marked
// as artifacts where it is drawn (see paint.go).

// structEntry is what the painter keeps for a box with structure.
type structEntry struct {
	elem *pdf.StructElem // the box's own element
	body *pdf.StructElem // a list item's label or body, holding its content
	para *pdf.StructElem // the paragraph wrapping the box's lines
}

// structTypes maps HTML elements to standard structure types. Elements
// absent here are transparent: their content belongs to the enclosing
// element.
var structTypes = map[string]string{
	"h1": "H1", "h2": "H2", "h3": "H3", "h4": "H4", "h5": "H5", "h6": "H6",
	"p": "P", "pre": "P", "address": "P",
	"blockquote": "BlockQuote", "code": "Code",
	"ul": "L", "ol": "L", "dl": "L", "menu": "L",
	"li": "LI", "dt": "LI", "dd": "LI",
	"table": "Table", "caption": "Caption",
	"thead": "THead", "tbody": "TBody", "tfoot": "TFoot",
	"tr": "TR", "td": "TD", "th": "TH",
	"img": "Figure", "svg": "Figure", "picture": "Figure", "canvas": "Figure", "video": "Figure", "object": "Figure",
	"figure": "Div", "figcaption": "Caption",
	"section": "Sect", "article": "Art",
	"div": "Div", "nav": "Div", "aside": "Div", "header": "Div", "footer": "Div", "main": "Div",
	"form": "Div", "fieldset": "Div", "details": "Div", "hgroup": "Div",
}

// inlineContent lists the types whose text is written directly under
// them; the lines of any other element go into a paragraph.
var inlineContent = map[string]bool{
	"P": true, "H1": true, "H2": true, "H3": true, "H4": true, "H5": true, "H6": true,
	"TD": true, "TH": true, "Caption": true, "LBody": true, "Lbl": true,
	"Link": true, "Note": true, "Code": true, "Span": true, "Quote": true,
}

// structType gives the element type for a box, and the extra entries
// of its dictionary; "" for a transparent box.
func structType(b *layout.Box) (typ, attrs string) {
	if b.Anonymous || b.Pseudo != "" || b.Node == nil || b.Node.Type != html.ElementNode {
		return "", ""
	}
	if b.Style != nil && b.Style.Float == css.FloatFootnote {
		return "Note", ""
	}
	name := b.Node.Data
	if name == "a" {
		if b.Href != "" {
			return "Link", ""
		}
		return "", ""
	}
	typ = structTypes[name]
	switch typ {
	case "Figure":
		if alt, ok := attr(b.Node, "alt"); ok {
			attrs = "/Alt " + pdf.TextString(alt)
		} else if title, ok := attr(b.Node, "title"); ok {
			attrs = "/Alt " + pdf.TextString(title)
		}
	case "TD", "TH":
		var a []string
		if b.ColSpan > 1 {
			a = append(a, fmt.Sprintf("/ColSpan %d", b.ColSpan))
		}
		if b.RowSpan > 1 {
			a = append(a, fmt.Sprintf("/RowSpan %d", b.RowSpan))
		}
		if typ == "TH" {
			scope := "Column"
			if g := rowGroupOf(b); g != nil && g.Node != nil && g.Node.Data != "thead" {
				scope = "Row"
			}
			a = append(a, "/Scope /"+scope)
		}
		if len(a) > 0 {
			attrs = "/A << /O /Table " + strings.Join(a, " ") + " >>"
		}
	}
	return typ, attrs
}

func attr(n *html.Node, key string) (string, bool) {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val, true
		}
	}
	return "", false
}

// rowGroupOf finds the row group a cell belongs to.
func rowGroupOf(b *layout.Box) *layout.Box {
	for p := b.Parent; p != nil; p = p.Parent {
		if p.Kind == layout.TableRowGroupBox {
			return p
		}
		if p.Kind == layout.TableBox {
			return nil
		}
	}
	return nil
}

// typeOf names an element's type, the document's for nil.
func typeOf(e *pdf.StructElem) string {
	if e == nil {
		return "Document"
	}
	return e.Type
}

// enter opens the structure for a box fragment and returns the function
// that closes it, or nil when the fragment adds none.
func (pt *Painter) enter(f *layout.Fragment) func() {
	b := f.Box
	if !pt.tagged || b == nil || f.IsLine || f.Text != nil {
		return nil
	}
	if pt.clipToVisible && (f.Y+f.H < pt.visTop-0.01 || f.Y > pt.visBot+0.01) {
		// Nothing of the box is on this page: the painter only passes
		// through it on the way to fragments that are.
		return nil
	}
	prev := pt.cur
	if b.Marker {
		// A marker drawn as an image is its list item's label; a text
		// marker is laid out as a text fragment beside the marker box
		// and labelled when that is painted (enterLabel).
		if f.Image == nil {
			return nil
		}
		return pt.enterLabel(b, f)
	}
	ent := pt.elems[b]
	if ent == nil {
		ent = &structEntry{}
		if typ, attrs := structType(b); typ != "" {
			ent.elem = pt.doc.NewStruct(prev, typ, attrs)
			if typ == "LI" {
				body := "LBody"
				if b.Node.Data == "dt" {
					body = "Lbl"
				}
				ent.body = pt.doc.NewStruct(ent.elem, body, "")
			}
		}
	}
	cur := prev
	if ent.body != nil {
		cur = ent.body
	} else if ent.elem != nil {
		cur = ent.elem
	}
	// Lines inside a grouping element go into a paragraph of their own.
	if hasLines(f) && !inlineContent[typeOf(cur)] {
		if ent.para == nil {
			ent.para = pt.doc.NewStruct(cur, "P", "")
		}
		cur = ent.para
	}
	if cur == prev {
		return nil
	}
	pt.elems[b] = ent
	pt.cur = cur
	pt.page.Enter(cur)
	return func() {
		pt.page.Leave()
		pt.cur = prev
		if pt.complete(f) {
			ent.para.Done()
			ent.body.Done()
			ent.elem.Done()
			delete(pt.elems, b)
		}
	}
}

// markerOf returns the list-item marker box a text fragment belongs to,
// or nil.
func markerOf(b *layout.Box) *layout.Box {
	for ; b != nil; b = b.Parent {
		if b.Marker {
			return b
		}
		if b.Kind != layout.TextBox && b.Kind != layout.InlineBox {
			return nil
		}
	}
	return nil
}

// enterLabel opens the label (Lbl) of the list item a marker belongs to
// for the fragment f, part of the marker, and returns the function that
// closes it.
func (pt *Painter) enterLabel(marker *layout.Box, f *layout.Fragment) func() {
	prev := pt.cur
	ent := pt.elems[marker]
	if ent == nil {
		parent := prev
		for p := marker.Parent; p != nil; p = p.Parent {
			if e := pt.elems[p]; e != nil && e.elem != nil && e.elem.Type == "LI" {
				parent = e.elem
				break
			}
		}
		ent = &structEntry{elem: pt.doc.NewStruct(parent, "Lbl", "")}
		pt.elems[marker] = ent
	}
	pt.cur = ent.elem
	pt.page.Enter(ent.elem)
	return func() {
		pt.page.Leave()
		pt.cur = prev
		if pt.complete(f) {
			ent.elem.Done()
			delete(pt.elems, marker)
		}
	}
}

func hasLines(f *layout.Fragment) bool {
	for _, c := range f.Children {
		if c.IsLine {
			return true
		}
	}
	return false
}

// complete reports whether the fragment ends on the page being painted,
// so nothing of its box remains to paint on a later page.
func (pt *Painter) complete(f *layout.Fragment) bool {
	return !pt.clipToVisible || f.Y+f.H <= pt.visBot+0.01
}
