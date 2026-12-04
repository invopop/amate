// Package paint draws laid-out fragments into a PDF document.
package paint

import (
	"image"
	"math"
	"net/url"
	"strings"

	"github.com/invopop/amate/internal/css"
	"github.com/invopop/amate/internal/layout"
	"github.com/invopop/amate/internal/pdf"
	"github.com/invopop/amate/internal/svg"
	"github.com/invopop/amate/internal/text"
	"golang.org/x/net/html"
)

// Painter renders pages.
type Painter struct {
	doc *pdf.Document
	// streamed holds the PDF pages whose body was painted during layout,
	// by page index, until Render finishes them.
	streamed map[int]*pdf.Page
	images   map[imageKey]*pdf.Image
	svgs     map[*layout.Image]*svg.Image // parsed SVGs; nil when parsing failed
	// Current page context.
	page           *pdf.Page
	offX, offY     float64 // flow → page translation
	markX, markY   float64 // the room printer's marks add around the page, which annotations are moved by too
	visTop, visBot float64 // visible flow range for culling
	clipToVisible  bool
	skipPinned     bool // body pass: page floats are painted in their own pass
	// shaper gives SVG <text> its glyphs from the document's fonts.
	shaper svg.TextShaper
	// Structure tagging (structure.go): whether the document is tagged,
	// the entries of the boxes whose elements are open, and the element
	// the content being painted belongs to.
	tagged bool
	elems  map[*layout.Box]*structEntry
	cur    *pdf.StructElem
	// placed records the boxes whose anchor and bookmark are written,
	// so a box continued over pages registers once, where it starts.
	placed map[*layout.Box]bool
	// fields records the boxes whose form field is written.
	fields map[*layout.Box]bool
	// textFields is whether text inputs can become text fields, off in PDF/A whose fonts must be embedded.
	textFields bool
	// layered counts the transforms and opacity groups open, which a field's appearance would leave out.
	layered int
	// ctm is the transforms open, in the flow's space, which a signature field's rectangle follows.
	ctm [6]float64
	// deferred holds the boxes a stacking context paints in its layers
	// (stack.go), which the tree-order walk passes over.
	deferred map[*layout.Fragment]bool
	pending  map[*layout.Box][]layer
	// root is the fragment of the root element, the root stacking context.
	root *layout.Fragment
	// canvas is the box whose background paints the page area instead of
	// its own (canvasBox).
	canvas *layout.Box
	// bounds is the clip in force in flow coordinates, nil when there is
	// none (or a transform makes flow coordinates meaningless).
	bounds *[4]float64
}

// SetFonts lets SVG images draw their <text> with the document's fonts.
func (pt *Painter) SetFonts(f *text.Fonts) {
	if f != nil {
		pt.shaper = svgShaper{f}
	}
}

// svgShaper shapes SVG text with text.Fonts.
type svgShaper struct{ fonts *text.Fonts }

func (s svgShaper) Shape(str string, families []string, weight int, italic bool, size float64) []svg.ShapedRun {
	runes := []rune(str)
	style := css.FontNormal
	if italic {
		style = css.FontItalic
	}
	if len(families) == 0 {
		families = []string{"sans-serif"}
	}
	var out []svg.ShapedRun
	for _, run := range s.fonts.Shape(text.Item{Text: runes, Families: families, Weight: weight, Style: style, Size: size}) {
		sr := svg.ShapedRun{Face: run.Face, Advance: run.Advance}
		pen := 0.0
		texts := text.ClusterTexts(run, runes)
		for i, g := range run.Glyphs {
			sr.Glyphs = append(sr.Glyphs, pdf.PlacedGlyph{GID: g.GID, X: pen + g.XOffset, Y: -g.YOffset, Text: texts[i]})
			pen += g.Advance
		}
		out = append(out, sr)
	}
	return out
}

type imageKey struct {
	img  *layout.Image
	w, h int
}

// New creates a painter for a document.
func New(doc *pdf.Document) *Painter {
	return &Painter{doc: doc, images: map[imageKey]*pdf.Image{}, svgs: map[*layout.Image]*svg.Image{},
		tagged: doc.Tagged(), elems: map[*layout.Box]*structEntry{}, placed: map[*layout.Box]bool{}, fields: map[*layout.Box]bool{}, textFields: !doc.PDFA(), ctm: identity, deferred: map[*layout.Fragment]bool{}, pending: map[*layout.Box][]layer{}}
}

// Render draws every page of the layout result. Pages streamed during
// layout (Page.Streamed) had their body painted by Body already and get
// their margin boxes, overlays and marks here.
func (pt *Painter) Render(res *layout.Result) {
	for _, pg := range res.Pages {
		p := pt.streamed[pg.Index]
		if p == nil {
			p = pt.Body(pg, res.PinnedOn(pg.Index))
		}
		pt.Extras(p, pg)
	}
}

// marksExtra is how far the media box grows beyond the page box on each
// side when the page carries printer's marks: the bleed plus a fixed 48pt
// left and right and 57pt top and bottom (measured), the page box sitting
// in the middle as the trim box.
func marksExtra(pg *layout.Page) (extraX, extraY, bleed float64) {
	if ps := pg.PageStyle; ps != nil && ps.PrintMarks() {
		bleed = ps.BleedWidth()
		return bleed + 48, bleed + 57, bleed
	}
	return 0, 0, 0
}

// Body adds the page to the document and paints its background, border,
// body content and the fragments pinned to it. The page's margin boxes
// come later with Extras, so a page can be painted while the layout goes
// on (streaming) and finished once running strings and the page count
// are known.
func (pt *Painter) Body(pg *layout.Page, pinned []*layout.Fragment) *pdf.Page {
	// Pages can differ in size and margins (:first, :left/:right,
	// named pages); the flow keeps the default page's width.
	ml, mt := pg.Margins[css.Left], pg.Margins[css.Top]
	ch := pg.H - mt - pg.Margins[css.Bottom]
	extraX, extraY, bleed := marksExtra(pg)
	pt.markX, pt.markY = extraX, extraY
	p := pt.doc.AddPage(pg.W+2*extraX, pg.H+2*extraY)
	pt.page = p
	if pg.Streamed {
		if pt.streamed == nil {
			pt.streamed = map[int]*pdf.Page{}
		}
		pt.streamed[pg.Index] = p
	}
	if extraX > 0 {
		mh := pg.H + 2*extraY
		p.TrimBox = &[4]float64{extraX, mh - extraY - pg.H, extraX + pg.W, mh - extraY}
		p.BleedBox = &[4]float64{extraX - bleed, mh - extraY - pg.H - bleed, extraX + pg.W + bleed, mh - extraY + bleed}
		p.Save()
		p.Transform(1, 0, 0, 1, extraX, extraY)
	}
	// The page context's background paints the whole page box (and
	// the bleed around it); it and the page border are decoration.
	pt.cur = nil
	p.BeginArtifact("")
	if pg.Style != nil && (pg.Style.Background.Visible() || pg.BgImage != nil) {
		pt.offX, pt.offY = 0, 0
		pt.visTop, pt.visBot = -1e9, 1e9
		pt.clipToVisible = false
		pt.background(&layout.Fragment{X: -bleed, Y: -bleed, W: pg.W + 2*bleed, H: pg.H + 2*bleed, Box: &layout.Box{Style: pg.Style, BgImage: pg.BgImage}})
	}
	pt.canvas = nil
	if len(pg.Content) > 0 {
		pt.canvas = canvasBox(pg.Content[0])
	}
	if cb := pt.canvas; cb != nil {
		pt.offX, pt.offY = 0, 0
		pt.visTop, pt.visBot = -1e9, 1e9
		pt.clipToVisible = false
		// It covers the page box inside its border, padding included
		// (measured).
		in := pg.Margins
		if ps := pg.PageStyle; ps != nil {
			for i := range in {
				in[i] = ps.Margin[i] + ps.BorderWidth[i]
			}
		}
		pt.background(&layout.Fragment{X: in[css.Left], Y: in[css.Top], W: pg.W - in[css.Left] - in[css.Right], H: pg.H - in[css.Top] - in[css.Bottom], Box: &layout.Box{Style: cb.Style, BgImage: cb.BgImage}})
	}
	if ps := pg.PageStyle; ps != nil {
		// The page box's border sits inside its margins.
		bx, by := ps.Margin[css.Left], ps.Margin[css.Top]
		bw, bh := pg.W-ps.Margin[css.Left]-ps.Margin[css.Right], pg.H-ps.Margin[css.Top]-ps.Margin[css.Bottom]
		if w := ps.BorderWidth[css.Top]; w > 0 {
			p.FillRect(bx, by, bw, w, col(ps.BorderColor[css.Top]))
		}
		if w := ps.BorderWidth[css.Bottom]; w > 0 {
			p.FillRect(bx, by+bh-w, bw, w, col(ps.BorderColor[css.Bottom]))
		}
		if w := ps.BorderWidth[css.Left]; w > 0 {
			p.FillRect(bx, by, w, bh, col(ps.BorderColor[css.Left]))
		}
		if w := ps.BorderWidth[css.Right]; w > 0 {
			p.FillRect(bx+bw-w, by, w, bh, col(ps.BorderColor[css.Right]))
		}
	}
	p.EndArtifact()
	// Body content: clip to the page area's height (what spills over a
	// page break paints on the next page) but not its width, as the
	// reference lets boxes with negative outside margins reach into the
	// side margins.
	p.Save()
	p.ClipRect(0, mt, pg.W, ch)
	pt.offX, pt.offY = ml, mt-pg.OffsetY
	pt.visTop, pt.visBot = pg.OffsetY, pg.OffsetY+ch
	pt.clipToVisible = true
	p.Transform(1, 0, 0, 1, pt.offX, pt.offY)
	pt.skipPinned = true
	for _, f := range pg.Content {
		pt.root = f
		pt.fragment(f)
	}
	pt.root = nil
	p.Restore()
	// Page floats pinned to this page: unclipped, so they may hang into
	// the margin as the reference lets them.
	pt.skipPinned = false
	pt.clipToVisible = false
	p.Save()
	p.Transform(1, 0, 0, 1, pt.offX, pt.offY)
	for _, f := range pinned {
		pt.fragment(f)
	}
	p.Restore()
	if extraX > 0 {
		p.Restore()
	}
	// The body is final: out it goes, so a long document holds one
	// page's drawing at a time.
	p.EndBody()
	return p
}

// Extras paints the page's margin boxes, overlays and printer's marks.
func (pt *Painter) Extras(p *pdf.Page, pg *layout.Page) {
	pt.page = p
	// Margin boxes, overlays and marks are pagination artifacts: not
	// part of the document's logical structure.
	pt.cur = nil
	p.BeginArtifact("Pagination")
	defer p.EndArtifact()
	extraX, extraY, bleed := marksExtra(pg)
	pt.markX, pt.markY = extraX, extraY
	if extraX > 0 {
		p.Save()
		p.Transform(1, 0, 0, 1, extraX, extraY)
	}
	// Margin boxes and overlays are in page coordinates.
	pt.offX, pt.offY = 0, 0
	pt.visTop, pt.visBot = -1e9, 1e9
	pt.clipToVisible = false
	pt.skipPinned = false
	for _, f := range pg.MarginBox {
		pt.fragment(f)
	}
	for _, f := range pg.Overlay {
		pt.overlay(f)
	}
	if extraX > 0 {
		pt.marks(pg, bleed)
		p.Restore()
	}
}

// marks draws crop marks at the page box's corners and cross marks at
// its sides, in page box coordinates: measured against the reference,
// crop marks are 24pt lines starting 6pt (the bleed) out from each
// corner, cross marks a 60pt line, a 24pt line and a 6pt circle centred
// 18pt out from the middle of each side, all 0.1pt wide.
func (pt *Painter) marks(pg *layout.Page, bleed float64) {
	ps := pg.PageStyle
	length, offset := 24.0, bleed
	if ps.MarkLength > 0 {
		length = ps.MarkLength
	}
	if ps.MarkOffset > 0 {
		offset = ps.MarkOffset
	}
	black := pdf.Color{A: 1}
	line := func(x0, y0, x1, y1 float64) {
		pt.page.Path([]pdf.PathOp{{Op: 'M', Pts: [3][2]float64{{x0, y0}}}, {Op: 'L', Pts: [3][2]float64{{x1, y1}}}}, nil, &black, 0.1)
	}
	w, h := pg.W, pg.H
	if ps.MarksCrop {
		for _, c := range [][2]float64{{0, 0}, {w, 0}, {0, h}, {w, h}} {
			sx, sy := -1.0, -1.0
			if c[0] > 0 {
				sx = 1
			}
			if c[1] > 0 {
				sy = 1
			}
			line(c[0], c[1]+sy*offset, c[0], c[1]+sy*(offset+length))
			line(c[0]+sx*offset, c[1], c[0]+sx*(offset+length), c[1])
		}
	}
	if ps.MarksCross {
		cross := func(cx, cy float64) {
			line(cx-30, cy, cx+30, cy)
			line(cx, cy-12, cx, cy+12)
			const k = 0.5523 * 6
			ops := []pdf.PathOp{{Op: 'M', Pts: [3][2]float64{{cx + 6, cy}}},
				{Op: 'C', Pts: [3][2]float64{{cx + 6, cy + k}, {cx + k, cy + 6}, {cx, cy + 6}}},
				{Op: 'C', Pts: [3][2]float64{{cx - k, cy + 6}, {cx - 6, cy + k}, {cx - 6, cy}}},
				{Op: 'C', Pts: [3][2]float64{{cx - 6, cy - k}, {cx - k, cy - 6}, {cx, cy - 6}}},
				{Op: 'C', Pts: [3][2]float64{{cx + k, cy - 6}, {cx + 6, cy - k}, {cx + 6, cy}}}}
			pt.page.Path(ops, nil, &black, 0.1)
		}
		cross(w/2, -18)
		cross(w/2, h+18)
		cross(-18, h/2)
		cross(w+18, h/2)
	}
}

func (pt *Painter) overlay(f *layout.Fragment) {
	p := pt.page
	p.Save()
	if len(f.Transform) > 0 {
		pt.applyTransform(f.Transform, f, [2]css.Value{css.Pct(50), css.Pct(50)})
	}
	pt.fragment(f)
	p.Restore()
}

// applyTransform multiplies the transform list into the page's matrix
// about the fragment's transform origin (percentages of its box), and
// returns the matrix they make together.
func (pt *Painter) applyTransform(list []css.Transform, f *layout.Fragment, origin [2]css.Value) [6]float64 {
	m := identity
	apply := func(n [6]float64) {
		pt.page.Transform(n[0], n[1], n[2], n[3], n[4], n[5])
		m = concat(n, m)
	}
	cx := f.X + origin[0].Resolve(f.W, 0)
	cy := f.Y + origin[1].Resolve(f.H, 0)
	apply([6]float64{1, 0, 0, 1, cx, cy})
	for _, tr := range list {
		switch tr.Kind {
		case "rotate":
			a := tr.Deg * math.Pi / 180
			apply([6]float64{math.Cos(a), math.Sin(a), -math.Sin(a), math.Cos(a), 0, 0})
		case "scale":
			if len(tr.Args) == 2 {
				apply([6]float64{tr.Args[0].V, 0, 0, tr.Args[1].V, 0, 0})
			}
		case "translate":
			if len(tr.Args) == 2 {
				apply([6]float64{1, 0, 0, 1, tr.Args[0].Resolve(f.W, 0), tr.Args[1].Resolve(f.H, 0)})
			}
		case "matrix":
			apply(tr.M)
		}
	}
	apply([6]float64{1, 0, 0, 1, -cx, -cy})
	return m
}

// identity is the matrix that changes nothing.
var identity = [6]float64{1, 0, 0, 1, 0, 0}

// concat returns the matrix that applies m and then n, as a page's matrix takes one more.
func concat(m, n [6]float64) [6]float64 {
	return [6]float64{
		m[0]*n[0] + m[1]*n[2], m[0]*n[1] + m[1]*n[3],
		m[2]*n[0] + m[3]*n[2], m[2]*n[1] + m[3]*n[3],
		m[4]*n[0] + m[5]*n[2] + n[4], m[4]*n[1] + m[5]*n[3] + n[5],
	}
}

// through returns the box around the rectangle once the open transforms have moved it.
func (pt *Painter) through(x, y, w, h float64) (float64, float64, float64, float64) {
	m := pt.ctm
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, c := range [4][2]float64{{x, y}, {x + w, y}, {x, y + h}, {x + w, y + h}} {
		px, py := c[0]*m[0]+c[1]*m[2]+m[4], c[0]*m[1]+c[1]*m[3]+m[5]
		x0, y0, x1, y1 = math.Min(x0, px), math.Min(y0, py), math.Max(x1, px), math.Max(y1, py)
	}
	return x0, y0, x1 - x0, y1 - y0
}

func col(c css.Color) pdf.Color { return pdf.Color{R: c.R, G: c.G, B: c.B, A: c.A} }

func (pt *Painter) visible(f *layout.Fragment) bool {
	if !pt.clipToVisible {
		return true
	}
	// Half-open: a fragment starting exactly at the page bottom belongs to
	// the next page only (a pushed line sits exactly on the boundary).
	return f.Y+f.H > pt.visTop+0.01 && f.Y < pt.visBot-0.01
}

// fragment paints a fragment and its children.
func (pt *Painter) fragment(f *layout.Fragment) {
	if f.Pinned && pt.skipPinned || pt.deferred[f] {
		return
	}
	if pt.clipToVisible && f.Text == nil && f.SubBottom > f.SubTop && (f.SubBottom < pt.visTop-0.01 || f.SubTop > pt.visBot+0.01) {
		// The whole subtree lies on another page (extents are filled by
		// the layout; a degenerate range means they are not).
		return
	}
	if f.Text != nil {
		if len(f.Transform) > 0 {
			// Text of a vertical flow, turned about its centre.
			pt.page.Save()
			defer pt.page.Restore()
			pt.applyTransform(f.Transform, f, [2]css.Value{css.Pct(50), css.Pct(50)})
		}
		if pt.visible(f) {
			if m := markerOf(f.Box); m != nil && pt.tagged {
				leave := pt.enterLabel(m, f)
				pt.text(f)
				leave()
			} else {
				pt.text(f)
			}
		}
		return
	}
	if leave := pt.enter(f); leave != nil {
		defer leave()
	}
	if f.Image != nil && f.Box != nil && f.Box.Image != nil {
		if pt.visible(f) {
			if len(f.Box.Style.Transform) > 0 {
				pt.page.Save()
				pt.applyTransform(f.Box.Style.Transform, f, f.Box.Style.TransformOrigin)
			}
			if op := f.Box.Style.Opacity; op < 1 {
				pt.page.BeginGroup(op)
				defer pt.page.EndGroup()
			}
			pt.decoration(f, true)
			pt.image(f)
			pt.decoration(f, false)
			pt.link(f)
			if len(f.Box.Style.Transform) > 0 {
				pt.page.Restore()
			}
		}
		return
	}
	if f.IsLine {
		if !pt.visible(f) {
			return
		}
		for _, c := range f.Children {
			pt.fragment(c)
		}
		return
	}
	// Box fragment.
	leaf := len(f.Children) == 0
	if leaf && !pt.visible(f) {
		return
	}
	pt.place(f)
	if f.Box != nil && len(f.Box.Style.Transform) > 0 && f.Box.Kind != layout.InlineBox {
		// A transformed box paints its whole subtree under the transform
		// about its transform-origin; layout is unaffected (CSS
		// Transforms §1).
		pt.page.Save()
		defer pt.page.Restore()
		m := pt.applyTransform(f.Box.Style.Transform, f, f.Box.Style.TransformOrigin)
		bounds, ctm := pt.bounds, pt.ctm
		pt.bounds, pt.ctm = nil, concat(m, pt.ctm)
		pt.layered++
		defer func() { pt.bounds, pt.ctm = bounds, ctm; pt.layered-- }()
	}
	if f.Box != nil && f.Box.Style.Opacity < 1 {
		pt.page.BeginGroup(f.Box.Style.Opacity)
		pt.layered++
		defer func() { pt.page.EndGroup(); pt.layered-- }()
	}
	// A text field's drawing becomes its appearance (not in PDF/A, nor under a transform or opacity the appearance would lose).
	field := f.Box != nil && f.Box.Field != nil && pt.visible(f)
	drawn := field && !f.Box.Field.Signature && pt.textFields && pt.layered == 0
	if drawn {
		pt.page.BeginField()
	}
	if pt.visible(f) && pt.inBounds(f) {
		pt.decoration(f, true)
		pt.decoration(f, false)
	}
	clip := clips(f)
	bounds := pt.bounds
	if clip {
		pt.page.Save()
		pt.clip(f)
	}
	pt.children(f, f == pt.root || stacking(f.Box))
	if clip {
		pt.page.Restore()
		pt.bounds = bounds
	}
	if drawn {
		pt.field(f, pt.page.EndField())
	} else if field {
		pt.field(f, nil)
	}
	if pt.visible(f) {
		pt.link(f)
	}
}

// field adds the form field of f's box, once as the box's fragment is painted more than once: a signature field, or a text field drawn as data (none without it, in PDF/A or under a transform or opacity).
func (pt *Painter) field(f *layout.Fragment, data []byte) {
	b := f.Box
	if pt.fields[b] {
		return
	}
	pt.fields[b] = true
	x, y := f.X+pt.offX+pt.markX, f.Y+pt.offY+pt.markY
	if b.Field.Signature {
		// A widget's rectangle is outside the page's matrix, so it is moved here.
		sx, sy, sw, sh := pt.through(f.X, f.Y, f.W, f.H)
		pt.page.SignatureField(sx+pt.offX+pt.markX, sy+pt.offY+pt.markY, sw, sh, b.Field.Name)
		return
	}
	if data == nil {
		return
	}
	st := b.Style
	tf := pdf.TextField{Name: b.Field.Name, Value: b.Field.Value, MaxLen: b.Field.MaxLen, FontSize: st.FontSize, Color: col(st.Color), Font: fieldFont(st.FontFamily)}
	rtl := st.Direction == css.RTL
	switch st.TextAlign {
	case css.AlignCenter:
		tf.Align = 1
	case css.AlignRight:
		tf.Align = 2
	case css.AlignEnd:
		if !rtl {
			tf.Align = 2
		}
	case css.AlignStart:
		if rtl {
			tf.Align = 2
		}
	}
	// A viewer redraws one width, colour and style: four sides alike (solid, dashed or dotted) or a solid bottom alone, else none.
	side, bw := st.Border[css.Bottom], st.BorderWidth(css.Bottom)
	switch {
	case bw == 0:
	case st.Border[css.Top] == side && st.Border[css.Right] == side && st.Border[css.Left] == side:
		switch side.Style {
		case css.BorderSolid:
			tf.Border = "S"
		case css.BorderDashed:
			tf.Border, tf.BorderDash = "D", []float64{bw * 3, bw * 3}
		case css.BorderDotted:
			tf.Border, tf.BorderDash = "D", []float64{bw, bw}
		}
	case side.Style == css.BorderSolid && st.BorderWidth(css.Top) == 0 && st.BorderWidth(css.Right) == 0 && st.BorderWidth(css.Left) == 0:
		tf.Border = "U"
	}
	tf.BorderWidth, tf.BorderColor = bw, col(side.Color)
	pt.page.TextField(x, y, f.W, f.H, f.X, f.Y, tf, data)
}

// fieldFont is the standard font closest to the first family it recognises, which a viewer types an edited value in.
func fieldFont(families []string) string {
	for _, fam := range families {
		fam = strings.ToLower(fam)
		switch {
		case strings.Contains(fam, "mono") || strings.Contains(fam, "courier"):
			return "Courier"
		case strings.Contains(fam, "sans") || strings.Contains(fam, "arial") || strings.Contains(fam, "helvetica"):
			return "Helvetica"
		case strings.Contains(fam, "serif") || strings.Contains(fam, "times") || strings.Contains(fam, "georgia"):
			return "Times-Roman"
		}
	}
	return "Helvetica"
}

// canvasBox is the box whose background paints the page area of every
// page, under the content and over the page context's background, in
// place of its own (CSS Backgrounds 3 §2.11.2, measured): the root
// element's, or the body's when the root has none. Nil when neither has
// one.
func canvasBox(root *layout.Fragment) *layout.Box {
	if root == nil || root.Box == nil {
		return nil
	}
	if hasBackground(root.Box) {
		return root.Box
	}
	for _, c := range root.Box.Children {
		if c.Node != nil && c.Node.Type == html.ElementNode && c.Node.Data == "body" {
			if hasBackground(c) {
				return c
			}
			break
		}
	}
	return nil
}

// hasBackground reports whether a box paints a background.
func hasBackground(b *layout.Box) bool {
	st := b.Style
	return st != nil && (st.Background.Visible() || st.BackgroundImage != "" || st.BackgroundGradient != nil)
}

// decoration paints the background (bg) or the borders of a box, as an
// artifact of a tagged document.
func (pt *Painter) decoration(f *layout.Fragment, bg bool) {
	if bg && f.Box != nil && f.Box == pt.canvas {
		return
	}
	pt.page.BeginArtifact("")
	if bg {
		pt.background(f)
	} else {
		pt.borders(f)
	}
	pt.page.EndArtifact()
}

func (pt *Painter) background(f *layout.Fragment) {
	if f.Box == nil {
		return
	}
	st := f.Box.Style
	x, w := f.X, f.W
	pt.shadows(f)
	// Continued inline boxes draw no start/end edges but keep the background.
	if st.Background.Visible() {
		pt.page.FillRoundedRect(x, f.Y, w, f.H, clampRadius(st.Radius, w, f.H), col(st.Background))
	}
	// A gradient or an image paints over the colour, with or without one.
	if g := st.BackgroundGradient; g != nil {
		pt.gradient(f, g)
	}
	if img := f.Box.BgImage; img != nil && !img.Missing {
		pt.backgroundImage(f, img)
	}
	pt.insetShadows(f)
}

// backgroundImage draws a box's background image: sized by
// background-size, placed by background-position and tiled by
// background-repeat inside the border box.
func (pt *Painter) backgroundImage(f *layout.Fragment, img *layout.Image) {
	st := f.Box.Style
	bw, bh := f.W, f.H
	iw, ih := img.W, img.H
	if dpi := st.BackgroundImageResolution; dpi > 0 {
		iw, ih = iw*96/dpi, ih*96/dpi
	}
	if iw <= 0 || ih <= 0 {
		// An SVG without intrinsic dimensions fills the box.
		iw, ih = bw, bh
	}
	switch st.BackgroundSizeKW {
	case "cover":
		sc := math.Max(bw/iw, bh/ih)
		iw, ih = iw*sc, ih*sc
	case "contain":
		sc := math.Min(bw/iw, bh/ih)
		iw, ih = iw*sc, ih*sc
	default:
		sw, sh := st.BackgroundSize[0], st.BackgroundSize[1]
		switch {
		case !sw.IsAuto() && !sh.IsAuto():
			iw, ih = sw.Resolve(bw, iw), sh.Resolve(bh, ih)
		case !sw.IsAuto():
			nw := sw.Resolve(bw, iw)
			ih, iw = ih*nw/iw, nw
		case !sh.IsAuto():
			nh := sh.Resolve(bh, ih)
			iw, ih = iw*nh/ih, nh
		}
	}
	if iw <= 0 || ih <= 0 {
		return
	}
	offset := func(v css.Value, box, im float64) float64 {
		if v.IsPercent() {
			return v.Resolve(box-im, 0)
		}
		return v.Resolve(box, 0)
	}
	x0 := f.X + offset(st.BackgroundPosition[0], bw, iw)
	y0 := f.Y + offset(st.BackgroundPosition[1], bh, ih)
	draw := func(x, y float64) {
		if img.SVG {
			if vec := pt.vector(img); vec != nil && vec.Paint(pt.page, x, y, iw, ih) == nil {
				return
			}
		}
		if pimg := pt.pdfImage(img, iw, ih); pimg != nil {
			pt.page.Image(pimg, x, y, iw, ih)
		}
	}
	pt.page.Save()
	pt.page.ClipRect(f.X, f.Y, bw, bh)
	repX := st.BackgroundRepeat == 0 || st.BackgroundRepeat == 2
	repY := st.BackgroundRepeat == 0 || st.BackgroundRepeat == 3
	startX, endX := x0, x0
	if repX {
		startX = x0 - math.Ceil((x0-f.X)/iw)*iw
		endX = f.X + bw
	}
	startY, endY := y0, y0
	if repY {
		startY = y0 - math.Ceil((y0-f.Y)/ih)*ih
		endY = f.Y + bh
	}
	tiles := 0
	for y := startY; y <= endY && tiles < 400; y += ih {
		for x := startX; x <= endX && tiles < 400; x += iw {
			draw(x, y)
			tiles++
		}
	}
	pt.page.Restore()
}

func (pt *Painter) borders(f *layout.Fragment) {
	if f.Box == nil {
		return
	}
	st := f.Box.Style
	b := st.Border
	if f.Box.Kind == layout.TableCellBox && f.Box.Parent != nil {
		if tbl := tableOf(f.Box); tbl != nil && tbl.Style.BorderCollapse {
			for i := range b {
				b[i].Width /= 2
			}
		}
	}
	inline := f.Box.Kind == layout.InlineBox
	drawLeft := !inline || f.First || st.DecorationClone
	drawRight := !inline || f.Last || st.DecorationClone
	drawTop := !f.CutTop || st.DecorationClone
	drawBottom := !f.CutBottom || st.DecorationClone
	// Uniform solid border with radius: stroke the rounded path.
	if st.Radius != [4]float64{} && b[0].Width > 0 && b[0] == b[1] && b[1] == b[2] && b[2] == b[3] && b[0].Style == css.BorderSolid && drawLeft && drawRight && drawTop && drawBottom {
		w := b[0].Width
		pt.page.Save()
		pt.page.ClipRoundedRect(f.X, f.Y, f.W, f.H, st.Radius)
		// Fill a ring: outer rounded rect minus inner; approximate by stroking inside the clip with double width.
		pt.page.Restore()
		pt.strokeRounded(f, w, col(b[0].Color), st.Radius)
		return
	}
	for side := 0; side < 4; side++ {
		bw := b[side].Width
		if bw <= 0 || b[side].Style == css.BorderNone || b[side].Style == css.BorderHidden {
			continue
		}
		if side == css.Left && !drawLeft || side == css.Right && !drawRight || side == css.Top && !drawTop || side == css.Bottom && !drawBottom {
			continue
		}
		c := col(b[side].Color)
		if b[side].Style == css.BorderDashed || b[side].Style == css.BorderDotted {
			dash := []float64{bw * 3, bw * 3}
			if b[side].Style == css.BorderDotted {
				dash = []float64{bw, bw}
			}
			switch side {
			case css.Top:
				pt.page.StrokeLine(f.X, f.Y+bw/2, f.X+f.W, f.Y+bw/2, bw, c, dash)
			case css.Bottom:
				pt.page.StrokeLine(f.X, f.Y+f.H-bw/2, f.X+f.W, f.Y+f.H-bw/2, bw, c, dash)
			case css.Left:
				pt.page.StrokeLine(f.X+bw/2, f.Y, f.X+bw/2, f.Y+f.H, bw, c, dash)
			case css.Right:
				pt.page.StrokeLine(f.X+f.W-bw/2, f.Y, f.X+f.W-bw/2, f.Y+f.H, bw, c, dash)
			}
			continue
		}
		outer, inner := shades(b[side], side)
		if outer == inner {
			pt.borderBand(f, side, 0, bw, outer)
			continue
		}
		pt.borderBand(f, side, 0, bw/2, outer)
		pt.borderBand(f, side, bw/2, bw, inner)
	}
}

// shades returns the colours of the outer and inner halves of a border
// side: the border colour for the flat styles, and for the 3D ones the
// colour darkened to half (top and left of inset) or lightened halfway to
// white (its bottom and right), as the reference shades them.
func shades(b css.Border, side int) (outer, inner pdf.Color) {
	c := col(b.Color)
	dark := pdf.Color{R: c.R / 2, G: c.G / 2, B: c.B / 2, A: c.A}
	light := pdf.Color{R: (c.R + 1) / 2, G: (c.G + 1) / 2, B: (c.B + 1) / 2, A: c.A}
	topLeft := side == css.Top || side == css.Left
	switch b.Style {
	case css.BorderInset, css.BorderOutset:
		if topLeft == (b.Style == css.BorderInset) {
			return dark, dark
		}
		return light, light
	case css.BorderGroove, css.BorderRidge:
		if topLeft == (b.Style == css.BorderGroove) {
			return dark, light
		}
		return light, dark
	}
	return c, c
}

// borderBand fills the part of a border side from depth from to depth to,
// measured inwards from the border edge.
func (pt *Painter) borderBand(f *layout.Fragment, side int, from, to float64, c pdf.Color) {
	t := to - from
	switch side {
	case css.Top:
		pt.page.FillRect(f.X, f.Y+from, f.W, t, c)
	case css.Bottom:
		pt.page.FillRect(f.X, f.Y+f.H-to, f.W, t, c)
	case css.Left:
		pt.page.FillRect(f.X+from, f.Y, t, f.H, c)
	case css.Right:
		pt.page.FillRect(f.X+f.W-to, f.Y, t, f.H, c)
	}
}

// strokeRounded draws a uniform border following the rounded corners by
// filling the area between the outer and inner rounded rectangles.
func (pt *Painter) strokeRounded(f *layout.Fragment, w float64, c pdf.Color, r [4]float64) {
	// Outer fill clipped to outside of the inner rect is not expressible
	// with simple ops; approximate with a stroked centreline path.
	var inner [4]float64
	for i := range r {
		inner[i] = math.Max(r[i]-w/2, 0)
	}
	ops := roundedOps(f.X+w/2, f.Y+w/2, f.W-w, f.H-w, inner)
	pt.page.Path(ops, nil, &c, w)
}

func roundedOps(x, y, w, h float64, r [4]float64) []pdf.PathOp {
	const k = 0.5522847498
	m := math.Min(w, h) / 2
	for i := range r {
		if r[i] > m {
			r[i] = m
		}
	}
	tl, tr, br, bl := r[0], r[1], r[2], r[3]
	var ops []pdf.PathOp
	mv := func(px, py float64) { ops = append(ops, pdf.PathOp{Op: 'M', Pts: [3][2]float64{{px, py}}}) }
	ln := func(px, py float64) { ops = append(ops, pdf.PathOp{Op: 'L', Pts: [3][2]float64{{px, py}}}) }
	cv := func(a, b, c, d, e, g float64) {
		ops = append(ops, pdf.PathOp{Op: 'C', Pts: [3][2]float64{{a, b}, {c, d}, {e, g}}})
	}
	mv(x+tl, y)
	ln(x+w-tr, y)
	if tr > 0 {
		cv(x+w-tr+tr*k, y, x+w, y+tr-tr*k, x+w, y+tr)
	}
	ln(x+w, y+h-br)
	if br > 0 {
		cv(x+w, y+h-br+br*k, x+w-br+br*k, y+h, x+w-br, y+h)
	}
	ln(x+bl, y+h)
	if bl > 0 {
		cv(x+bl-bl*k, y+h, x, y+h-bl+bl*k, x, y+h-bl)
	}
	ln(x, y+tl)
	if tl > 0 {
		cv(x, y+tl-tl*k, x+tl-tl*k, y, x+tl, y)
	}
	ops = append(ops, pdf.PathOp{Op: 'Z'})
	return ops
}

func tableOf(b *layout.Box) *layout.Box {
	for p := b.Parent; p != nil; p = p.Parent {
		if p.Kind == layout.TableBox {
			return p
		}
	}
	return nil
}

// syntheticSlant is the horizontal shear applied to an upright face that
// has to stand in for an italic one: x' = x + 0.2·y, about 11°.
const syntheticSlant = 0.2

func (pt *Painter) text(f *layout.Fragment) {
	tf := f.Text
	baseY := f.Y + tf.Baseline
	for _, g := range tf.Groups() {
		if g.Face == nil || blankGlyphs(g.Glyphs) {
			// Whitespace draws nothing; skipping it keeps a fallback font
			// used only for an exotic space out of the PDF, as the reference does.
			continue
		}
		placed := make([]pdf.PlacedGlyph, len(g.Glyphs))
		for i, pg := range g.Glyphs {
			placed[i] = pdf.PlacedGlyph{GID: pg.GID, X: f.X + pg.X, Y: baseY + pg.Y, Text: pg.Text}
		}
		skew := 0.0
		if tf.Italic && g.Face.Style == css.FontNormal {
			// No italic face: slant the upright one (synthetic oblique).
			skew = syntheticSlant
		}
		pt.page.Glyphs(g.Face, tf.Size, col(tf.Color), placed, skew)
	}
	if tf.Decoration != 0 && tf.Face != nil {
		pt.page.BeginArtifact("")
		defer pt.page.EndArtifact()
		m := tf.Face.Metrics(tf.Size)
		c := col(tf.Color)
		if tf.Decoration&css.DecorationUnderline != 0 {
			y := baseY + m.UnderlinePos
			pt.page.FillRect(f.X, y-m.UnderlineThick/2, tf.Width, m.UnderlineThick, c)
		}
		if tf.Decoration&css.DecorationLineThrough != 0 {
			y := baseY - m.XHeight/2
			pt.page.FillRect(f.X, y-m.UnderlineThick/2, tf.Width, m.UnderlineThick, c)
		}
		if tf.Decoration&css.DecorationOverline != 0 {
			y := baseY - m.Ascent
			pt.page.FillRect(f.X, y, tf.Width, m.UnderlineThick, c)
		}
	}
}

func (pt *Painter) image(f *layout.Fragment) {
	img := f.Box.Image
	if img == nil || img.Missing {
		return
	}
	st := f.Box.Style
	x := f.X + st.BorderWidth(css.Left) + st.Padding[css.Left].Resolve(0, 0)
	y := f.Y + st.BorderWidth(css.Top) + st.Padding[css.Top].Resolve(0, 0)
	w := f.W - st.BorderWidth(css.Left) - st.BorderWidth(css.Right) - st.Padding[css.Left].Resolve(0, 0) - st.Padding[css.Right].Resolve(0, 0)
	h := f.H - st.BorderWidth(css.Top) - st.BorderWidth(css.Bottom) - st.Padding[css.Top].Resolve(0, 0) - st.Padding[css.Bottom].Resolve(0, 0)
	if f.FullH > 0 {
		// Taller than its page: the image keeps its size and the page
		// edge cuts it (the fragment is pinned, so no page area clip).
		h = f.FullH - st.BorderWidth(css.Top) - st.BorderWidth(css.Bottom) - st.Padding[css.Top].Resolve(0, 0) - st.Padding[css.Bottom].Resolve(0, 0)
	}
	if w <= 0 || h <= 0 {
		return
	}
	// object-fit: contain keeps the aspect ratio inside the box.
	if st.ObjectFit == css.ObjectContain || st.ObjectFit == css.ObjectScaleDown {
		if img.W > 0 && img.H > 0 {
			scale := math.Min(w/img.W, h/img.H)
			nw, nh := img.W*scale, img.H*scale
			x += (w - nw) / 2
			y += (h - nh) / 2
			w, h = nw, nh
		}
	}
	pt.page.BeginContent()
	defer pt.page.EndContent()
	if img.SVG {
		// SVG is drawn as vector paths; the bitmap is the fallback for
		// documents that do not parse.
		if vec := pt.vector(img); vec != nil && vec.Paint(pt.page, x, y, w, h) == nil {
			return
		}
	}
	pimg := pt.pdfImage(img, w, h)
	if pimg == nil {
		return
	}
	pt.page.Image(pimg, x, y, w, h)
}

// vector returns the parsed SVG for an image, or nil when it cannot be
// parsed.
func (pt *Painter) vector(img *layout.Image) *svg.Image {
	if v, ok := pt.svgs[img]; ok {
		return v
	}
	v, err := svg.Parse(img.Data)
	if err == nil {
		v.Shaper = pt.shaper
	}
	if err != nil {
		v = nil
	}
	pt.svgs[img] = v
	return v
}

// pdfImage converts a layout image to a PDF resource. SVG that could not
// be drawn as vectors is rasterized at four times the display size.
func (pt *Painter) pdfImage(img *layout.Image, w, h float64) *pdf.Image {
	key := imageKey{img: img}
	if img.SVG {
		key.w, key.h = int(math.Ceil(w*4)), int(math.Ceil(h*4))
	}
	if p, ok := pt.images[key]; ok {
		return p
	}
	var p *pdf.Image
	switch {
	case img.SVG:
		pw, ph := key.w, key.h
		if pw < 1 {
			pw = 1
		}
		if ph < 1 {
			ph = 1
		}
		if pw > 4000 {
			pw = 4000
		}
		if ph > 4000 {
			ph = 4000
		}
		ras, err := svg.Rasterize(img.Data, pw, ph)
		if err != nil {
			pt.images[key] = nil
			return nil
		}
		p = pt.doc.AddGoImage(ras)
	case img.Raster != nil:
		p = pt.doc.AddGoImage(img.Raster)
	case len(img.Data) > 0:
		var err error
		p, err = pt.doc.AddImage(img.Data)
		if err != nil {
			p = nil
		}
	}
	pt.images[key] = p
	return p
}

var _ image.Image = (*image.RGBA)(nil)

func (pt *Painter) link(f *layout.Fragment) {
	if f.Box == nil || f.Box.Href == "" {
		return
	}
	href := f.Box.Href
	if len(href) == 0 {
		return
	}
	x := f.X + pt.offX + pt.markX
	y := f.Y + pt.offY + pt.markY
	if pt.clipToVisible {
		// Trim to the visible page range.
		top := pt.visTop + pt.offY + pt.markY
		bot := pt.visBot + pt.offY + pt.markY
		if y+f.H < top || y > bot {
			return
		}
		if y < top {
			y = top
		}
	}
	if href[0] == '#' {
		// An internal link: to the element with that id, on whatever
		// page it lands.
		name := href[1:]
		if u, err := url.PathUnescape(name); err == nil {
			name = u
		}
		pt.page.LinkTo(x, y, f.W, f.H, name)
		return
	}
	pt.page.Link(x, y, f.W, f.H, href)
}

// place registers what a box's first visible fragment stands for: its
// id (and an anchor's name) as a destination for links, and a heading
// as a bookmark.
func (pt *Painter) place(f *layout.Fragment) {
	b := f.Box
	if b == nil || b.Node == nil || pt.placed[b] || !pt.visible(f) {
		return
	}
	if pt.clipToVisible && f.Y+f.H < pt.visTop-0.01 {
		return
	}
	pt.placed[b] = true
	x, y := f.X+pt.offX+pt.markX, f.Y+pt.offY+pt.markY
	if pt.clipToVisible && f.Y < pt.visTop {
		y = pt.visTop + pt.offY + pt.markY
	}
	for _, a := range b.Node.Attr {
		if a.Key == "id" || (a.Key == "name" && b.Node.Data == "a") {
			pt.page.Anchor(a.Val, x, y)
		}
	}
	if lvl := b.Style.BookmarkLevel; lvl > 0 {
		title := b.Style.BookmarkLabel
		if title == "" {
			title = boxText(b)
		}
		pt.page.Bookmark(lvl, title, x, y)
	}
}

// boxText is the text of a box's content, white space collapsed,
// generated text left out.
func boxText(b *layout.Box) string {
	var sb strings.Builder
	var walk func(b *layout.Box)
	walk = func(b *layout.Box) {
		for _, c := range b.Children {
			if c.Kind == layout.TextBox {
				if c.Pseudo == "" {
					sb.WriteString(string(c.Text))
				}
				continue
			}
			walk(c)
		}
	}
	walk(b)
	return strings.Join(strings.Fields(sb.String()), " ")
}

// clampRadius keeps corner radii within half the box, as CSS scales
// overlapping radii down (a 0.5em radius on a 1em radio button is a circle).
func clampRadius(r [4]float64, w, h float64) [4]float64 {
	m := math.Min(w, h) / 2
	for i := range r {
		if r[i] > m {
			r[i] = m
		}
	}
	return r
}
