package layout

import (
	"math"

	"github.com/invopop/amate/internal/css"
)

// gridItem is one child of a grid container with its placement.
type gridItem struct {
	box          *Box
	e            edges
	col, colSpan int // first column and span, 0-based
	row, rowSpan int
	colDef       bool // column placement given by the properties
	rowDef       bool
	placed       bool
	frag         *Fragment
	// paged marks an item laid out in place with the pager, as part of
	// a row that breaks across pages; its fragment is final.
	paged bool
}

// gridTrack is one column or row during sizing.
type gridTrack struct {
	minKind, maxKind css.TrackKind
	minV, maxV       float64
	base             float64 // the size being built up
	limit            float64 // growth limit; +Inf when unbounded
	fr               float64 // flex factor when the max is a <flex>
}

// gridLayout is what the phases of a grid container's layout share.
type gridLayout struct {
	d              *Doc
	st             *css.Style
	cw             float64
	colGap, rowGap float64
	items          []*gridItem
	cols, rows     []gridTrack
	colX           []float64 // track offsets from the content edge
}

// layoutGrid lays out a grid container (CSS Grid Layout, simplified):
// items are placed on the explicit grid and the implicit rows after it,
// columns are sized from their track sizes and the items' content
// widths, rows from the items laid out at those widths, and rows move
// to the next page as units when they do not fit.
func (d *Doc) layoutGrid(b *Box, x, y, cbW, cbH float64, cbHKnown bool, pg *pager, P *margins, o layoutOpts) *Fragment {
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
	g := &gridLayout{d: d, st: st, cw: cw, colGap: st.ColumnGap.Resolve(cw, 0), rowGap: st.RowGap.ResolveOr(cbH, cbHKnown, 0)}
	g.build(b)
	g.sizeColumns()
	g.sizeRows(contentHeight(st, &e, cbH, cbHKnown))
	rowY, bottom := g.placeRows(contentX, contentY, pg)

	frag := &Fragment{Box: b, X: bx, Y: by, W: cw + e.bpHorizontal()}
	for _, it := range g.items {
		frag.Children = append(frag.Children, g.placeItem(it, contentX, rowY))
	}
	h := bottom - contentY
	if st.Contain&css.ContainSize != 0 {
		h = 0
	}
	own := false
	if fh := contentHeight(st, &e, cbH, cbHKnown); fh > h {
		h, own = fh, true
	}
	auto := h
	h = clampHeight(st, &e, h, cbH, cbHKnown)
	h = pg.spanHeight(st, contentY, h, own || h != auto)
	frag.H = h + e.bpVertical()
	P.add(e.margin[css.Bottom])
	return frag
}

// build collects the items and places them on the grid, adding the
// implicit tracks they reach.
func (g *gridLayout) build(b *Box) {
	st, cw := g.st, g.cw
	g.items = g.d.gridItems(b, cw)
	g.cols = expandTracks(st.GridTemplateColumns, cw, g.colGap)
	g.rows = expandTracks(st.GridTemplateRows, -1, g.rowGap)
	areas := gridAreas(st.GridTemplateAreas)
	ncols := len(g.cols)
	if ncols == 0 {
		ncols = 1
	}
	for _, c := range areas {
		if c.colEnd > ncols {
			ncols = c.colEnd
		}
	}
	g.d.placeGridItems(g.items, ncols, len(g.rows), areas, st.GridAutoFlowDense)
	// The implicit grid: every column and row an item reaches.
	nrows := len(g.rows)
	for _, it := range g.items {
		if it.col+it.colSpan > ncols {
			ncols = it.col + it.colSpan
		}
		if it.row+it.rowSpan > nrows {
			nrows = it.row + it.rowSpan
		}
	}
	for len(g.cols) < ncols {
		g.cols = append(g.cols, autoTrack(st.GridAutoColumns, len(g.cols)-len(expandTracks(st.GridTemplateColumns, cw, g.colGap))))
	}
	for len(g.rows) < nrows {
		g.rows = append(g.rows, autoTrack(st.GridAutoRows, len(g.rows)-len(expandTracks(st.GridTemplateRows, -1, g.rowGap))))
	}
}

// sizeColumns sizes the columns from the items' intrinsic widths and
// finds their offsets, packed as justify-content says.
func (g *gridLayout) sizeColumns() {
	d, st, cw := g.d, g.st, g.cw
	d.sizeTracks(g.cols, g.items, true, cw, g.colGap, func(it *gridItem) (float64, float64) {
		mn, mx := d.intrinsic(it.box)
		if w := contentWidth(it.box.Style, &it.e, cw); w >= 0 {
			mn, mx = w+it.e.bpHorizontal(), w+it.e.bpHorizontal()
		}
		m := it.e.margin[css.Left] + it.e.margin[css.Right]
		return mn + m, mx + m
	})
	stretchTracks(g.cols, cw, g.colGap, st.JustifyContent != css.JustifyNormal)
	g.colX = trackOffsets(g.cols, g.colGap)
	// justify-content packs the tracks together at the start, centre or
	// end of a container wider than they are.
	if free := cw - g.colX[len(g.cols)]; free > 0 {
		shift := 0.0
		switch st.JustifyContent {
		case css.JustifyCenter, css.JustifySpaceAround, css.JustifySpaceEvenly:
			shift = free / 2
		case css.JustifyFlexEnd:
			shift = free
		}
		for i := range g.colX {
			g.colX[i] += shift
		}
	}
}

// areaW is the width of the columns an item spans.
func (g *gridLayout) areaW(it *gridItem) float64 {
	w := 0.0
	for c := it.col; c < it.col+it.colSpan; c++ {
		w += g.cols[c].base
	}
	return w + float64(it.colSpan-1)*g.colGap
}

// layoutItem lays an item out at its area's width, forceH high when
// not negative.
func (g *gridLayout) layoutItem(it *gridItem, forceH float64, pgr *pager) *Fragment {
	w := g.areaW(it)
	opts := layoutOpts{forceW: -1, forceH: forceH}
	justify := it.box.Style.JustifySelf
	if justify == css.AlignAuto {
		justify = g.st.JustifyItems
	}
	if cwid := contentWidth(it.box.Style, &it.e, w); cwid >= 0 {
		opts.forceW = cwid
	} else if justify == css.AlignStretch || justify == css.AlignAuto {
		opts.forceW = maxf(w-it.e.horizontal(), 0)
	} else {
		opts.shrink, opts.avail = true, w
	}
	return g.d.layoutBlockBox(it.box, 0, 0, w, 0, false, &floatCtx{}, pgr, &margins{}, opts)
}

// sizeRows sizes the rows from the items laid out at their area widths,
// stretched to a definite container height fh.
func (g *gridLayout) sizeRows(fh float64) {
	for _, it := range g.items {
		it.frag = g.layoutItem(it, -1, nil)
	}
	g.d.sizeTracks(g.rows, g.items, false, -1, g.rowGap, func(it *gridItem) (float64, float64) {
		h := it.frag.H + it.e.margin[css.Top] + it.e.margin[css.Bottom]
		return h, h
	})
	if fh >= 0 {
		stretchTracks(g.rows, fh, g.rowGap, g.st.AlignContent != css.AlignStretch && g.st.AlignContent != css.AlignAuto)
	}
}

// placeRows gives each row its y. A row that reaches past the page
// breaks inside: its items are laid out in place with the pager, so
// their content flows on to the next page and the row ends there
// (measured: the reference splits a row even when it would fit whole
// on the next page). A row spanned by an item, or holding one that
// avoids breaks inside, moves to the next page whole instead. It
// returns the rows' tops (and the bottom of the last) and the bottom.
func (g *gridLayout) placeRows(contentX, contentY float64, pg *pager) ([]float64, float64) {
	rowY := make([]float64, len(g.rows)+1)
	curY := contentY
	for r := range g.rows {
		if r > 0 {
			curY += g.rowGap
			if pg.active() && g.forcedBefore(r, pg) {
				if ny := pg.nextTop(curY - g.rowGap); ny > curY-g.rowGap+0.01 {
					// As after a forced break in block flow, the open
					// boxes' top edges repeat on the new page, and the
					// gap before the row is truncated there.
					curY = ny + pg.topEdge - pg.splitEdge
					pg.markSplit()
					g.d.forcedTo = curY
				}
			}
		}
		base := g.rows[r].base
		if pg.active() && base > 0 {
			if curY+base > pg.limit(curY)+0.01 && g.splittable(r) {
				rowY[r] = curY
				curY = g.layoutPagedRow(r, contentX, curY, pg)
				continue
			}
			curY = pg.fit(curY, minf(base, pg.usable(curY)))
		}
		rowY[r] = curY
		curY += base
	}
	rowY[len(g.rows)] = curY
	return rowY, curY
}

// forcedBefore reports a forced break between row r and the row above
// it: break-before on an item starting in r, or break-after on one
// ending above it.
func (g *gridLayout) forcedBefore(r int, pg *pager) bool {
	for _, it := range g.items {
		if it.row == r && forcedBreak(it.box.Style.BreakBefore, pg) || it.row+it.rowSpan == r && forcedBreak(it.box.Style.BreakAfter, pg) {
			return true
		}
	}
	return false
}

// splittable reports whether row r may break across pages: no item
// spans it along with other rows, and neither the container nor an item
// in it avoids breaks inside.
func (g *gridLayout) splittable(r int) bool {
	if g.st.BreakInside == css.BreakAvoid {
		return false
	}
	for _, it := range g.items {
		if it.row <= r && r < it.row+it.rowSpan && (it.rowSpan > 1 || needsAtomic(it.box)) {
			return false
		}
	}
	return true
}

// layoutPagedRow lays the items of row r out in place from y with the
// pager and returns the row's bottom. Items stretched to the row are
// laid out again at its height, so they follow it across the pages.
func (g *gridLayout) layoutPagedRow(r int, contentX, y float64, pg *pager) float64 {
	bottom := y
	type laid struct {
		it   *gridItem
		snap layoutSnap
	}
	var items []laid
	for _, it := range g.items {
		if it.row != r || it.rowSpan != 1 {
			continue
		}
		snap := g.d.snapshot(pg)
		it.frag = g.layoutItemAt(it, contentX+g.colX[it.col], y, -1, pg)
		it.paged = true
		items = append(items, laid{it, snap})
		bottom = maxf(bottom, it.frag.Y+it.frag.H+it.e.margin[css.Bottom])
	}
	for _, l := range items {
		it := l.it
		align := it.box.Style.AlignSelf
		if align == css.AlignAuto {
			align = g.st.AlignItems
		}
		if (align == css.AlignStretch || align == css.AlignAuto) && it.box.Style.Height.IsAuto() &&
			it.frag.Y+it.frag.H+it.e.margin[css.Bottom] < bottom-0.01 {
			g.d.restore(l.snap, pg)
			it.frag = g.layoutItemAt(it, contentX+g.colX[it.col], y, maxf(bottom-y-it.e.vertical(), 0), pg)
		}
	}
	return bottom
}

// layoutItemAt lays an item out at its area's width with its margin box
// at (x, y), through the pager, forceH high when not negative.
func (g *gridLayout) layoutItemAt(it *gridItem, x, y, forceH float64, pg *pager) *Fragment {
	w := g.areaW(it)
	opts := layoutOpts{forceW: -1, forceH: forceH}
	justify := it.box.Style.JustifySelf
	if justify == css.AlignAuto {
		justify = g.st.JustifyItems
	}
	if cwid := contentWidth(it.box.Style, &it.e, w); cwid >= 0 {
		opts.forceW = cwid
	} else if justify == css.AlignStretch || justify == css.AlignAuto {
		opts.forceW = maxf(w-it.e.horizontal(), 0)
	} else {
		opts.shrink, opts.avail = true, w
	}
	return g.d.layoutBlockBox(it.box, x, y, w, 0, false, &floatCtx{}, pg, &margins{}, opts)
}

// placeItem positions an item in its area, stretching or aligning it.
func (g *gridLayout) placeItem(it *gridItem, contentX float64, rowY []float64) *Fragment {
	if it.paged {
		return it.frag
	}
	st := g.st
	ax := contentX + g.colX[it.col]
	ay := rowY[it.row]
	aw := g.areaW(it)
	// The rows' tops are a gap apart from the previous row's bottom: the
	// area reaches the last spanned row's bottom, gaps inside the span.
	ah := rowY[it.row+it.rowSpan] - ay
	if it.row+it.rowSpan < len(g.rows) {
		ah -= g.rowGap
	}
	align := it.box.Style.AlignSelf
	if align == css.AlignAuto {
		align = st.AlignItems
	}
	f := it.frag
	if (align == css.AlignStretch || align == css.AlignAuto) && it.box.Style.Height.IsAuto() {
		f = g.layoutItem(it, maxf(ah-it.e.vertical(), 0), nil)
	}
	it.frag = f
	// Horizontal alignment inside the area.
	justify := it.box.Style.JustifySelf
	if justify == css.AlignAuto {
		justify = st.JustifyItems
	}
	outerW := f.W + it.e.margin[css.Left] + it.e.margin[css.Right]
	dx := 0.0
	switch justify {
	case css.AlignCenterItems:
		dx = (aw - outerW) / 2
	case css.AlignFlexEnd:
		dx = aw - outerW
	}
	outerH := f.H + it.e.margin[css.Top] + it.e.margin[css.Bottom]
	dy := 0.0
	switch align {
	case css.AlignCenterItems:
		dy = (ah - outerH) / 2
	case css.AlignFlexEnd:
		dy = ah - outerH
	}
	shiftFragment(f, ax+dx+it.e.margin[css.Left]-f.X, ay+dy+it.e.margin[css.Top]-f.Y)
	return f
}

// gridItems collects the container's items with their edges resolved.
func (d *Doc) gridItems(b *Box, cw float64) []*gridItem {
	var items []*gridItem
	for _, c := range b.Children {
		if c.Kind == TextBox || c.Kind == LineBreakBox {
			continue
		}
		it := &gridItem{box: c, e: resolveEdges(c.Style, cw), colSpan: 1, rowSpan: 1}
		for _, i := range []int{css.Left, css.Right, css.Top, css.Bottom} {
			if it.e.marginAuto[i] {
				it.e.margin[i] = 0
			}
		}
		items = append(items, it)
	}
	return items
}

// gridArea is a named area of grid-template-areas.
type gridArea struct {
	rowStart, rowEnd, colStart, colEnd int // 0-based, end exclusive
}

// gridAreas finds the rectangle of every name in grid-template-areas.
func gridAreas(rows [][]string) map[string]gridArea {
	out := map[string]gridArea{}
	for r, row := range rows {
		for c, name := range row {
			if name == "." || name == "" {
				continue
			}
			a, ok := out[name]
			if !ok {
				out[name] = gridArea{r, r + 1, c, c + 1}
				continue
			}
			if r+1 > a.rowEnd {
				a.rowEnd = r + 1
			}
			if c+1 > a.colEnd {
				a.colEnd = c + 1
			}
			if c < a.colStart {
				a.colStart = c
			}
			out[name] = a
		}
	}
	return out
}

// resolveLines turns a start/end pair into a 0-based index and span
// against an explicit track count (negative numbers count from the end
// of the explicit grid). ok is false when the placement is automatic in
// this axis.
func resolveLines(start, end css.GridLine, explicit int, areas map[string]gridArea, rowAxis bool) (idx, span int, ok bool) {
	lineOf := func(gl css.GridLine) (int, bool) {
		if gl.Auto || gl.Span {
			return 0, false
		}
		if gl.Name != "" {
			a, found := areas[gl.Name]
			if !found {
				return 0, false
			}
			if rowAxis {
				return a.rowStart, true
			}
			return a.colStart, true
		}
		if gl.N > 0 {
			return gl.N - 1, true
		}
		if gl.N < 0 {
			return explicit + 1 + gl.N, true
		}
		return 0, false
	}
	spanOf := func(gl css.GridLine) int {
		if gl.Span && gl.N > 0 {
			return gl.N
		}
		return 1
	}
	// A name on both ends is the area itself.
	if start.Name != "" && !start.Span {
		if a, found := areas[start.Name]; found {
			if rowAxis {
				return a.rowStart, a.rowEnd - a.rowStart, true
			}
			return a.colStart, a.colEnd - a.colStart, true
		}
	}
	s, sok := lineOf(start)
	en, eok := lineOf(end)
	switch {
	case sok && eok:
		if en <= s {
			s, en = en, s
			if en == s {
				en = s + 1
			}
		}
		return s, en - s, true
	case sok:
		return s, spanOf(end), true
	case eok:
		sp := spanOf(start)
		return maxInt(en-sp, 0), sp, true
	}
	return 0, maxInt(spanOf(start), spanOf(end)), false
}

// placeGridItems resolves every item's position (CSS Grid §8.5):
// definite placements first, then automatic ones in row order from a
// cursor, or from the start of the grid when the flow is dense.
func (d *Doc) placeGridItems(items []*gridItem, ncols, explicitRows int, areas map[string]gridArea, dense bool) {
	occupied := map[[2]int]bool{}
	fits := func(r, c, rs, cs int) bool {
		if c+cs > ncols {
			return false
		}
		for i := r; i < r+rs; i++ {
			for j := c; j < c+cs; j++ {
				if occupied[[2]int{i, j}] {
					return false
				}
			}
		}
		return true
	}
	take := func(it *gridItem) {
		for i := it.row; i < it.row+it.rowSpan; i++ {
			for j := it.col; j < it.col+it.colSpan; j++ {
				occupied[[2]int{i, j}] = true
			}
		}
		it.placed = true
	}
	explicitCols := ncols
	for _, it := range items {
		cs := it.box.Style
		col, cspan, cok := resolveLines(cs.GridColumnStart, cs.GridColumnEnd, explicitCols, areas, false)
		row, rspan, rok := resolveLines(cs.GridRowStart, cs.GridRowEnd, explicitRows, areas, true)
		it.colSpan, it.rowSpan = maxInt(cspan, 1), maxInt(rspan, 1)
		if cok {
			it.col, it.colDef = col, true
			if it.col+it.colSpan > ncols {
				ncols = it.col + it.colSpan
			}
		} else if it.colSpan > ncols {
			// The implicit grid grows to the widest span (§7.1), or the
			// item could never be placed; found by fuzzing, where an
			// auto-placed "span 2" in a one-column grid looped forever.
			ncols = it.colSpan
		}
		if rok {
			it.row, it.rowDef = row, true
		}
		if cok && rok {
			take(it)
		}
	}
	// Items locked to a row: the first free columns of it.
	for _, it := range items {
		if it.placed || !it.rowDef {
			continue
		}
		for c := 0; ; c++ {
			if c+it.colSpan > ncols {
				// Nothing free on this row: overlap at the start.
				it.col = 0
				break
			}
			if fits(it.row, c, it.rowSpan, it.colSpan) {
				it.col = c
				break
			}
		}
		take(it)
	}
	// Automatic placement from a cursor.
	cr, cc := 0, 0
	for _, it := range items {
		if it.placed {
			continue
		}
		if it.colDef {
			r := cr
			if dense {
				r = 0
			} else if it.col < cc {
				r = cr + 1
			}
			for !fits(r, it.col, it.rowSpan, it.colSpan) {
				r++
			}
			it.row = r
			take(it)
			cr, cc = r, it.col+it.colSpan
			continue
		}
		r, c := cr, cc
		if dense {
			r, c = 0, 0
		}
		for {
			if c+it.colSpan > ncols {
				r, c = r+1, 0
				continue
			}
			if fits(r, c, it.rowSpan, it.colSpan) {
				break
			}
			c++
		}
		it.row, it.col = r, c
		take(it)
		cr, cc = r, c+it.colSpan
	}
}

// expandTracks turns a track list into tracks, expanding repeat(); an
// auto-fill repeat takes as many copies as fit the available width
// (-1 when unknown: one copy).
func expandTracks(list []css.GridTrack, avail, gap float64) []gridTrack {
	var out []gridTrack
	for _, t := range list {
		if len(t.Tracks) > 0 {
			n := t.Count
			if t.AutoFill {
				n = 1
				if avail > 0 {
					w := 0.0
					for _, s := range t.Tracks {
						w += fixedTrack(s, avail)
					}
					if w > 0 {
						n = maxInt(int(math.Floor((avail+gap)/(w+float64(len(t.Tracks))*gap))), 1)
					}
				}
			}
			for i := 0; i < n; i++ {
				out = append(out, expandTracks(t.Tracks, avail, gap)...)
			}
			continue
		}
		out = append(out, newTrack(t, avail))
	}
	return out
}

// fixedTrack is the definite size of a track, 0 for content-sized or
// flexible ones.
func fixedTrack(t css.GridTrack, avail float64) float64 {
	switch t.Max.Kind {
	case css.TrackLength:
		return t.Max.V
	case css.TrackPercent:
		if avail > 0 {
			return t.Max.V / 100 * avail
		}
	}
	return 0
}

// newTrack initialises a track's base and limit from its size.
func newTrack(t css.GridTrack, avail float64) gridTrack {
	tr := gridTrack{minKind: t.Min.Kind, maxKind: t.Max.Kind, minV: t.Min.V, maxV: t.Max.V, limit: math.Inf(1)}
	switch t.Min.Kind {
	case css.TrackLength:
		tr.base = t.Min.V
	case css.TrackPercent:
		if avail > 0 {
			tr.base = t.Min.V / 100 * avail
		}
	}
	switch t.Max.Kind {
	case css.TrackLength:
		tr.limit = t.Max.V
	case css.TrackPercent:
		if avail > 0 {
			tr.limit = t.Max.V / 100 * avail
		}
	case css.TrackFr:
		tr.fr = t.Max.V
	}
	if tr.limit < tr.base {
		tr.limit = tr.base
	}
	return tr
}

// autoTrack is the i-th implicit track from grid-auto-columns / rows
// (cycling through the list), auto when none is given.
func autoTrack(list []css.GridTrack, i int) gridTrack {
	if len(list) == 0 {
		return gridTrack{limit: math.Inf(1)}
	}
	if i < 0 {
		i = 0
	}
	return newTrack(list[i%len(list)], -1)
}

// contentSized reports a track whose base grows with its items.
func (t *gridTrack) contentSized() bool {
	return t.minKind == css.TrackAuto || t.minKind == css.TrackMinContent || t.minKind == css.TrackMaxContent || t.minKind == css.TrackFr
}

// sizeTracks sizes the tracks of one axis (CSS Grid §11, simplified):
// content-sized tracks take their items' contributions, spanning items
// spread what they still need over the content-sized tracks they span,
// then flexible tracks share the space left in a definite container.
func (d *Doc) sizeTracks(tracks []gridTrack, items []*gridItem, columns bool, avail, gap float64, contrib func(*gridItem) (minC, maxC float64)) {
	span := func(it *gridItem) (int, int) {
		if columns {
			return it.col, it.colSpan
		}
		return it.row, it.rowSpan
	}
	// Single-span items.
	for _, it := range items {
		s, n := span(it)
		if n != 1 || s >= len(tracks) {
			continue
		}
		t := &tracks[s]
		mn, mx := contrib(it)
		if t.contentSized() {
			want := mn
			if t.minKind == css.TrackMaxContent {
				want = mx
			}
			if want > t.base {
				t.base = want
			}
		}
		if t.maxKind == css.TrackAuto || t.maxKind == css.TrackMaxContent || t.maxKind == css.TrackMinContent {
			want := mx
			if t.maxKind == css.TrackMinContent {
				want = mn
			}
			if math.IsInf(t.limit, 1) || want > t.limit {
				t.limit = want
			}
		}
	}
	for i := range tracks {
		if tracks[i].limit < tracks[i].base {
			tracks[i].limit = tracks[i].base
		}
	}
	// Spanning items: distribute what they still need.
	for _, it := range items {
		s, n := span(it)
		if n < 2 || s+n > len(tracks) {
			continue
		}
		mn, _ := contrib(it)
		sum := float64(n-1) * gap
		var growable []int
		for i := s; i < s+n; i++ {
			sum += tracks[i].base
			if tracks[i].contentSized() && tracks[i].fr == 0 {
				growable = append(growable, i)
			}
		}
		if extra := mn - sum; extra > 0 && len(growable) > 0 {
			per := extra / float64(len(growable))
			for _, i := range growable {
				tracks[i].base += per
				if tracks[i].limit < tracks[i].base {
					tracks[i].limit = tracks[i].base
				}
			}
		}
	}
	if avail < 0 {
		return
	}
	// Grow tracks to their limits with the free space (maximise).
	free := avail - float64(maxInt(len(tracks)-1, 0))*gap
	for i := range tracks {
		free -= tracks[i].base
	}
	if free > 0 {
		for iter := 0; iter < 8 && free > 0.01; iter++ {
			var open []int
			for i := range tracks {
				if tracks[i].fr == 0 && tracks[i].limit > tracks[i].base+0.01 {
					open = append(open, i)
				}
			}
			if len(open) == 0 {
				break
			}
			per := free / float64(len(open))
			for _, i := range open {
				room := tracks[i].limit - tracks[i].base
				g := minf(per, room)
				tracks[i].base += g
				free -= g
			}
		}
	}
	// Flexible tracks share what is left, never below their base.
	sumFr := 0.0
	for i := range tracks {
		sumFr += tracks[i].fr
	}
	if sumFr > 0 {
		left := avail - float64(maxInt(len(tracks)-1, 0))*gap
		for i := range tracks {
			if tracks[i].fr == 0 {
				left -= tracks[i].base
			}
		}
		frSize := maxf(left, 0) / sumFr
		for iter := 0; iter < 4; iter++ {
			// Tracks whose base already exceeds their share keep it.
			sum, used := 0.0, 0.0
			for i := range tracks {
				if tracks[i].fr == 0 {
					continue
				}
				if tracks[i].base > frSize*tracks[i].fr {
					used += tracks[i].base
				} else {
					sum += tracks[i].fr
				}
			}
			if sum == 0 {
				break
			}
			frSize = maxf(left-used, 0) / sum
		}
		for i := range tracks {
			if tracks[i].fr > 0 && frSize*tracks[i].fr > tracks[i].base {
				tracks[i].base = frSize * tracks[i].fr
			}
		}
	}
}

// stretchTracks gives auto-sized tracks the free space of a definite
// container (justify-content / align-content: normal), unless the
// content is to be packed instead.
func stretchTracks(tracks []gridTrack, avail, gap float64, pack bool) {
	if avail < 0 || pack {
		return
	}
	free := avail - float64(maxInt(len(tracks)-1, 0))*gap
	var auto []int
	for i := range tracks {
		free -= tracks[i].base
		if tracks[i].maxKind == css.TrackAuto && tracks[i].fr == 0 {
			auto = append(auto, i)
		}
	}
	if free <= 0 || len(auto) == 0 {
		return
	}
	per := free / float64(len(auto))
	for _, i := range auto {
		tracks[i].base += per
	}
}

// trackOffsets returns each track's start offset and the total extent.
func trackOffsets(tracks []gridTrack, gap float64) []float64 {
	out := make([]float64, len(tracks)+1)
	pos := 0.0
	for i := range tracks {
		out[i] = pos
		pos += tracks[i].base
		if i < len(tracks)-1 {
			pos += gap
		}
	}
	out[len(tracks)] = pos
	return out
}

// gridIntrinsic measures a grid container's min- and max-content widths:
// its columns sized from the items without a container width.
func (d *Doc) gridIntrinsic(b *Box) (float64, float64) {
	st := b.Style
	items := d.gridItems(b, 0)
	gap := st.ColumnGap.Resolve(0, 0)
	cols := expandTracks(st.GridTemplateColumns, -1, gap)
	areas := gridAreas(st.GridTemplateAreas)
	ncols := maxInt(len(cols), 1)
	d.placeGridItems(items, ncols, len(st.GridTemplateRows), areas, st.GridAutoFlowDense)
	for _, it := range items {
		if it.col+it.colSpan > ncols {
			ncols = it.col + it.colSpan
		}
	}
	explicit := len(cols)
	for len(cols) < ncols {
		cols = append(cols, autoTrack(st.GridAutoColumns, len(cols)-explicit))
	}
	d.sizeTracks(cols, items, true, -1, gap, func(it *gridItem) (float64, float64) {
		mn, mx := d.intrinsic(it.box)
		m := it.e.margin[css.Left] + it.e.margin[css.Right]
		return mn + m, mx + m
	})
	mn, mx := float64(maxInt(len(cols)-1, 0))*gap, float64(maxInt(len(cols)-1, 0))*gap
	for _, t := range cols {
		mn += t.base
		if math.IsInf(t.limit, 1) {
			mx += t.base
		} else {
			mx += t.limit
		}
	}
	e := resolveEdges(st, 0)
	return mn + e.bpHorizontal(), mx + e.bpHorizontal()
}
