package layout

import (
	"fmt"
	"math"
	"os"
	"sort"

	"github.com/invopop/merino/internal/css"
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

// layoutFlex implements the flex layout algorithm for the subset of
// properties the templates use (CSS Flexbox §9).
//
//nolint:gocyclo // the flex algorithm in one pass; to be split into phases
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
	var fh float64
	if o.forceH >= 0 {
		fh = o.forceH
	} else {
		fh = contentHeight(st, &e, cbH, cbHKnown)
	}
	row := st.FlexDirection.IsRow()
	reverse := st.FlexDirection == css.FlexRowReverse || st.FlexDirection == css.FlexColumnReverse
	if row && st.Direction == css.RTL {
		// In a right-to-left container the main axis of a row runs
		// right to left.
		reverse = !reverse
	}
	contentX := bx + e.border[css.Left] + e.padding[css.Left]
	contentY := by + e.border[css.Top] + e.padding[css.Top]

	// Main/cross sizes of the container.
	mainSize, mainKnown := cw, true
	crossSize, crossKnown := fh, fh >= 0
	if !row {
		mainSize, mainKnown = fh, fh >= 0
		crossSize, crossKnown = cw, true
	}
	rowGap := st.RowGap.ResolveOr(fh, fh >= 0, 0)
	colGap := st.ColumnGap.Resolve(cw, 0)
	mainGap, crossGap := colGap, rowGap
	if !row {
		mainGap, crossGap = rowGap, colGap
	}

	// Collect items.
	var items []*flexItem
	for _, c := range b.Children {
		if c.Kind == TextBox || c.Kind == LineBreakBox {
			continue
		}
		it := &flexItem{box: c, e: resolveEdges(c.Style, cw)}
		for _, i := range []int{css.Left, css.Right, css.Top, css.Bottom} {
			if it.e.marginAuto[i] {
				it.e.margin[i] = 0
			}
		}
		if row {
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

	// Flex base sizes.
	for _, it := range items {
		cs := it.box.Style
		bp := it.mainMargin - mainMarginsOnly(it, row)
		basis := cs.FlexBasis
		base := -1.0
		if basis.K == css.Length {
			base = basis.V
		} else if basis.K == css.Percent && mainKnown {
			base = basis.V / 100 * mainSize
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
				if mainKnown && base > mainSize-it.mainMargin {
					// fit-content: shrink to the available space but not below min-content
					mn, _ := d.intrinsic(it.box)
					base = maxf(mn-bp, mainSize-it.mainMargin)
					if base > mx-bp {
						base = mx - bp
					}
				}
			} else {
				f := d.layoutItem(it, contentX, contentY, cw, crossSize, crossKnown, -1, row, false)
				base = f.H - it.e.bpVertical()
			}
		}
		base = maxf(base, 0)
		it.base = base
		// min/max main size.
		it.min, it.max = 0, math.Inf(1)
		if row {
			if cs.MaxWidth.K == css.Length || (cs.MaxWidth.K == css.Percent) {
				it.max = cs.MaxWidth.Resolve(cw, math.Inf(1))
				if cs.BoxSizing == css.BorderBox {
					it.max -= bp
				}
			}
			if cs.MinWidth.K == css.Length || cs.MinWidth.K == css.Percent {
				it.min = cs.MinWidth.Resolve(cw, 0)
				if cs.BoxSizing == css.BorderBox {
					it.min -= bp
				}
			} else if cs.Overflow == css.OverflowVisible {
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
			if cs.MaxHeight.K == css.Length || (cs.MaxHeight.K == css.Percent && mainKnown) {
				it.max = cs.MaxHeight.Resolve(mainSize, math.Inf(1))
				if cs.BoxSizing == css.BorderBox {
					it.max -= bp
				}
			}
			if cs.MinHeight.K == css.Length || (cs.MinHeight.K == css.Percent && mainKnown) {
				it.min = cs.MinHeight.Resolve(mainSize, 0)
				if cs.BoxSizing == css.BorderBox {
					it.min -= bp
				}
			}
		}
		it.min = maxf(it.min, 0)
		it.hypo = minf(maxf(it.base, it.min), it.max)
	}

	// Lines.
	var lines [][]*flexItem
	if st.FlexWrap == css.NoWrap || !mainKnown {
		lines = append(lines, items)
	} else {
		var cur []*flexItem
		used := 0.0
		for _, it := range items {
			outer := it.hypo + it.mainMargin
			gap := 0.0
			if len(cur) > 0 {
				gap = mainGap
			}
			if len(cur) > 0 && used+gap+outer > mainSize+0.01 {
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

	// Resolve flexible lengths per line.
	for li, ln := range lines {
		for _, it := range ln {
			it.line = li
		}
		if !mainKnown {
			for _, it := range ln {
				it.main = it.hypo
			}
			continue
		}
		gaps := float64(maxInt(len(ln)-1, 0)) * mainGap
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
			if grow && sumFactor < 1 && sumFactor > 0 {
				free *= sumFactor
			}
			if !grow && sumFactor < 1 && sumFactor > 0 {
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

	if os.Getenv("MERINO_FLEXDBG") != "" {
		for _, it := range items {
			imin, imax := d.intrinsic(it.box)
			fmt.Fprintf(os.Stderr, "flex item %s %s.%s base=%.2f min=%.2f max=%.2f hypo=%.2f main=%.2f margins=%.2f intrinsic=%.2f/%.2f overflow=%d children=%d\n",
				it.box.Kind, it.box.Tag(), attr(it.box.Node, "class"), it.base, it.min, it.max, it.hypo, it.main, it.mainMargin, imin, imax, it.box.Style.Overflow, len(it.box.Children))
		}
	}
	// Cross sizes: lay out each item at its main size.
	lineCross := make([]float64, len(lines))
	for li, ln := range lines {
		for _, it := range ln {
			var f *Fragment
			if row {
				f = d.layoutItem(it, contentX, contentY, cw, crossSize, crossKnown, it.main, row, false)
				it.hypoCross = f.H - it.e.bpVertical()
			} else {
				f = d.layoutItem(it, contentX, contentY, cw, crossSize, crossKnown, it.main, row, false)
				it.hypoCross = f.W - it.e.bpHorizontal()
			}
			it.frag = f
			lineCross[li] = maxf(lineCross[li], it.hypoCross+it.crossBP+it.crossM)
		}
	}
	if len(lines) == 1 && crossKnown {
		lineCross[0] = crossSize
	}
	// Multi-line with a definite cross size: lines fill it (align-content stretch).
	if len(lines) > 1 && crossKnown {
		total := float64(len(lines)-1) * crossGap
		for _, lc := range lineCross {
			total += lc
		}
		if extra := crossSize - total; extra > 0 && (st.AlignContent == css.AlignStretch || st.AlignContent == css.AlignAuto) {
			for i := range lineCross {
				lineCross[i] += extra / float64(len(lines))
			}
		}
	}

	// Final layout per line.
	crossPos := contentY
	if !row {
		crossPos = contentX
	}
	var children []*Fragment
	usedCross := 0.0
	for li, ln := range lines {
		lc := lineCross[li]
		lineBottom := crossPos + lc
		// Main axis distribution.
		gaps := float64(maxInt(len(ln)-1, 0)) * mainGap
		sumMain := gaps
		autoMargins := 0
		for _, it := range ln {
			sumMain += it.main + it.mainMargin
			if row {
				if it.box.Style.Margin[css.Left].IsAuto() {
					autoMargins++
				}
				if it.box.Style.Margin[css.Right].IsAuto() {
					autoMargins++
				}
			} else {
				if it.box.Style.Margin[css.Top].IsAuto() {
					autoMargins++
				}
				if it.box.Style.Margin[css.Bottom].IsAuto() {
					autoMargins++
				}
			}
		}
		free := 0.0
		if mainKnown {
			free = mainSize - sumMain
		}
		start, between := 0.0, 0.0
		if autoMargins > 0 && free > 0 {
			// auto margins absorb free space
			per := free / float64(autoMargins)
			for _, it := range ln {
				if row {
					if it.box.Style.Margin[css.Left].IsAuto() {
						it.e.margin[css.Left] += per
						it.mainMargin += per
					}
					if it.box.Style.Margin[css.Right].IsAuto() {
						it.e.margin[css.Right] += per
						it.mainMargin += per
					}
				} else {
					if it.box.Style.Margin[css.Top].IsAuto() {
						it.e.margin[css.Top] += per
						it.mainMargin += per
					}
					if it.box.Style.Margin[css.Bottom].IsAuto() {
						it.e.margin[css.Bottom] += per
						it.mainMargin += per
					}
				}
			}
			free = 0
		}
		if free > 0 || !mainKnown {
			switch st.JustifyContent {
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
			switch st.JustifyContent {
			case css.JustifyFlexEnd:
				start = free
			case css.JustifyCenter:
				start = free / 2
			}
		}
		mainPos := start
		order := ln
		mirror := reverse && row && mainKnown
		if reverse && !mirror {
			order = make([]*flexItem, len(ln))
			for i := range ln {
				order[i] = ln[len(ln)-1-i]
			}
		}
		for i, it := range order {
			if i > 0 {
				mainPos += mainGap + between
			}
			cs := it.box.Style
			align := cs.AlignSelf
			if align == css.AlignAuto {
				align = st.AlignItems
				if align == css.AlignAuto {
					align = css.AlignStretch
				}
			}
			// Cross size.
			crossContent := it.hypoCross
			stretch := false
			crossAutoMargin := false
			if row {
				crossAutoMargin = cs.Margin[css.Top].IsAuto() || cs.Margin[css.Bottom].IsAuto()
			} else {
				crossAutoMargin = cs.Margin[css.Left].IsAuto() || cs.Margin[css.Right].IsAuto()
			}
			if align == css.AlignStretch && !crossAutoMargin {
				if row && cs.Height.IsAuto() || !row && cs.Width.IsAuto() {
					crossContent = lc - it.crossBP - it.crossM
					stretch = true
				}
			}
			if row {
				if crossContent < 0 {
					crossContent = 0
				}
				mainStart := contentX + mainPos + it.e.margin[css.Left]
				if mirror {
					// Positions measured from the right edge.
					mainStart = contentX + mainSize - mainPos - it.main - it.mainMargin + it.e.margin[css.Left]
				}
				f := it.frag
				// The line needs paged layout when it crosses a page or
				// reaches into the space reserved for the open boxes'
				// bottom edges.
				crossPaged := pg != nil && (pg.pageOf(crossPos) != pg.pageOf(crossPos+lc) ||
					crossPos+lc > pg.top(crossPos)+pg.ch-pg.reserve+0.01)
				if crossPaged {
					// The line crosses a page boundary: lay the item out in
					// place with the pager so its content fragments.
					itemY := crossPos + it.e.margin[css.Top]
					// Lay the item out at its natural height: content pushed
					// to the next page makes it taller than the line, and a
					// forced height would hide that from the container.
					f = d.layoutItemPaged(it, mainStart-it.e.margin[css.Left], itemY, cw, crossSize, crossKnown, it.main, row, false, pg)
					if stretch && f.H < crossContent+it.crossBP {
						f.H = crossContent + it.crossBP
					}
					shiftFragment(f, mainStart-f.X, 0)
					children = append(children, f)
					mainPos += it.main + it.mainMargin
					lineBottom = maxf(lineBottom, f.Y+f.H+it.e.margin[css.Bottom])
					continue
				}
				if stretch || math.Abs(f.H-it.e.bpVertical()-crossContent) > 0.01 {
					f = d.layoutItem(it, contentX, contentY, cw, crossSize, crossKnown, it.main, row, true, crossContent)
				}
				// Cross position.
				outer := f.H + it.crossM
				var crossOff float64
				switch align {
				case css.AlignFlexEnd:
					crossOff = lc - outer
				case css.AlignCenterItems:
					crossOff = (lc - outer) / 2
				case css.AlignBaseline:
					crossOff = 0
				}
				// Auto margins in the cross axis take precedence.
				mt, mb := cs.Margin[css.Top].IsAuto(), cs.Margin[css.Bottom].IsAuto()
				if (mt || mb) && lc-outer > 0 {
					switch {
					case mt && mb:
						crossOff = (lc - outer) / 2
					case mt:
						crossOff = lc - outer
					default:
						crossOff = 0
					}
				}
				shiftFragment(f, mainStart-f.X, crossPos+crossOff+it.e.margin[css.Top]-f.Y)
				children = append(children, f)
				mainPos += it.main + it.mainMargin
			} else {
				if crossContent < 0 {
					crossContent = 0
				}
				f := it.frag
				if stretch || math.Abs(f.W-it.e.bpHorizontal()-crossContent) > 0.01 {
					f = d.layoutItem(it, contentX, contentY, cw, crossSize, crossKnown, it.main, row, true, crossContent)
				}
				outer := f.W + it.crossM
				var crossOff float64
				switch align {
				case css.AlignFlexEnd:
					crossOff = lc - outer
				case css.AlignCenterItems:
					crossOff = (lc - outer) / 2
				}
				ml, mr := cs.Margin[css.Left].IsAuto(), cs.Margin[css.Right].IsAuto()
				if (ml || mr) && lc-outer > 0 {
					switch {
					case ml && mr:
						crossOff = (lc - outer) / 2
					case ml:
						crossOff = lc - outer
					default:
						crossOff = 0
					}
				}
				mainStart := contentY + mainPos + it.e.margin[css.Top]
				shiftFragment(f, crossPos+crossOff+it.e.margin[css.Left]-f.X, mainStart-f.Y)
				children = append(children, f)
				mainPos += it.main + it.mainMargin
			}
		}
		if row && lineBottom > crossPos+lc {
			// Paginated items made the line taller.
			lc = lineBottom - crossPos
		}
		crossPos += lc + crossGap
		usedCross += lc
		if li < len(lines)-1 {
			usedCross += crossGap
		}
	}

	// Container height.
	var h float64
	if row {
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
					h = maxf(h, it.frag.Y+it.frag.H+it.e.margin[css.Bottom]-contentY)
				}
			}
			for _, c := range children {
				h = maxf(h, c.Y+c.H-contentY)
			}
		}
	}
	h = clampHeight(st, &e, h, cbH, cbHKnown)
	frag := &Fragment{Box: b, X: bx, Y: by, W: cw + e.bpHorizontal(), H: h + e.bpVertical(), Children: children}
	// Same rule as block containers: if every item's content starts on a
	// later page than the container's top edge, start the container there.
	if pg != nil && !o.noTopMargin && (e.border[css.Top] > 0 || e.padding[css.Top] > 0) && len(children) > 0 {
		if first := firstContentY(frag); first >= 0 && pg.pageOf(first) > pg.pageOf(by) && first-by < pg.ch {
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
