package layout

import (
	"math"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/net/html"

	"github.com/invopop/amate/internal/css"
)

// margins accumulates adjoining vertical margins (CSS 2.1 §8.3.1).
type margins struct {
	pos, neg float64
	// top marks the accumulator at the top of a page (the first page, or
	// one after a forced break): what collapses into it collapses with
	// the page's top margin as well, so only the excess over limit is
	// left (measured: a 50pt margin on the first box puts it 50pt from
	// the page edge whatever the page margin, 100pt beats a 54pt page
	// margin by 46pt; a page with a top margin box keeps the margin
	// whole, limit 0; a pager without pages truncates it, limit +Inf).
	top   bool
	limit float64
}

func (m *margins) add(v float64) {
	if v >= 0 {
		m.pos = maxf(m.pos, v)
	} else {
		m.neg = minf(m.neg, v)
	}
}

func (m *margins) merge(o *margins) {
	m.pos = maxf(m.pos, o.pos)
	m.neg = minf(m.neg, o.neg)
}

func (m *margins) value() float64 {
	if m.top {
		return maxf(m.pos-m.limit, 0) + m.neg
	}
	return m.pos + m.neg
}
func (m *margins) reset() { *m = margins{} }

// pager maps the continuous strip of flow coordinates to pages. With a
// page sequence the strip is cut at the content height of each page
// (:first, :left/:right and named pages differ); without one (margin
// boxes, measuring passes) every page has the fixed height ch.
type pager struct {
	ch   float64
	seq  *pageSeq
	cols *colSeq // inside a multi-column container: the strip is cut at columns
	// reserve is the bottom padding and border of the open ancestor boxes.
	// The reference keeps that space free at every page break inside a box (the
	// edge is drawn on each fragment), so content fits a page only above
	// it.
	reserve float64
	// topEdge is the top padding and border of the open ancestor boxes,
	// repeated at the top of the page after a forced break (measured: a
	// break inside a padded body or div starts the new page below the
	// padding; natural breaks do not repeat it). edges holds one entry
	// per open box with such an edge; once a forced break has split a
	// box, its edge repeats on every later page it continues onto
	// (measured), and splitEdge sums those.
	topEdge   float64
	edges     []*edgeEntry
	splitEdge float64
	// cloneEdge sums the top edges of the open boxes that clone their
	// decorations (box-decoration-break: clone), which repeat at every
	// break, in columns too; splitEdge counts them as well.
	cloneEdge float64
	// hardReserve is the part of reserve that a box's own height keeps
	// free at a break as well as lines do: the cloning boxes' bottom
	// edges and the footer rows a table repeats there.
	hardReserve float64
	// clones are the open cloning boxes. One whose height is its own ends
	// where that height runs out: its edges are not repeated at the
	// breaks below, where the content overflowing it goes on.
	clones []*cloneEntry
	// repeat is the height of the header rows a table repeats at the top
	// of every page a row continues onto, kept free below the page top.
	repeat float64
	// contentMax and boxMax are, in a column strip, the lowest line and
	// box placed so far (the document's own track the pages).
	contentMax, boxMax float64
}

// cloneEntry is an open box that clones its decorations at breaks, its
// top and bottom edges, and where its content ends on the strip (+Inf
// while its content decides).
type cloneEntry struct {
	b                *Box
	top, bottom, end float64
}

// ended sums the edges of the cloning boxes that end above a break at b.
func (p *pager) ended(b float64) (top, bottom float64) {
	for _, c := range p.clones {
		if c.end <= b+0.01 {
			top += c.top
			bottom += c.bottom
		}
	}
	return top, bottom
}

// endClone records where the content of b, an open cloning box with a
// height of its own, ends.
func (p *pager) endClone(b *Box, end float64) {
	if !p.active() {
		return
	}
	if n := len(p.clones); n > 0 && p.clones[n-1].b == b {
		p.clones[n-1].end = end
	}
}

// edgeEntry is an open box's top edge and whether a forced break has
// split the box.
type edgeEntry struct {
	top   float64
	split bool
}

// markSplit records that a forced break split every open box.
func (p *pager) markSplit() {
	for _, e := range p.edges {
		if !e.split {
			e.split = true
			p.splitEdge += e.top
		}
	}
}

// pageStart is where flow content starts on the page whose top is b:
// below a top page float's space and the split boxes' repeated edges.
func (p *pager) pageStart(b float64) float64 {
	ended, _ := p.ended(b)
	if p.seq == nil {
		return b + p.topReserve(b) + p.cloneEdge - ended + p.repeat
	}
	return b + p.topReserve(b) + p.splitEdge - ended + p.repeat
}

func (p *pager) active() bool { return p != nil && (p.seq != nil || p.cols != nil || p.ch > 0) }

// topLimit returns the page top margin that a margin at the top of the
// page holding strip position y collapses with: none when the page has
// a top margin box with content, everything without a page sequence.
func (p *pager) topLimit(y float64) float64 {
	if p == nil || p.seq == nil {
		return math.Inf(1)
	}
	st := p.seq.styles[p.seq.pageOf(y)]
	if hasTopMarginBox(st) {
		return 0
	}
	return st.Inset(css.Top)
}

func (p *pager) pageOf(y float64) int {
	if !p.active() {
		return 0
	}
	if p.seq != nil {
		return p.seq.pageOf(y)
	}
	if p.cols != nil {
		return p.cols.colOf(y)
	}
	return int(math.Floor(y/p.ch + 1e-7))
}

func (p *pager) top(y float64) float64 {
	if p != nil && p.seq != nil {
		return p.seq.tops[p.seq.pageOf(y)]
	}
	if p != nil && p.cols != nil {
		return p.cols.tops[p.cols.colOf(y)]
	}
	return float64(p.pageOf(y)) * p.ch
}

// capacity is the content height of the page or column containing y,
// unbounded without pages.
func (p *pager) capacity(y float64) float64 {
	if !p.active() {
		return math.Inf(1)
	}
	return p.heightAt(y)
}

// eachBreak calls at with the top of every page (or column) after the
// one holding from, up to the one holding to.
func (p *pager) eachBreak(from, to float64, at func(next float64)) {
	for y := from; p.pageOf(y) < p.pageOf(to); {
		next := p.bottom(y)
		at(next)
		y = next
	}
}

// heightAt is the content height of the page containing y.
func (p *pager) heightAt(y float64) float64 {
	if !p.active() {
		return 0
	}
	if p.seq != nil {
		i := p.seq.pageOf(y)
		return p.seq.tops[i+1] - p.seq.tops[i]
	}
	if p.cols != nil {
		i := p.cols.colOf(y)
		return p.cols.tops[i+1] - p.cols.tops[i]
	}
	return p.ch
}

// bottom is the strip position where the page containing y ends, which
// is also the top of the next page.
func (p *pager) bottom(y float64) float64 { return p.top(y) + p.heightAt(y) }

// limit is the lowest strip position content may reach on the page
// containing y: its bottom less the open boxes' bottom edges and the
// space bottom page floats took.
func (p *pager) limit(y float64) float64 {
	l := p.bottom(y) - p.reserve
	if p.seq != nil {
		l -= p.seq.reserves[p.seq.pageOf(y)]
	}
	if p.cols != nil {
		l -= p.cols.reserveOf(p.cols.colOf(y))
	}
	return l
}

// reserveBottom keeps h points free at the bottom of page (or column) i.
func (p *pager) reserveBottom(i int, h float64) {
	switch {
	case p.seq != nil:
		p.seq.reserveBottom(i, h)
	case p.cols != nil:
		p.cols.reserve(i, h)
	}
}

// usable is the height left for content on the page containing y.
func (p *pager) usable(y float64) float64 { return p.limit(y) - p.flowTop(y) }

// nextTop returns the top of the page after the one containing y, or y
// itself when y already sits at a page top.
func (p *pager) nextTop(y float64) float64 {
	if !p.active() {
		return y
	}
	if math.Abs(y-p.flowTop(y)) < 0.01 {
		return y
	}
	return p.pageStart(p.bottom(y))
}

// topReserve is the space a top page float keeps at the top of the page
// containing y.
func (p *pager) topReserve(y float64) float64 {
	if p != nil && p.seq != nil {
		return p.seq.topRes[p.seq.pageOf(y)]
	}
	if p != nil && p.cols != nil {
		return p.cols.topRes[p.cols.colOf(y)]
	}
	return 0
}

// flowTop is where flow content may start on the page containing y.
func (p *pager) flowTop(y float64) float64 { return p.pageStart(p.top(y)) }

// fit returns where an atomic box of height h starting at y should go:
// unchanged when it fits on its page, else the next page top.
func (p *pager) fit(y, h float64) float64 {
	if !p.active() || h > p.usable(y) {
		return y
	}
	if ft := p.flowTop(y); y < ft-0.01 {
		// Under a top page float: start below it.
		y = ft
	}
	if y+h > p.limit(y)+0.01 {
		return p.pageStart(p.bottom(y))
	}
	return y
}

// hardLimit is how low a box's own height may reach on the page holding
// y: the limit. In columns, the bottom edges of the boxes that slice
// their decorations are kept clear only by lines and boxes moving whole
// (the reserve less its hard part); on pages a box's height keeps clear
// of them too (measured: a 190px block in a box with 20px of bottom
// padding breaks 20px above the page bottom).
func (p *pager) hardLimit(y float64) float64 {
	_, ended := p.ended(p.bottom(y))
	if p.cols == nil {
		return p.limit(y) + ended
	}
	return p.limit(y) + p.reserve - p.hardReserve + ended
}

// span lays content h high out from y across breaks: what does not fit
// above a page's (or column's) hard limit goes on below the next one's
// start. It returns where the content ends on the strip.
func (p *pager) span(y, h float64) float64 {
	if !p.active() || h <= 0 {
		return y + h
	}
	for i := 0; i < 10000; i++ {
		lim := p.hardLimit(y)
		if y+h <= lim+0.01 {
			break
		}
		next := p.pageStart(p.bottom(y))
		if p.hardLimit(next)-next < 0.01 {
			// Nothing fits on the next page either: run on unbroken.
			break
		}
		h -= maxf(lim-y, 0)
		y = next
	}
	return y + h
}

// spanHeight is the height on the strip of a box's content box h high
// starting at contentY: h itself when the content decides it (it already
// ran across the breaks), else (own is set) h spanned across them. A
// cloning border-box height is what the box's pieces add up to, edges
// and all.
func (p *pager) spanHeight(st *css.Style, contentY, h float64, own bool) float64 {
	if !own || st.DecorationClone && st.BoxSizing == css.BorderBox || monolithic(st) {
		return h
	}
	return p.span(contentY, h) - contentY
}

// monolithic reports a box that is not broken across columns or pages
// (CSS Fragmentation 3 §4.1): under size containment, or a scroll
// container. It moves whole, or overflows the fragmentainer it starts in.
func monolithic(st *css.Style) bool {
	return st.Contain&css.ContainSize != 0 || st.Overflow != css.OverflowVisible && st.Overflow != css.OverflowClip
}

// gapsOf finds the bands of the strip a fragment laid out under p runs
// across without filling them: those its own edges do not take.
func (p *pager) gapsOf(f *Fragment) [][2]float64 {
	if !p.active() || f.H <= 0 {
		return nil
	}
	var gaps [][2]float64
	end := f.Y + f.H
	for y := f.Y; end > p.bottom(y)+0.01; {
		b := p.bottom(y)
		lim, next := p.hardLimit(y), p.pageStart(b)
		if lim < b-0.01 || next > b+0.01 {
			gaps = append(gaps, [2]float64{maxf(lim, y), next})
		}
		if b <= y {
			break
		}
		y = b
	}
	return gaps
}

// bottomEdge is the space a box's bottom padding and border take, which
// the pager reserves while the box's content is laid out.
func bottomEdge(b *Box, cbW float64) float64 {
	e := resolveEdges(b.Style, maxf(cbW, 0))
	if b.Kind == TableBox && b.Style.BorderCollapse {
		return e.border[css.Bottom] / 2
	}
	return e.padding[css.Bottom] + e.border[css.Bottom]
}

// topEdgeOf is a box's top padding and border.
func topEdgeOf(b *Box, cbW float64) float64 {
	e := resolveEdges(b.Style, maxf(cbW, 0))
	if b.Kind == TableBox && b.Style.BorderCollapse {
		return e.border[css.Top] / 2
	}
	return e.padding[css.Top] + e.border[css.Top]
}

// floatRect is a placed float's margin box.
type floatRect struct {
	x, y, w, h float64
	left       bool
}

// floatCtx tracks floats of one block formatting context.
type floatCtx struct {
	rects []floatRect
	frags []*Fragment
}

type floatMark struct{ n, m int }

func (f *floatCtx) save() floatMark { return floatMark{len(f.rects), len(f.frags)} }
func (f *floatCtx) restore(mk floatMark) {
	f.rects = f.rects[:mk.n]
	f.frags = f.frags[:mk.m]
}

// available returns the free horizontal range at [y, y+h) within [x, x+w].
func (f *floatCtx) available(y, h, x, w float64) (float64, float64) {
	l, r := x, x+w
	if f == nil {
		return l, r
	}
	for _, rc := range f.rects {
		if rc.y >= y+h || rc.y+rc.h <= y {
			continue
		}
		if rc.left {
			l = maxf(l, rc.x+rc.w)
		} else {
			r = minf(r, rc.x)
		}
	}
	if r < l {
		r = l
	}
	return l, r
}

// nextEdge returns the nearest bottom edge below y of the floats that
// intrude on [y, y+h) within [x, x+w].
func (f *floatCtx) nextEdge(y, h, x, w float64) (float64, bool) {
	if f == nil {
		return 0, false
	}
	next, ok := 0.0, false
	for _, rc := range f.rects {
		if rc.y >= y+h || rc.y+rc.h <= y || rc.x >= x+w || rc.x+rc.w <= x {
			continue
		}
		if b := rc.y + rc.h; !ok || b < next {
			next, ok = b, true
		}
	}
	return next, ok
}

func (f *floatCtx) clearY(y float64, c css.Clear) float64 {
	if f == nil {
		return y
	}
	for _, rc := range f.rects {
		if (c == css.ClearLeft && !rc.left) || (c == css.ClearRight && rc.left) {
			continue
		}
		y = maxf(y, rc.y+rc.h)
	}
	return y
}

func (f *floatCtx) bottom() float64 {
	b := 0.0
	if f == nil {
		return 0
	}
	for _, rc := range f.rects {
		b = maxf(b, rc.y+rc.h)
	}
	return b
}

// place lays out a float and positions it at or below y.
func (f *floatCtx) place(d *Doc, b *Box, y, cbX, cbW float64, pg *pager) {
	f.put(f.prepare(d, b, y, cbX, cbW, pg), y, cbX, cbW)
}

// readyFloat is a float laid out and measured, waiting for its position.
type readyFloat struct {
	frag           *Fragment
	e              edges
	outerW, outerH float64
	right          bool
	// d and pg record the float on its page once it is placed.
	d  *Doc
	pg *pager
}

// prepare lays a float out for a containing block, measuring its margin
// box; y says which page it is on.
func (f *floatCtx) prepare(d *Doc, b *Box, y, cbX, cbW float64, pg *pager) *readyFloat {
	P := &margins{}
	if pg.active() {
		d.lastLeft = leftPageAt(pg, y)
	}
	right := floatsRight(b.Style, d.lastLeft)
	frag := d.layoutBlockBox(b, cbX, y, cbW, 0, false, nil, nil, P, layoutOpts{forceW: -1, forceH: -1, shrink: true, avail: cbW})
	e := resolveEdges(sideStyle(b.Style, d.lastLeft), cbW)
	return &readyFloat{frag: frag, e: e, right: right, d: d, pg: pg,
		outerW: frag.W + e.margin[css.Left] + e.margin[css.Right],
		outerH: frag.H + e.margin[css.Top] + e.margin[css.Bottom]}
}

// put positions a prepared float at the highest place from y where it
// fits beside the floats before it.
func (f *floatCtx) put(rf *readyFloat, y, cbX, cbW float64) {
	frag, e, outerW, outerH := rf.frag, rf.e, rf.outerW, rf.outerH
	fy := y
	var fx float64
	for i := 0; i < 50; i++ {
		l, r := f.available(fy, maxf(outerH, 0.01), cbX, cbW)
		if r-l >= outerW-0.01 || l == cbX && r == cbX+cbW {
			if rf.right {
				fx = r - outerW
			} else {
				fx = l
			}
			break
		}
		// Move below the lowest float overlapping this band.
		next := math.Inf(1)
		for _, rc := range f.rects {
			if rc.y+rc.h > fy && rc.y+rc.h < next {
				next = rc.y + rc.h
			}
		}
		if math.IsInf(next, 1) {
			fx = l
			break
		}
		fy = next
	}
	shiftFragment(frag, fx+e.margin[css.Left]-frag.X, fy+e.margin[css.Top]-frag.Y)
	frag.OutOfFlow = true
	// A float holds its page as a box does (measured: a float before a
	// change of named page keeps the page it is on).
	switch pg := rf.pg; {
	case pg != nil && pg.cols == nil:
		rf.d.boxMax = maxf(rf.d.boxMax, fy)
	case pg != nil:
		pg.boxMax = maxf(pg.boxMax, fy)
	}
	f.rects = append(f.rects, floatRect{x: fx, y: fy, w: outerW, h: outerH, left: !rf.right})
	f.frags = append(f.frags, frag)
}

// layoutOpts override sizing for flex items, table cells and floats.
type layoutOpts struct {
	forceW      float64 // content width, <0 none
	forceH      float64 // content height, <0 none
	shrink      bool    // shrink-to-fit within avail
	avail       float64
	noTopMargin bool // margin truncated at a page top
	inColumns   bool // laying out the content of a multi-column container
}

// layoutBlockBox dispatches a block-level box. x is the containing block's
// content left edge; y is the flow position before the box's top margin
// (pending margins in P).
func (d *Doc) layoutBlockBox(b *Box, x, y, cbW, cbH float64, cbHKnown bool, fl *floatCtx, pg *pager, P *margins, o layoutOpts) (frag *Fragment) {
	if pg.active() {
		// Once the box's own edges are off the pager again.
		defer func() {
			if frag != nil {
				frag.gaps = pg.gapsOf(frag)
			}
		}()
	}
	if pg.active() {
		d.lastLeft = leftPageAt(pg, y)
	}
	if b.Style.Display == css.DisplayListItem && !b.Style.ListStyleInside {
		// An outside marker hangs left of the item's first line.
		if holder, marker := leadingMarker(b, "marker"); marker != nil {
			holder.Hang = d.markerWidth(marker)
		}
	}
	if b.Style.MarginOutsideSet || b.Style.MarginInsideSet {
		// margin-outside / margin-inside name a side by the page the box
		// lands on; resolve them for this layout of the box.
		orig := b.Style
		b.Style = sideStyle(orig, d.lastLeft)
		defer func() { b.Style = orig }()
	}
	if pg != nil && b.Style.DecorationClone {
		pg.clones = append(pg.clones, &cloneEntry{b: b, top: topEdgeOf(b, cbW), bottom: bottomEdge(b, cbW), end: math.Inf(1)})
		defer func() { pg.clones = pg.clones[:len(pg.clones)-1] }()
	}
	if pg != nil {
		if pb := bottomEdge(b, cbW); pb > 0 {
			pg.reserve += pb
			clone := b.Style.DecorationClone
			if clone {
				pg.hardReserve += pb
			}
			defer func() {
				pg.reserve -= pb
				if clone {
					pg.hardReserve -= pb
				}
			}()
		}
		if te := topEdgeOf(b, cbW); te > 0 {
			ent := &edgeEntry{top: te}
			pg.topEdge += te
			pg.edges = append(pg.edges, ent)
			clone := b.Style.DecorationClone
			if clone {
				// Repeated at every break, as if split already.
				ent.split = true
				pg.splitEdge += te
				pg.cloneEdge += te
			}
			defer func() {
				pg.edges = pg.edges[:len(pg.edges)-1]
				pg.topEdge -= te
				if ent.split {
					pg.splitEdge -= te
				}
				if clone {
					pg.cloneEdge -= te
				}
			}()
		}
	}
	switch {
	case orthogonal(b):
		frag = d.layoutOrthogonal(b, x, y, cbW, cbH, cbHKnown, P, o)
	case isMulticol(b) && !o.inColumns:
		frag = d.layoutMulticol(b, x, y, cbW, cbH, cbHKnown, pg, P, o)
	case b.Kind == FlexBox:
		frag = d.layoutFlex(b, x, y, cbW, cbH, cbHKnown, fl, pg, P, o)
	case b.Kind == GridBox:
		frag = d.layoutGrid(b, x, y, cbW, cbH, cbHKnown, pg, P, o)
	case b.Kind == TableBox:
		frag = d.layoutTable(b, x, y, cbW, cbH, cbHKnown, fl, pg, P, o)
	case b.Kind == ReplacedBox:
		frag = d.layoutReplaced(b, x, y, cbW, cbH, cbHKnown, P, o)
	default:
		frag = d.layoutBlockContainer(b, x, y, cbW, cbH, cbHKnown, fl, pg, P, o)
	}
	if len(b.Abs) > 0 {
		var cols *pager
		if pg != nil && pg.cols != nil {
			cols = &pager{cols: pg.cols}
		}
		d.layoutAbs(b, frag, cols)
	}
	return frag
}

// layoutAbs lays out the absolutely positioned boxes whose containing
// block is cb, against its padding box, and paints them with it. Those
// of the root, fixed ones included, are placed once, against the page
// area of the page their static position falls on. In columns (cols),
// their content breaks across them as flow content does.
func (d *Doc) layoutAbs(cb *Box, cbFrag *Fragment, cols *pager) {
	e := resolveEdges(cb.Style, cbFrag.W)
	x, y := cbFrag.X+e.border[css.Left], cbFrag.Y+e.border[css.Top]
	w, h := cbFrag.W-e.border[css.Left]-e.border[css.Right], cbFrag.H-e.border[css.Top]-e.border[css.Bottom]
	var tops map[*Box]float64
	if cb == d.root {
		x, y, w, h = 0, 0, d.cw, d.ch
		tops = fragmentTops(cbFrag)
	}
	var at map[*Box][]placed
	for _, ab := range cb.Abs {
		var static *[2]float64
		st := ab.Style
		if st.Top.IsAuto() && st.Bottom.IsAuto() || st.Left.IsAuto() && st.Right.IsAuto() {
			if at == nil {
				at = placements(cbFrag)
			}
			if sx, sy, ok := staticPosition(ab, at); ok {
				static = &[2]float64{sx, sy}
			}
		}
		if cb == d.root && d.seq != nil {
			// The initial containing block is the page area of the page
			// the box would have appeared on, where its static position
			// falls (measured: a box after a three-page block is on the
			// third page; a cover page with margin 0 places `left: 2cm;
			// bottom: 1.5cm` boxes against the whole page while the other
			// pages keep their margins). A fixed box is not repeated.
			if at == nil {
				at = placements(cbFrag)
			}
			n, ok := d.pageOfAnchor(ab, tops)
			if _, sy, sok := staticPosition(ab, at); sok {
				n, ok = d.seq.pageOf(sy), true
			}
			if ok {
				st := d.seq.styles[n]
				x, y, w, h = 0, d.seq.tops[n], st.AreaWidth(), st.AreaHeight()
				f := d.placeAbs(ab, x, y, w, h, static, cols)
				if !ab.Style.ZIndexSet || ab.Style.ZIndex >= 0 {
					// It is drawn on that page only, whole down to the
					// page's edge, and does not continue on the next
					// (measured).
					f.Pinned, f.Page = true, n
				}
				// Its page exists even when nothing else is on it.
				d.boxMax = maxf(d.boxMax, d.seq.tops[n])
				cbFrag.Children = append(cbFrag.Children, f)
				continue
			}
		}
		cbFrag.Children = append(cbFrag.Children, d.placeAbs(ab, x, y, w, h, static, cols))
	}
}

// pageOfAnchor finds the page holding the nearest laid-out ancestor of
// an absolutely positioned box, where the box would have appeared.
func (d *Doc) pageOfAnchor(ab *Box, tops map[*Box]float64) (int, bool) {
	for a := ab.Parent; a != nil; a = a.Parent {
		if y, ok := tops[a]; ok {
			return d.seq.pageOf(y), true
		}
	}
	return 0, false
}

// placeAbs lays out one absolutely positioned box inside the containing
// block rectangle: shrink-to-fit unless both left and right pin its
// width, then offset by the insets (bottom and right measured from the
// far edges), or, along an axis with both insets auto, placed at its
// static position when it has one.
func (d *Doc) placeAbs(ab *Box, x, y, w, h float64, static *[2]float64, cols *pager) *Fragment {
	st := ab.Style
	ae := resolveEdges(st, w)
	opts := layoutOpts{forceW: -1, forceH: -1, shrink: true, avail: w}
	left, right := !st.Left.IsAuto(), !st.Right.IsAuto()
	// The available width for shrink-to-fit excludes the insets (CSS 2.1
	// §10.3.7; measured).
	if left {
		opts.avail -= st.Left.Resolve(w, 0)
	}
	if right {
		opts.avail -= st.Right.Resolve(w, 0)
	}
	if left && right && st.Width.IsAuto() {
		opts.shrink = false
		opts.forceW = maxf(w-st.Left.Resolve(w, 0)-st.Right.Resolve(w, 0)-ae.horizontal(), 0)
	}
	if !st.Top.IsAuto() && !st.Bottom.IsAuto() && st.Height.IsAuto() {
		// Top and bottom both set: they decide the height (CSS 2.1 §10.6.4).
		opts.forceH = maxf(h-st.Top.Resolve(h, 0)-st.Bottom.Resolve(h, 0)-ae.vertical(), 0)
	}
	frag := d.layoutBlockBox(ab, x, y, w, h, true, nil, nil, &margins{}, opts)
	fx := x + ae.margin[css.Left]
	switch {
	case left:
		fx = x + st.Left.Resolve(w, 0) + ae.margin[css.Left]
	case right:
		fx = x + w - st.Right.Resolve(w, 0) - frag.W - ae.margin[css.Right]
	case static != nil:
		fx = static[0] + ae.margin[css.Left]
	}
	fy := y + ae.margin[css.Top]
	switch {
	case !st.Top.IsAuto():
		fy = y + st.Top.Resolve(h, 0) + ae.margin[css.Top]
	case !st.Bottom.IsAuto():
		fy = y + h - st.Bottom.Resolve(h, 0) - frag.H - ae.margin[css.Bottom]
	case static != nil:
		fy = static[1] + ae.margin[css.Top]
	}
	if cols != nil {
		// Placed where its unbroken layout puts it, then laid out there
		// again across the columns.
		frag = d.layoutBlockBox(ab, x, fy-ae.margin[css.Top], w, h, true, nil, cols, &margins{}, opts)
		fy = frag.Y
	}
	shiftFragment(frag, fx-frag.X, fy-frag.Y)
	frag.OutOfFlow = true
	return frag
}

// usedWidth resolves the content width and auto margins of a block.
func (d *Doc) usedWidth(b *Box, e *edges, cbW float64, o layoutOpts) float64 {
	st := b.Style
	bp := e.bpHorizontal()
	for _, i := range []int{css.Left, css.Right} {
		if e.marginAuto[i] {
			e.margin[i] = 0
		}
	}
	if o.forceW >= 0 {
		return o.forceW
	}
	cw := contentWidth(st, e, cbW)
	if cw < 0 && (st.Width.K == css.MaxContent || st.Width.K == css.MinContent || st.Width.K == css.FitContent) {
		// Content-based width keywords size the box on its intrinsic
		// widths and then behave like a specified width (auto margins
		// can centre or push it).
		mn, mx := d.intrinsic(b)
		switch st.Width.K {
		case css.MaxContent:
			cw = mx - bp
		case css.MinContent:
			cw = mn - bp
		default:
			cw = minf(maxf(mn-bp, cbW-e.horizontal()), mx-bp)
		}
		cw = maxf(cw, 0)
	}
	if cw < 0 && o.shrink {
		availC := o.avail - e.horizontal()
		saved := d.pctAvail
		d.pctAvail = maxf(availC, 0)
		mn, mx := d.intrinsic(b)
		d.pctAvail = saved
		cw = minf(maxf(mn-bp, availC), mx-bp)
		return clampWidth(st, e, cw, cbW)
	}
	if cw < 0 {
		cw = cbW - e.horizontal()
		return clampWidth(st, e, cw, cbW)
	}
	cw = clampWidth(st, e, cw, cbW)
	free := cbW - cw - bp - e.margin[css.Left] - e.margin[css.Right]
	switch {
	case e.marginAuto[css.Left] && e.marginAuto[css.Right]:
		if free > 0 {
			e.margin[css.Left], e.margin[css.Right] = free/2, free/2
		}
	case e.marginAuto[css.Left]:
		if free > 0 {
			e.margin[css.Left] = free
		}
	case e.marginAuto[css.Right]:
		if free > 0 {
			e.margin[css.Right] = free
		}
	default:
		// Over-constrained: the end margin gives way, which in a
		// right-to-left container is the left one (CSS 2.1 §10.3.3).
		if free > 0 && st.Direction == css.RTL {
			e.margin[css.Left] += free
		}
	}
	return cw
}

func isBFCRoot(b *Box, o layoutOpts) bool {
	st := b.Style
	return b.Kind != BlockBox || st.Overflow != css.OverflowVisible && st.Overflow != css.OverflowClip || st.Contain&(css.ContainLayout|css.ContainPaint) != 0 || st.Float != css.FloatNone ||
		st.Display == css.DisplayInlineBlock || o.shrink || st.Position == css.PositionRunning || st.ColumnSpan
}

// needsAtomic reports boxes that must not be split across pages. Flex
// containers fragment like the reference's: their items' lines and rows move to
// the next page individually unless break-inside: avoid says otherwise.
func needsAtomic(b *Box) bool {
	// Size containment makes a box monolithic (CSS Containment 2 §3.1).
	if b.Style.BreakInside == css.BreakAvoid || b.Style.Contain&css.ContainSize != 0 {
		return true
	}
	return b.Kind == ReplacedBox
}

// blockLayout is the state of one block container's layout: its resolved
// edges and sizes, where it starts once its top margin is settled (by,
// resolved: a collapsible top margin stays pending in P until the first
// content or edge resolves it), its float context and the fragment being
// built.
type blockLayout struct {
	d                                 *Doc
	b                                 *Box
	st                                *css.Style
	e                                 edges
	cw                                float64
	bx                                float64 // left of the border box
	y                                 float64 // top of the margin box
	fh                                float64 // content height, or -1 for auto
	minH                              float64
	bfc                               bool
	hasTopBP, hasBottomBP             bool
	collapsibleTop, collapsibleBottom bool
	frag                              *Fragment
	by                                float64
	resolved                          bool
	fl, cfl                           *floatCtx
	pg                                *pager
	P                                 *margins
	fr                                *frame
	contentX                          float64
	contentBottom                     float64
}

// layoutBlockContainer lays out a block container (block flow or inline
// content).
func (d *Doc) layoutBlockContainer(b *Box, x, y, cbW, cbH float64, cbHKnown bool, fl *floatCtx, pg *pager, P *margins, o layoutOpts) *Fragment {
	st := b.Style
	e := resolveEdges(st, cbW)
	cw := d.usedWidth(b, &e, cbW, o)
	bl := &blockLayout{d: d, b: b, st: st, e: e, cw: cw, bx: x + e.margin[css.Left], y: y, fl: fl, pg: pg, P: P}
	if !o.noTopMargin && !emptyList(b) {
		// A list whose items are all empty loses its top margin
		// (measured: with one, two or whitespace-only items, and with an
		// explicit margin; an item with text keeps it).
		P.add(e.margin[css.Top])
	}
	bl.hasTopBP = e.border[css.Top] > 0 || e.padding[css.Top] > 0
	bl.hasBottomBP = e.border[css.Bottom] > 0 || e.padding[css.Bottom] > 0
	bl.fh = o.forceH
	if bl.fh < 0 {
		bl.fh = contentHeight(st, &e, cbH, cbHKnown)
	}
	if !st.MinHeight.IsPercent() || cbHKnown {
		bl.minH = st.MinHeight.Resolve(cbH, 0)
	}
	bl.bfc = isBFCRoot(b, o)
	bl.collapsibleTop = !bl.hasTopBP && !bl.bfc
	bl.collapsibleBottom = !bl.hasBottomBP && !bl.bfc && bl.fh < 0 && bl.minH == 0
	bl.frag = &Fragment{Box: b, X: bl.bx, W: cw + e.bpHorizontal()}
	bl.by = y

	// Streaming: this container is an open frame while it is filled.
	bl.fr = d.pushFrame(b, !hasInlineChildren(b))
	defer d.popFrame(bl.fr)
	if fr := bl.fr; fr != nil {
		fr.frag = bl.frag
		fr.y = func() (float64, bool) { return bl.by, bl.resolved }
		fr.restartPending = pg != nil && !o.noTopMargin && bl.hasTopBP
	}
	if !bl.collapsibleTop {
		bl.by = y + P.value()
		P.reset()
		bl.resolved = true
		if bl.fh >= 0 && st.DecorationClone && st.BoxSizing != css.BorderBox && !monolithic(st) {
			contentY := bl.by + e.border[css.Top] + e.padding[css.Top]
			pg.endClone(b, pg.span(contentY, bl.fh))
		}
	}
	bl.cfl = fl
	if bl.bfc || fl == nil {
		bl.cfl = &floatCtx{}
	}
	cfl := bl.cfl
	// Floats placed by a layout pass that is thrown away must go too.
	startMark := cfl.save()
	// A box that would show on a page holding none of its content: one
	// with a top edge, a background or side borders.
	shows := bl.hasTopBP || st.Background.A > 0 || st.BackgroundImage != "" || st.BackgroundGradient != nil ||
		e.border[css.Left] > 0 || e.border[css.Right] > 0
	var snap layoutSnap
	if pg != nil && shows {
		// Taken in case the box has to start again on the next page.
		snap = d.snapshot(pg)
	}
	bl.contentX = bl.bx + e.border[css.Left] + e.padding[css.Left]

	if hasInlineChildren(b) {
		bl.layoutInlineContent()
	} else if len(b.Children) > 0 {
		bl.layoutBlockChildren()
	}

	frag := bl.frag
	if !bl.resolved {
		if bl.hasTopBP || bl.hasBottomBP || bl.fh > 0 || bl.minH > 0 || bl.bfc {
			bl.by = y + P.value()
			P.reset()
			bl.contentBottom = bl.by + e.border[css.Top] + e.padding[css.Top]
		} else {
			// Self-collapsing: zero height, margins pass through.
			frag.Y = y + P.value()
			frag.H = 0
			frag.selfCollapsing = true
			P.add(e.margin[css.Bottom])
			return frag
		}
	}
	by, fh := bl.by, bl.fh
	contentY := by + e.border[css.Top] + e.padding[css.Top]
	// A box whose first content moved to the next page starts there too
	// (the reference keeps the top edge, padding and border with the
	// content, and a box without one leaves nothing of itself behind).
	if pg != nil && !o.noTopMargin && shows && len(frag.Children) > 0 {
		first := d.firstContent(frag)
		if pg.cols != nil {
			// In columns a block with a height of its own keeps the box
			// in the column it starts in, empty or not.
			if fb := firstBlockY(frag); fb >= 0 && pg.pageOf(fb) == pg.pageOf(by) {
				first = -1
			}
		}
		if first >= 0 && pg.pageOf(first) == pg.pageOf(by)+1 {
			ny := pg.nextTop(by)
			if math.Abs(first-d.forcedTo) < 0.01 {
				// Moved by a forced break: the ancestors' top edges repeat
				// above this box on the new page, where the box itself
				// starts afresh (its own edge is not a repeated one).
				own := e.border[css.Top] + e.padding[css.Top]
				ny += pg.topEdge - pg.splitEdge - own
				if n := len(pg.edges); n > 0 && pg.edges[n-1].split && math.Abs(pg.edges[n-1].top-own) < 0.01 {
					pg.edges[n-1].split = false
					pg.splitEdge -= own
				}
			}
			if ny > by {
				cfl.restore(startMark)
				d.restore(snap, pg)
				P.reset()
				return d.layoutBlockContainer(b, x, ny, cbW, cbH, cbHKnown, fl, pg, P, layoutOpts{forceW: o.forceW, forceH: o.forceH, shrink: o.shrink, avail: o.avail, noTopMargin: true})
			}
		}
	}
	h := bl.contentBottom - contentY
	if st.Contain&css.ContainSize != 0 {
		// Size containment: as tall as an empty box.
		h = 0
	}
	if fh >= 0 {
		h = fh
	}
	if cfl != fl {
		// Floats extend a formatting context root's auto height, except
		// a running element's: the reference lets them overflow the page
		// margin box (a logo float hanging below the footer's last line
		// leaves the footer where it was).
		if fh < 0 && st.Position != css.PositionRunning && st.Contain&css.ContainSize == 0 {
			h = maxf(h, cfl.bottom()-contentY)
		}
		frag.Children = append(frag.Children, cfl.frags...)
	}
	auto := h
	h = clampHeight(st, &e, h, cbH, cbHKnown)
	h = pg.spanHeight(st, contentY, h, fh >= 0 || h != auto)
	frag.Y = by
	frag.H = h + e.bpVertical()
	if bl.collapsibleBottom {
		P.add(e.margin[css.Bottom])
	} else {
		P.reset()
		P.add(e.margin[css.Bottom])
	}
	return frag
}

// layoutInlineContent lays out a container's inline content as lines,
// which resolve the pending margins.
func (bl *blockLayout) layoutInlineContent() {
	d, e, P := bl.d, &bl.e, bl.P
	pending := *P
	if !bl.resolved {
		bl.by = bl.y + P.value()
		P.reset()
		bl.resolved = true
	}
	contentY := bl.by + e.border[css.Top] + e.padding[css.Top]
	lines, h, _ := d.layoutInline(bl.b, bl.contentX, contentY, bl.cw, bl.fh, bl.fh >= 0, bl.cfl, bl.pg)
	bl.frag.Children = append(bl.frag.Children, lines...)
	if len(lines) > 0 && bl.pg != nil && bl.pg.seq != nil {
		d.contentMax = maxf(d.contentMax, contentY+h)
	}
	if len(lines) > 0 && bl.pg != nil && bl.pg.cols != nil {
		bl.pg.contentMax = maxf(bl.pg.contentMax, contentY+h)
	}
	bl.contentBottom = contentY + h
	hasContent := len(lines) > 0 || bl.hasTopBP || bl.hasBottomBP || bl.fh > 0 || bl.minH > 0
	if !hasContent {
		// Whitespace-only content (perhaps around a float): behaves as
		// empty, and the margin it would have resolved stays pending.
		bl.resolved = false
		*P = pending
	}
}

// layoutBlockChildren lays out a container's block-level children in
// flow, one after the other, collapsing margins through childP.
func (bl *blockLayout) layoutBlockChildren() {
	d, b, P, pg, fr := bl.d, bl.b, bl.P, bl.pg, bl.fr
	childP := P
	if !bl.collapsibleTop {
		childP = &margins{}
	}
	curY := bl.y
	if bl.resolved {
		curY = bl.by + bl.e.border[css.Top] + bl.e.padding[css.Top]
	}
	for i, c := range b.Children {
		var skip bool
		if curY, skip = bl.beforeChild(c, curY, childP); skip {
			continue
		}
		cf := bl.layoutChild(i, c, curY, childP)
		bl.frag.Children = append(bl.frag.Children, cf)
		// A box reaching onto a page (or column) holds it as one
		// starting there; an empty anonymous block (around an empty
		// inline) does not (measured).
		switch {
		case c.Anonymous && cf.H == 0:
		case pg != nil && pg.cols == nil:
			d.boxMax = maxf(d.boxMax, maxf(cf.Y, cf.Y+cf.H-0.05))
		case pg != nil:
			pg.boxMax = maxf(pg.boxMax, maxf(cf.Y, cf.Y+cf.H-0.05))
		}
		if fr != nil {
			if !framed(c) {
				fr.busy--
			}
			if fr.restartPending {
				// Once the first content sits on this box's own page,
				// the box will not start again on the next one.
				if fc := d.firstContent(bl.frag); fc >= 0 && pg.pageOf(fc) == pg.pageOf(bl.by) {
					fr.restartPending = false
				}
			}
			d.safePoint(pg, cf.Y+cf.H)
		}
		if cf.H == 0 && cf.selfCollapsing {
			continue
		}
		if !bl.resolved {
			bl.by = cf.Y
			bl.resolved = true
		}
		curY = cf.Y + cf.H
		if pg != nil && forcedBreak(breakAfterOf(c), pg) {
			curY += childP.value()
			if ny := pg.nextTop(curY); ny > curY+0.01 {
				// The open ancestors' top edges repeat on the new page
				// (nextTop already holds the split ones').
				curY = ny + pg.topEdge - pg.splitEdge
				pg.markSplit()
				d.forcedTo = curY
				*childP = d.pageTopMargins(pg, curY)
			}
		}
	}
	if bl.resolved {
		bl.contentBottom = curY
		if !bl.collapsibleBottom {
			bl.contentBottom += childP.value()
			childP.reset()
		} else if childP != P {
			P.merge(childP)
		}
	} else {
		// Only self-collapsing children: their margins are in childP.
		if childP != P {
			P.merge(childP)
		}
	}
}

// beforeChild handles what comes before a child enters the flow: side
// and page floats (placed and skipped), clearance and forced breaks. It
// returns the child's y and whether the child is done with.
func (bl *blockLayout) beforeChild(c *Box, curY float64, childP *margins) (float64, bool) {
	d, pg, cfl := bl.d, bl.pg, bl.cfl
	if isSideFloat(c.Style) {
		fy := curY + childP.value()
		cfl.place(d, c, fy, bl.contentX, bl.cw, pg)
		return curY, true
	}
	if c.Style.Float == css.FloatTop || c.Style.Float == css.FloatBottom {
		if pg == nil || !pg.active() {
			return curY, true
		}
		if cf := d.pageFloat(c, pg, &curY, childP, bl.contentX, bl.cw, bl.fh, bl.fh >= 0); cf != nil {
			if !bl.resolved {
				bl.by = curY
				bl.resolved = true
			}
			bl.frag.Children = append(bl.frag.Children, cf)
		}
		return curY, true
	}
	if c.Style.Clear != css.ClearNone {
		curY += childP.value()
		childP.reset()
		if !bl.resolved {
			bl.by = curY
			bl.resolved = true
		}
		curY = cfl.clearY(curY, c.Style.Clear)
	}
	if c.AfterOutOfFlow && pg != nil && pg.cols == nil {
		d.boxMax = maxf(d.boxMax, curY)
	}
	if pg != nil {
		// Margins before a forced break are truncated (CSS Fragmentation
		// §5.2), so the break is measured from the content so far.
		if ny, ok := d.pageBreakBefore(c, pg, curY); ok {
			// The margin at the top of the new page collapses with
			// the page margin (measured: on the element with the
			// break and on its first child alike). A break taken
			// in place keeps collapsing as before (measured: a
			// title page's 6cm margin under the body's padding
			// stays whole).
			if ny > curY+0.01 {
				*childP = d.pageTopMargins(pg, ny)
			}
			curY = ny
			if !bl.resolved {
				bl.by = curY
				bl.resolved = true
			}
		}
	}
	return curY, false
}

// layoutChild lays out the i-th child at curY and settles its place on
// the page: a box that must not split moves whole to the next page, one
// to keep with the next block moves with it, and an image taller than
// the page is cut at the page edge.
func (bl *blockLayout) layoutChild(i int, c *Box, curY float64, childP *margins) *Fragment {
	d, pg, cfl, fr := bl.d, bl.pg, bl.cfl, bl.fr
	innerKnown := bl.fh >= 0
	mark := cfl.save()
	saved := *childP
	if fr != nil && !framed(c) {
		// A child without a frame of its own holds its content
		// back until it is attached below.
		fr.busy++
	}
	cf := d.layoutBlockBox(c, bl.contentX, curY, bl.cw, bl.fh, innerKnown, cfl, pg, childP, layoutOpts{forceW: -1, forceH: -1})
	if pg != nil && needsAtomic(c) {
		// Floats placed inside the block count towards the height
		// that must fit (they do not extend a non-BFC block). A
		// block taller than a page still starts on a fresh page,
		// as in the reference, and then breaks inside.
		ah := cf.H
		for _, rc := range cfl.rects[mark.n:] {
			ah = maxf(ah, rc.y+rc.h-cf.Y)
		}
		if ah > pg.usable(cf.Y) {
			ah = pg.usable(cf.Y)
		}
		top := pg.top(cf.Y)
		contentMax, boxMax := d.contentMax, d.boxMax
		if pg.cols != nil {
			contentMax, boxMax = pg.contentMax, pg.boxMax
		}
		if ah >= pg.usable(cf.Y)-0.01 && contentMax <= top+0.01 && boxMax < top-0.01 {
			// Taller than a page that holds nothing yet but the open
			// boxes' top edges: the next one would not hold it either.
			ah = 0
		}
		if ny := pg.fit(cf.Y, ah); ny != cf.Y {
			cfl.restore(mark)
			*childP = saved
			childP.reset()
			cf = d.layoutBlockBox(c, bl.contentX, ny, bl.cw, bl.fh, innerKnown, cfl, pg, childP, layoutOpts{forceW: -1, forceH: -1, noTopMargin: true})
		}
	}
	if pg.active() && c.Style.BreakAfter == css.BreakAvoid && cf.Y > pg.flowTop(cf.Y)+0.01 {
		// Keep with the next block: when its first line would not
		// fit under this one, this one moves to the next page or
		// column with it.
		if nx := nextInFlow(bl.b.Children[i+1:]); nx != nil {
			need := cf.Y + cf.H + childP.value() + d.lineHeight(nx.Style)
			if need > pg.limit(cf.Y)+0.01 {
				cfl.restore(mark)
				*childP = saved
				childP.reset()
				cf = d.layoutBlockBox(c, bl.contentX, pg.nextTop(cf.Y), bl.cw, bl.fh, innerKnown, cfl, pg, childP, layoutOpts{forceW: -1, forceH: -1, noTopMargin: true})
			}
		}
	}
	if c.Kind == ReplacedBox && pg != nil && pg.seq != nil && cf.H > pg.usable(cf.Y)+0.01 {
		// An image taller than its page is monolithic: the page
		// shows what fits down to its edge, the rest is dropped and
		// the flow resumes on the next page (measured). Pinned to
		// its page, it paints unclipped by the page area.
		cf.FullH = cf.H
		cf.H = maxf(pg.limit(cf.Y)-cf.Y, 0)
		cf.Pinned, cf.Page = true, pg.pageOf(cf.Y)
	}
	return cf
}

// framed reports a child that opens a streaming frame of its own while it
// is laid out (block containers in block flow, and tables).
func framed(b *Box) bool {
	return b.Kind == TableBox || (b.Kind == BlockBox && !isMulticol(b))
}

// firstContentY returns the top of the first line, text or replaced
// fragment inside f, or -1 when there is none.
func firstContentY(f *Fragment) float64 {
	best := -1.0
	var walk func(fr *Fragment)
	walk = func(fr *Fragment) {
		// A size-contained box is monolithic content of its own, empty
		// or not.
		sized := fr.Box != nil && fr.Box.Style != nil && fr.Box.Style.Contain&css.ContainSize != 0 && fr.H > 0
		if fr.IsLine || fr.Text != nil || fr.Image != nil || sized {
			if best < 0 || fr.Y < best {
				best = fr.Y
			}
			return
		}
		for _, c := range fr.Children {
			walk(c)
		}
	}
	for _, c := range f.Children {
		walk(c)
	}
	return best
}

// firstBlockY is the top of the first childless block with a height
// under f, or -1.
func firstBlockY(f *Fragment) float64 {
	best := -1.0
	var walk func(fr *Fragment)
	walk = func(fr *Fragment) {
		if fr.IsLine || fr.Text != nil || fr.OutOfFlow {
			return
		}
		if len(fr.Children) == 0 && fr.H > 0 && fr.Box != nil && fr.Box.Kind == BlockBox {
			if best < 0 || fr.Y < best {
				best = fr.Y
			}
			return
		}
		for _, c := range fr.Children {
			walk(c)
		}
	}
	for _, c := range f.Children {
		walk(c)
	}
	return best
}

// layoutReplaced positions an image box.
func (d *Doc) layoutReplaced(b *Box, x, y, cbW, cbH float64, cbHKnown bool, P *margins, o layoutOpts) *Fragment {
	st := b.Style
	e := resolveEdges(st, cbW)
	w, h := d.replacedSize(b, cbW, cbHKnown, cbH)
	if o.forceW >= 0 {
		w = o.forceW
	}
	if o.forceH >= 0 {
		h = o.forceH
	}
	if !o.noTopMargin {
		P.add(e.margin[css.Top])
	}
	by := y + P.value()
	P.reset()
	P.add(e.margin[css.Bottom])
	for _, i := range []int{css.Left, css.Right} {
		if e.marginAuto[i] {
			e.margin[i] = 0
		}
	}
	bx := x + e.margin[css.Left]
	if e.marginAuto[css.Left] && e.marginAuto[css.Right] {
		free := cbW - w - e.bpHorizontal()
		if free > 0 {
			bx = x + free/2
		}
	}
	return &Fragment{Box: b, X: bx, Y: by, W: w + e.bpHorizontal(), H: h + e.bpVertical(), Image: b.Image}
}

// replacedSize computes the content size of a replaced element.
func (d *Doc) replacedSize(b *Box, cbW float64, cbHKnown bool, cbH float64) (float64, float64) {
	st := b.Style
	e := resolveEdges(st, maxf(cbW, 0))
	iw, ih := 0.0, 0.0
	if b.Image != nil {
		iw, ih = b.Image.W, b.Image.H
		if dpi := st.ImageResolution; dpi > 0 {
			// image-resolution: the natural size is 96dpi; a higher
			// resolution shrinks the image accordingly.
			iw, ih = iw*96/dpi, ih*96/dpi
		}
		if d.turned {
			iw, ih = ih, iw
		}
	}
	cw := -1.0
	if cbW >= 0 {
		cw = contentWidth(st, &e, cbW)
	} else if st.Width.K == css.Length {
		cw = st.Width.V
	}
	ch := contentHeight(st, &e, cbH, cbHKnown)
	var w, h float64
	switch {
	case cw >= 0 && ch >= 0:
		w, h = cw, ch
	case cw >= 0:
		w = cw
		if iw > 0 {
			h = cw * ih / iw
		} else {
			h = ih
		}
	case ch >= 0:
		h = ch
		if ih > 0 {
			w = ch * iw / ih
		} else {
			w = iw
		}
	default:
		w, h = iw, ih
	}
	// max-width / max-height clamp the constrained dimension; the other
	// follows the ratio only when it was auto (CSS 2.1 §10.4: a specified
	// height stays and the image is stretched, as the reference does).
	if !st.MaxWidth.IsAuto() && cbW >= 0 {
		mx := st.MaxWidth.Resolve(cbW, math.Inf(1))
		if w > mx && w > 0 {
			if ch < 0 {
				h = h * mx / w
			}
			w = mx
		}
	}
	if !st.MaxHeight.IsAuto() && (!st.MaxHeight.IsPercent() || cbHKnown) {
		mx := st.MaxHeight.Resolve(cbH, math.Inf(1))
		if h > mx && h > 0 {
			if cw < 0 {
				w = w * mx / h
			}
			h = mx
		}
	}
	return w, h
}

// measureAtomic lays out an inline-block or inline image for line layout.
func (d *Doc) measureAtomic(it *item, cbW, cbH float64, cbHKnown bool) {
	b := it.box
	e := resolveEdges(b.Style, maxf(cbW, 0))
	it.edges = e
	it.marginTop, it.marginBottom = e.margin[css.Top], e.margin[css.Bottom]
	if b.Image != nil {
		w, h := d.replacedSize(b, cbW, cbHKnown, cbH)
		it.frag = &Fragment{Box: b, W: w + e.bpHorizontal(), H: h + e.bpVertical(), Image: b.Image}
		it.w = it.frag.W + e.margin[css.Left] + e.margin[css.Right]
		it.h = it.frag.H
		it.base = it.h + e.margin[css.Bottom]
		return
	}
	P := &margins{}
	avail := cbW
	if avail <= 0 {
		avail = 1e6
	}
	frag := d.layoutBlockBox(b, 0, 0, avail, 0, false, nil, nil, P, layoutOpts{forceW: -1, forceH: -1, shrink: true, avail: avail})
	shiftFragment(frag, -frag.X, -frag.Y)
	it.frag = frag
	it.w = frag.W + e.margin[css.Left] + e.margin[css.Right]
	it.h = frag.H
	// The baseline is the last line's whatever the overflow (measured: the
	// reference aligns an overflow: hidden inline-block on its last line).
	if bl, ok := atomicBaseline(b, frag); ok {
		it.base = bl
	} else {
		it.base = it.h + e.margin[css.Bottom]
	}
}

// lastBaseline finds the baseline of the last line in a fragment tree,
// relative to the fragment's top.
// atomicBaseline is an inline-block's baseline: its last line's, or its
// first line's for a box that aligns like an inline table (a list box).
func atomicBaseline(b *Box, f *Fragment) (float64, bool) {
	if b.BaselineFirst {
		return firstBaseline(f)
	}
	return lastBaseline(f)
}

// firstBaseline is the baseline of the first line box inside f.
func firstBaseline(f *Fragment) (float64, bool) {
	var found float64
	ok := false
	var walk func(fr *Fragment)
	walk = func(fr *Fragment) {
		if ok {
			return
		}
		if fr.IsLine {
			found = fr.Y + fr.Baseline - f.Y
			ok = true
			return
		}
		for _, c := range fr.Children {
			walk(c)
		}
	}
	walk(f)
	return found, ok
}

func lastBaseline(f *Fragment) (float64, bool) {
	var found float64
	ok := false
	var walk func(fr *Fragment)
	walk = func(fr *Fragment) {
		if fr.IsLine {
			found = fr.Y + fr.Baseline - f.Y
			ok = true
		}
		for _, c := range fr.Children {
			walk(c)
		}
	}
	walk(f)
	return found, ok
}

// Counters ---------------------------------------------------------------

// assignCounters resolves static counters (everything but page/pages) in
// document order, writing the text into counter boxes.
func assignCounters(root *Box) map[string]*Box {
	ids := map[string]*Box{}
	var targets []*Box
	footnotes := 0
	// Out-of-flow boxes sit in their containing block's Abs, not among their parent's children: first lists those that open their parent, next those after a box, and oof all of a parent's.
	oof, first, next := map[*Box][]*Box{}, map[*Box][]*Box{}, map[*Box][]*Box{}
	done := map[*Box]bool{}
	var collect func(b *Box)
	collect = func(b *Box) {
		for _, a := range b.Abs {
			p := a.Parent
			if p == nil {
				p = b
			}
			oof[p] = append(oof[p], a)
			switch {
			case a.Pseudo == "after":
			case a.After == nil:
				first[p] = append(first[p], a)
			default:
				next[a.After] = append(next[a.After], a)
			}
			collect(a)
		}
		for _, c := range b.Children {
			collect(c)
		}
	}
	collect(root)
	// walk numbers b with the counter instances in scope at its start and
	// returns the instances b's own resets created, which stay in scope
	// for its following siblings (CSS Lists 3 §4.2).
	var walk func(b *Box, scope []*counterInst) []*counterInst
	walk = func(b *Box, scope []*counterInst) []*counterInst {
		st := b.Style
		var created []*counterInst
		if b.Kind != TextBox {
			if b.Footnote != nil {
				footnotes++
				b.Footnote.FootnoteNo = footnotes
				defer walk(b.Footnote, scope)
			}
			resets := st.CounterReset
			if b.Tag() == "ol" || b.Tag() == "ul" {
				start := 0
				if n, err := strconv.Atoi(strings.TrimSpace(attr(b.Node, "start"))); err == nil && b.Tag() == "ol" {
					start = n - 1
				}
				resets = append([]css.CounterOp{{Name: "list-item", Value: start}}, resets...)
			}
			for _, op := range resets {
				if op.Name == "page" || op.Name == "pages" || op.Name == "footnote" {
					continue
				}
				in := &counterInst{name: op.Name, value: op.Value, origin: b}
				scope = instantiate(scope, in, b)
				created = append(created, in)
			}
			incs := st.CounterIncrement
			if st.Display == css.DisplayListItem {
				incs = append([]css.CounterOp{{Name: "list-item", Value: 1}}, incs...)
			}
			for _, op := range incs {
				if op.Name == "page" || op.Name == "pages" || op.Name == "footnote" {
					continue
				}
				if in := innermost(scope, op.Name); in != nil {
					in.value += op.Value
					continue
				}
				// No instance in scope: as if reset to 0 here, then incremented.
				in := &counterInst{name: op.Name, value: op.Value, origin: b}
				scope = append(scope, in)
				created = append(created, in)
			}
			if len(resets)+len(incs) > 0 {
				b.CounterVals = map[string]int{}
				for _, op := range append(append([]css.CounterOp(nil), resets...), incs...) {
					if in := innermost(scope, op.Name); in != nil {
						b.CounterVals[op.Name] = in.value
					}
				}
			}
			if b.Node != nil {
				if id := attr(b.Node, "id"); id != "" {
					ids[id] = b
					b.Counters = map[string]int{}
					for _, in := range scope {
						b.Counters[in.name] = in.value
					}
				}
			}
			if len(st.StringSet) > 0 {
				b.Strings = b.Strings[:0]
				for _, ss := range st.StringSet {
					b.Strings = append(b.Strings, contentValue(b, ss.Content, scope))
				}
			}
		}
		if b.Kind == TextBox && strings.HasPrefix(b.Pseudo, "target:") {
			targets = append(targets, b)
		}
		if b.Kind == TextBox && (strings.HasPrefix(b.Pseudo, "counter:") || strings.HasPrefix(b.Pseudo, "counters:")) {
			parts := strings.SplitN(b.Pseudo, ":", 4)
			name := parts[1]
			if name == "footnote" {
				b.Text = []rune(formatCounter(footnotes, styleOf(parts)))
			} else if name != "page" && name != "pages" {
				b.Text = []rune(counterString(scope, parts))
			}
		}
		view := scope
		// Out-of-flow boxes are numbered where they occur among their parent's children, the rest (an ::after, a box whose predecessor was wrapped) last.
		visit := func(boxes []*Box) {
			for _, a := range boxes {
				if !done[a] {
					done[a] = true
					view = append(view, walk(a, view)...)
				}
			}
		}
		visit(first[b])
		for _, c := range b.Children {
			// A child's own counters stay in scope for its later siblings.
			view = append(view, walk(c, view)...)
			visit(next[c])
		}
		visit(oof[b])
		return created
	}
	walk(root, nil)
	// Cross-references to element counters read the snapshot taken at the
	// target; page numbers are filled in by the layout passes.
	for _, b := range targets {
		parts := strings.SplitN(strings.TrimPrefix(b.Pseudo, "target:"), ":", 3)
		if len(parts) < 3 || parts[0] == "page" {
			continue
		}
		if tb := ids[parts[2]]; tb != nil && tb.Counters != nil {
			b.Text = []rune(formatCounter(tb.Counters[parts[0]], parts[1]))
		}
	}
	return ids
}

// counterInst is one instance of a counter: created by a reset on origin,
// in scope for origin, its descendants and its following siblings.
type counterInst struct {
	name   string
	value  int
	origin *Box
}

// instantiate adds a new instance to a scope: it replaces one the element
// or a previous sibling created, and nests inside one an ancestor created.
func instantiate(scope []*counterInst, in *counterInst, b *Box) []*counterInst {
	out := make([]*counterInst, 0, len(scope)+1)
	for _, o := range scope {
		if o.name == in.name && (o.origin == b || o.origin.Parent == b.Parent) {
			continue
		}
		out = append(out, o)
	}
	return append(out, in)
}

// innermost returns the instance of a counter created last, if any.
func innermost(scope []*counterInst, name string) *counterInst {
	for i := len(scope) - 1; i >= 0; i-- {
		if scope[i].name == name {
			return scope[i]
		}
	}
	return nil
}

func styleOf(parts []string) string {
	if len(parts) > 2 && parts[2] != "" {
		return parts[2]
	}
	return "decimal"
}

// counterString formats counter(name, style) or counters(name, sep, style)
// from a pseudo name split into its parts.
func counterString(scope []*counterInst, parts []string) string {
	name, style := parts[1], styleOf(parts)
	if parts[0] == "counters" {
		sep := ""
		if len(parts) > 3 {
			sep = parts[3]
		}
		var vals []string
		for _, in := range scope {
			if in.name == name {
				vals = append(vals, formatCounter(in.value, style))
			}
		}
		if len(vals) == 0 {
			return formatCounter(0, style)
		}
		return strings.Join(vals, sep)
	}
	if in := innermost(scope, name); in != nil {
		return formatCounter(in.value, style)
	}
	return formatCounter(0, style)
}

// contentValue evaluates a string-set content list at a box with the
// counter values in force there.
func contentValue(b *Box, items []css.ContentItem, scope []*counterInst) string {
	var sb strings.Builder
	for _, it := range items {
		switch it.Kind {
		case css.ContentText:
			sb.WriteString(textContent(b.Node))
		case css.ContentString:
			sb.WriteString(it.Text)
		case css.ContentCounter:
			sb.WriteString(counterString(scope, []string{"counter", it.Text, it.Style}))
		case css.ContentCounters:
			sb.WriteString(counterString(scope, []string{"counters", it.Text, it.Style, it.Sep}))
		case css.ContentAttr:
			if b.Node != nil {
				sb.WriteString(attr(b.Node, it.Text))
			}
		}
	}
	return sb.String()
}

// dynamicText resolves the text of a page counter or running-string box
// for the page being laid out.
func (d *Doc) dynamicText(b *Box) (string, bool) {
	switch {
	case strings.HasPrefix(b.Pseudo, "counter:"):
		return d.counterText(b), true
	case strings.HasPrefix(b.Pseudo, "counters:") && d.pageCtx != nil:
		parts := strings.SplitN(b.Pseudo, ":", 4)
		if vals, ok := d.pageCounter(b, parts[1]); ok {
			style, sep := styleOf(parts), ""
			if len(parts) > 3 {
				sep = parts[3]
			}
			out := make([]string, len(vals))
			for i, v := range vals {
				out[i] = formatCounter(v, style)
			}
			return strings.Join(out, sep), true
		}
	case strings.HasPrefix(b.Pseudo, "string:"):
		return d.stringText(b), true
	}
	return "", false
}

// stringText evaluates string(name, policy) on the current page: the
// value set on the page (first or last assignment) or carried over from
// earlier pages; first-except is empty on the pages that set it.
func (d *Doc) stringText(b *Box) string {
	parts := strings.SplitN(b.Pseudo, ":", 3)
	if len(parts) < 2 {
		return ""
	}
	name, policy := parts[1], "first"
	if len(parts) > 2 && parts[2] != "" {
		policy = parts[2]
	}
	var before, first, last string
	onPage := false
	for _, a := range d.strings[name] {
		switch {
		case a.page < d.curPage:
			before = a.value
		case a.page == d.curPage:
			if !onPage {
				first = a.value
			}
			last = a.value
			onPage = true
		}
	}
	switch policy {
	case "start":
		return before
	case "last":
		if onPage {
			return last
		}
		return before
	case "first-except":
		if onPage {
			return ""
		}
		return before
	}
	if onPage {
		return first
	}
	return before
}

// counterText returns the text of a counter box, resolving page counters
// against the current page.
func (d *Doc) counterText(b *Box) string {
	parts := strings.SplitN(b.Pseudo, ":", 3)
	if len(parts) < 2 {
		return string(b.Text)
	}
	style := "decimal"
	if len(parts) > 2 && parts[2] != "" {
		style = parts[2]
	}
	switch parts[1] {
	case "page":
		return formatCounter(d.counters["page"], style)
	case "pages":
		return formatCounter(d.counters["pages"], style)
	}
	if vals, ok := d.pageCounter(b, parts[1]); ok {
		return formatCounter(vals[len(vals)-1], style)
	}
	if as, ok := d.counterPages[parts[1]]; ok {
		// In a page margin box: the value from the first reset or
		// increment on the page, else the one carried from before
		// (measured).
		v := 0
		for _, a := range as {
			if a.page > d.curPage {
				break
			}
			v = a.value
			if a.page == d.curPage {
				break
			}
		}
		return formatCounter(v, style)
	}
	return string(b.Text)
}

// pageCounter returns the instances of a counter the page context
// increments, outermost first, as a margin box's content sees them: the
// page's value, then one the box's own counter-reset nests inside it,
// with the box's increments added to the innermost (measured). It
// reports false for a counter the @page rules do not increment.
func (d *Doc) pageCounter(b *Box, name string) ([]int, bool) {
	v, ok := d.pageCtx[name]
	if !ok {
		return nil, false
	}
	vals := []int{v}
	for _, op := range b.Style.CounterReset {
		if op.Name == name {
			vals = append(vals, op.Value)
		}
	}
	for _, op := range b.Style.CounterIncrement {
		if op.Name == name {
			vals[len(vals)-1] += op.Value
		}
	}
	return vals, true
}

func formatCounter(v int, style string) string {
	switch style {
	case "upper-roman":
		return strings.ToUpper(roman(v))
	case "lower-roman":
		return roman(v)
	case "upper-alpha", "upper-latin":
		return alpha(v, 'A')
	case "lower-alpha", "lower-latin":
		return alpha(v, 'a')
	case "decimal-leading-zero":
		if v < 10 && v >= 0 {
			return "0" + strconv.Itoa(v)
		}
	case "none":
		return ""
	}
	return strconv.Itoa(v)
}

func roman(v int) string {
	if v <= 0 || v >= 4000 {
		return strconv.Itoa(v)
	}
	vals := []int{1000, 900, 500, 400, 100, 90, 50, 40, 10, 9, 5, 4, 1}
	syms := []string{"m", "cm", "d", "cd", "c", "xc", "l", "xl", "x", "ix", "v", "iv", "i"}
	var sb strings.Builder
	for i, n := range vals {
		for v >= n {
			sb.WriteString(syms[i])
			v -= n
		}
	}
	return sb.String()
}

func alpha(v int, base rune) string {
	if v <= 0 {
		return strconv.Itoa(v)
	}
	var out []rune
	for v > 0 {
		v--
		out = append([]rune{base + rune(v%26)}, out...)
		v /= 26
	}
	return string(out)
}

// forcedBreak reports whether a break-before or break-after value forces
// a break where pg lays out: a column break only inside columns.
func forcedBreak(b css.Break, pg *pager) bool {
	switch b {
	case css.BreakPage, css.BreakLeft, css.BreakRight, css.BreakAlways:
		return true
	case css.BreakColumn:
		return pg.cols != nil
	}
	return false
}

// breakBeforeOf is the break-before value between b and the content
// before it: a flex or grid container takes its first item's when it
// sets none itself (CSS Fragmentation §3.1, propagation of breaks).
func breakBeforeOf(b *Box) css.Break {
	if brk := b.Style.BreakBefore; brk != css.BreakAuto || (b.Kind != FlexBox && b.Kind != GridBox) {
		return brk
	}
	if c := firstItem(b, false); c != nil {
		return breakBeforeOf(c)
	}
	return css.BreakAuto
}

// breakAfterOf is breakBeforeOf for break-after and the last item.
func breakAfterOf(b *Box) css.Break {
	if brk := b.Style.BreakAfter; brk != css.BreakAuto || (b.Kind != FlexBox && b.Kind != GridBox) {
		return brk
	}
	if c := firstItem(b, true); c != nil {
		return breakAfterOf(c)
	}
	return css.BreakAuto
}

// firstItem is the first (or last) in-flow item of a flex or grid
// container.
func firstItem(b *Box, last bool) *Box {
	n := len(b.Children)
	for i := range b.Children {
		c := b.Children[i]
		if last {
			c = b.Children[n-1-i]
		}
		if c.Style != nil && c.Style.Position != css.PositionAbsolute && c.Style.Position != css.PositionFixed && (c.Kind != TextBox || strings.TrimSpace(string(c.Text)) != "") {
			return c
		}
	}
	return nil
}

// pageBreakBefore applies the forced breaks a box asks for before it: a
// page break, a break to the next left or right page (leaving a blank
// page when needed), a change of named page or the start of a page group.
// It returns the new position and whether a break happened.
func (d *Doc) pageBreakBefore(c *Box, pg *pager, y float64) (float64, bool) {
	st := c.Style
	brk := breakBeforeOf(c)
	forced := forcedBreak(brk, pg)
	newName := false
	name := startPage(c)
	if pg.seq != nil {
		// page is inherited, so an empty name is the default page: leaving
		// a named page for it is a change too.
		newName = name != pg.seq.nameAt(y)
	}
	group := st.PageGroupStart && pg.seq != nil
	if !forced && !newName && !group {
		return y, false
	}
	// A page that holds no content yet (only ancestors' top edges) takes
	// the break in place instead of leaving a blank page behind; any box
	// placed on it, empty or out of flow, counts as content.
	y0 := y
	switch {
	case d.contentMax > pg.top(y)+0.01:
		y = pg.nextTop(y)
	case d.boxMax >= pg.top(y)-0.01:
		// Boxes but no content: the flow may still sit at the page top,
		// where nextTop would stay.
		y = pg.pageStart(pg.bottom(y))
	default:
		y = pg.top(y) + (y - pg.top(y))
	}
	if pg.seq != nil {
		if brk == css.BreakLeft || brk == css.BreakRight {
			if py := pg.seq.parity(y, brk == css.BreakRight); py != y {
				y = pg.pageStart(py)
			}
		}
		if newName || group {
			// A page group start does not make its first page match
			// :first (measured: only the document's first page does).
			pg.seq.restart(pg.seq.pageOf(y), name, false)
		}
	}
	if y > y0+0.01 {
		// Moved to a new page (by the break or by its parity): the open
		// ancestors' top edges repeat there (pageStart already holds the
		// split ones'), and from now on they repeat on every page.
		y += pg.topEdge - pg.splitEdge
		pg.markSplit()
		d.forcedTo = y
	}
	return y, true
}

// startPage is the named page a box starts on (CSS Paged Media 3 §4.1,
// the start page value): that of its first in-flow child when both are
// blocks, else its own (measured: a flex container's first item does
// not name its page).
func startPage(b *Box) string {
	name := b.Style.PageName
	for b.Kind == BlockBox {
		first := firstInFlow(b.Children, nil)
		if first == nil || first.Kind != BlockBox {
			break
		}
		b, name = first, first.Style.PageName
	}
	return name
}

// pageTopMargins is the margin accumulator for content starting a page
// after a forced break: it collapses with the page margin, unless an
// ancestor's repeated top edge separates them (measured).
func (d *Doc) pageTopMargins(pg *pager, y float64) margins {
	if pg.topEdge > 0 {
		return margins{}
	}
	return margins{top: true, limit: pg.topLimit(y)}
}

// pageFloat places a page float: a top float starts the page it is on
// (or the next one when content precedes it) and the flow continues
// below it; a bottom float sits at the bottom of the current page (or
// the next page when it does not fit) and the page keeps that space.
func (d *Doc) pageFloat(c *Box, pg *pager, curY *float64, childP *margins, contentX, cw, fh float64, innerKnown bool) *Fragment {
	y0 := *curY + childP.value()
	if n := c.Style.FloatDeferPage; n >= 0 && pg.seq != nil {
		// Deferred to a given page: placed at that page's top or bottom
		// and the space kept free before the flow gets there.
		pg.seq.ensure(n)
		trial := d.layoutBlockBox(c, contentX, 0, cw, fh, innerKnown, &floatCtx{}, nil, &margins{}, layoutOpts{forceW: -1, forceH: -1})
		e := resolveEdges(c.Style, cw)
		h := trial.H + e.margin[css.Top] + e.margin[css.Bottom]
		var fy float64
		if c.Style.Float == css.FloatTop {
			fy = pg.seq.tops[n] + pg.seq.topRes[n]
			pg.seq.reserveTop(n, h)
		} else {
			fy = pg.seq.tops[n+1] - pg.seq.reserves[n] - h
			pg.seq.reserveBottom(n, h)
		}
		cf := d.layoutBlockBox(c, contentX, fy, cw, fh, innerKnown, &floatCtx{}, nil, &margins{}, layoutOpts{forceW: -1, forceH: -1})
		cf.Pinned, cf.Page = true, n
		return cf
	}
	if c.Style.Float == css.FloatTop {
		return d.topFloat(c, pg, curY, childP, contentX, cw, fh, innerKnown)
	}
	if c.Style.PageFloat && pg.cols != nil {
		return d.pageBottomFloatInColumns(c, pg, y0, fh, innerKnown)
	}
	trial := d.layoutBlockBox(c, contentX, 0, cw, fh, innerKnown, &floatCtx{}, nil, &margins{}, layoutOpts{forceW: -1, forceH: -1})
	e := resolveEdges(c.Style, cw)
	h := trial.H + e.margin[css.Top] + e.margin[css.Bottom]
	py := y0
	if y0+h > pg.limit(y0) {
		py = pg.nextTop(y0)
	}
	fy := pg.limit(py) - h
	cf := d.layoutBlockBox(c, contentX, fy, cw, fh, innerKnown, &floatCtx{}, nil, &margins{}, layoutOpts{forceW: -1, forceH: -1})
	pg.reserveBottom(pg.pageOf(fy), h)
	if pg.seq != nil {
		cf.Pinned, cf.Page = true, pg.pageOf(fy)
	}
	return cf
}

// emptyList reports a ul or ol whose items hold nothing but markers and
// whitespace.
func emptyList(b *Box) bool {
	if t := b.Tag(); t != "ul" && t != "ol" || len(b.Children) == 0 {
		return false
	}
	var empty func(c *Box) bool
	empty = func(c *Box) bool {
		switch {
		case c.Marker:
			return true
		case c.Kind == TextBox:
			return isWhitespaceText(c)
		case c.Image != nil:
			return false
		}
		for _, g := range c.Children {
			if !empty(g) {
				return false
			}
		}
		return true
	}
	for _, c := range b.Children {
		if !empty(c) {
			return false
		}
	}
	return true
}

// isMulticol reports a block that lays its content out in columns.
func isMulticol(b *Box) bool {
	st := b.Style
	container := b.Kind == BlockBox || b.Kind == AtomicInlineBox && st.Display == css.DisplayInlineBlock && b.Image == nil
	return container && (st.ColumnCount > 1 || (st.ColumnWidth.K == css.Length && st.ColumnWidth.V > 0))
}

// columnsFor resolves the column count, width and gap of a multi-column
// container with content width cw (CSS Multi-column §3.4 pseudo-algorithm).
func columnsFor(st *css.Style, cw float64) (n int, colW, gap float64) {
	gap = st.FontSize
	if !st.ColumnGap.IsAuto() {
		gap = st.ColumnGap.Resolve(cw, st.FontSize)
	}
	n = st.ColumnCount
	if st.ColumnWidth.K == css.Length && st.ColumnWidth.V > 0 {
		fit := int(math.Floor((cw + gap) / (st.ColumnWidth.V + gap)))
		if fit < 1 {
			fit = 1
		}
		if n == 0 || fit < n {
			n = fit
		}
	}
	n = min(max(n, 1), css.MaxColumns)
	colW = maxf((cw-float64(n-1)*gap)/float64(n), 0)
	return n, colW, gap
}

// multicolIntrinsic is the content width a multi-column container needs
// from the widths its content needs (CSS Multi-column §3.4): its columns
// side by side, each as wide as the content's min-content (no wider
// than column-width) or max-content (no narrower), with the gaps.
func multicolIntrinsic(st *css.Style, cmin, cmax float64) (float64, float64) {
	n := max(st.ColumnCount, 1)
	gap := st.FontSize
	if !st.ColumnGap.IsAuto() && !st.ColumnGap.IsPercent() {
		gap = st.ColumnGap.Resolve(0, st.FontSize)
	} else if st.ColumnGap.IsPercent() {
		gap = 0
	}
	colMin, colMax := cmin, cmax
	if st.ColumnWidth.K == css.Length && st.ColumnWidth.V > 0 {
		colMin = minf(colMin, st.ColumnWidth.V)
		colMax = maxf(colMax, st.ColumnWidth.V)
	}
	gaps := float64(n-1) * gap
	if st.ColumnCount <= 1 {
		// Column-width alone: one column at least, as many as fit.
		return colMin, colMax
	}
	return float64(n)*colMin + gaps, float64(n)*colMax + gaps
}

// layoutMulticol lays out a multi-column container. Its children flow in
// column-wide segments; a child with column-span: all sits between
// segments at full width.
func (d *Doc) layoutMulticol(b *Box, x, y, cbW, cbH float64, cbHKnown bool, pg *pager, P *margins, o layoutOpts) *Fragment {
	st := b.Style
	e := resolveEdges(st, cbW)
	cw := d.usedWidth(b, &e, cbW, o)
	bx := x + e.margin[css.Left]
	if !o.noTopMargin {
		P.add(e.margin[css.Top])
	}
	by := y + P.value()
	P.reset()
	contentX := bx + e.border[css.Left] + e.padding[css.Left]
	contentY := by + e.border[css.Top] + e.padding[css.Top]
	n, colW, gap := columnsFor(st, cw)
	frag := &Fragment{Box: b, X: bx, Y: by, W: cw + e.bpHorizontal()}
	curY := contentY
	rows := columnRows(st, &e, cw, cbH, cbHKnown)
	// Margins collapse between a spanning child and the column content
	// around it, like siblings' do (a spanner's bottom margin and the
	// first heading's top margin inside the columns give one gap).
	pending := &margins{}
	var run []*Box
	// The columns before a spanner are balanced whatever column-fill
	// says (CSS Multi-column §7.1).
	flush := func(beforeSpanner bool) {
		if len(run) == 0 {
			return
		}
		inner := &Box{Kind: BlockBox, Style: anonymousStyle(st), Anonymous: true, Parent: b, Children: run}
		wrapInlines(inner)
		segRows := rows
		if segRows.h > 0 && segRows.fromBox {
			// Spanners above take their share of the box's height.
			segRows.h = maxf(rows.h-(curY-contentY), 1)
		}
		cf, bottom := d.layoutColumns(inner, contentX, curY, colW, n, gap, pg, beforeSpanner || st.ColumnFill != "auto", pending, segRows)
		frag.Children = append(frag.Children, cf)
		curY = bottom
		run = nil
	}
	for _, c := range b.Children {
		if spansColumns(c) {
			// A spanning child (an inline image too) is a block of its own.
			flush(true)
			cf := d.layoutBlockBox(c, contentX, curY, cw, cbH, cbHKnown, &floatCtx{}, pg, pending, layoutOpts{forceW: -1, forceH: -1})
			frag.Children = append(frag.Children, cf)
			curY = cf.Y + cf.H
			continue
		}
		run = append(run, c)
	}
	flush(false)
	curY += pending.value()
	h := curY - contentY
	if fh := contentHeight(st, &e, cbH, cbHKnown); fh >= 0 {
		h = fh
	}
	h = clampHeight(st, &e, h, cbH, cbHKnown)
	frag.H = h + e.bpVertical()
	P.add(e.margin[css.Bottom])
	return frag
}

// layoutColumns flows a block's content through n columns of width colW
// from (x0, y0): the content is laid out in a strip that an inner pager
// cuts at the column heights (what is left of the current page, then
// whole pages) and every fragment is then moved to its column. Content
// that fits the first page's columns is balanced. It returns the
// fragment and the flow position below the columns.
func (d *Doc) layoutColumns(inner *Box, x0, y0, colW float64, n int, gap float64, outer *pager, balance bool, P *margins, rows colRows) (*Fragment, float64) {
	first := 1e9
	if rows.h > 0 {
		first = rows.h
	} else if outer.active() {
		first = outer.limit(y0) - y0
		if first < 24 {
			y0 = outer.nextTop(y0)
			first = outer.usable(y0)
		}
	}
	snap := d.snapshot(outer)
	startP := *P
	lay := func(lastPage int, lastH float64) (*Fragment, *colSeq, float64) {
		d.restore(snap, outer)
		*P = startP
		cs := &colSeq{outer: outer, n: n, base: y0, first: first, tops: []float64{y0}, node: inner.Parent.Node,
			topRes: d.floats.colRes[inner.Parent.Node], lastPage: lastPage, lastH: lastH,
			x0: x0, width: float64(n)*colW + float64(n-1)*gap, colW: colW, gap: gap, rows: rows}
		fl := &floatCtx{}
		f := d.layoutBlockBox(inner, x0, y0, colW, 0, false, fl, &pager{cols: cs}, P, layoutOpts{forceW: -1, forceH: -1, inColumns: true})
		f.Children = append(f.Children, fl.frags...)
		return f, cs, maxf(f.Y+f.H, columnsBottom(f))
	}
	f, cs, end := lay(-1, 0)
	if balance {
		// The columns of the last page (the only one, or the last of
		// several) are balanced: shorten them until the content just
		// needs all of them.
		p := cs.colOf(end-0.01) / n
		full := cs.heightOf(p, &pageCursor{})
		target := math.Ceil((end - cs.tops[p*n]) / float64(n))
		if rows.h > 0 && !rows.wrap && p > 0 {
			// Content past the box's columns overflows to the side; there
			// is nothing left to balance.
			target = full
		}
		accepted := false
		for i := 0; i < 8 && target < full; i++ {
			f2, cs2, end2 := lay(p, target)
			if cs2.colOf(end2-0.01)/n == p && !cs2.overflows(f2) {
				f, cs, end = f2, cs2, end2
				accepted = true
				break
			}
			target *= 1.15
		}
		if !accepted && target < full {
			// Keep the unbalanced layout, and the float plan it made.
			f, cs, end = lay(-1, 0)
		}
	}
	cs.remap(f)
	last := cs.colOf(end - 0.01)
	p := last / n
	bottom := cs.pageTop(p)
	for i := p * n; i <= last; i++ {
		bottom = maxf(bottom, cs.pageTop(p)+minf(end, cs.tops[i+1])-cs.tops[i])
	}
	f.Children = append(f.Children, d.columnRules(cs, inner.Parent.Style, p, bottom)...)
	return f, bottom
}

// columnRules draws the column-rule in every gap of each page's column
// row: the full row height, the last page's up to its content.
func (d *Doc) columnRules(cs *colSeq, st *css.Style, lastPage int, bottom float64) []*Fragment {
	rule := st.ColumnRule
	if rule.Width <= 0 || rule.Style == css.BorderNone || rule.Style == css.BorderHidden || cs.n < 2 {
		return nil
	}
	rs := anonymousStyle(st)
	rs.Border[css.Left] = rule
	var out []*Fragment
	var c pageCursor
	for p := 0; p <= lastPage; p++ {
		top := cs.pageTopAt(p, &c)
		h := cs.heightOf(p, &c)
		if p == lastPage {
			h = bottom - top
		}
		if h <= 0 {
			continue
		}
		gaps := cs.n - 1
		if cs.rows.h > 0 && !cs.rows.wrap && p < lastPage {
			gaps++ // the gap to the overflow columns beside
		}
		for i := 0; i < gaps; i++ {
			x := cs.colX(p*cs.n+i) + cs.colW + (cs.gap-rule.Width)/2
			out = append(out, &Fragment{Box: &Box{Kind: BlockBox, Style: rs, Anonymous: true}, X: x, Y: top, W: rule.Width, H: h})
		}
	}
	return out
}

// colSeq cuts the strip of a multi-column segment into columns: the
// first page's columns are first high, later pages' as high as the page
// leaves. tops[i] is the strip position where column i starts.
type colSeq struct {
	outer    *pager
	n        int
	base     float64
	first    float64
	tops     []float64
	reserves map[int]float64 // space column floats took at the bottom of a column
	topRes   map[int]float64 // space column floats took at the top of a column
	node     *html.Node      // the multi-column container, the key of its reservations
	// lastPage's columns are lastH high while they are being balanced.
	lastPage int
	lastH    float64
	// Geometry: the container's content box starts at x0 and is width
	// wide; columns are colW wide with gap between them.
	x0, width, colW, gap float64
	// rows, when its height is set, makes every row of columns that
	// high instead of what the pages leave; the groups of n columns
	// stand for rows rather than pages.
	rows colRows
}

// colRows is the height the multi-column box gives its columns.
type colRows struct {
	h       float64 // column height; zero when the pages decide it
	wrap    bool    // columns past the count start a row below; else they overflow to the side
	rowGap  float64 // between wrapped rows
	fromBox bool    // h is the box's own height, which spanners share
}

// columnRows resolves the column height of a multi-column box:
// column-height, else the box's own height, else its max-height as a
// cap; none leaves it to the pages.
func columnRows(st *css.Style, e *edges, cw, cbH float64, cbHKnown bool) colRows {
	r := colRows{rowGap: st.RowGap.ResolveOr(cw, true, 0)}
	if st.RowGap.IsAuto() {
		r.rowGap = 0
	}
	switch {
	case st.ColumnHeight.K == css.Length && st.ColumnHeight.V > 0:
		r.h = st.ColumnHeight.V
		r.wrap = st.ColumnWrap != "nowrap"
	case contentHeight(st, e, cbH, cbHKnown) >= 0:
		r.h = clampHeight(st, e, contentHeight(st, e, cbH, cbHKnown), cbH, cbHKnown)
		r.fromBox = true
	default:
		if mx := clampHeight(st, e, math.Inf(1), cbH, cbHKnown); !math.IsInf(mx, 1) {
			r.h, r.fromBox = mx, true
		}
	}
	if r.h > 0 && st.ColumnWrap == "wrap" {
		r.wrap = true
	}
	if r.h > 0 && r.h < 1 {
		r.h = 1
	}
	return r
}

// colX is the left edge of column i: columns past the count overflow
// to the side of a box that fixes their height and does not wrap them.
func (cs *colSeq) colX(i int) float64 {
	if cs.rows.h > 0 && !cs.rows.wrap {
		return cs.x0 + float64(i)*(cs.colW+cs.gap)
	}
	return cs.x0 + float64(i%cs.n)*(cs.colW+cs.gap)
}

func (cs *colSeq) reserveOf(i int) float64 { return cs.reserves[i] }

func (cs *colSeq) reserve(i int, h float64) {
	if cs.reserves == nil {
		cs.reserves = map[int]float64{}
	}
	cs.reserves[i] += h
}

// pageCursor walks the outer pages in order: t is where page p starts
// before its top reservation. Callers that visit pages in increasing
// order keep one, so each page is stepped over once rather than walked
// to from the first page every time.
type pageCursor struct {
	p  int
	t  float64
	ok bool
}

// pageTop is the real position of the top of page p's columns.
func (cs *colSeq) pageTop(p int) float64 {
	var c pageCursor
	return cs.pageTopAt(p, &c)
}

// pageTopAt is pageTop moving c forward to page p (or restarting it
// when p is behind it).
func (cs *colSeq) pageTopAt(p int, c *pageCursor) float64 {
	if cs.rows.h > 0 {
		if cs.rows.wrap {
			return cs.base + float64(p)*(cs.rows.h+cs.rows.rowGap)
		}
		return cs.base
	}
	if p == 0 || !cs.outer.active() {
		return cs.base
	}
	if !c.ok || c.p > p {
		*c = pageCursor{t: cs.outer.top(cs.base), ok: true}
	}
	for ; c.p < p; c.p++ {
		c.t = cs.outer.bottom(c.t)
	}
	return c.t + cs.outer.topReserve(c.t)
}

func (cs *colSeq) heightOf(p int, c *pageCursor) float64 {
	if p == cs.lastPage && cs.lastH > 0 {
		return cs.lastH
	}
	if p == 0 {
		return cs.first
	}
	if cs.rows.h > 0 {
		return cs.rows.h
	}
	if !cs.outer.active() {
		return 1e9
	}
	return cs.outer.usable(cs.pageTopAt(p, c))
}

func (cs *colSeq) colOf(y float64) int {
	var c pageCursor
	for cs.tops[len(cs.tops)-1] <= y+1e-7 {
		col := len(cs.tops) - 1
		h := cs.heightOf(col/cs.n, &c)
		if h < 1 {
			h = 1
		}
		cs.tops = append(cs.tops, cs.tops[col]+h)
	}
	i := sort.Search(len(cs.tops), func(k int) bool { return cs.tops[k] > y+1e-7 }) - 1
	if i < 0 {
		i = 0
	}
	return i
}

// remap moves every fragment from the strip to its column: down to the
// column's page and across to its column.
func (cs *colSeq) remap(f *Fragment) {
	var c pageCursor
	// piece is a part of a box going on in column col.
	type piece struct {
		f   *Fragment
		col int
	}
	// walk moves f and its subtree, and returns the pieces of f that
	// continue in later columns, to be placed beside it. The pieces of
	// its children go into its own piece in their column, so they stay
	// under it (and its clip) there.
	var walk func(f *Fragment) []piece
	walk = func(f *Fragment) []piece {
		if f.Pinned {
			// A page float spanning the columns is already in page
			// coordinates.
			return nil
		}
		i := cs.colOf(f.Y)
		later := make([][]piece, len(f.Children))
		starts := make([]int, len(f.Children))
		for k, ch := range f.Children {
			starts[k] = cs.colOf(ch.Y)
			later[k] = walk(ch)
		}
		sy, sh := f.Y, f.H
		f.X += cs.colX(i) - cs.x0
		f.Y += cs.pageTopAt(i/cs.n, &c) - cs.tops[i]
		var pieces []piece
		if sy+sh > cs.tops[i+1]+0.01 {
			// A block running past its column keeps its lines (they moved
			// on their own) and is cut at the column's foot, so it neither
			// paints over the next column nor counts towards the page
			// count; its box goes on in the columns it reaches.
			// The pieces leave out the gaps at the breaks: the box ends
			// above the first and goes on below the second.
			end := func(j int) float64 {
				for _, g := range f.gaps {
					if g[0] > cs.tops[j]+0.01 && g[0] <= cs.tops[j+1]+0.01 {
						return minf(g[0], cs.tops[j+1])
					}
				}
				return cs.tops[j+1]
			}
			start := func(j int) float64 {
				t := cs.tops[j]
				for _, g := range f.gaps {
					if g[1] > t && g[1] < cs.tops[j+1] {
						t = g[1]
					}
				}
				return t
			}
			f.H = maxf(end(i)-sy, 0)
			if f.Text == nil && !f.IsLine && f.Image == nil && f.Box != nil && breaksInColumns(f.Box.Kind) {
				f.CutBottom = true
				last := cs.colOf(sy + sh - 0.01)
				for j := i + 1; j <= last; j++ {
					top := start(j)
					h := minf(sy+sh, end(j)) - top
					if h <= 0 {
						continue
					}
					pieces = append(pieces, piece{&Fragment{Box: f.Box, X: f.X - (cs.colX(i) - cs.x0) + (cs.colX(j) - cs.x0),
						Y: cs.pageTopAt(j/cs.n, &c) + top - cs.tops[j], W: f.W, H: h, CutTop: true, CutBottom: j < last, OutOfFlow: f.OutOfFlow}, j})
				}
			}
		}
		kids := f.Children[:0:0]
		for k, ch := range f.Children {
			// A child starting in a later column than f (pushed there,
			// or a line) belongs to f's piece in that column.
			home := &kids
			for _, own := range pieces {
				if own.col == starts[k] && !ch.IsLine && ch.Text == nil {
					home = &own.f.Children
					break
				}
			}
			*home = append(*home, ch)
		next:
			for _, p := range later[k] {
				for _, own := range pieces {
					if own.col == p.col {
						own.f.Children = append(own.f.Children, p.f)
						continue next
					}
				}
				kids = append(kids, p.f)
			}
		}
		f.Children = kids
		return pieces
	}
	for _, p := range walk(f) {
		f.Children = append(f.Children, p.f)
	}
}

// columnsBottom is the lowest edge of the content of columns, the
// absolutely positioned boxes in them included (but for those a box
// clips): the columns are balanced and added for those too.
func columnsBottom(f *Fragment) float64 {
	b := deepestBottom(f)
	var walk func(f *Fragment)
	walk = func(f *Fragment) {
		for _, c := range f.Children {
			if c.OutOfFlow && !c.Pinned && c.Box != nil && c.Box.Style != nil && c.Box.Style.Position == css.PositionAbsolute {
				b = maxf(b, c.Y+c.H)
				continue
			}
			clipped := c.Box != nil && c.Box.Style != nil && (c.Box.Style.Overflow != css.OverflowVisible || c.Box.Style.Contain&css.ContainPaint != 0)
			if c.Text == nil && !c.IsLine && !clipped {
				walk(c)
			}
		}
	}
	walk(f)
	return b
}

// breaksInColumns reports the kinds of box that go on in the next column
// as a piece of their own: block containers and tables with their parts.
func breaksInColumns(k BoxKind) bool {
	switch k {
	case BlockBox, FlexBox, GridBox, TableBox, TableRowGroupBox, TableRowBox, TableCellBox:
		return true
	}
	return false
}

// spansColumns reports a child that spans all columns: one with
// column-span: all, or a block whose content is nothing but spanning
// boxes (a <header> holding spanning headings).
func spansColumns(c *Box) bool {
	if c.Kind == TextBox {
		return false
	}
	if c.Style.ColumnSpan {
		return true
	}
	if c.Kind != BlockBox || len(c.Children) == 0 {
		return false
	}
	spans := false
	for _, k := range c.Children {
		if isWhitespaceText(k) {
			continue
		}
		if !spansColumns(k) {
			return false
		}
		spans = true
	}
	return spans
}

// floatSlot names a page, or a column of a multi-column container, where
// a top float asked for space.
type floatSlot struct {
	node   *html.Node // the multi-column container; nil for a page
	i      int        // page or column index
	bottom bool       // space at the bottom of the page (a page bottom float met in columns)
}

// slotOf is the page or column of strip position y.
func (p *pager) slotOf(y float64) floatSlot {
	if p.cols != nil {
		return floatSlot{node: p.cols.node, i: p.cols.colOf(y)}
	}
	return floatSlot{i: p.pageOf(y)}
}

// floatPlan carries, from one layout round to the next, the space top
// floats take at the top of the page or column they were met on. The
// last round is frozen: floats that still do not fit start the next page
// or column rather than ask for more rounds.
type floatPlan struct {
	taken   map[*html.Node]floatReservation
	pageRes map[int]float64
	pageBot map[int]float64
	colRes  map[*html.Node]map[int]float64
	changed bool
	frozen  bool
}

type floatReservation struct {
	slot floatSlot
	h    float64
}

func newFloatPlan() *floatPlan {
	return &floatPlan{taken: map[*html.Node]floatReservation{}, pageRes: map[int]float64{}, pageBot: map[int]float64{}, colRes: map[*html.Node]map[int]float64{}}
}

// reserve records h points at the top of slot for the float of node n,
// replacing a reservation it held elsewhere, and asks for another round
// when that changes anything. It reports false once the plan is frozen.
func (fp *floatPlan) reserve(n *html.Node, slot floatSlot, h float64) bool {
	if n == nil || fp.frozen {
		return false
	}
	if r, ok := fp.taken[n]; ok {
		if r.slot == slot && math.Abs(r.h-h) < 0.01 {
			return true
		}
		fp.release(n)
	}
	fp.taken[n] = floatReservation{slot, h}
	switch {
	case slot.node == nil && slot.bottom:
		fp.pageBot[slot.i] += h
	case slot.node == nil:
		fp.pageRes[slot.i] += h
	default:
		if fp.colRes[slot.node] == nil {
			fp.colRes[slot.node] = map[int]float64{}
		}
		fp.colRes[slot.node][slot.i] += h
	}
	fp.changed = true
	return true
}

// release gives the float of node n its reserved space back.
func (fp *floatPlan) release(n *html.Node) {
	r, ok := fp.taken[n]
	if !ok || fp.frozen {
		return
	}
	delete(fp.taken, n)
	switch {
	case r.slot.node == nil && r.slot.bottom:
		fp.pageBot[r.slot.i] -= r.h
	case r.slot.node == nil:
		fp.pageRes[r.slot.i] -= r.h
	default:
		fp.colRes[r.slot.node][r.slot.i] -= r.h
	}
	fp.changed = true
}

// snapshot copies the plan, so trial layouts (column balancing) can
// start from the same state and only the accepted one leaves its mark.
func (fp *floatPlan) snapshot() *floatPlan {
	c := &floatPlan{taken: map[*html.Node]floatReservation{}, pageRes: map[int]float64{}, pageBot: map[int]float64{}, colRes: map[*html.Node]map[int]float64{}, changed: fp.changed, frozen: fp.frozen}
	for k, v := range fp.taken {
		c.taken[k] = v
	}
	for k, v := range fp.pageRes {
		c.pageRes[k] = v
	}
	for k, v := range fp.pageBot {
		c.pageBot[k] = v
	}
	for k, m := range fp.colRes {
		c.colRes[k] = map[int]float64{}
		for i, v := range m {
			c.colRes[k][i] = v
		}
	}
	return c
}

// restore puts the plan back to a snapshot.
func (fp *floatPlan) restore(s *floatPlan) {
	c := s.snapshot()
	fp.taken, fp.pageRes, fp.pageBot, fp.colRes, fp.changed = c.taken, c.pageRes, c.pageBot, c.colRes, c.changed
}

// leftPageAt reports whether the page holding strip position y of pg is a
// left page (the second, fourth… page of the document). Columns are
// mapped to their page first.
func leftPageAt(pg *pager, y float64) bool {
	for pg != nil && pg.cols != nil {
		cs := pg.cols
		i := cs.colOf(y)
		y = cs.pageTop(i/cs.n) + y - cs.tops[i]
		pg = cs.outer
	}
	if pg == nil || pg.seq == nil {
		return false
	}
	return pg.seq.pageOf(y)%2 == 1
}

// sideStyle resolves margin-outside and margin-inside into the left and
// right margins for a page side, returning st itself when neither is set.
func sideStyle(st *css.Style, left bool) *css.Style {
	if !st.MarginOutsideSet && !st.MarginInsideSet {
		return st
	}
	c := st.Clone()
	out, in := css.Right, css.Left
	if left {
		out, in = css.Left, css.Right
	}
	if st.MarginOutsideSet {
		c.Margin[out] = st.MarginOutside
	}
	if st.MarginInsideSet {
		c.Margin[in] = st.MarginInside
	}
	return c
}

// isSideFloat reports a float to the left or right (outside and inside
// resolve to one of them by the page side).
func isSideFloat(st *css.Style) bool {
	switch st.Float {
	case css.FloatLeft, css.FloatRight, css.FloatOutside, css.FloatInside:
		return true
	}
	return false
}

// floatsRight reports whether a side float goes to the right on a page of
// the given side.
func floatsRight(st *css.Style, left bool) bool {
	switch st.Float {
	case css.FloatRight:
		return true
	case css.FloatOutside:
		return !left
	case css.FloatInside:
		return left
	}
	return false
}

// alignFor resolves text-align: inside | outside for a page side.
func alignFor(a css.TextAlign, left bool) css.TextAlign {
	switch a {
	case css.AlignInside:
		if left {
			return css.AlignRight
		}
		return css.AlignLeft
	case css.AlignOutside:
		if left {
			return css.AlignLeft
		}
		return css.AlignRight
	}
	return a
}

// topFloat places a top float on the page or column it is met on. The
// reference puts it at the top even when content already sits there,
// moving that content down, as long as everything still fits (measured);
// otherwise the float starts the next page or column. Moving earlier
// content takes another layout round with the space reserved at the top
// of that page or column (floatPlan), so the float is left out of the
// round that asks for it.
func (d *Doc) topFloat(c *Box, pg *pager, curY *float64, childP *margins, contentX, cw, fh float64, innerKnown bool) *Fragment {
	y0 := *curY + childP.value()
	if c.Style.PageFloat && pg.cols != nil {
		return d.pageTopFloatInColumns(c, pg, y0, fh, innerKnown)
	}
	res, has := d.floats.taken[c.Node]
	slot := pg.slotOf(y0)
	reserved := func() *Fragment {
		// The space at the top of this page or column is its own: the
		// flow already starts below it.
		cf := d.layoutBlockBox(c, contentX, pg.top(y0), cw, fh, innerKnown, &floatCtx{}, nil, &margins{}, layoutOpts{forceW: -1, forceH: -1, noTopMargin: true})
		if pg.seq != nil {
			cf.Pinned, cf.Page = true, pg.pageOf(y0)
		}
		return cf
	}
	if math.Abs(y0-pg.flowTop(y0)) > 0.01 {
		if has && res.slot == slot {
			return reserved()
		}
		trial := d.layoutBlockBox(c, contentX, 0, cw, fh, innerKnown, &floatCtx{}, nil, &margins{}, layoutOpts{forceW: -1, forceH: -1, noTopMargin: true})
		e := resolveEdges(c.Style, cw)
		h := trial.H + e.margin[css.Bottom]
		if y0+h <= pg.limit(y0)+0.01 && d.floats.reserve(c.Node, slot, h) {
			return nil
		}
		y0 = pg.nextTop(y0)
		slot = pg.slotOf(y0)
	}
	if has && res.slot == slot {
		return reserved()
	}
	if has {
		// Its content moved elsewhere: give the old space back.
		d.floats.release(c.Node)
	}
	childP.reset()
	cf := d.layoutBlockBox(c, contentX, y0, cw, fh, innerKnown, &floatCtx{}, pg, childP, layoutOpts{forceW: -1, forceH: -1, noTopMargin: true})
	*curY = cf.Y + cf.H
	if pg.seq != nil {
		cf.Pinned, cf.Page = true, pg.pageOf(y0)
	}
	return cf
}

// overflows reports a line or replaced box that runs past the bottom of
// the column it starts in: a balanced trial that cut the columns shorter
// than a line is no layout.
func (cs *colSeq) overflows(f *Fragment) bool {
	bad := false
	var walk func(f *Fragment)
	walk = func(f *Fragment) {
		if bad {
			return
		}
		if f.IsLine || f.Image != nil {
			i := cs.colOf(f.Y)
			if f.Y+f.H > cs.tops[i+1]+0.01 {
				bad = true
				return
			}
		}
		for _, c := range f.Children {
			walk(c)
		}
	}
	walk(f)
	return bad
}

// nextInFlow returns the first block in flow among boxes: not a float,
// not positioned out of flow, not whitespace.
func nextInFlow(boxes []*Box) *Box {
	for _, c := range boxes {
		if isSideFloat(c.Style) || c.Style.Float == css.FloatTop || c.Style.Float == css.FloatBottom || isWhitespaceText(c) {
			continue
		}
		if c.Style.Position == css.PositionAbsolute || c.Style.Position == css.PositionFixed || c.Style.Position == css.PositionRunning {
			continue
		}
		return c
	}
	return nil
}

// pageTopFloatInColumns places `float: page top` met inside a column at
// the top of the page, across all the columns (measured: the columns
// start below it). The space is reserved on the page for the next layout
// round, as for any top float with content above it; once reserved, the
// float is pinned there in page coordinates.
func (d *Doc) pageTopFloatInColumns(c *Box, pg *pager, y0, fh float64, innerKnown bool) *Fragment {
	cs := pg.cols
	outer := cs.outer
	if outer == nil || !outer.active() {
		return nil
	}
	i := cs.colOf(y0)
	py := cs.pageTop(i/cs.n) + y0 - cs.tops[i]
	slot := outer.slotOf(py)
	opts := layoutOpts{forceW: -1, forceH: -1, noTopMargin: true}
	if res, has := d.floats.taken[c.Node]; has && res.slot == slot {
		cf := d.layoutBlockBox(c, cs.x0, outer.top(py), cs.width, fh, innerKnown, &floatCtx{}, nil, &margins{}, opts)
		cf.Pinned, cf.Page = true, outer.pageOf(py)
		return cf
	}
	trial := d.layoutBlockBox(c, cs.x0, 0, cs.width, fh, innerKnown, &floatCtx{}, nil, &margins{}, opts)
	e := resolveEdges(c.Style, cs.width)
	h := trial.H + e.margin[css.Bottom]
	if py+h <= outer.limit(py)+0.01 && d.floats.reserve(c.Node, slot, h) {
		return nil
	}
	// Does not fit above the content of this page: the next page's top.
	ny := outer.nextTop(py)
	nslot := outer.slotOf(ny)
	if res, has := d.floats.taken[c.Node]; has && res.slot == nslot {
		cf := d.layoutBlockBox(c, cs.x0, outer.top(ny), cs.width, fh, innerKnown, &floatCtx{}, nil, &margins{}, opts)
		cf.Pinned, cf.Page = true, outer.pageOf(ny)
		return cf
	}
	if d.floats.reserve(c.Node, nslot, h) {
		return nil
	}
	return nil
}

// pageBottomFloatInColumns places `float: page bottom` met inside a
// column at the bottom of the page, across all the columns (measured:
// the newsletter's meetings box sits under both columns). The space is
// reserved on the page for the next layout round, which cuts every
// column of that page short; once reserved, the float is pinned there
// in page coordinates.
func (d *Doc) pageBottomFloatInColumns(c *Box, pg *pager, y0, fh float64, innerKnown bool) *Fragment {
	cs := pg.cols
	outer := cs.outer
	if outer == nil || !outer.active() || outer.seq == nil {
		return nil
	}
	i := cs.colOf(y0)
	py := cs.pageTop(i/cs.n) + y0 - cs.tops[i]
	opts := layoutOpts{forceW: -1, forceH: -1, noTopMargin: true}
	trial := d.layoutBlockBox(c, cs.x0, 0, cs.width, fh, innerKnown, &floatCtx{}, nil, &margins{}, opts)
	e := resolveEdges(c.Style, cs.width)
	h := trial.H + e.margin[css.Top] + e.margin[css.Bottom]
	page := outer.pageOf(py)
	// It fits on this page when the content met so far on the page,
	// spread over all its columns, still fits above it (measured: a float
	// met at the foot of the first column takes the page bottom and the
	// column text flows on; one met at the foot of the last column goes
	// to the next page). Otherwise the next page's bottom.
	p := i / cs.n
	used := y0 - cs.tops[p*cs.n]
	avail := cs.heightOf(p, &pageCursor{})
	if res, has := d.floats.taken[c.Node]; has && res.slot.bottom && res.slot.node == nil && res.slot.i == page {
		avail += res.h // the page is already cut for this float
	}
	if used/float64(cs.n)+h > avail+0.01 {
		page++
	}
	slot := floatSlot{i: page, bottom: true}
	if res, has := d.floats.taken[c.Node]; has && res.slot == slot {
		outer.seq.ensure(page)
		fy := outer.seq.tops[page+1] - h
		cf := d.layoutBlockBox(c, cs.x0, fy+e.margin[css.Top], cs.width, fh, innerKnown, &floatCtx{}, nil, &margins{}, opts)
		cf.Pinned, cf.Page = true, page
		return cf
	}
	d.floats.reserve(c.Node, slot, h)
	return nil
}

// layoutSnap is the document state a trial layout may change besides its
// fragments: footnotes and floats pinned to pages, the space they took on
// those pages, and the float plan.
type layoutSnap struct {
	pinned     int
	fnPage     map[int][]*Fragment
	reserves   []float64
	topRes     []float64
	plan       *floatPlan
	contentMax float64
	boxMax     float64
	// colContent and colBox are the column strip's own (pager fields).
	colContent, colBox float64
}

func (d *Doc) snapshot(pg *pager) layoutSnap {
	s := layoutSnap{pinned: len(d.pinned), fnPage: map[int][]*Fragment{}, plan: d.floats.snapshot(), contentMax: d.contentMax, boxMax: d.boxMax}
	if pg != nil {
		s.colContent, s.colBox = pg.contentMax, pg.boxMax
	}
	for k, v := range d.fnPage {
		s.fnPage[k] = append([]*Fragment(nil), v...)
	}
	if pg != nil && pg.seq != nil {
		s.reserves = append([]float64(nil), pg.seq.reserves...)
		s.topRes = append([]float64(nil), pg.seq.topRes...)
	}
	return s
}

// restore puts the state back, so trials start alike and only the kept
// one leaves its footnotes, reserves and plan behind.
func (d *Doc) restore(s layoutSnap, pg *pager) {
	d.pinned = d.pinned[:s.pinned]
	d.fnPage = map[int][]*Fragment{}
	for k, v := range s.fnPage {
		d.fnPage[k] = append([]*Fragment(nil), v...)
	}
	d.floats.restore(s.plan)
	d.contentMax = s.contentMax
	d.boxMax = s.boxMax
	if pg != nil {
		pg.contentMax, pg.boxMax = s.colContent, s.colBox
	}
	if pg != nil && pg.seq != nil {
		copy(pg.seq.reserves, s.reserves)
		for i := len(s.reserves); i < len(pg.seq.reserves); i++ {
			// Pages materialised during the trial keep what the float
			// plan reserved on them, as materialise would give them.
			pg.seq.reserves[i] = d.floats.pageBot[i]
		}
		copy(pg.seq.topRes, s.topRes)
		for i := len(s.topRes); i < len(pg.seq.topRes); i++ {
			pg.seq.topRes[i] = d.floats.pageRes[i]
		}
	}
}
