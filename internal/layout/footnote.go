package layout

import "github.com/invopop/merino/internal/css"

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
	if pg.cols != nil {
		// A column footnote sits at the bottom of the call's column.
		cs := pg.cols
		fnX = cs.colX(cs.colOf(lineY)) + e.margin[css.Left]
		fnW = maxf(cs.colW-e.margin[css.Left]-e.margin[css.Right], 1)
	}
	var frags []*Fragment
	total := 0.0
	for _, fn := range fns {
		if holder, marker := footnoteMarker(fn); marker != nil && !fn.Style.FootnoteInside {
			holder.Hang = d.markerWidth(marker)
		}
		f := d.layoutBlockBox(fn, fnX, 0, fnW, 0, false, &floatCtx{}, nil, &margins{}, layoutOpts{forceW: -1, forceH: -1})
		fe := resolveEdges(fn.Style, d.cw)
		frags = append(frags, f)
		total += f.H + fe.margin[css.Top] + fe.margin[css.Bottom]
	}
	areaH := func(p int) float64 {
		if len(d.fnPage[p]) > 0 {
			return 0
		}
		return e.margin[css.Top] + e.border[css.Top] + e.padding[css.Top]
	}
	need := total + areaH(page)
	if lineY+lineH > pg.limit(lineY)-need+0.01 {
		// Move the line, and the footnotes with it.
		lineY = pg.nextTop(lineY)
		if pg.cols != nil {
			page = outer.pageOf(toPage(lineY))
		} else {
			page = pg.pageOf(lineY)
		}
		need = total + areaH(page)
	}
	pageY := toPage(lineY)
	base := outer.limit(pageY)
	for _, f := range d.fnPage[page] {
		shiftFragment(f, 0, -need)
	}
	y := base - need
	if areaH(page) > 0 {
		area := &Fragment{Box: &Box{Kind: BlockBox, Style: d.page.MarginBoxes["footnotes"]}, X: fnX, Y: y + e.margin[css.Top], W: fnW,
			H: e.border[css.Top] + e.padding[css.Top], Pinned: true, Page: page}
		d.fnPage[page] = append(d.fnPage[page], area)
		d.pinned = append(d.pinned, area)
		y += e.margin[css.Top] + e.border[css.Top] + e.padding[css.Top]
	}
	for i, f := range frags {
		fe := resolveEdges(fns[i].Style, d.cw)
		shiftFragment(f, 0, y+fe.margin[css.Top]-f.Y)
		f.Pinned, f.Page = true, page
		d.fnPage[page] = append(d.fnPage[page], f)
		d.pinned = append(d.pinned, f)
		y += f.H + fe.margin[css.Top] + fe.margin[css.Bottom]
	}
	outer.reserveBottom(page, need)
	if pg.cols != nil {
		// The current column ends above the area from now on.
		cs := pg.cols
		i := cs.colOf(lineY)
		cs.reserve(i, need)
	}
	return lineY
}

// footnoteMarker finds a footnote body's marker box and the block whose
// first line holds it (the body, or an anonymous block wrapping its
// leading inline content).
func footnoteMarker(fn *Box) (holder, marker *Box) {
	holder = fn
	for len(holder.Children) > 0 {
		c := holder.Children[0]
		if c.Pseudo == "footnote-marker" {
			return holder, c
		}
		if c.Kind != BlockBox || !c.Anonymous {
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
	p := d.flatten(marker, 0)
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
