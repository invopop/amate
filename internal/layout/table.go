package layout

import (
	"math"
	"runtime"
	"sync"
	"sync/atomic"

	"github.com/invopop/amate/internal/css"
	"github.com/invopop/amate/internal/guard"
)

type gridCell struct {
	box      *Box
	row, col int
	rs, cs   int
}

type tableGrid struct {
	rows     []*Box // row boxes in visual order (header, body, footer)
	groups   []*Box // parallel: group of each row
	cells    []*gridCell
	ncols    int
	header   int // number of header rows at the top
	footer   int
	occupied map[[2]int]*gridCell
}

// buildGrid places cells in the grid honoring spans.
func buildGrid(t *Box) *tableGrid {
	g := &tableGrid{occupied: map[[2]int]*gridCell{}}
	var head, body, foot []*Box
	for _, grp := range t.Children {
		if grp.Kind != TableRowGroupBox {
			continue
		}
		// Only the first header and the first footer group are moved to
		// the table's top and bottom; any further ones stay in place as
		// ordinary row groups (CSS 2.1 §17.2.1), which is how a second
		// <thead> holding the totals ends up after the line items.
		switch grp.Style.Display {
		case css.DisplayTableHeaderGroup:
			if len(head) == 0 {
				head = append(head, grp)
				continue
			}
		case css.DisplayTableFooterGroup:
			if len(foot) == 0 {
				foot = append(foot, grp)
				continue
			}
		}
		body = append(body, grp)
	}
	add := func(groups []*Box) int {
		n := 0
		for _, grp := range groups {
			for _, r := range grp.Children {
				if r.Kind == TableRowBox {
					g.rows = append(g.rows, r)
					g.groups = append(g.groups, grp)
					n++
				}
			}
		}
		return n
	}
	g.header = add(head)
	add(body)
	g.footer = add(foot)
	for ri, r := range g.rows {
		col := 0
		for _, c := range r.Children {
			if c.Kind != TableCellBox {
				continue
			}
			for g.occupied[[2]int{ri, col}] != nil {
				col++
			}
			gc := &gridCell{box: c, row: ri, col: col, rs: maxInt(c.RowSpan, 1), cs: maxInt(c.ColSpan, 1)}
			if gc.rs > len(g.rows)-ri {
				gc.rs = len(g.rows) - ri
			}
			for dr := 0; dr < gc.rs; dr++ {
				for dc := 0; dc < gc.cs; dc++ {
					g.occupied[[2]int{ri + dr, col + dc}] = gc
				}
			}
			g.cells = append(g.cells, gc)
			col += gc.cs
			if col > g.ncols {
				g.ncols = col
			}
		}
	}
	return g
}

type column struct {
	min, max float64
	pct      float64 // specified percentage (0 none)
	fixed    float64 // specified length (<0 none)
	fit      bool    // width: fit-content / max-content
	width    float64
}

// cellEdges returns the border/padding of a cell, halving borders in the
// collapsed model.
func cellEdges(c *Box, collapse bool, cbW float64) edges {
	e := resolveEdges(c.Style, cbW)
	if collapse {
		for i := range e.border {
			e.border[i] /= 2
		}
	}
	for i := range e.margin {
		e.margin[i] = 0
	}
	return e
}

// prefetcher shapes the plain-text cells of the rows ahead of the one
// being laid out, on every core, so a long table's layout finds its
// paragraphs ready instead of shaping each cell in turn. It looks a
// bounded number of rows ahead, so it holds little at a time.
type prefetcher struct {
	d        *Doc
	rowCells [][]*gridCell
	work     chan prefetchJob
	wg       sync.WaitGroup
	next     int // first row not handed to the workers yet
}

// prefetchJob is a cell to shape and the future that receives it.
type prefetchJob struct {
	b *Box
	f *paraFuture
}

const prefetchRows = 64

// prefetchCells starts the prefetcher for a table with enough plain
// cells; for a small one it does nothing (nil is safe to use).
func (d *Doc) prefetchCells(rowCells [][]*gridCell) *prefetcher {
	workers := runtime.GOMAXPROCS(0)
	if workers < 2 {
		return nil
	}
	plain := 0
	for _, row := range rowCells {
		for _, gc := range row {
			if plainText(gc.box) {
				plain++
			}
		}
	}
	if plain < 256 {
		return nil
	}
	pf := &prefetcher{d: d, rowCells: rowCells, work: make(chan prefetchJob, 4096)}
	for i := 0; i < workers; i++ {
		pf.wg.Add(1)
		go func() {
			defer pf.wg.Done()
			for j := range pf.work {
				j.f.fail = guard.Run(func() { j.f.p = d.flattenNow(j.b, 0, 0, false) })
				close(j.f.done)
			}
		}()
	}
	return pf
}

// ahead hands the workers the cells of the rows up to prefetchRows
// past row ri.
func (pf *prefetcher) ahead(ri int) {
	if pf == nil {
		return
	}
	for pf.next < len(pf.rowCells) && pf.next <= ri+prefetchRows {
		for _, gc := range pf.rowCells[pf.next] {
			if plainText(gc.box) {
				f := &paraFuture{done: make(chan struct{})}
				gc.box.para = f
				pf.work <- prefetchJob{gc.box, f}
			}
		}
		pf.next++
	}
}

// stop lets the workers finish and waits for them.
func (pf *prefetcher) stop() {
	if pf == nil {
		return
	}
	close(pf.work)
	pf.wg.Wait()
}

// measureCells finds the intrinsic widths of a large table's cells in
// parallel before columnWidths reads them, which it then finds on the
// boxes: shaping is the bulk of a long table's cost. Only cells whose
// content is plain inline text take part; one with an atomic inline, a
// block or small caps is measured in turn, as measuring it touches the
// document's state.
func (d *Doc) measureCells(cells []*gridCell) {
	const minCells = 256
	if len(cells) < minCells {
		return
	}
	var boxes []*Box
	for _, gc := range cells {
		if plainInline(gc.box) {
			boxes = append(boxes, gc.box)
		}
	}
	if len(boxes) < minCells {
		return
	}
	workers := runtime.GOMAXPROCS(0)
	if workers < 2 {
		return
	}
	var wg sync.WaitGroup
	var failed atomic.Pointer[guard.PanicError] // the first worker panic, raised again here
	next := make(chan *Box)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for b := range next {
				if p := guard.Run(func() { d.intrinsic(b) }); p != nil {
					failed.CompareAndSwap(nil, p)
				}
			}
		}()
	}
	for _, b := range boxes {
		next <- b
	}
	close(next)
	wg.Wait()
	if p := failed.Load(); p != nil {
		panic(p)
	}
}

// plainInline reports a box whose content is text and inline boxes only.
func plainInline(b *Box) bool {
	if b.Style != nil && b.Style.FontVariantCaps {
		return false
	}
	for _, c := range b.Children {
		switch c.Kind {
		case TextBox, LineBreakBox:
		case InlineBox:
			if c.Image != nil || c.Marker || !plainInline(c) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// columnWidths runs the automatic table layout algorithm.
func (d *Doc) columnWidths(t *Box, g *tableGrid, cbW float64, tableContentW float64, haveWidth bool) ([]column, float64) {
	st := t.Style
	collapse := st.BorderCollapse
	hs := 0.0
	if !collapse {
		hs = st.BorderSpacing[0]
	}
	cols := make([]column, g.ncols)
	for i := range cols {
		cols[i].fixed = -1
	}
	d.measureCells(g.cells)
	// Non-spanning cells first.
	for _, gc := range g.cells {
		if gc.cs != 1 {
			continue
		}
		e := cellEdges(gc.box, collapse, cbW)
		mn, mx := d.intrinsic(gc.box) // includes cell bp (full borders)
		if collapse {
			// intrinsic used full borders; adjust to half
			full := resolveEdges(gc.box.Style, cbW)
			adj := (full.border[css.Left] + full.border[css.Right]) / 2
			mn -= adj
			mx -= adj
		}
		_ = e
		c := &cols[gc.col]
		c.min = maxf(c.min, mn)
		c.max = maxf(c.max, mx)
		cs := gc.box.Style
		switch cs.Width.K {
		case css.Percent:
			c.pct = maxf(c.pct, cs.Width.V)
		case css.Length:
			w := cs.Width.V
			if cs.BoxSizing != css.BorderBox {
				w += e.bpHorizontal()
			}
			if w > c.fixed {
				c.fixed = w
			}
			c.min = maxf(c.min, w)
			c.max = maxf(c.max, w)
		case css.FitContent, css.MaxContent:
			// Treated as auto: the reference still shares extra space with them.
		}
	}
	// Spanning cells distribute their excess.
	for _, gc := range g.cells {
		if gc.cs == 1 {
			continue
		}
		mn, mx := d.intrinsic(gc.box)
		spanMin, spanMax := 0.0, 0.0
		for i := gc.col; i < gc.col+gc.cs && i < len(cols); i++ {
			spanMin += cols[i].min
			spanMax += cols[i].max
		}
		spacing := hs * float64(gc.cs-1)
		if extra := mn - spacing - spanMin; extra > 0 {
			per := extra / float64(gc.cs)
			for i := gc.col; i < gc.col+gc.cs && i < len(cols); i++ {
				cols[i].min += per
			}
		}
		if extra := mx - spacing - spanMax; extra > 0 {
			per := extra / float64(gc.cs)
			for i := gc.col; i < gc.col+gc.cs && i < len(cols); i++ {
				cols[i].max += per
			}
		}
	}
	for i := range cols {
		if cols[i].max < cols[i].min {
			cols[i].max = cols[i].min
		}
	}
	spacingTotal := hs * float64(g.ncols+1)
	sumMin, sumMax := spacingTotal, spacingTotal
	for _, c := range cols {
		sumMin += c.min
		sumMax += c.max
	}
	sumMax = percentMax(cols, sumMax, spacingTotal)
	// Table width.
	var W float64
	if haveWidth {
		W = maxf(tableContentW, sumMin)
	} else {
		W = maxf(sumMin, minf(sumMax, tableContentW))
	}
	avail := W - spacingTotal
	// Assign: fixed and percentage columns first.
	assigned := 0.0
	var auto []int
	autoMin, autoMax := 0.0, 0.0
	for i := range cols {
		c := &cols[i]
		switch {
		case c.pct > 0:
			c.width = maxf(c.min, avail*c.pct/100)
			assigned += c.width
		case c.fixed >= 0:
			c.width = maxf(c.min, c.fixed)
			assigned += c.width
		case c.fit && haveWidth:
			c.width = c.max
			assigned += c.width
		default:
			auto = append(auto, i)
			autoMin += c.min
			autoMax += c.max
		}
	}
	remaining := avail - assigned
	if len(auto) > 0 {
		switch {
		case remaining >= autoMax:
			// Distribute extra proportionally to max widths (or equally).
			extra := remaining - autoMax
			for _, i := range auto {
				c := &cols[i]
				share := 0.0
				if autoMax > 0 {
					share = extra * c.max / autoMax
				} else {
					share = extra / float64(len(auto))
				}
				c.width = c.max + share
			}
		case remaining >= autoMin:
			// The reference shares the width in proportion to max-content (not by
			// interpolating between min and max as browsers do); columns
			// that would drop below their minimum are pinned there and the
			// rest is reshared among the others.
			pinned := make([]bool, len(cols))
			for {
				avail, sumMax, n := remaining, 0.0, 0
				for _, i := range auto {
					if pinned[i] {
						avail -= cols[i].min
						continue
					}
					sumMax += cols[i].max
					n++
				}
				changed := false
				for _, i := range auto {
					if pinned[i] {
						continue
					}
					w := avail / float64(n)
					if sumMax > 0 {
						w = avail * cols[i].max / sumMax
					}
					if w < cols[i].min-1e-6 {
						pinned[i] = true
						changed = true
						continue
					}
					cols[i].width = w
				}
				if !changed {
					break
				}
			}
			for _, i := range auto {
				if pinned[i] {
					cols[i].width = cols[i].min
				}
			}
		default:
			for _, i := range auto {
				cols[i].width = cols[i].min
			}
		}
	} else if remaining > 0.01 {
		// Only fixed/percent columns: percent columns absorb, else spread.
		var pcts []int
		for i := range cols {
			if cols[i].pct > 0 {
				pcts = append(pcts, i)
			}
		}
		if len(pcts) > 0 && !haveWidth {
			// shrink table instead
			W -= remaining
		} else {
			per := remaining / float64(len(cols))
			for i := range cols {
				cols[i].width += per
			}
		}
	} else if remaining < -0.01 {
		// Over-constrained: scale fixed/pct columns down to their minimums proportionally.
		over := -remaining
		var slack float64
		for i := range cols {
			slack += cols[i].width - cols[i].min
		}
		for i := range cols {
			if slack > 0 {
				cols[i].width -= over * (cols[i].width - cols[i].min) / slack
			}
		}
		total := spacingTotal
		for _, c := range cols {
			total += c.width
		}
		W = maxf(W, total)
	}
	total := spacingTotal
	for _, c := range cols {
		total += c.width
	}
	if !haveWidth {
		W = total
	}
	return cols, W
}

// percentMax widens a table's max-content width so that every column
// with a percentage width gets its content at that share, and the other
// columns share the rest (CSS Tables 3 §4.2 and what browsers do). It is
// why the `width: 1%` trick on the last column of an auto-width table
// stretches the table to its container while keeping that column tight.
// The max-content only grows this way when the table is laid out against
// its containing block; a shrink-to-fit container (inline-block, float)
// sizes the table on its plain content widths, as the reference does.
func percentMax(cols []column, sumMax, spacing float64) float64 {
	totalPct, nonPct := 0.0, 0.0
	for _, c := range cols {
		if c.pct > 0 {
			totalPct += c.pct
		} else {
			nonPct += c.max
		}
	}
	if totalPct <= 0 {
		return sumMax
	}
	w := sumMax
	if totalPct < 100 {
		w = maxf(w, spacing+nonPct*100/(100-totalPct))
	}
	for _, c := range cols {
		if c.pct > 0 {
			w = maxf(w, spacing+c.max*100/minf(c.pct, 100))
		}
	}
	return w
}

// layoutTable lays out a table box.
func (d *Doc) layoutTable(t *Box, x, y, cbW, cbH float64, cbHKnown bool, _ *floatCtx, pg *pager, P *margins, o layoutOpts) *Fragment {
	st := t.Style
	e := resolveEdges(st, cbW)
	collapse := st.BorderCollapse
	if collapse {
		// Collapsed borders: the table has no padding (CSS 2.1 §17.6.2)
		// and shares half of its border with the outer cells.
		for i := range e.border {
			e.border[i] /= 2
			e.padding[i] = 0
		}
	}
	for _, i := range []int{css.Left, css.Right} {
		if e.marginAuto[i] {
			e.margin[i] = 0
		}
	}
	g := buildGrid(t)
	// Width.
	haveWidth := false
	tableContentW := cbW - e.horizontal()
	if o.forceW >= 0 {
		tableContentW = o.forceW
		haveWidth = true
	} else if w := contentWidth(st, &e, cbW); w >= 0 {
		tableContentW = w
		haveWidth = true
	} else if o.shrink {
		tableContentW = o.avail - e.horizontal()
	}
	tableContentW = clampWidth(st, &e, tableContentW, cbW)
	cols, W := d.columnWidths(t, g, cbW, tableContentW, haveWidth)
	autoMargins(&e, cbW-W-e.bpHorizontal()-e.margin[css.Left]-e.margin[css.Right], st.Direction == css.RTL)
	bx := x + e.margin[css.Left]
	if !o.noTopMargin {
		P.add(e.margin[css.Top])
	}
	by := y + P.value()
	P.reset()
	contentX := bx + e.border[css.Left] + e.padding[css.Left]
	contentY := by + e.border[css.Top] + e.padding[css.Top]
	hs, vs := 0.0, 0.0
	if !collapse {
		hs, vs = st.BorderSpacing[0], st.BorderSpacing[1]
	}
	rtl := st.Direction == css.RTL
	colX := columnXs(cols, contentX, hs, W, rtl)

	frag := &Fragment{Box: t, X: bx, Y: by, W: W + e.bpHorizontal()}
	groupFrags := map[*Box]*Fragment{}
	var groupOrder []*Fragment
	// Streaming: the table is an open frame; its rows attach to row
	// group fragments that join the table at its end.
	fr := d.pushFrame(t, true)
	defer d.popFrame(fr)
	if fr != nil {
		fr.frag = frag
		fr.groups = func() []*Fragment { return groupOrder }
	}
	groupFrag := func(grp *Box) *Fragment {
		if f, ok := groupFrags[grp]; ok {
			return f
		}
		f := &Fragment{Box: grp, X: contentX, W: W}
		groupFrags[grp] = f
		groupOrder = append(groupOrder, f)
		return f
	}

	var lineBorder []float64
	if collapse {
		lineBorder = collapsedLines(g, &e, cbW)
	}
	// Lay out rows. Each row: cells at column widths, height = max.
	type rowResult struct {
		frag   *Fragment
		height float64
	}
	// paged, while a row taller than the rest of its page is laid out
	// again, lets its cells break their lines at the page breaks.
	var paged *pager
	cellLayout := func(gc *gridCell, rowY float64) (*Fragment, float64) {
		cb := gc.box
		ce := cellEdges(cb, collapse, cbW)
		width := 0.0
		for i := gc.col; i < gc.col+gc.cs && i < g.ncols; i++ {
			width += cols[i].width
		}
		width += hs * float64(gc.cs-1)
		contentW := maxf(width-ce.bpHorizontal(), 0)
		cellX := colX[gc.col]
		if rtl && gc.cs > 1 {
			last := gc.col + gc.cs - 1
			if last >= g.ncols {
				last = g.ncols - 1
			}
			cellX = colX[last]
		}
		P := &margins{}
		cf := d.layoutBlockContainer(cb, cellX, rowY, width, 0, false, nil, paged, P, layoutOpts{forceW: contentW, forceH: -1})
		// Cell edges with halved borders: recompute the fragment box.
		cf.X = cellX
		cf.W = width
		inner := cf.H
		if collapse {
			// The cell was laid out with its own borders; move its content
			// to a full grid-line border below the line and count that
			// border alone in the row (the next line carries the bottom).
			be := resolveEdges(cb.Style, cbW)
			if dy := lineBorder[gc.row] - be.border[css.Top]; dy != 0 {
				for _, c := range cf.Children {
					shiftFragment(c, 0, dy)
				}
			}
			inner = cf.H - be.border[css.Top] - be.border[css.Bottom] + lineBorder[gc.row]
			cf.H = inner
		}
		return cf, inner
	}
	// Cells by starting row, so laying out a row does not scan them all
	// (a 10,000-row table was quadratic here).
	rowCells := make([][]*gridCell, len(g.rows))
	for _, gc := range g.cells {
		rowCells[gc.row] = append(rowCells[gc.row], gc)
	}
	pf := d.prefetchCells(rowCells)
	defer pf.stop()
	// measuring lays out rows out of order, ahead of the prefetcher.
	measuring := false
	layoutRow := func(ri int, rowY float64) rowResult {
		d.checkCtx()
		if !measuring {
			pf.ahead(ri)
		}
		r := g.rows[ri]
		rf := &Fragment{Box: r, X: contentX, Y: rowY, W: W}
		rowH := 0.0
		if r.Style.Height.K == css.Length {
			rowH = r.Style.Height.V
		}
		type placed struct {
			gc *gridCell
			f  *Fragment
		}
		var cellsHere []placed
		for _, gc := range rowCells[ri] {
			cf, h := cellLayout(gc, rowY)
			cellsHere = append(cellsHere, placed{gc, cf})
			if gc.rs == 1 {
				rowH = maxf(rowH, h)
			} else {
				// Row-spanning cells: give the first row at least a share.
				rowH = maxf(rowH, h/float64(gc.rs))
			}
		}
		for _, p := range cellsHere {
			cf := p.f
			cellH := rowH
			if p.gc.rs > 1 {
				cellH = rowH // extended later when spanned rows are known
			}
			d.alignCell(cf, cellH)
			rf.Children = append(rf.Children, cf)
		}
		rf.H = rowH
		return rowResult{rf, rowH}
	}

	curY := contentY + vs
	// Header rows repeat on the pages the table goes on to only when
	// they take at most a quarter of the page (or column) the table
	// starts in, so a tall header does not crowd out the rows (as
	// browsers do).
	fragH := pg.capacity(curY)
	var headerRows []rowResult
	headerH := func() float64 {
		h := 0.0
		for _, rr := range headerRows {
			h += rr.height + vs
		}
		return h
	}
	// repeatRows lays out a copy of rows [from, to) at atY, in row group
	// fragments of their own, and returns their height.
	repeatRows := func(from, to int, atY float64) float64 {
		h := 0.0
		copies := map[*Box]*Fragment{}
		for ri := from; ri < to; ri++ {
			rr := layoutRow(ri, atY+h)
			grp := g.groups[ri]
			gf := copies[grp]
			if gf == nil {
				gf = &Fragment{Box: grp, X: contentX, W: W}
				copies[grp] = gf
				groupOrder = append(groupOrder, gf)
			}
			gf.Children = append(gf.Children, rr.frag)
			h += rr.height + vs
		}
		return h
	}
	repeatHeader := func(atY float64) float64 { return repeatRows(0, g.header, atY) }
	// Footer rows repeat at the foot of every page (or column) the table
	// breaks out of, under the same rule as the header; the body rows
	// keep their height free.
	footStart := len(g.rows) - g.footer
	footRes := 0.0
	if g.footer > 0 && pg.active() {
		measuring = true
		h := 0.0
		for ri := footStart; ri < len(g.rows); ri++ {
			h += layoutRow(ri, curY).height + vs
		}
		measuring = false
		if r := repeats(h, fragH); r > 0 {
			// With the spacing between the last row and the footer.
			footRes = r + vs
		}
	}
	repeatFooter := func(atY float64) {
		if footRes > 0 {
			repeatRows(footStart, len(g.rows), atY)
		}
	}
	for ri := 0; ri < len(g.rows); ri++ {
		body := ri >= g.header && ri < footStart
		if body && footRes > 0 {
			pg.reserve += footRes
			pg.hardReserve += footRes
		}
		rr := layoutRow(ri, curY)
		if pg != nil {
			brk := spacingAtBreak(pg, vs)
			// A row must fit with the border or the border spacing below
			// it (measured: the reference breaks before a row whose bottom
			// border or spacing would not fit), although the next row is
			// placed from the shared line.
			fitH := rr.height + brk
			if collapse {
				fitH += lineBorder[ri+1]
			}
			ny := pg.fit(curY, fitH)
			if ny != curY {
				// Move to the next page, closing this one with the footer
				// rows and repeating the header rows first.
				if body && ri > g.header {
					repeatFooter(curY)
				}
				// The table goes on below its border spacing (measured).
				curY = ny + brk
				if ri >= g.header && repeats(headerH(), fragH) > 0 {
					curY += repeatHeader(curY)
				}
				rr = layoutRow(ri, curY)
			}
			if pg.active() && pg.pageOf(curY) != pg.pageOf(curY+rr.height-0.01) && ri >= g.header {
				// Taller than what is left of the page: its cells break
				// their lines at the page breaks, below the header rows
				// repeated at the top of every page it reaches.
				// The header rows sit below the border spacing.
				rh := repeats(headerH(), fragH)
				band := rh
				if rh > 0 {
					band += brk
				}
				pg.repeat += band
				paged = pg
				rr = layoutRow(ri, curY)
				paged = nil
				pg.eachBreak(curY, curY+rr.height-0.01, func(next float64) {
					if body {
						repeatFooter(pg.limit(next - 0.01))
					}
					if rh > 0 {
						repeatHeader(pg.pageStart(next) - rh)
					}
				})
				pg.repeat -= band
			}
		}
		if body && footRes > 0 {
			pg.reserve -= footRes
			pg.hardReserve -= footRes
		}
		gf := groupFrag(g.groups[ri])
		gf.Children = append(gf.Children, rr.frag)
		if ri < g.header {
			headerRows = append(headerRows, rr)
		}
		curY += rr.height + vs
		if fr != nil {
			d.safePoint(pg, curY)
		}
	}
	_ = headerRows
	frag.Children = append(frag.Children, groupExtents(groupOrder)...)
	h := curY - contentY
	if len(g.rows) == 0 {
		h = 0
	} else if collapse {
		h += lineBorder[len(g.rows)]
	}
	if fh := contentHeight(st, &e, cbH, cbHKnown); fh > h {
		h = pg.spanHeight(st, contentY, fh, true)
	}
	frag.H = h + e.bpVertical()
	P.reset()
	P.add(e.margin[css.Bottom])
	return frag
}

// collapsedLines is the border on each horizontal grid line of a table
// with collapsed borders (measured against the reference): the widest
// of the borders meeting there. A row is that border plus its content,
// the content sitting a full border below the line; the last line
// closes the table.
func collapsedLines(g *tableGrid, e *edges, cbW float64) []float64 {
	lineBorder := make([]float64, len(g.rows)+1)
	for _, gc := range g.cells {
		be := resolveEdges(gc.box.Style, cbW)
		lineBorder[gc.row] = maxf(lineBorder[gc.row], be.border[css.Top])
		if end := gc.row + gc.rs; end < len(lineBorder) {
			lineBorder[end] = maxf(lineBorder[end], be.border[css.Bottom])
		}
	}
	// Rows and the table collapse their borders into the lines too.
	for i, r := range g.rows {
		re := resolveEdges(r.Style, cbW)
		lineBorder[i] = maxf(lineBorder[i], re.border[css.Top])
		lineBorder[i+1] = maxf(lineBorder[i+1], re.border[css.Bottom])
	}
	if n := len(g.rows); n > 0 {
		lineBorder[0] = maxf(lineBorder[0], e.border[css.Top])
		lineBorder[n] = maxf(lineBorder[n], e.border[css.Bottom])
	}
	return lineBorder
}

// groupExtents sizes the row group fragments to the rows they hold and
// returns those holding any.
func groupExtents(groups []*Fragment) []*Fragment {
	var out []*Fragment
	for _, gf := range groups {
		if len(gf.Children) == 0 {
			continue
		}
		top, bottom := math.Inf(1), math.Inf(-1)
		for _, rf := range gf.Children {
			top = minf(top, rf.Y)
			bottom = maxf(bottom, rf.Y+rf.H)
		}
		gf.Y, gf.H = top, bottom-top
		out = append(out, gf)
	}
	return out
}

// autoMargins centres or pushes a table with auto margins over the free
// width; without them an over-constrained right-to-left table gives the
// free width to its left margin.
func autoMargins(e *edges, free float64, rtl bool) {
	if free <= 0 {
		return
	}
	switch {
	case e.marginAuto[css.Left] && e.marginAuto[css.Right]:
		e.margin[css.Left], e.margin[css.Right] = free/2, free/2
	case e.marginAuto[css.Left]:
		e.margin[css.Left] = free
	case e.marginAuto[css.Right]:
		e.margin[css.Right] = free
	case rtl:
		e.margin[css.Left] += free
	}
}

// columnXs is the left edge of each column of a table and, last, the
// right edge of the last one (columns run right to left in an RTL
// table).
func columnXs(cols []column, contentX, hs, W float64, rtl bool) []float64 {
	n := len(cols)
	colX := make([]float64, n+1)
	cx := contentX + hs
	for i := 0; i < n; i++ {
		colX[i] = cx
		cx += cols[i].width + hs
	}
	colX[n] = cx
	if rtl {
		right := contentX + W
		for i := 0; i < n; i++ {
			colX[i] = right - (colX[i] - contentX) - cols[i].width
		}
	}
	return colX
}

// alignCell applies vertical-align within a cell of the given height.
func (d *Doc) alignCell(cf *Fragment, cellH float64) {
	inner := cf.H
	cf.H = cellH
	extra := cellH - inner
	if extra <= 0 {
		return
	}
	var dy float64
	switch cf.Box.Style.VerticalAlign {
	case css.VAlignMiddle:
		dy = extra / 2
	case css.VAlignBottom:
		dy = extra
	default:
		dy = 0
	}
	if dy != 0 {
		for _, c := range cf.Children {
			shiftFragment(c, 0, dy)
		}
	}
}

// tableIntrinsic measures a table's min/max content widths.
func (d *Doc) tableIntrinsic(t *Box) (float64, float64) {
	st := t.Style
	g := buildGrid(t)
	collapse := st.BorderCollapse
	hs := 0.0
	if !collapse {
		hs = st.BorderSpacing[0]
	}
	mins := make([]float64, g.ncols)
	maxs := make([]float64, g.ncols)
	for _, gc := range g.cells {
		mn, mx := d.intrinsic(gc.box)
		if gc.cs == 1 {
			mins[gc.col] = maxf(mins[gc.col], mn)
			maxs[gc.col] = maxf(maxs[gc.col], mx)
			continue
		}
		per := mn / float64(gc.cs)
		perMax := mx / float64(gc.cs)
		for i := gc.col; i < gc.col+gc.cs && i < g.ncols; i++ {
			mins[i] = maxf(mins[i], per)
			maxs[i] = maxf(maxs[i], perMax)
		}
	}
	spacing := hs * float64(g.ncols+1)
	smin, smax := spacing, spacing
	for i := range mins {
		smin += mins[i]
		smax += maxf(maxs[i], mins[i])
	}
	if st.Width.K == css.Length {
		return maxf(smin, st.Width.V), maxf(smin, st.Width.V)
	}
	return smin, smax
}

// spacingAtBreak is the vertical border spacing a table keeps at a break:
// on pages it stays with the rows on both sides (measured); in columns it
// is truncated there, as browsers do.
func spacingAtBreak(pg *pager, vs float64) float64 {
	if pg.cols != nil {
		return 0
	}
	return vs
}

// repeats is the height of header rows h that repeat on the pages a
// table goes on to: all of it when it takes at most a quarter of the
// page or column the table starts in (capacity), else none.
func repeats(h, capacity float64) float64 {
	if h > capacity/4 {
		return 0
	}
	return h
}
