package layout

import (
	"strconv"
	"strings"

	"github.com/invopop/amate/internal/css"
	"github.com/invopop/amate/internal/text"
	"golang.org/x/net/html"
)

// Form controls are drawn as the reference draws them: as styled
// inline-blocks whose content comes from the element's attributes (the
// user agent stylesheet has the borders, padding and backgrounds). Text
// and signature inputs that pdf-form enables also become PDF form fields.

// Field is a PDF form field: a signature field, else a text field holding Value, at most MaxLen long (0 for any).
type Field struct {
	Signature   bool
	Name, Value string
	MaxLen      int
}

// controlUnits measures 1ch (the advance of "0") and 1lh (the used line
// height) of a style, the units form control sizes are given in.
func controlUnits(fonts *text.Fonts, res *css.Resolver) func(st *css.Style) (ch, lh float64) {
	fu := fontUnits(fonts)
	lh12 := res.Quirk("line-height-12")
	return func(st *css.Style) (ch, lh float64) {
		ch, _ = fu(st)
		if ch <= 0 {
			ch = st.FontSize * 0.5
		}
		return ch, lineHeightOf(fonts, lh12, st)
	}
}

// formControl fills in what the attributes decide for an input, textarea
// or select: the text shown, and a width or height from size, cols and
// rows (1ch and 1lh as the stylesheet's units). It reports whether the
// box's children are set.
func (b *builder) formControl(n *html.Node, box *Box) bool {
	st := box.Style
	ch, lh := st.FontSize*0.5, st.FontSize*1.2
	if b.units != nil {
		ch, lh = b.units(st)
	}
	switch n.Data {
	case "input":
		switch css.StripVendor(strings.ToLower(attr(n, "type"))) {
		case "checkbox", "radio", "hidden", "image", "file":
			return false // the stylesheet's content rules apply
		case "submit", "reset", "button":
			label := attr(n, "value")
			if label == "" {
				label = map[string]string{"submit": "Submit", "reset": "Reset", "button": ""}[strings.ToLower(attr(n, "type"))]
			}
			box.add(&Box{Kind: TextBox, Text: []rune(label), Style: st, Node: n})
			return true
		case "pdf-signature":
			// An empty box, a signature field when pdf-form enables it.
			if st.PDFForm {
				box.Field = &Field{Signature: true, Name: attr(n, "name")}
			}
			box.add(&Box{Kind: TextBox, Text: []rune(" "), Style: st, Node: n})
		case "password":
			// Shown blank, as the reference shows it.
			box.add(&Box{Kind: TextBox, Text: []rune(" "), Style: st, Node: n})
		default:
			// Text-like: the value, in a box as wide as size characters, a text field when pdf-form enables it.
			v := attr(n, "value")
			if st.PDFForm {
				box.Field = &Field{Name: attr(n, "name"), Value: v, MaxLen: attrInt(n, "maxlength", 0)}
			}
			if v == "" {
				v = " "
			}
			box.add(&Box{Kind: TextBox, Text: []rune(v), Style: st, Node: n})
		}
		// The stylesheet's width and height win over the attributes, as in the reference.
		st = st.Clone()
		if st.Width.IsAuto() {
			st.Width = css.Pt(float64(attrInt(n, "size", 20)) * ch)
		}
		if st.Height.IsAuto() {
			st.Height = css.Pt(lh)
		}
		box.Style = st
		return true
	case "textarea":
		st = st.Clone()
		if st.Width.IsAuto() {
			st.Width = css.Pt(float64(attrInt(n, "cols", 20)) * ch)
		}
		if st.Height.IsAuto() {
			st.Height = css.Pt(float64(attrInt(n, "rows", 2)) * lh)
		}
		box.Style = st
		return false // its text is its content
	case "select":
		var options []*html.Node
		var walk func(c *html.Node)
		walk = func(c *html.Node) {
			for ; c != nil; c = c.NextSibling {
				if c.Type == html.ElementNode && c.Data == "option" {
					options = append(options, c)
				} else if c.Type == html.ElementNode && c.Data == "optgroup" {
					walk(c.FirstChild)
				}
			}
		}
		walk(n.FirstChild)
		size := attrInt(n, "size", 1)
		if hasAttr(n, "multiple") && size <= 1 {
			size = 4
		}
		st = st.Clone()
		if size <= 1 {
			// A drop-down shows the selected option (else the first).
			text := " "
			for i, o := range options {
				if i == 0 || hasAttr(o, "selected") {
					text = optionText(o)
				}
				if hasAttr(o, "selected") {
					break
				}
			}
			st.Height = css.Pt(lh)
			st.WhiteSpace = css.WhiteSpacePre
			box.Style = st
			box.add(&Box{Kind: TextBox, Text: []rune(text + " \u25bc"), Style: st, Node: n})
			return true
		}
		// A list box shows size rows of options, selected ones shaded; it
		// aligns on its first row like the inline table it is in the
		// reference.
		st.Height = css.Pt(float64(size) * lh)
		box.Style = st
		box.BaselineFirst = true
		for _, o := range options {
			ost := b.res.Style(o).Clone()
			ost.Display = css.DisplayBlock
			ost.WhiteSpace = css.WhiteSpacePre
			if hasAttr(o, "selected") {
				ost.Background = css.Color{R: 0.83, G: 0.83, B: 0.83, A: 1}
			}
			ob := &Box{Node: o, Style: ost, Kind: BlockBox}
			ob.add(&Box{Kind: TextBox, Text: []rune(optionText(o)), Style: ost, Node: o})
			box.add(ob)
		}
		return true
	}
	return false
}

// optionText is an option's label: its label attribute, else its text.
func optionText(o *html.Node) string {
	if l := attr(o, "label"); l != "" {
		return l
	}
	var sb strings.Builder
	for c := o.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.TextNode {
			sb.WriteString(c.Data)
		}
	}
	return strings.Join(strings.Fields(sb.String()), " ")
}

func attrInt(n *html.Node, key string, def int) int {
	if v, err := strconv.Atoi(strings.TrimSpace(attr(n, key))); err == nil && v > 0 {
		return v
	}
	return def
}

func hasAttr(n *html.Node, key string) bool {
	for _, a := range n.Attr {
		if a.Key == key {
			return true
		}
	}
	return false
}
