package layout

import (
	"math"
	"sort"

	"github.com/invopop/amate/internal/css"
)

type flexItem struct {
	box        *Box
	e          edges
	base       float64 // flex base size (content main size)
	hypo       float64 // hypothetical main size (clamped)
	min, max   float64 // main size constraints (content)
	main       float64 // final main size
	hypoCross  float64
	frozen     bool
	violation  float64
	line       int
	frag       *Fragment
	mainMargin float64 // sum of main-axis margins + border + padding
	crossBP    float64
	crossM     float64
}

// flexContainer is what the phases of the flex algorithm share: the
// container's resolved geometry, its axes and gaps.
type flexContainer struct {
	d                  *Doc
	st                 *css.Style
	e                  edges
	cw, fh             float64 // content width; content height or -1
	row, reverse       bool
	contentX, contentY float64
	mainSize           float64
	mainKnown          bool
	crossSize          float64
	crossKnown         bool
	mainGap, crossGap  float64
	pg                 *pager
}

// layoutFlex implements the flex layout algorithm for the subset of
// properties the templates use (CSS Flexbox §9), in its phases: collect
// the items, find their flex base sizes, break them into lines, resolve
// the flexible lengths, find the cross sizes, place everything.
func (d *Doc) layoutFlex(b *Box, x, y, cbW, cbH float64, cbHKnown bool, _ *floatCtx, pg *pager, P *margins, o layoutOpts) *Fragment {
	st := b.Style
	e := resolveEdges(st, cbW)
	cw := d.usedWidth(b, &e, cbW, o)
	bx := x + e.margin[css.Left]
	if !o.noTopMargin {
		P.add(e.margin[css.Top])
	}
	by := y + P.value()
	P.reset()
	fh := o.forceH
	if fh < 0 {
		fh = contentHeight(st, &e, cbH, cbHKnown)
	}
	fc := newFlexContainer(d, st, e, cw, fh, bx, by, pg)
	items := fc.collectItems(b)
	for _, it := range items {
		fc.baseSize(it)
	}
	lines := fc.breakLines(items)
	for li, ln := range lines {
		for _, it := range ln {
			it.line = li
		}
		fc.resolveLengths(ln)
	}
	lineCross := fc.crossSizes(lines)
	children, usedCross := fc.place(lines, lineCross)

	// Container height.
	var h float64
	if fc.row {
		h = usedCross
		if fh >= 0 {
			h = fh
		}
	} else {
		// column: main axis is vertical
		if fh >= 0 {
			h = fh
		} else {
			h = 0
			for _, it := range items {
				if it.frag != nil {
					h = maxf(h, it.frag.Y+it.frag.H+it.e.margin[css.Bottom]-fc.contentY)
				}
			}
			for _, c := range children {
				h = maxf(h, c.Y+c.H-fc.contentY)
			}
		}
	}
	if st.Contain&css.ContainSize != 0 && fh < 0 {
		h = 0
	}
	auto := h
	h = clampHeight(st, &e, h, cbH, cbHKnown)
	h = pg.spanHeight(st, fc.contentY, h, fh >= 0 || h != auto)
	frag := &Fragment{Box: b, X: bx, Y: by, W: cw + e.bpHorizontal(), H: h + e.bpVertical(), Children: children}
	// Same rule as block containers: if every item's content starts on a
	// later page than the container's top edge, start the container there.
	if pg != nil && !o.noTopMargin && (e.border[css.Top] > 0 || e.padding[css.Top] > 0) && len(children) > 0 {
		if first := firstContentY(frag); first >= 0 && pg.pageOf(first) > pg.pageOf(by) && first-by < pg.heightAt(by) {
			if ny := pg.nextTop(by); ny > by {
				P.reset()
				return d.layoutFlex(b, x, ny, cbW, cbH, cbHKnown, nil, pg, P, layoutOpts{forceW: o.forceW, forceH: o.forceH, shrink: o.shrink, avail: o.avail, noTopMargin: true})
			}
		}
	}
	P.reset()
	P.add(e.margin[css.Bottom])
	return frag
}

func newFlexContainer(d *Doc, st *css.Style, e edges, cw, fh, bx, by float64, pg *pager) *flexContainer {
	fc := &flexContainer{d: d, st: st, e: e, cw: cw, fh: fh, pg: pg}
	fc.row = st.FlexDirection.IsRow()
	fc.reverse = st.FlexDirection == css.FlexRowReverse || st.FlexDirection == css.FlexColumnReverse
	if fc.row && st.Direction == css.RTL {
		// In a right-to-left container the main axis of a row runs
		// right to left.
		fc.reverse = !fc.reverse
	}
	fc.contentX = bx + e.border[css.Left] + e.padding[css.Left]
	fc.contentY = by + e.border[css.Top] + e.padding[css.Top]

	// Main/cross sizes of the container.
	fc.mainSize, fc.mainKnown = cw, true
	fc.crossSize, fc.crossKnown = fh, fh >= 0
	if !fc.row {
		fc.mainSize, fc.mainKnown = fh, fh >= 0
		fc.crossSize, fc.crossKnown = cw, true
	}
	rowGap := st.RowGap.ResolveOr(fh, fh >= 0, 0)
	colGap := st.ColumnGap.Resolve(cw, 0)
	fc.mainGap, fc.crossGap = colGap, rowGap
	if !fc.row {
		fc.mainGap, fc.crossGap = rowGap, colGap
	}
	return fc
}

// mainSides are the margin sides along the main axis.
func (fc *flexContainer) mainSides() [2]int {
	if fc.row {
		return [2]int{css.Left, css.Right}
	}
	return [2]int{css.Top, css.Bottom}
}

// collectItems gathers the container's items in `order` order, with
// their edges resolved (auto margins count as zero until distribution).
func (fc *flexContainer) collectItems(b *Box) []*flexItem {
	var items []*flexItem
	for _, c := range b.Children {
		if c.Kind == TextBox || c.Kind == LineBreakBox {
			continue
		}
		it := &flexItem{box: c, e: resolveEdges(c.Style, fc.cw)}
		for _, i := range []int{css.Left, css.Right, css.Top, css.Bottom} {
			if it.e.marginAuto[i] {
				it.e.margin[i] = 0
			}
		}
		if fc.row {
			it.mainMargin = it.e.horizontal()
			it.crossBP = it.e.bpVertical()
			it.crossM = it.e.margin[css.Top] + it.e.margin[css.Bottom]
		} else {
			it.mainMargin = it.e.vertical()
			it.crossBP = it.e.bpHorizontal()
			it.crossM = it.e.margin[css.Left] + it.e.margin[css.Right]
		}
		items = append(items, it)
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].box.Style.Order < items[j].box.Style.Order })
	return items
}

// baseSize finds the item's flex base size, its main-size limits and
// its hypothetical main size.
func (fc *flexContainer) baseSize(it *flexItem) {
	d, row, cw, fh := fc.d, fc.row, fc.cw, fc.fh
	cs := it.box.Style
	bp := it.mainMargin - mainMarginsOnly(it, row)
	basis := cs.FlexBasis
	base := -1.0
	if basis.K == css.Length {
		base = basis.V
	} else if basis.IsPercent() && fc.mainKnown {
		base = basis.Resolve(fc.mainSize, 0)
	} else if basis.K == css.Auto {
		if row {
			if w := contentWidth(cs, &it.e, cw); w >= 0 {
				base = w
			}
		} else {
			if h := contentHeight(cs, &it.e, fh, fh >= 0); h >= 0 {
				base = h
			}
		}
	}
	if base >= 0 && cs.BoxSizing == css.BorderBox && (basis.K != css.Auto) {
		base -= bp
	}
	if base < 0 {
		// Content size.
		if row {
			_, mx := d.intrinsic(it.box)
			base = mx - bp
			if fc.mainKnown && base > fc.mainSize-it.mainMargin {
				// fit-content: shrink to the available space but not below min-content
				mn, _ := d.intrinsic(it.box)
				base = maxf(mn-bp, fc.mainSize-it.mainMargin)
				if base > mx-bp {
					base = mx - bp
				}
			}
		} else {
			f := d.layoutItem(it, fc.contentX, fc.contentY, cw, fc.crossSize, fc.crossKnown, -1, row, false)
			base = f.H - it.e.bpVertical()
		}
	}
	base = maxf(base, 0)
	it.base = base
	// min/max main size.
	it.min, it.max = 0, math.Inf(1)
	if row {
		if cs.MaxWidth.K == css.Length || cs.MaxWidth.IsPercent() {
			it.max = cs.MaxWidth.Resolve(cw, math.Inf(1))
			if cs.BoxSizing == css.BorderBox {
				it.max -= bp
			}
		}
		if cs.MinWidth.K == css.Length || cs.MinWidth.IsPercent() {
			it.min = cs.MinWidth.Resolve(cw, 0)
			if cs.BoxSizing == css.BorderBox {
				it.min -= bp
			}
		} else if cs.Overflow == css.OverflowVisible || cs.Overflow == css.OverflowClip {
			// min-width: auto → min-content size (word-based, as in
			// Measured: a long email widens its column rather than
			// breaking), capped by a definite width.
			mn, _ := d.intrinsic(it.box)
			it.min = mn - bp
			if w := contentWidth(cs, &it.e, cw); w >= 0 && w < it.min {
				it.min = w
			}
		}
	} else {
		if cs.MaxHeight.K == css.Length || (cs.MaxHeight.IsPercent() && fc.mainKnown) {
			it.max = cs.MaxHeight.Resolve(fc.mainSize, math.Inf(1))
			if cs.BoxSizing == css.BorderBox {
				it.max -= bp
			}
		}
		if cs.MinHeight.K == css.Length || (cs.MinHeight.IsPercent() && fc.mainKnown) {
			it.min = cs.MinHeight.Resolve(fc.mainSize, 0)
			if cs.BoxSizing == css.BorderBox {
				it.min -= bp
			}
		}
	}
	it.min = maxf(it.min, 0)
	it.hypo = minf(maxf(it.base, it.min), it.max)
}

// breakLines splits the items into flex lines.
func (fc *flexContainer) breakLines(items []*flexItem) [][]*flexItem {
	var lines [][]*flexItem
	if fc.st.FlexWrap == css.NoWrap || !fc.mainKnown {
		lines = append(lines, items)
	} else {
		var cur []*flexItem
		used := 0.0
		for _, it := range items {
			outer := it.hypo + it.mainMargin
			gap := 0.0
			if len(cur) > 0 {
				gap = fc.mainGap
			}
			if len(cur) > 0 && used+gap+outer > fc.mainSize+0.01 {
				lines = append(lines, cur)
				cur = nil
				used = 0
				gap = 0
			}
			cur = append(cur, it)
			used += gap + outer
		}
		if len(cur) > 0 {
			lines = append(lines, cur)
		}
	}
	if len(lines) == 0 {
		lines = [][]*flexItem{{}}
	}
	return lines
}

// resolveLengths finds the main size of each item of a line (Flexbox
// §9.7).
func (fc *flexContainer) resolveLengths(ln []*flexItem) {
	if !fc.mainKnown {
		for _, it := range ln {
			it.main = it.hypo
		}
		return
	}
	mainSize := fc.mainSize
	gaps := float64(maxInt(len(ln)-1, 0)) * fc.mainGap
	sumHypo := gaps
	for _, it := range ln {
		sumHypo += it.hypo + it.mainMargin
	}
	grow := sumHypo < mainSize
	for _, it := range ln {
		it.frozen = false
		it.main = it.base
		cs := it.box.Style
		if (grow && cs.FlexGrow == 0) || (!grow && cs.FlexShrink == 0) || (grow && it.base > it.hypo) || (!grow && it.base < it.hypo) {
			it.frozen = true
			it.main = it.hypo
		}
	}
	for iter := 0; iter < 20; iter++ {
		free := mainSize - gaps
		sumFactor := 0.0
		sumScaled := 0.0
		unfrozen := 0
		for _, it := range ln {
			if it.frozen {
				free -= it.main + it.mainMargin
			} else {
				free -= it.base + it.mainMargin
				unfrozen++
				if grow {
					sumFactor += it.box.Style.FlexGrow
				} else {
					sumFactor += it.box.Style.FlexShrink
					sumScaled += it.box.Style.FlexShrink * it.base
				}
			}
		}
		if unfrozen == 0 {
			break
		}
		if sumFactor < 1 && sumFactor > 0 {
			free *= sumFactor
		}
		for _, it := range ln {
			if it.frozen {
				continue
			}
			cs := it.box.Style
			if grow {
				if sumFactor > 0 {
					it.main = it.base + free*cs.FlexGrow/sumFactor
				} else {
					it.main = it.base
				}
			} else {
				if sumScaled > 0 {
					it.main = it.base + free*(cs.FlexShrink*it.base)/sumScaled
				} else {
					it.main = it.base
				}
			}
		}
		totalViolation := 0.0
		for _, it := range ln {
			if it.frozen {
				continue
			}
			clamped := minf(maxf(it.main, it.min), it.max)
			it.violation = clamped - it.main
			totalViolation += it.violation
			it.main = clamped
		}
		switch {
		case math.Abs(totalViolation) < 0.001:
			for _, it := range ln {
				it.frozen = true
			}
		case totalViolation > 0:
			for _, it := range ln {
				if it.violation > 0 {
					it.frozen = true
				}
			}
		default:
			for _, it := range ln {
				if it.violation < 0 {
					it.frozen = true
				}
			}
		}
	}
}

// crossSizes lays each item out at its main size and returns the cross
// size of each line.
func (fc *flexContainer) crossSizes(lines [][]*flexItem) []float64 {
	lineCross := make([]float64, len(lines))
	for li, ln := range lines {
		for _, it := range ln {
			f := fc.d.layoutItem(it, fc.contentX, fc.contentY, fc.cw, fc.crossSize, fc.crossKnown, it.main, fc.row, false)
			if fc.row {
				it.hypoCross = f.H - it.e.bpVertical()
			} else {
				it.hypoCross = f.W - it.e.bpHorizontal()
			}
			it.frag = f
			lineCross[li] = maxf(lineCross[li], it.hypoCross+it.crossBP+it.crossM)
		}
	}
	if len(lines) == 1 && fc.crossKnown {
		lineCross[0] = fc.crossSize
	}
	// Multi-line with a definite cross size: lines fill it (align-content stretch).
	if len(lines) > 1 && fc.crossKnown {
		total := float64(len(lines)-1) * fc.crossGap
		for _, lc := range lineCross {
			total += lc
		}
		if extra := fc.crossSize - total; extra > 0 && (fc.st.AlignContent == css.AlignStretch || fc.st.AlignContent == css.AlignAuto) {
			for i := range lineCross {
				lineCross[i] += extra / float64(len(lines))
			}
		}
	}
	return lineCross
}

// place positions the items of every line and returns their fragments
// and the cross size the lines took.
func (fc *flexContainer) place(lines [][]*flexItem, lineCross []float64) (children []*Fragment, usedCross float64) {
	crossPos := fc.contentY
	if !fc.row {
		crossPos = fc.contentX
	}
	for li, ln := range lines {
		lc := lineCross[li]
		if fc.row && fc.pg.active() {
			var prevLine []*flexItem
			if li > 0 {
				prevLine = lines[li-1]
			}
			ny := fc.rowBreak(ln, prevLine, crossPos, lc)
			usedCross += ny - crossPos
			crossPos = ny
		}
		lineBottom := crossPos + lc
		start, between := fc.distribute(ln)
		mainPos := start
		order := ln
		mirror := fc.reverse && fc.row && fc.mainKnown
		if fc.reverse && !mirror {
			order = make([]*flexItem, len(ln))
			for i := range ln {
				order[i] = ln[len(ln)-1-i]
			}
		}
		var prev *flexItem
		for i, it := range order {
			if i > 0 {
				mainPos += fc.mainGap + between
			}
			var f *Fragment
			if fc.row {
				var paged bool
				if f, paged = fc.placeRowItem(it, mainPos, crossPos, lc, mirror); paged {
					lineBottom = maxf(lineBottom, f.Y+f.H+it.e.margin[css.Bottom])
				}
			} else {
				f = fc.placeColumnItem(it, mainPos, crossPos, lc)
				if fc.pg.active() && !fc.reverse {
					var moved float64
					f, moved = fc.pageColumnItem(it, f, prev)
					mainPos += moved
				}
			}
			prev = it
			children = append(children, f)
			mainPos += it.main + it.mainMargin
		}
		if fc.row && lineBottom > crossPos+lc {
			// Paginated items made the line taller.
			lc = lineBottom - crossPos
		}
		crossPos += lc + fc.crossGap
		usedCross += lc
		if li < len(lines)-1 {
			usedCross += fc.crossGap
		}
	}
	return children, usedCross
}

// rowBreak settles where a line of a row container starts on the pages
// or columns: a forced break before one of its items, or after one of
// the previous line's, moves it to the next one, and so does a line that
// does not fit when one of its items must not split.
func (fc *flexContainer) rowBreak(ln, prev []*flexItem, y, lc float64) float64 {
	pg := fc.pg
	forced := false
	for _, it := range ln {
		forced = forced || prev != nil && forcedBreak(it.box.Style.BreakBefore, pg)
	}
	for _, it := range prev {
		forced = forced || forcedBreak(it.box.Style.BreakAfter, pg)
	}
	if forced {
		if ny := pg.nextTop(y); ny > y+0.01 {
			ny += pg.topEdge - pg.splitEdge
			pg.markSplit()
			fc.d.forcedTo = ny
			return ny
		}
		return y
	}
	for _, it := range ln {
		if needsAtomic(it.box) {
			return pg.fit(y, lc)
		}
	}
	return y
}

// distribute hands a line's free main space to auto margins, or else
// places it according to justify-content: the offset of the first item
// and the space between items.
func (fc *flexContainer) distribute(ln []*flexItem) (start, between float64) {
	sides := fc.mainSides()
	gaps := float64(maxInt(len(ln)-1, 0)) * fc.mainGap
	sumMain := gaps
	autoMargins := 0
	for _, it := range ln {
		sumMain += it.main + it.mainMargin
		for _, side := range sides {
			if it.box.Style.Margin[side].IsAuto() {
				autoMargins++
			}
		}
	}
	free := 0.0
	if fc.mainKnown {
		free = fc.mainSize - sumMain
	}
	if autoMargins > 0 && free > 0 {
		// auto margins absorb free space
		per := free / float64(autoMargins)
		for _, it := range ln {
			for _, side := range sides {
				if it.box.Style.Margin[side].IsAuto() {
					it.e.margin[side] += per
					it.mainMargin += per
				}
			}
		}
		free = 0
	}
	if free > 0 || !fc.mainKnown {
		switch fc.st.JustifyContent {
		case css.JustifyFlexEnd:
			start = free
		case css.JustifyCenter:
			start = free / 2
		case css.JustifySpaceBetween:
			if len(ln) > 1 {
				between = free / float64(len(ln)-1)
			}
		case css.JustifySpaceAround:
			if len(ln) > 0 {
				between = free / float64(len(ln))
				start = between / 2
			}
		case css.JustifySpaceEvenly:
			between = free / float64(len(ln)+1)
			start = between
		}
	} else if free < 0 {
		// Overflow: items start at the beginning (flex-start) for most values.
		switch fc.st.JustifyContent {
		case css.JustifyFlexEnd:
			start = free
		case css.JustifyCenter:
			start = free / 2
		}
	}
	return start, between
}

// alignOf is the item's cross-axis alignment.
func (fc *flexContainer) alignOf(cs *css.Style) css.Align {
	align := cs.AlignSelf
	if align == css.AlignAuto {
		align = fc.st.AlignItems
		if align == css.AlignAuto {
			align = css.AlignStretch
		}
	}
	return align
}

// crossContent is the item's cross size (content box) on a line of
// cross size lc, and whether it was stretched to the line.
func (fc *flexContainer) crossContent(it *flexItem, align css.Align, lc float64) (crossContent float64, stretch bool) {
	cs := it.box.Style
	crossContent = it.hypoCross
	var crossAutoMargin bool
	if fc.row {
		crossAutoMargin = cs.Margin[css.Top].IsAuto() || cs.Margin[css.Bottom].IsAuto()
	} else {
		crossAutoMargin = cs.Margin[css.Left].IsAuto() || cs.Margin[css.Right].IsAuto()
	}
	if align == css.AlignStretch && !crossAutoMargin {
		if fc.row && cs.Height.IsAuto() || !fc.row && cs.Width.IsAuto() {
			crossContent = lc - it.crossBP - it.crossM
			stretch = true
		}
	}
	if crossContent < 0 {
		crossContent = 0
	}
	return crossContent, stretch
}

// crossOffset positions an item of outer cross size outer on a line of
// cross size lc: by its alignment, unless auto margins on the cross
// axis (mStart, mEnd) take the free space.
func crossOffset(align css.Align, lc, outer float64, mStart, mEnd bool) float64 {
	var off float64
	switch align {
	case css.AlignFlexEnd:
		off = lc - outer
	case css.AlignCenterItems:
		off = (lc - outer) / 2
	}
	if (mStart || mEnd) && lc-outer > 0 {
		switch {
		case mStart && mEnd:
			off = (lc - outer) / 2
		case mStart:
			off = lc - outer
		default:
			off = 0
		}
	}
	return off
}

// placeRowItem positions an item of a row container at main offset
// mainPos on the line starting at crossPos, laying it out again when
// stretched or when the line crosses a page (paged).
func (fc *flexContainer) placeRowItem(it *flexItem, mainPos, crossPos, lc float64, mirror bool) (f *Fragment, paged bool) {
	cs := it.box.Style
	align := fc.alignOf(cs)
	crossContent, stretch := fc.crossContent(it, align, lc)
	mainStart := fc.contentX + mainPos + it.e.margin[css.Left]
	if mirror {
		// Positions measured from the right edge.
		mainStart = fc.contentX + fc.mainSize - mainPos - it.main - it.mainMargin + it.e.margin[css.Left]
	}
	f = it.frag
	// The line needs paged layout when it crosses a page or reaches into
	// the space reserved for the open boxes' bottom edges.
	pg := fc.pg
	if pg != nil && (pg.pageOf(crossPos) != pg.pageOf(crossPos+lc) || crossPos+lc > pg.limit(crossPos)+0.01) {
		// The line crosses a page boundary: lay the item out in place
		// with the pager so its content fragments. At its natural
		// height: content pushed to the next page makes it taller than
		// the line, and a forced height would hide that from the
		// container.
		itemY := crossPos + it.e.margin[css.Top]
		f = fc.d.layoutItemPaged(it, mainStart-it.e.margin[css.Left], itemY, fc.cw, fc.crossSize, fc.crossKnown, it.main, true, false, pg)
		if stretch {
			// Stretched to the line, which runs across the breaks too.
			top := it.e.border[css.Top] + it.e.padding[css.Top]
			h := pg.span(f.Y+top, crossContent) - f.Y + it.crossBP - top
			f.H = maxf(f.H, h)
		}
		shiftFragment(f, mainStart-f.X, 0)
		return f, true
	}
	if stretch || math.Abs(f.H-it.e.bpVertical()-crossContent) > 0.01 {
		f = fc.d.layoutItem(it, fc.contentX, fc.contentY, fc.cw, fc.crossSize, fc.crossKnown, it.main, true, true, crossContent)
	}
	outer := f.H + it.crossM
	crossOff := crossOffset(align, lc, outer, cs.Margin[css.Top].IsAuto(), cs.Margin[css.Bottom].IsAuto())
	shiftFragment(f, mainStart-f.X, crossPos+crossOff+it.e.margin[css.Top]-f.Y)
	return f, false
}

// placeColumnItem positions an item of a column container at main
// offset mainPos on the line starting at crossPos.
func (fc *flexContainer) placeColumnItem(it *flexItem, mainPos, crossPos, lc float64) *Fragment {
	cs := it.box.Style
	align := fc.alignOf(cs)
	crossContent, stretch := fc.crossContent(it, align, lc)
	f := it.frag
	if stretch || math.Abs(f.W-it.e.bpHorizontal()-crossContent) > 0.01 {
		f = fc.d.layoutItem(it, fc.contentX, fc.contentY, fc.cw, fc.crossSize, fc.crossKnown, it.main, false, true, crossContent)
	}
	outer := f.W + it.crossM
	crossOff := crossOffset(align, lc, outer, cs.Margin[css.Left].IsAuto(), cs.Margin[css.Right].IsAuto())
	mainStart := fc.contentY + mainPos + it.e.margin[css.Top]
	shiftFragment(f, crossPos+crossOff+it.e.margin[css.Left]-f.X, mainStart-f.Y)
	return f
}

// pageColumnItem settles an item of a column container placed at f on
// the pages or columns it reaches, as block layout settles a child: a
// forced break before it (or after the previous item) moves it to the
// next one, an item that must not split moves there whole when it does
// not fit, and one that crosses a break is laid out again in place so
// its content breaks; content pushed down makes it taller. It returns
// the fragment and how far the items after it move down.
func (fc *flexContainer) pageColumnItem(it *flexItem, f *Fragment, prev *flexItem) (*Fragment, float64) {
	pg := fc.pg
	// Laid out again, the item takes its margins from its style, where
	// the auto ones are zero.
	e0 := resolveEdges(it.box.Style, fc.cw)
	top := f.Y - e0.margin[css.Top]
	moved := 0.0
	if prev != nil && (forcedBreak(it.box.Style.BreakBefore, pg) || forcedBreak(prev.box.Style.BreakAfter, pg)) {
		if ny := pg.nextTop(top); ny > top+0.01 {
			// The open boxes' top edges repeat on the new page, as
			// after a forced break in block flow.
			ny += pg.topEdge - pg.splitEdge
			pg.markSplit()
			fc.d.forcedTo = ny
			moved = ny - top
			shiftFragment(f, 0, moved)
			top = ny
		}
	}
	if pg.pageOf(f.Y) == pg.pageOf(f.Y+f.H-0.01) && f.Y+f.H <= pg.limit(f.Y)+0.01 {
		return f, moved
	}
	if needsAtomic(it.box) {
		if ny := pg.fit(f.Y, f.H); ny > f.Y+0.01 {
			moved += ny - f.Y
			shiftFragment(f, 0, ny-f.Y)
		}
		return f, moved
	}
	// Laid out again at its flexed size, so percentages inside resolve
	// as before; an item sized by its content grows by how much further
	// its content reaches than without the breaks, which is what the
	// breaks pushed it down by. A set height stays.
	cross := f.W - it.e.bpHorizontal()
	g := fc.d.layoutItemPaged(it, f.X-e0.margin[css.Left], top, fc.cw, fc.crossSize, fc.crossKnown, it.main, false, true, pg, cross)
	if grow := (reach(g) - g.Y) - (reach(f) - f.Y); grow > 0.01 && it.box.Style.Height.IsAuto() {
		g.H += grow
		moved += grow
	}
	return g, moved
}

// reach is the bottom of f's lowest descendant, or f's top when it has
// none.
func reach(f *Fragment) float64 {
	r := f.Y
	for _, c := range f.Children {
		r = maxf(r, maxf(c.Y+c.H, reach(c)))
	}
	return r
}

func mainMarginsOnly(it *flexItem, row bool) float64 {
	if row {
		return it.e.margin[css.Left] + it.e.margin[css.Right]
	}
	return it.e.margin[css.Top] + it.e.margin[css.Bottom]
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// layoutItem lays out a flex item with a forced main size (content) and
// an optional forced cross size.
func (d *Doc) layoutItem(it *flexItem, cx, cy, cw, crossSize float64, crossKnown bool, main float64, row bool, forceCross bool, cross ...float64) *Fragment {
	return d.layoutItemPaged(it, cx, cy, cw, crossSize, crossKnown, main, row, forceCross, nil, cross...)
}

// layoutItemPaged is layoutItem with a pager for the final pass, so that
// content inside flex items moves to the next page where it must.
func (d *Doc) layoutItemPaged(it *flexItem, cx, cy, cw, crossSize float64, crossKnown bool, main float64, row bool, forceCross bool, pg *pager, cross ...float64) *Fragment {
	P := &margins{}
	o := layoutOpts{forceW: -1, forceH: -1}
	if row {
		if main >= 0 {
			o.forceW = main
		} else {
			o.shrink = true
			o.avail = cw
		}
		if forceCross && len(cross) > 0 {
			o.forceH = cross[0]
		}
	} else {
		if forceCross && len(cross) > 0 {
			o.forceW = cross[0]
		} else {
			// Column items: cross = width; stretch handled by caller; default shrink-to-fit.
			if w := contentWidth(it.box.Style, &it.e, cw); w >= 0 {
				o.forceW = w
			} else {
				o.forceW = cw - it.e.horizontal()
			}
		}
		if main >= 0 {
			o.forceH = main
		}
	}
	f := d.layoutBlockBox(it.box, cx, cy, cw, crossSize, crossKnown, nil, pg, P, o)
	return f
}

// flexIntrinsic measures a flex container: row → sum/max of items,
// column → max/max.
func (d *Doc) flexIntrinsic(b *Box) (float64, float64) {
	row := b.Style.FlexDirection.IsRow()
	gap := b.Style.ColumnGap.Resolve(0, 0)
	if !row {
		gap = b.Style.RowGap.Resolve(0, 0)
	}
	var mn, mx float64
	n := 0
	for _, c := range b.Children {
		if c.Kind == TextBox {
			continue
		}
		cmin, cmax := d.intrinsic(c)
		e := resolveEdges(c.Style, 0)
		m := e.margin[css.Left] + e.margin[css.Right]
		if row {
			if b.Style.FlexWrap == css.NoWrap {
				mn += cmin + m
			} else {
				mn = maxf(mn, cmin+m)
			}
			mx += cmax + m
			n++
		} else {
			mn = maxf(mn, cmin+m)
			mx = maxf(mx, cmax+m)
		}
	}
	if row && n > 1 {
		mx += gap * float64(n-1)
		if b.Style.FlexWrap == css.NoWrap {
			mn += gap * float64(n-1)
		}
	}
	return mn, mx
}
