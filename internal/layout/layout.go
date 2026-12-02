package layout

import (
	"context"
	"image"
	"math"

	"github.com/invopop/amate/internal/css"
	"github.com/invopop/amate/internal/text"
)

// Image is a replaced element's content.
type Image struct {
	Data    []byte
	MIME    string
	W, H    float64 // intrinsic size in points (0 when unknown)
	SVG     bool
	Raster  image.Image
	Missing bool
}

// Fragment is a positioned piece of a box. Coordinates are absolute within
// the continuous flow (y grows across pages); Page/Y on page are assigned
// at the end of layout.
type Fragment struct {
	Box        *Box
	X, Y, W, H float64 // border box
	Children   []*Fragment
	Text       *TextFrag
	IsLine     bool
	First      bool // first fragment of an inline box (draw start edge)
	Last       bool // last fragment of an inline box (draw end edge)
	// CutTop and CutBottom mark a piece of a block that a column break
	// split: the edge on that side belongs to another piece and is not
	// drawn, unless box-decoration-break clones it.
	CutTop, CutBottom bool
	Baseline          float64 // from top of fragment; valid for lines and atomic inlines
	// Marker fragments (images) carry the image.
	Image *Image
	// Collapsed table borders drawn by the table: per-cell border overrides.
	CellBorders *[4]css.Border
	// Transform applies to overlay fragments (watermark).
	Transform []css.Transform
	// OutOfFlow marks floats and positioned boxes, whose overhang past the
	// last page's bottom does not add a page.
	OutOfFlow bool
	// Pinned fragments (page floats) belong to page Page: they are painted
	// there only, unclipped, so a footer may hang into the page margin.
	Pinned bool
	Page   int
	// selfCollapsing marks empty blocks whose margins passed through.
	selfCollapsing bool
	// gaps are the bands of the strip, at the breaks the box runs across,
	// that are not part of it: the reserved edges of the boxes around it
	// and the space kept at the top of the next column or page. A column
	// cuts the box's piece off at a gap and starts the next piece below.
	gaps [][2]float64
	// FullH is the painted height of a replaced box taller than its
	// page: the fragment is clipped to the page (H) and the rest of the
	// image is dropped, the flow resuming on the next page (measured).
	FullH float64
	// SubTop and SubBottom bound the fragment and everything under it
	// (children may overhang their parent), so a page can skip whole
	// subtrees that lie off it.
	SubTop, SubBottom float64
}

// TextFrag holds the glyphs of a text piece.
type TextFrag struct {
	Face       *text.Face
	Size       float64
	Color      css.Color
	Decoration css.TextDecoration
	Glyphs     []PlacedGlyph
	Runes      []rune
	Width      float64
	Baseline   float64 // from top of the fragment
	// Italic is the requested style; a face without an italic variant is
	// drawn slanted (synthetic oblique) by the painter.
	Italic bool
	mixed  []mixedGlyph
}

type mixedGlyph struct {
	idx  int
	face *text.Face
}

// subset is t with only the glyphs keep accepts, their faces kept.
func (t *TextFrag) subset(keep func(i int) bool) *TextFrag {
	n := *t
	n.Glyphs, n.mixed = nil, nil
	for i, g := range t.Glyphs {
		if !keep(i) {
			continue
		}
		if fc := t.faceOf(i); fc != t.Face {
			n.mixed = append(n.mixed, mixedGlyph{idx: len(n.Glyphs), face: fc})
		}
		n.Glyphs = append(n.Glyphs, g)
	}
	return &n
}

// faceOf is the face glyph i is drawn with.
func (t *TextFrag) faceOf(i int) *text.Face {
	for _, m := range t.mixed {
		if m.idx == i {
			return m.face
		}
	}
	return t.Face
}

// GlyphGroup is a run of glyphs sharing one face.
type GlyphGroup struct {
	Face   *text.Face
	Glyphs []PlacedGlyph
}

// Groups splits the glyphs by face (fallback fonts) in drawing order.
func (t *TextFrag) Groups() []GlyphGroup {
	if len(t.mixed) == 0 {
		return []GlyphGroup{{Face: t.Face, Glyphs: t.Glyphs}}
	}
	faceOf := make([]*text.Face, len(t.Glyphs))
	for i := range faceOf {
		faceOf[i] = t.Face
	}
	for _, m := range t.mixed {
		if m.idx >= 0 && m.idx < len(faceOf) {
			faceOf[m.idx] = m.face
		}
	}
	var groups []GlyphGroup
	for i, g := range t.Glyphs {
		if len(groups) == 0 || groups[len(groups)-1].Face != faceOf[i] {
			groups = append(groups, GlyphGroup{Face: faceOf[i]})
		}
		gr := &groups[len(groups)-1]
		gr.Glyphs = append(gr.Glyphs, g)
	}
	return groups
}

// PlacedGlyph is one glyph relative to the fragment origin.
type PlacedGlyph struct {
	GID  uint32
	X, Y float64 // pen position; Y is the baseline (relative to fragment top)
	Text string
}

// Page is one output page: its fragments with page-relative coordinates.
type Page struct {
	Index     int
	W, H      float64
	Content   []*Fragment // body fragments intersecting this page (still in flow coordinates)
	OffsetY   float64     // subtract from flow Y to get page Y for Content
	Margins   [4]float64
	MarginBox []*Fragment // footer etc., already in page coordinates
	Overlay   []*Fragment
	// Style is the page context (its background paints the page box);
	// BgImage its loaded background image.
	Style   *css.Style
	BgImage *Image
	// PageStyle is the @page style the page was made from (marks, bleed).
	PageStyle *css.PageStyle
	// Streamed marks a page whose body went to the sink during layout;
	// the result's fragment tree no longer holds its content.
	Streamed bool
}

// Doc carries the state of one layout run.
type Doc struct {
	fonts   *text.Fonts
	res     *css.Resolver
	page    *css.PageStyle
	root    *Box
	running map[string]*Box
	lang    string

	// content area
	cw, ch float64
	// page count after layout
	pages int
	// breakable switches intrinsic min-content to the character-based
	// measure used for flex items' automatic minimum size.
	breakable bool
	// pctAvail is the available width of the shrink-to-fit box being
	// measured, against which percentage widths of replaced boxes
	// resolve (measured: an `img { width: 85% }` in an absolutely
	// positioned box with auto width makes the box 85% of its available
	// width and is then 85% of that); zero outside shrink-to-fit sizing.
	pctAvail float64
	// turned is set while a vertical flow is laid out in rotated
	// coordinates, where images take their natural size turned.
	turned bool
	// page counter per page (1-based), total pages
	counters map[string]int
	// pageNumbers[i] is the page counter shown on page i (counter-reset:
	// page restarts it); curPage is the page whose margin boxes are being
	// laid out; strings holds the string-set assignments by name in
	// document order.
	pageNumbers []int
	curPage     int
	strings     map[string][]stringAssign
	// fnPage holds the footnote area fragments of each page, in order;
	// pinned collects every fragment pinned to a page for the root.
	fnPage map[int][]*Fragment
	pinned []*Fragment
	// contentMax is the lowest strip position content has reached, so a
	// forced break on a page that holds nothing yet makes no blank page.
	contentMax float64
	// counterPages lists each element counter's assignments by page once
	// layout is done, for page margin boxes (nil during layout).
	counterPages map[string][]counterAssign
	// pageCtx holds the counters the @page rules increment, other than
	// page, with their values on the page whose margin boxes are being
	// laid out; nil during the flow's layout.
	pageCtx map[string]int
	// ctx ends the layout early: checked once per page and per table row.
	ctx context.Context
	// seq is the page sequence of the current pass (nil while measuring).
	seq *pageSeq
	// Streaming (stream.go): the sink for finished pages (nil: off), the
	// open containers, how many pages went out, and what the passes after
	// layout need from the fragments dropped since.
	stream       Sink
	frames       []*frame
	flushed      int
	pruned       map[*Fragment]prunedInfo
	prunedTops   map[*Box]float64
	prunedBottom float64
	images       ImageLoader
	// forcedTo is where content last started after a forced page break
	// (-1 before any): a box whose first content sits there moved for
	// that break, so its ancestors' top edges repeat above it.
	forcedTo float64
	// boxMax is the highest strip position an in-flow box (empty or
	// not) reaches or an out-of-flow box has been placed at, -1 before
	// any: a
	// forced break on a page that holds no box takes effect in place
	// (measured: an empty div, a zero-height div or an absolutely
	// positioned box before the break all earn a new page; only
	// ancestors' top edges do not).
	boxMax float64
	// lastLeft is the side of the last page layout reached, for boxes laid
	// out without a pager (floats, cells) that depend on the page side.
	lastLeft bool
	// smallCaps caches the 80% style used for the lowercase runs of
	// small-caps text, per original style.
	smallCaps map[*css.Style]*css.Style
	// floats carries the top float reservations between layout rounds.
	floats *floatPlan
	// hyphenGlyphs caches the hyphen glyph of each style's font.
	hyphenGlyphs map[*css.Style]hyphenGlyph
	// lineHeight12 is the `@quirks line-height-12` quirk: normal
	// line height is 1.2 times the font size, whatever the font says.
	lineHeight12 bool
}

// hyphenGlyph is the "-" of a font, drawn when a line breaks inside a
// word.
type hyphenGlyph struct {
	face *text.Face
	gid  uint32
	w    float64
}

// stringAssign is one string-set assignment: the page it happens on and
// the value.
type stringAssign struct {
	page  int
	value string
}

// counterAssign is one counter reset or increment: the page it happens
// on and the value after it.
type counterAssign struct {
	page  int
	value int
}

// edges are the resolved margin/border/padding of a box in points.
type edges struct {
	margin, border, padding [4]float64
	marginAuto              [4]bool
}

func (e *edges) horizontal() float64 {
	return e.margin[css.Left] + e.margin[css.Right] + e.border[css.Left] + e.border[css.Right] + e.padding[css.Left] + e.padding[css.Right]
}

func (e *edges) vertical() float64 {
	return e.margin[css.Top] + e.margin[css.Bottom] + e.border[css.Top] + e.border[css.Bottom] + e.padding[css.Top] + e.padding[css.Bottom]
}

func (e *edges) bpHorizontal() float64 {
	return e.border[css.Left] + e.border[css.Right] + e.padding[css.Left] + e.padding[css.Right]
}

func (e *edges) bpVertical() float64 {
	return e.border[css.Top] + e.border[css.Bottom] + e.padding[css.Top] + e.padding[css.Bottom]
}

// resolveEdges computes margins, borders and padding against the
// containing block width (percentages of vertical padding/margin also use
// the width, per CSS).
func resolveEdges(st *css.Style, cbW float64) edges {
	var e edges
	for i := 0; i < 4; i++ {
		e.margin[i] = st.Margin[i].Resolve(cbW, 0)
		e.marginAuto[i] = st.Margin[i].IsAuto()
		e.padding[i] = st.Padding[i].Resolve(cbW, 0)
		e.border[i] = st.BorderWidth(i)
	}
	return e
}

// contentWidth resolves a specified width (or auto → -1) as a content-box
// width.
func contentWidth(st *css.Style, e *edges, cbW float64) float64 {
	if st.Width.IsAuto() || st.Width.K == css.MaxContent || st.Width.K == css.MinContent || st.Width.K == css.FitContent {
		return -1
	}
	w := st.Width.Resolve(cbW, 0)
	if st.BoxSizing == css.BorderBox {
		w -= e.bpHorizontal()
	}
	return math.Max(w, 0)
}

// clampWidth applies min/max-width to a content width.
func clampWidth(st *css.Style, e *edges, w, cbW float64) float64 {
	if !st.MaxWidth.IsAuto() {
		mx := st.MaxWidth.Resolve(cbW, math.Inf(1))
		if st.BoxSizing == css.BorderBox {
			mx -= e.bpHorizontal()
		}
		if w > mx {
			w = mx
		}
	}
	mn := st.MinWidth.Resolve(cbW, 0)
	if st.BoxSizing == css.BorderBox {
		mn -= e.bpHorizontal()
	}
	if w < mn {
		w = mn
	}
	return math.Max(w, 0)
}

// contentHeight resolves a specified height, or -1 for auto.
func contentHeight(st *css.Style, e *edges, cbH float64, cbHKnown bool) float64 {
	if st.Height.IsAuto() || st.Height.K == css.MaxContent || st.Height.K == css.MinContent || st.Height.K == css.FitContent {
		// Content-based keywords on height are the content height.
		return -1
	}
	if st.Height.IsPercent() && !cbHKnown {
		return -1
	}
	h := st.Height.Resolve(cbH, 0)
	if st.BoxSizing == css.BorderBox {
		h -= e.bpVertical()
	}
	return math.Max(h, 0)
}

// clampHeight applies min/max-height to a content height.
func clampHeight(st *css.Style, e *edges, h, cbH float64, cbHKnown bool) float64 {
	if !st.MaxHeight.IsAuto() && (!st.MaxHeight.IsPercent() || cbHKnown) {
		mx := st.MaxHeight.Resolve(cbH, math.Inf(1))
		if st.BoxSizing == css.BorderBox {
			mx -= e.bpVertical()
		}
		if h > mx {
			h = mx
		}
	}
	if !st.MinHeight.IsPercent() || cbHKnown {
		mn := st.MinHeight.Resolve(cbH, 0)
		if st.BoxSizing == css.BorderBox {
			mn -= e.bpVertical()
		}
		if h < mn {
			h = mn
		}
	}
	return math.Max(h, 0)
}

// face returns the primary face for a style.
func (d *Doc) face(st *css.Style) *text.Face {
	return d.fonts.Match(st.FontFamily, st.FontWeight, st.FontStyle)
}

// lineHeight resolves the used line-height of a style.
func (d *Doc) lineHeight(st *css.Style) float64 {
	return lineHeightOf(d.fonts, d.lineHeight12, st)
}

// lineHeightOf is the used line-height of a style with the given fonts;
// lh12 is the line-height-12 quirk (normal is 1.2 times the font size).
func lineHeightOf(fonts *text.Fonts, lh12 bool, st *css.Style) float64 {
	if st.LineHeight.K != css.Auto {
		return st.LineHeightPt(0)
	}
	if lh12 {
		return st.FontSize * 1.2
	}
	f := fonts.Match(st.FontFamily, st.FontWeight, st.FontStyle)
	if f == nil {
		return st.FontSize * 1.2
	}
	m := f.Metrics(st.FontSize)
	return m.Ascent + m.Descent + m.LineGap
}

// fontUnits measures a style's font for the ch and ex units: the advance
// of "0" and the x-height at the font size (both measured on the
// reference: a 10ch box is 5.56em wide in Liberation Sans, 5em in
// Liberation Serif and 6em in Liberation Mono; 10ex is 5.28em and 4.59em
// in the first two).
func fontUnits(fonts *text.Fonts) css.FontMetrics {
	return func(st *css.Style) (ch, ex float64) {
		f := fonts.Match(st.FontFamily, st.FontWeight, st.FontStyle)
		if f == nil {
			return 0, 0
		}
		ch = st.FontSize * 0.5
		if gid, ok := f.GID('0'); ok {
			ch = f.Advance(gid) / f.Upem() * st.FontSize
		}
		return ch, f.Metrics(st.FontSize).XHeight
	}
}

// strut returns ascent and descent of the inline box of a style, with the
// half-leading applied (CSS 2.1 §10.8.1).
func (d *Doc) strut(st *css.Style) (ascent, descent float64) {
	f := d.face(st)
	var a, dd float64
	if f != nil {
		m := f.Metrics(st.FontSize)
		a, dd = m.Ascent, m.Descent
	} else {
		a, dd = st.FontSize*0.8, st.FontSize*0.2
	}
	lh := d.lineHeight(st)
	leading := lh - (a + dd)
	return a + leading/2, dd + leading/2
}

func maxf(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}

func minf(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}

// intrinsic returns min-content and max-content widths of a box's border
// box (margins excluded), caching the result.
func (d *Doc) intrinsic(b *Box) (minW, maxW float64) {
	if d.breakable {
		if b.intrinsicSetB && b.intrAvailB == d.pctAvail {
			return b.minWB, b.maxWB
		}
	} else if b.intrinsicSet && b.intrAvail == d.pctAvail {
		return b.minW, b.maxW
	}
	st := b.Style
	e := resolveEdges(st, 0)
	bp := e.bpHorizontal()
	if b.Kind == TableBox && st.BorderCollapse {
		// Collapsed borders: the table has no padding and shares half of
		// its border with the outer cells (as layoutTable lays it out).
		bp = (e.border[css.Left] + e.border[css.Right]) / 2
	}
	var cmin, cmax float64
	switch b.Kind {
	case TextBox:
		cmin, cmax = d.textIntrinsic(b)
	case ReplacedBox, AtomicInlineBox:
		if b.Image != nil {
			w, _ := d.replacedSize(b, -1, false, 0)
			cmin, cmax = w, w
			if st.MaxWidth.K == css.Length && cmax > st.MaxWidth.V {
				cmax = st.MaxWidth.V
			}
			if st.Width.IsPercent() || st.MaxWidth.IsPercent() {
				// A percentage width or max-width resolves against the
				// box being sized, so it counts as zero for min-content
				// (CSS Sizing 3 §5.2.1) while max-content keeps the natural
				// width under a fixed max-width (measured: that is what
				// lets a `width: 100%; max-width: 300px` logo size its
				// table column, and what keeps a `max-width: 100%` logo
				// from widening its flex column).
				cmin = 0
			}
			if st.Width.IsPercent() && d.pctAvail > 0 {
				cmax = st.Width.Resolve(d.pctAvail, 0)
			}
		} else {
			// An inline-block with block children (a table, say) sizes
			// like a block; one with inline content like a line.
			cmin, cmax = d.blockIntrinsic(b)
		}
	case TableBox:
		cmin, cmax = d.tableIntrinsic(b)
	case FlexBox:
		cmin, cmax = d.flexIntrinsic(b)
	case GridBox:
		cmin, cmax = d.gridIntrinsic(b)
	case InlineBox:
		cmin, cmax = d.inlineContentIntrinsic(b)
	default:
		cmin, cmax = d.blockIntrinsic(b)
	}
	if isMulticol(b) {
		var smin, smax float64
		if hasSpanner(b) {
			cmin, cmax, smin, smax = d.columnContentIntrinsic(b)
		}
		cmin, cmax = multicolIntrinsic(st, cmin, cmax)
		cmin, cmax = maxf(cmin, smin), maxf(cmax, smax)
	}
	if st.Contain&(css.ContainSize|css.ContainInlineSize) != 0 && b.Kind != TextBox && b.Kind != InlineBox {
		// Size containment: as wide as an empty box.
		cmin, cmax = 0, 0
	}
	// A specified width (not percentage) overrides content sizes.
	if st.Width.K == css.Length {
		w := st.Width.V
		if st.BoxSizing == css.BorderBox {
			w -= bp
		}
		cmin, cmax = w, w
	}
	if st.MaxWidth.K == css.Length {
		mx := st.MaxWidth.V
		if st.BoxSizing == css.BorderBox {
			mx -= bp
		}
		cmin, cmax = minf(cmin, mx), minf(cmax, mx)
	}
	if st.MinWidth.K == css.Length {
		mn := st.MinWidth.V
		if st.BoxSizing == css.BorderBox {
			mn -= bp
		}
		cmin, cmax = maxf(cmin, mn), maxf(cmax, mn)
	}
	if d.breakable {
		b.minWB, b.maxWB = cmin+bp, cmax+bp
		b.intrinsicSetB, b.intrAvailB = true, d.pctAvail
		return b.minWB, b.maxWB
	}
	b.minW, b.maxW = cmin+bp, cmax+bp
	b.intrinsicSet, b.intrAvail = true, d.pctAvail
	return b.minW, b.maxW
}

// blockIntrinsic measures a block container: the max over children of
// their outer sizes (inline content measured as a paragraph).
func (d *Doc) blockIntrinsic(b *Box) (float64, float64) {
	if hasInlineChildren(b) {
		return d.inlineContentIntrinsic(b)
	}
	var mn, mx float64
	for _, c := range b.Children {
		cmin, cmax := d.intrinsic(c)
		ce := resolveEdges(c.Style, 0)
		m := ce.margin[css.Left] + ce.margin[css.Right]
		if c.Style.Margin[css.Left].IsAuto() || c.Style.Margin[css.Right].IsAuto() {
			m = 0
		}
		mn = maxf(mn, cmin+m)
		mx = maxf(mx, cmax+m)
	}
	return mn, mx
}

// hasSpanner reports whether a block holds a box spanning the columns of
// the multi-column container it is in.
func hasSpanner(b *Box) bool {
	for _, c := range b.Children {
		if c.Kind == BlockBox && c.Style != nil && (c.Style.ColumnSpan || !isMulticol(c) && hasSpanner(c)) {
			return true
		}
	}
	return false
}

// columnContentIntrinsic splits the widths the content of a multi-column
// container needs between what flows in its columns and the boxes that
// span them, which are as wide as the container rather than a column.
func (d *Doc) columnContentIntrinsic(b *Box) (cmin, cmax, smin, smax float64) {
	if hasInlineChildren(b) {
		cmin, cmax = d.inlineContentIntrinsic(b)
		return cmin, cmax, 0, 0
	}
	for _, c := range b.Children {
		ce := resolveEdges(c.Style, 0)
		m := ce.margin[css.Left] + ce.margin[css.Right]
		if c.Style.Margin[css.Left].IsAuto() || c.Style.Margin[css.Right].IsAuto() {
			m = 0
		}
		switch {
		case c.Kind == BlockBox && c.Style.ColumnSpan:
			mn, mx := d.intrinsic(c)
			smin, smax = maxf(smin, mn+m), maxf(smax, mx+m)
		case c.Kind == BlockBox && !isMulticol(c) && hasSpanner(c):
			mn, mx, sn, sx := d.columnContentIntrinsic(c)
			bp := ce.bpHorizontal() + m
			cmin, cmax = maxf(cmin, mn+bp), maxf(cmax, mx+bp)
			smin, smax = maxf(smin, sn), maxf(smax, sx)
		default:
			mn, mx := d.intrinsic(c)
			cmin, cmax = maxf(cmin, mn+m), maxf(cmax, mx+m)
		}
	}
	return cmin, cmax, smin, smax
}

func hasInlineChildren(b *Box) bool {
	for _, c := range b.Children {
		if c.IsInline() {
			return true
		}
	}
	return false
}
