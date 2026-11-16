package layout

import (
	"math"
	"strings"

	"golang.org/x/net/html"

	"github.com/invopop/merino/internal/css"
	"github.com/invopop/merino/internal/text"
)

// Result is the output of a layout run.
type Result struct {
	Pages     []*Page
	PageStyle *css.PageStyle
	Root      *Fragment
}

// Layout lays the document out on pages.
func Layout(doc *html.Node, res *css.Resolver, fonts *text.Fonts, images ImageLoader, lang string) *Result {
	ps := res.Page()
	root, running := BuildTree(doc, res, images)
	assignCounters(root)
	for _, rb := range running {
		assignCounters(rb)
	}
	d := &Doc{fonts: fonts, res: res, page: ps, root: root, running: running, lang: lang,
		counters: map[string]int{}}
	d.cw = ps.Width - ps.Margin[css.Left] - ps.Margin[css.Right]
	d.ch = ps.Height - ps.Margin[css.Top] - ps.Margin[css.Bottom]
	pg := &pager{ch: d.ch}
	P := &margins{truncate: true}
	fl := &floatCtx{}
	rootFrag := d.layoutBlockBox(root, 0, 0, d.cw, d.ch, true, fl, pg, P, layoutOpts{forceW: -1, forceH: -1})
	bottom := rootFrag.Y + rootFrag.H
	bottom = maxf(bottom, fl.bottom())
	// Floats placed directly in the page's formatting context (the root
	// and body are not BFC roots of their own) are painted with the root.
	rootFrag.Children = append(rootFrag.Children, fl.frags...)
	bottom = maxf(bottom, deepestBottom(rootFrag))
	pages := int(math.Ceil(bottom/d.ch - 1e-6))
	if pages < 1 {
		pages = 1
	}
	d.pages = pages
	d.counters["pages"] = pages

	out := &Result{PageStyle: ps, Root: rootFrag}
	for n := 0; n < pages; n++ {
		p := &Page{Index: n, W: ps.Width, H: ps.Height, Margins: ps.Margin, OffsetY: float64(n) * d.ch}
		p.Content = []*Fragment{rootFrag}
		d.counters["page"] = n + 1
		p.MarginBox = d.layoutMarginBoxes()
		p.Overlay = d.layoutOverlay()
		out.Pages = append(out.Pages, p)
	}
	return out
}

// deepestBottom finds the lowest fragment edge (lines moved to later
// pages can extend past their parent's computed height).
func deepestBottom(f *Fragment) float64 {
	b := f.Y + f.H
	for _, c := range f.Children {
		b = maxf(b, deepestBottom(c))
	}
	return b
}

// marginArea returns the rectangle of a page margin box.
func (d *Doc) marginArea(name string) (x, y, w, h float64, ok bool) {
	ps := d.page
	ml, mr, mt, mb := ps.Margin[css.Left], ps.Margin[css.Right], ps.Margin[css.Top], ps.Margin[css.Bottom]
	cw := ps.Width - ml - mr
	switch name {
	case "top-left":
		return ml, 0, cw / 3, mt, true
	case "top-center":
		return ml, 0, cw, mt, true
	case "top-right":
		return ml + cw*2/3, 0, cw / 3, mt, true
	case "bottom-left":
		return ml, ps.Height - mb, cw / 3, mb, true
	case "bottom-center":
		return ml, ps.Height - mb, cw, mb, true
	case "bottom-right":
		return ml + cw*2/3, ps.Height - mb, cw / 3, mb, true
	case "top-left-corner":
		return 0, 0, ml, mt, true
	case "top-right-corner":
		return ps.Width - mr, 0, mr, mt, true
	case "bottom-left-corner":
		return 0, ps.Height - mb, ml, mb, true
	case "bottom-right-corner":
		return ps.Width - mr, ps.Height - mb, mr, mb, true
	case "left-top":
		return 0, mt, ml, (ps.Height - mt - mb) / 3, true
	case "left-middle":
		return 0, mt, ml, ps.Height - mt - mb, true
	case "left-bottom":
		return 0, ps.Height - mb - (ps.Height-mt-mb)/3, ml, (ps.Height - mt - mb) / 3, true
	case "right-top":
		return ps.Width - mr, mt, mr, (ps.Height - mt - mb) / 3, true
	case "right-middle":
		return ps.Width - mr, mt, mr, ps.Height - mt - mb, true
	case "right-bottom":
		return ps.Width - mr, ps.Height - mb - (ps.Height-mt-mb)/3, mr, (ps.Height - mt - mb) / 3, true
	}
	return 0, 0, 0, 0, false
}

// layoutMarginBoxes lays out the page margin boxes for the current page
// counters, in page coordinates.
func (d *Doc) layoutMarginBoxes() []*Fragment {
	var out []*Fragment
	for name, mst := range d.page.MarginBoxes {
		x, y, w, h, ok := d.marginArea(name)
		if !ok {
			continue
		}
		box := d.marginBoxContent(mst)
		if box == nil {
			continue
		}
		e := resolveEdges(box.Style, w)
		P := &margins{}
		frag := d.layoutBlockBox(box, x, y, w, h, true, nil, nil, P, layoutOpts{forceW: w - e.bpHorizontal(), forceH: -1})
		// Vertical alignment inside the margin area: middle by default.
		total := frag.H + e.margin[css.Top] + e.margin[css.Bottom]
		dy := 0.0
		switch box.Style.VerticalAlign {
		case css.VAlignTop:
			dy = 0
		case css.VAlignBottom:
			dy = h - total
		default:
			dy = (h - total) / 2
		}
		if dy < 0 {
			dy = 0
		}
		shiftFragment(frag, 0, y+dy+e.margin[css.Top]-frag.Y)
		out = append(out, frag)
	}
	return out
}

// marginBoxContent builds the box for a margin box style: generated
// content, or the running element it names.
func (d *Doc) marginBoxContent(mst *css.Style) *Box {
	box := &Box{Kind: BlockBox, Style: mst.Clone()}
	box.Style.Width, box.Style.Height = css.Value{K: css.Auto}, css.Value{K: css.Auto}
	for _, it := range mst.Content {
		if it.Kind == css.ContentElement {
			rb := d.running[it.Text]
			if rb == nil {
				continue
			}
			// Fresh parent link; the running box keeps its own style.
			rb.Parent = box
			box.Children = append(box.Children, rb)
		}
	}
	if len(box.Children) == 0 {
		b := &builder{res: d.res, running: map[string]*Box{}}
		b.generated(box, mst.Content, box.Style)
		if len(box.Children) == 0 {
			return nil
		}
		fixupTree(box)
	}
	return box
}

// layoutOverlay lays out the @prince-overlay content centred on the page.
func (d *Doc) layoutOverlay() []*Fragment {
	ost := d.page.Overlay
	if ost == nil {
		return nil
	}
	var rb *Box
	for _, it := range ost.Content {
		if it.Kind == css.ContentElement {
			rb = d.running[it.Text]
		}
	}
	if rb == nil {
		return nil
	}
	P := &margins{}
	frag := d.layoutBlockBox(rb, 0, 0, d.page.Width, d.page.Height, true, nil, nil, P, layoutOpts{forceW: -1, forceH: -1, shrink: true, avail: d.page.Width})
	// Centre on the page unless positioned explicitly.
	st := rb.Style
	cx := (d.page.Width - frag.W) / 2
	cy := (d.page.Height - frag.H) / 2
	if !st.Left.IsAuto() {
		cx = st.Left.Resolve(d.page.Width, 0)
	}
	if !st.Top.IsAuto() {
		cy = st.Top.Resolve(d.page.Height, 0)
	}
	shiftFragment(frag, cx-frag.X, cy-frag.Y)
	frag.Transform = st.Transform
	return []*Fragment{frag}
}

// DebugString dumps a fragment tree.
func DebugString(f *Fragment, depth int) string {
	var sb strings.Builder
	var walk func(fr *Fragment, dep int)
	walk = func(fr *Fragment, dep int) {
		sb.WriteString(strings.Repeat("  ", dep))
		tag := "anon"
		if fr.Box != nil {
			tag = fr.Box.Kind.String()
			if t := fr.Box.Tag(); t != "" {
				tag += ":" + t
				if cls := attr(fr.Box.Node, "class"); cls != "" {
					tag += "." + strings.ReplaceAll(cls, " ", ".")
				}
			}
		}
		if fr.IsLine {
			tag = "line"
		}
		if fr.Text != nil {
			tag = "text " + strings.TrimSpace(string(fr.Text.Runes))
			if len(tag) > 40 {
				tag = tag[:40] + "…"
			}
			if fr.Text.Face != nil {
				tag += " {" + fr.Text.Face.Family + " " + itoa(int64(fr.Text.Face.Weight)) + "}"
			}
		}
		sb.WriteString(tag)
		sb.WriteString(" ")
		sb.WriteString(fmtRect(fr))
		sb.WriteString("\n")
		for _, c := range fr.Children {
			walk(c, dep+1)
		}
	}
	walk(f, depth)
	return sb.String()
}

func fmtRect(f *Fragment) string {
	return "[" + ftoa(f.X) + "," + ftoa(f.Y) + " " + ftoa(f.W) + "x" + ftoa(f.H) + "]"
}

func ftoa(v float64) string {
	s := strings.TrimRight(strings.TrimRight(formatFloat(v), "0"), ".")
	if s == "" || s == "-0" {
		return "0"
	}
	return s
}

func formatFloat(v float64) string {
	return strings.TrimSpace(strings.Replace(strings.Replace(
		string(appendFloat(nil, v)), "+", "", 1), "e0", "", 1))
}

func appendFloat(b []byte, v float64) []byte {
	// two decimals
	neg := v < 0
	if neg {
		v = -v
	}
	i := int64(v)
	frac := int64((v - float64(i)) * 100)
	if neg {
		b = append(b, '-')
	}
	b = append(b, []byte(itoa(i))...)
	b = append(b, '.')
	if frac < 10 {
		b = append(b, '0')
	}
	b = append(b, []byte(itoa(frac))...)
	return b
}

func itoa(i int64) string {
	if i == 0 {
		return "0"
	}
	var buf [20]byte
	n := len(buf)
	for i > 0 {
		n--
		buf[n] = byte('0' + i%10)
		i /= 10
	}
	return string(buf[n:])
}
