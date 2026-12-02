package layout

import (
	"unicode/utf8"

	"github.com/invopop/amate/internal/css"
	"github.com/invopop/amate/internal/text"
)

// Vertical writing modes (CSS Writing Modes 3). A box whose writing mode
// differs from its parent's starts an orthogonal flow: its lines run
// down the page and stack across it. It is laid out by the horizontal
// layout in rotated coordinates: for the time of its layout every style
// of its subtree is turned a quarter (widths become heights, the top
// side the right one in vertical-rl), the content is laid out with the
// box's height as its line length, and each fragment is turned back onto
// the page, text rotated to run downwards. The flow is not fragmented:
// it stays on the page it starts on.

// orthogonal reports whether b starts a vertical flow inside a
// horizontal one.
func orthogonal(b *Box) bool {
	if b.Style == nil || b.Kind == ReplacedBox {
		return false
	}
	parent := css.WritingHorizontal
	if b.Parent != nil && b.Parent.Style != nil {
		parent = b.Parent.Style.WritingMode
	}
	return b.Style.WritingMode != css.WritingHorizontal && parent == css.WritingHorizontal
}

// turnSides maps physical sides to the rotated layout's sides: logical
// side i takes physical side turn[i].
func turnSides(wm css.WritingMode) [4]int {
	if wm == css.WritingVerticalLR {
		return [4]int{css.Left, css.Bottom, css.Right, css.Top}
	}
	return [4]int{css.Right, css.Bottom, css.Left, css.Top}
}

// turnedStyle is st as the rotated layout sees it.
func turnedStyle(st *css.Style) *css.Style {
	t := st.Clone()
	sides := turnSides(st.WritingMode)
	for i, p := range sides {
		t.Margin[i], t.Padding[i], t.Border[i] = st.Margin[p], st.Padding[p], st.Border[p]
	}
	offsets := [4]css.Value{st.Top, st.Right, st.Bottom, st.Left}
	t.Top, t.Right, t.Bottom, t.Left = offsets[sides[0]], offsets[sides[1]], offsets[sides[2]], offsets[sides[3]]
	t.Width, t.Height = st.Height, st.Width
	t.MinWidth, t.MinHeight = st.MinHeight, st.MinWidth
	t.MaxWidth, t.MaxHeight = st.MaxHeight, st.MaxWidth
	t.Radius = [4]float64{}
	t.OverflowX, t.OverflowY = st.OverflowY, st.OverflowX
	t.WritingMode = css.WritingHorizontal
	// Characters set upright take the font's vertical forms (brackets,
	// the long vowel mark, punctuation placed in the corner).
	t.FontFeatures = append(append([]css.FontFeature(nil), st.FontFeatures...), css.FontFeature{Tag: "vert", Value: 1})
	return t
}

// turnSubtree gives every box under b its rotated style, sharing one
// rotated style per original as the originals were shared, and returns
// the function that puts the originals back.
func turnSubtree(children []*Box, memo map[*css.Style]*css.Style) func() {
	type saved struct {
		b  *Box
		st *css.Style
	}
	var undo []saved
	var walk func(b *Box)
	walk = func(b *Box) {
		undo = append(undo, saved{b, b.Style})
		if b.Style != nil {
			t, ok := memo[b.Style]
			if !ok {
				t = turnedStyle(b.Style)
				memo[b.Style] = t
			}
			b.Style = t
		}
		b.intrinsicSet, b.intrinsicSetB = false, false
		for _, c := range b.Children {
			walk(c)
		}
		for _, c := range b.Abs {
			walk(c)
		}
	}
	for _, c := range children {
		walk(c)
	}
	return func() {
		for _, s := range undo {
			s.b.Style = s.st
			s.b.intrinsicSet, s.b.intrinsicSetB = false, false
		}
	}
}

// layoutOrthogonal lays out a box that starts a vertical flow.
func (d *Doc) layoutOrthogonal(b *Box, x, y, cbW, cbH float64, cbHKnown bool, P *margins, o layoutOpts) *Fragment {
	st := b.Style
	e := resolveEdges(st, cbW)
	if !o.noTopMargin {
		P.add(e.margin[css.Top])
	}
	bx := x + e.margin[css.Left]
	by := y + P.value()
	P.reset()

	// The physical width, when the box sets it, is the flow's block
	// size; its height, or else the page area's, bounds the line length.
	physW := -1.0
	switch {
	case o.forceW >= 0:
		physW = o.forceW
	case !st.Width.IsAuto() && (!st.Width.IsPercent() || cbW > 0):
		physW = d.usedWidth(b, &e, cbW, o)
	}
	physH := contentHeight(st, &e, cbH, cbHKnown)
	if o.forceH >= 0 {
		physH = o.forceH
	}

	// The flow's content in a block of its own, styled as the box's
	// content turned, without the box's own edges and decorations.
	inner := turnedStyle(st)
	inner.Margin, inner.Padding = [4]css.Value{}, [4]css.Value{}
	inner.Border = [4]css.Border{}
	inner.Background, inner.BackgroundImage, inner.BackgroundGradient = css.Transparent, "", nil
	inner.BoxShadow = nil
	inner.Width, inner.Height = css.Value{K: css.Auto}, css.Value{K: css.Auto}
	inner.MinWidth, inner.MinHeight = css.Value{K: css.Auto}, css.Value{K: css.Auto}
	inner.MaxWidth, inner.MaxHeight = css.Value{K: css.Auto}, css.Value{K: css.Auto}
	inner.Position, inner.Float = css.PositionStatic, css.FloatNone
	inner.Transform = nil
	inner.Opacity, inner.ZIndexSet = 1, false
	inner.Contain = 0
	kind := b.Kind
	if kind != FlexBox && kind != GridBox && kind != TableBox {
		kind = BlockBox
	}
	lb := &Box{Kind: kind, Style: inner, Anonymous: true, Children: b.Children, Node: b.Node}
	memo := map[*css.Style]*css.Style{st: inner}
	restore := turnSubtree(b.Children, memo)
	for _, c := range b.Children {
		c.Parent = lb
	}
	d.turned = true
	defer func() {
		d.turned = false
		restore()
		for _, c := range b.Children {
			c.Parent = b
		}
	}()

	lineLen := physH
	if lineLen < 0 {
		avail := d.ch
		if cbHKnown && cbH > 0 {
			avail = cbH
		}
		mn, mx := d.intrinsic(lb)
		lineLen = minf(maxf(mn, avail), mx)
		lineLen = clampHeight(st, &e, lineLen, cbH, cbHKnown)
	}
	blockForce := -1.0
	if physW >= 0 {
		blockForce = physW
	}
	lf := d.layoutBlockBox(lb, 0, 0, lineLen, blockForce, blockForce >= 0, nil, nil, &margins{}, layoutOpts{forceW: lineLen, forceH: blockForce})
	if physW < 0 {
		physW = lf.H
		if !st.MinWidth.IsAuto() || !st.MaxWidth.IsAuto() {
			physW = clampWidth(st, &e, physW, cbW)
		}
	}
	cx := bx + e.border[css.Left] + e.padding[css.Left]
	cy := by + e.border[css.Top] + e.padding[css.Top]
	frag := &Fragment{Box: b, X: bx, Y: by, W: physW + e.bpHorizontal(), H: lineLen + e.bpVertical(), Children: turnBack(lf, st.WritingMode, cx, cy, physW)}
	P.add(e.margin[css.Bottom])
	return frag
}

// turnBack moves every fragment of a rotated layout onto the page: the
// layout's x runs down from cy, its y across from the right edge of a
// vertical-rl box blockW wide (from the left of a vertical-lr one).
// Text keeps its own rectangle, centred where it lands, and is drawn
// turned a quarter clockwise, except the characters set upright, which
// are drawn unturned one below the other (turnText).
func turnBack(f *Fragment, wm css.WritingMode, cx, cy, blockW float64) []*Fragment {
	lx, ly, lw, lh := f.X, f.Y, f.W, f.H
	px := cx + ly
	if wm != css.WritingVerticalLR {
		px = cx + blockW - ly - lh
	}
	py := cy + lx
	var kids []*Fragment
	for _, c := range f.Children {
		kids = append(kids, turnBack(c, wm, cx, cy, blockW)...)
	}
	f.Children = kids
	f.SubTop, f.SubBottom = 0, 0
	if f.Text != nil {
		return turnText(f, px, py)
	}
	f.X, f.Y, f.W, f.H = px, py, lh, lw
	return []*Fragment{f}
}

// turnText places a text fragment of the rotated layout whose box lands
// at (px, py) on the page. Glyphs of characters set upright become a
// fragment of their own, each centred across the line and standing in
// the length its advance took along it; the others stay in f, turned.
func turnText(f *Fragment, px, py float64) []*Fragment {
	t := f.Text
	lw, lh := f.W, f.H
	up := make([]bool, len(t.Glyphs))
	ups := 0
	orient := css.OrientMixed
	if f.Box != nil && f.Box.Style != nil {
		orient = f.Box.Style.Orientation()
	}
	prev := false
	for i, g := range t.Glyphs {
		if r, n := utf8.DecodeRuneInString(g.Text); n > 0 {
			prev = text.Upright(r, orient)
		}
		up[i] = prev
		if prev {
			ups++
		}
	}
	turned := func() *Fragment {
		f.X, f.Y = px+lh/2-lw/2, py+lw/2-lh/2
		f.Transform = []css.Transform{{Kind: "rotate", Deg: 90}}
		return f
	}
	if ups == 0 {
		return []*Fragment{turned()}
	}
	stand := *f
	stand.X, stand.Y, stand.W, stand.H = px, py, lh, lw
	stand.Children, stand.Transform = nil, nil
	st := t.subset(func(i int) bool { return up[i] })
	st.Baseline, st.Decoration, st.Width = 0, 0, lh
	k := 0
	for i, g := range t.Glyphs {
		if !up[i] {
			continue
		}
		end := t.Width
		if i+1 < len(t.Glyphs) {
			end = t.Glyphs[i+1].X
		}
		adv := end - g.X
		base := adv * 0.88
		if fc := t.faceOf(i); fc != nil {
			if m := fc.Metrics(t.Size); m.Ascent+m.Descent > 0 {
				base = adv * m.Ascent / (m.Ascent + m.Descent)
			}
		}
		w := adv
		if fc := t.faceOf(i); fc != nil && fc.Upem() > 0 {
			w = fc.Advance(g.GID) * t.Size / fc.Upem()
		}
		st.Glyphs[k].X = (lh - w) / 2
		st.Glyphs[k].Y = g.X + base
		k++
	}
	stand.Text = st
	if ups == len(t.Glyphs) {
		return []*Fragment{&stand}
	}
	t2 := t.subset(func(i int) bool { return !up[i] })
	t2.Decoration = 0
	f.Text = t2
	return []*Fragment{turned(), &stand}
}
