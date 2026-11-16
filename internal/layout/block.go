package layout

import (
	"math"
	"strconv"
	"strings"

	"github.com/invopop/merino/internal/css"
)

// margins accumulates adjoining vertical margins (CSS 2.1 §8.3.1).
type margins struct {
	pos, neg float64
	// truncate drops whatever collapses into this accumulator until the
	// first box resolves it: the margin at the top of the first page is
	// truncated like one at a page break (the reference renderer starts
	// the document's first box flush with the page area).
	truncate bool
}

func (m *margins) add(v float64) {
	if m.truncate {
		return
	}
	if v >= 0 {
		m.pos = maxf(m.pos, v)
	} else {
		m.neg = minf(m.neg, v)
	}
}

func (m *margins) merge(o *margins) {
	if m.truncate {
		return
	}
	m.pos = maxf(m.pos, o.pos)
	m.neg = minf(m.neg, o.neg)
}

func (m *margins) value() float64 { return m.pos + m.neg }
func (m *margins) reset()         { *m = margins{} }

// pager knows the page content height; y positions live in a continuous
// strip where page n spans [n*ch, (n+1)*ch).
type pager struct {
	ch float64
	// reserve is the bottom padding and border of the open ancestor boxes.
	// The reference keeps that space free at every page break inside a box (the
	// edge is drawn on each fragment), so content fits a page only above
	// it.
	reserve float64
}

func (p *pager) pageOf(y float64) int {
	if p == nil || p.ch <= 0 {
		return 0
	}
	return int(math.Floor(y/p.ch + 1e-7))
}

func (p *pager) top(y float64) float64 {
	return float64(p.pageOf(y)) * p.ch
}

// nextTop returns the top of the page after the one containing y, or y
// itself when y already sits at a page top.
func (p *pager) nextTop(y float64) float64 {
	if p == nil || p.ch <= 0 {
		return y
	}
	t := p.top(y)
	if math.Abs(y-t) < 0.01 {
		return y
	}
	return t + p.ch
}

// fit returns where an atomic box of height h starting at y should go:
// unchanged when it fits on its page, else the next page top.
func (p *pager) fit(y, h float64) float64 {
	if p == nil || p.ch <= 0 || h > p.ch-p.reserve {
		return y
	}
	t := p.top(y)
	if y+h > t+p.ch-p.reserve+0.01 {
		return t + p.ch
	}
	return y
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
func (f *floatCtx) place(d *Doc, b *Box, y, cbX, cbW float64) {
	P := &margins{}
	frag := d.layoutBlockBox(b, cbX, y, cbW, 0, false, nil, nil, P, layoutOpts{forceW: -1, forceH: -1, shrink: true, avail: cbW})
	e := resolveEdges(b.Style, cbW)
	outerW := frag.W + e.margin[css.Left] + e.margin[css.Right]
	outerH := frag.H + e.margin[css.Top] + e.margin[css.Bottom]
	fy := y
	var fx float64
	for i := 0; i < 50; i++ {
		l, r := f.available(fy, maxf(outerH, 0.01), cbX, cbW)
		if r-l >= outerW-0.01 || l == cbX && r == cbX+cbW {
			if b.Style.Float == css.FloatRight {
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
	f.rects = append(f.rects, floatRect{x: fx, y: fy, w: outerW, h: outerH, left: b.Style.Float != css.FloatRight})
	f.frags = append(f.frags, frag)
}

// layoutOpts override sizing for flex items, table cells and floats.
type layoutOpts struct {
	forceW      float64 // content width, <0 none
	forceH      float64 // content height, <0 none
	shrink      bool    // shrink-to-fit within avail
	avail       float64
	noTopMargin bool // margin truncated at a page top
}

// layoutBlockBox dispatches a block-level box. x is the containing block's
// content left edge; y is the flow position before the box's top margin
// (pending margins in P).
func (d *Doc) layoutBlockBox(b *Box, x, y, cbW, cbH float64, cbHKnown bool, fl *floatCtx, pg *pager, P *margins, o layoutOpts) *Fragment {
	if pg != nil {
		if pb := bottomEdge(b, cbW); pb > 0 {
			pg.reserve += pb
			defer func() { pg.reserve -= pb }()
		}
	}
	switch b.Kind {
	case FlexBox:
		return d.layoutFlex(b, x, y, cbW, cbH, cbHKnown, fl, pg, P, o)
	case TableBox:
		return d.layoutTable(b, x, y, cbW, cbH, cbHKnown, fl, pg, P, o)
	case ReplacedBox:
		return d.layoutReplaced(b, x, y, cbW, cbH, cbHKnown, P, o)
	}
	return d.layoutBlockContainer(b, x, y, cbW, cbH, cbHKnown, fl, pg, P, o)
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
		mn, mx := d.intrinsic(b)
		availC := o.avail - e.horizontal()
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
	return b.Kind != BlockBox || st.Overflow != css.OverflowVisible || st.Float != css.FloatNone ||
		st.Display == css.DisplayInlineBlock || o.shrink || st.Position == css.PositionRunning
}

// needsAtomic reports boxes that must not be split across pages. Flex
// containers fragment like the reference's: their items' lines and rows move to
// the next page individually unless break-inside: avoid says otherwise.
func needsAtomic(b *Box) bool {
	if b.Style.BreakInside == css.BreakAvoid {
		return true
	}
	return b.Kind == ReplacedBox
}

// layoutBlockContainer lays out a block container (block flow or inline
// content).
//
//nolint:gocyclo // margin collapsing and pagination together; to be split
func (d *Doc) layoutBlockContainer(b *Box, x, y, cbW, cbH float64, cbHKnown bool, fl *floatCtx, pg *pager, P *margins, o layoutOpts) *Fragment {
	st := b.Style
	e := resolveEdges(st, cbW)
	cw := d.usedWidth(b, &e, cbW, o)
	bx := x + e.margin[css.Left]
	if !o.noTopMargin {
		P.add(e.margin[css.Top])
	}
	hasTopBP := e.border[css.Top] > 0 || e.padding[css.Top] > 0
	hasBottomBP := e.border[css.Bottom] > 0 || e.padding[css.Bottom] > 0
	var fh float64
	if o.forceH >= 0 {
		fh = o.forceH
	} else {
		fh = contentHeight(st, &e, cbH, cbHKnown)
	}
	minH := 0.0
	if st.MinHeight.K != css.Percent || cbHKnown {
		minH = st.MinHeight.Resolve(cbH, 0)
	}
	bfc := isBFCRoot(b, o)
	collapsibleTop := !hasTopBP && !bfc
	collapsibleBottom := !hasBottomBP && !bfc && fh < 0 && minH == 0
	frag := &Fragment{Box: b, X: bx, W: cw + e.bpHorizontal()}

	by := y
	resolved := false
	if !collapsibleTop {
		by = y + P.value()
		P.reset()
		resolved = true
	}
	cfl := fl
	if bfc || fl == nil {
		cfl = &floatCtx{}
	}
	// Floats placed by a layout pass that is thrown away must go too.
	startMark := cfl.save()
	contentX := bx + e.border[css.Left] + e.padding[css.Left]
	contentBottom := 0.0
	hasContent := false

	if hasInlineChildren(b) {
		// Inline content: lines resolve pending margins.
		if !resolved {
			by = y + P.value()
			P.reset()
			resolved = true
		}
		contentY := by + e.border[css.Top] + e.padding[css.Top]
		lines, h, _ := d.layoutInline(b, contentX, contentY, cw, cfl, pg)
		frag.Children = append(frag.Children, lines...)
		contentBottom = contentY + h
		hasContent = len(lines) > 0 || hasTopBP || hasBottomBP || fh > 0 || minH > 0
		if !hasContent {
			// Whitespace-only content: behaves as empty.
			resolved = false
		}
	} else if len(b.Children) > 0 {
		childP := P
		if !collapsibleTop {
			childP = &margins{}
		}
		curY := y
		if resolved {
			curY = by + e.border[css.Top] + e.padding[css.Top]
		}
		innerKnown := fh >= 0
		for _, c := range b.Children {
			if c.Style.Float == css.FloatLeft || c.Style.Float == css.FloatRight {
				fy := curY + childP.value()
				cfl.place(d, c, fy, contentX, cw)
				continue
			}
			if c.Style.Float == css.FloatTop || c.Style.Float == css.FloatBottom {
				// Page floats (float: top | bottom): only used by the scripting variant.
				continue
			}
			if c.Style.Clear != css.ClearNone {
				curY += childP.value()
				childP.reset()
				if !resolved {
					by = curY
					resolved = true
				}
				curY = cfl.clearY(curY, c.Style.Clear)
			}
			if c.Style.BreakBefore == css.BreakPage && pg != nil {
				curY += childP.value()
				childP.reset()
				curY = pg.nextTop(curY)
				if !resolved {
					by = curY
					resolved = true
				}
			}
			mark := cfl.save()
			saved := *childP
			cf := d.layoutBlockBox(c, contentX, curY, cw, fh, innerKnown, cfl, pg, childP, layoutOpts{forceW: -1, forceH: -1})
			if pg != nil && needsAtomic(c) {
				// Floats placed inside the block count towards the height
				// that must fit (they do not extend a non-BFC block). A
				// block taller than a page still starts on a fresh page,
				// as in the reference, and then breaks inside.
				ah := cf.H
				for _, rc := range cfl.rects[mark.n:] {
					ah = maxf(ah, rc.y+rc.h-cf.Y)
				}
				if ah > pg.ch-pg.reserve {
					ah = pg.ch - pg.reserve
				}
				if ny := pg.fit(cf.Y, ah); ny != cf.Y {
					cfl.restore(mark)
					*childP = saved
					childP.reset()
					cf = d.layoutBlockBox(c, contentX, ny, cw, fh, innerKnown, cfl, pg, childP, layoutOpts{forceW: -1, forceH: -1, noTopMargin: true})
				}
			}
			frag.Children = append(frag.Children, cf)
			if cf.H == 0 && cf.selfCollapsing {
				continue
			}
			if !resolved {
				by = cf.Y
				resolved = true
			}
			curY = cf.Y + cf.H
			if c.Style.BreakAfter == css.BreakPage && pg != nil {
				curY += childP.value()
				childP.reset()
				curY = pg.nextTop(curY)
			}
		}
		if resolved {
			contentBottom = curY
			if !collapsibleBottom {
				contentBottom += childP.value()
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

	if !resolved {
		if hasTopBP || hasBottomBP || fh > 0 || minH > 0 || bfc {
			by = y + P.value()
			P.reset()
			contentBottom = by + e.border[css.Top] + e.padding[css.Top]
		} else {
			// Self-collapsing: zero height, margins pass through.
			frag.Y = y + P.value()
			frag.H = 0
			frag.selfCollapsing = true
			P.add(e.margin[css.Bottom])
			return frag
		}
	}
	contentY := by + e.border[css.Top] + e.padding[css.Top]
	// A box whose first content moved to the next page starts there too
	// (the reference keeps the top edge, padding and border with the content).
	if pg != nil && !o.noTopMargin && hasTopBP && len(frag.Children) > 0 {
		if first := firstContentY(frag); first >= 0 && pg.pageOf(first) > pg.pageOf(by) && first-by < pg.ch {
			ny := pg.nextTop(by)
			if ny > by {
				cfl.restore(startMark)
				P.reset()
				return d.layoutBlockContainer(b, x, ny, cbW, cbH, cbHKnown, fl, pg, P, layoutOpts{forceW: o.forceW, forceH: o.forceH, shrink: o.shrink, avail: o.avail, noTopMargin: true})
			}
		}
	}
	h := contentBottom - contentY
	if fh >= 0 {
		h = fh
	}
	if cfl != fl {
		// Floats extend a formatting context root's auto height, except
		// a running element's: the reference lets them overflow the page
		// margin box (a logo float hanging below the footer's last line
		// leaves the footer where it was).
		if fh < 0 && st.Position != css.PositionRunning {
			h = maxf(h, cfl.bottom()-contentY)
		}
		frag.Children = append(frag.Children, cfl.frags...)
	}
	h = clampHeight(st, &e, h, cbH, cbHKnown)
	frag.Y = by
	frag.H = h + e.bpVertical()
	if collapsibleBottom {
		P.add(e.margin[css.Bottom])
	} else {
		P.reset()
		P.add(e.margin[css.Bottom])
	}
	return frag
}

// firstContentY returns the top of the first line, text or replaced
// fragment inside f, or -1 when there is none.
func firstContentY(f *Fragment) float64 {
	best := -1.0
	var walk func(fr *Fragment)
	walk = func(fr *Fragment) {
		if fr.IsLine || fr.Text != nil || fr.Image != nil {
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
	if !st.MaxHeight.IsAuto() && (st.MaxHeight.K != css.Percent || cbHKnown) {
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
func (d *Doc) measureAtomic(it *item, cbW float64) {
	b := it.box
	e := resolveEdges(b.Style, maxf(cbW, 0))
	it.marginTop, it.marginBottom = e.margin[css.Top], e.margin[css.Bottom]
	if b.Image != nil {
		w, h := d.replacedSize(b, cbW, false, 0)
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
	if bl, ok := lastBaseline(frag); ok && b.Style.Overflow == css.OverflowVisible {
		it.base = bl
	} else {
		it.base = it.h + e.margin[css.Bottom]
	}
}

// lastBaseline finds the baseline of the last line in a fragment tree,
// relative to the fragment's top.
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
func assignCounters(root *Box) {
	vals := map[string]int{}
	var walk func(b *Box)
	walk = func(b *Box) {
		st := b.Style
		var restore []struct {
			name string
			v    int
			had  bool
		}
		if b.Kind != TextBox {
			resets := st.CounterReset
			if b.Tag() == "ol" || b.Tag() == "ul" {
				resets = append([]css.CounterOp{{Name: "list-item", Value: 0}}, resets...)
			}
			for _, op := range resets {
				v, had := vals[op.Name]
				restore = append(restore, struct {
					name string
					v    int
					had  bool
				}{op.Name, v, had})
				vals[op.Name] = op.Value
			}
			incs := st.CounterIncrement
			if st.Display == css.DisplayListItem {
				incs = append([]css.CounterOp{{Name: "list-item", Value: 1}}, incs...)
			}
			for _, op := range incs {
				if op.Name == "page" || op.Name == "pages" {
					continue
				}
				vals[op.Name] += op.Value
			}
		}
		if b.Kind == TextBox && strings.HasPrefix(b.Pseudo, "counter:") {
			parts := strings.SplitN(b.Pseudo, ":", 3)
			name := parts[1]
			if name != "page" && name != "pages" {
				style := "decimal"
				if len(parts) > 2 {
					style = parts[2]
				}
				b.Text = []rune(formatCounter(vals[name], style))
			}
		}
		for _, c := range b.Children {
			walk(c)
		}
		for i := len(restore) - 1; i >= 0; i-- {
			r := restore[i]
			if r.had {
				vals[r.name] = r.v
			} else {
				delete(vals, r.name)
			}
		}
	}
	walk(root)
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
	return string(b.Text)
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
