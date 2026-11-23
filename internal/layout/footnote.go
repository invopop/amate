package layout

import "github.com/invopop/amate/internal/css"

// lineFootnotes lists the footnotes whose calls sit on a line.
func lineFootnotes(ln *line) []*Box {
	var out []*Box
	for _, pc := range ln.pieces {
		if pc.it.kind == itemOpen && pc.it.box != nil && pc.it.box.Footnote != nil {
			out = append(out, pc.it.box.Footnote)
		}
	}
	return out
}

// placeFootnotes puts the bodies of the footnotes called from a line into
// the footnote area at the bottom of the page the line lands on, in
// document order, and keeps that space free of flow. A line that no
// longer fits above the area moves to the next page with its footnotes.
// It returns the line's position.
func (d *Doc) placeFootnotes(pg *pager, lineY, lineH float64, fns []*Box) float64 {
	page := pg.pageOf(lineY)
	// Inside columns, positions are column-strip positions; the footnote
	// area belongs to the page the column is on.
	outer := pg
	toPage := func(y float64) float64 { return y }
	if pg.cols != nil {
		cs := pg.cols
		outer = cs.outer
		toPage = func(y float64) float64 {
			i := cs.colOf(y)
			return cs.pageTop(i/cs.n) + y - cs.tops[i]
		}
		if outer == nil || !outer.active() {
			return lineY
		}
		page = outer.pageOf(toPage(lineY))
	} else if pg.seq == nil {
		return lineY
	}
	e := edges{}
	if area := d.page.MarginBoxes["footnotes"]; area != nil {
		e = resolveEdges(sideStyle(area, page%2 == 1), d.cw)
	}
	fnX := e.margin[css.Left]
	fnW := maxf(d.cw-e.margin[css.Left]-e.margin[css.Right], 1)
	columnNote := pg.cols != nil && len(fns) > 0 && fns[0].Style.ColumnFloat
	if columnNote {
		// A column footnote sits at the bottom of the call's column.
		cs := pg.cols
		fnX = cs.colX(cs.colOf(lineY)) + e.margin[css.Left]
		fnW = maxf(cs.colW-e.margin[css.Left]-e.margin[css.Right], 1)
	}
	var frags []*Fragment
	total := 0.0
	for _, fn := range fns {
		if holder, marker := leadingMarker(fn, "footnote-marker"); marker != nil && !fn.Style.FootnoteInside {
			holder.Hang = d.markerWidth(marker)
		}
		f := d.layoutBlockBox(fn, fnX, 0, fnW, 0, false, &floatCtx{}, nil, &margins{}, layoutOpts{forceW: -1, forceH: -1})
		fe := resolveEdges(fn.Style, d.cw)
		frags = append(frags, f)
		total += f.H + fe.margin[css.Top] + fe.margin[css.Bottom]
	}
	// The area's own edges: paid once per page, when it opens.
	head := e.margin[css.Top] + e.border[css.Top] + e.padding[css.Top]
	foot := e.margin[css.Bottom] + e.border[css.Bottom] + e.padding[css.Bottom]
	extra := func(p int) float64 {
		if len(d.fnPage[p]) > 0 {
			return 0
		}
		return head + foot
	}
	need := total + extra(page)
	if lineY+lineH > pg.limit(lineY)-need+0.01 {
		// Move the line, and the footnotes with it.
		lineY = pg.nextTop(lineY)
		if pg.cols != nil {
			page = outer.pageOf(toPage(lineY))
		} else {
			page = pg.pageOf(lineY)
		}
		need = total + extra(page)
	}
	pageY := toPage(lineY)
	base := outer.limit(pageY)
	var area *Fragment
	for _, f := range d.fnPage[page] {
		if f.Box != nil && f.Box.Pseudo == "footnotes" {
			area = f
			break
		}
	}
	opened := len(d.fnPage[page]) == 0
	for _, f := range d.fnPage[page] {
		shiftFragment(f, 0, -need)
	}
	switch {
	case area != nil:
		// The area grows upwards; its bottom stays at the page's.
		area.H += need
	case opened && d.page.MarginBoxes["footnotes"] != nil:
		// The @footnotes box paints the area's background and edges.
		area = &Fragment{Box: &Box{Kind: BlockBox, Style: d.page.MarginBoxes["footnotes"], Pseudo: "footnotes"}, X: fnX, Y: base - need + e.margin[css.Top], W: fnW,
			H: need - e.margin[css.Top] - e.margin[css.Bottom], Pinned: true, Page: page}
		d.fnPage[page] = append(d.fnPage[page], area)
		d.pinned = append(d.pinned, area)
	}
	// New bodies end just above the area's bottom edges; earlier ones
	// moved up to make room.
	y := base - foot - total
	for i, f := range frags {
		fe := resolveEdges(fns[i].Style, d.cw)
		shiftFragment(f, 0, y+fe.margin[css.Top]-f.Y)
		f.Pinned, f.Page = true, page
		d.fnPage[page] = append(d.fnPage[page], f)
		d.pinned = append(d.pinned, f)
		y += f.H + fe.margin[css.Top] + fe.margin[css.Bottom]
	}
	if pg.cols != nil {
		// Inside columns only the call's column ends above the area from
		// now on, whether the note is a column footnote or spans the page
		// (measured: the reference lets the next column run its full
		// height past a page footnote's area).
		cs := pg.cols
		cs.reserve(cs.colOf(lineY), need)
	} else {
		outer.reserveBottom(page, need)
	}
	return lineY
}

// leadingMarker finds the marker box with the given pseudo name that
// starts b's content, and the block whose first line holds it (b, or the
// first block, anonymous or not, that b's content starts with).
func leadingMarker(b *Box, pseudo string) (holder, marker *Box) {
	holder = b
	for len(holder.Children) > 0 {
		c := holder.Children[0]
		if c.Pseudo == pseudo {
			return holder, c
		}
		if c.Kind != BlockBox {
			break
		}
		holder = c
	}
	return nil, nil
}

// markerWidth measures a marker's inline content, trailing spaces and the
// marker's own edges included: an outside marker's right edge meets the
// line's left edge, so its last space is the gap before the text.
func (d *Doc) markerWidth(marker *Box) float64 {
	p := d.flatten(marker, 0, 0, false)
	w := 0.0
	for _, it := range p.items {
		switch it.kind {
		case itemOpen, itemClose:
			w += it.edge
		case itemAtomic:
			w += it.w
		case itemText:
			w += it.width(0, len(it.runes))
		}
	}
	e := resolveEdges(marker.Style, 0)
	for _, side := range []int{css.Left, css.Right} {
		w += e.margin[side] + e.border[side] + e.padding[side]
	}
	return w
}
