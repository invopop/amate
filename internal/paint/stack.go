package paint

import (
	"sort"

	"github.com/invopop/amate/internal/css"
	"github.com/invopop/amate/internal/layout"
)

// Painting order (CSS 2 Appendix E, CSS Positioned Layout §11): a
// stacking context paints its own background and borders, then the
// stacking contexts inside it with a negative z-index, then its
// in-flow content in tree order, then its positioned descendants with
// z-index auto or 0 in tree order, then those with a positive z-index.
// A positioned box with z-index auto paints as a layer of its own but
// leaves the stacking contexts inside it to its context. A layer keeps
// the overflow clips of the boxes between it and its context.

// layer is a box painted in a layer of its stacking context.
type layer struct {
	f     *layout.Fragment
	z     int
	clips []*layout.Fragment // clipping boxes between the context and f
}

// positioned reports whether a box takes part in z ordering: positioned,
// or a stacking context (an opaque-less, transformed or z-indexed flex or
// grid item paints in z order too).
func positioned(b *layout.Box) bool {
	if b == nil || b.Style == nil || b.Kind == layout.TextBox {
		return false
	}
	return b.Style.Position != css.PositionStatic || stacking(b)
}

// stacking reports whether a box starts a stacking context (the root
// one aside, which the painter knows by its fragment).
func stacking(b *layout.Box) bool {
	if b == nil || b.Style == nil || b.Kind == layout.TextBox {
		return false
	}
	st := b.Style
	switch {
	case st.ZIndexSet && st.Position != css.PositionStatic:
		return true
	case st.ZIndexSet && b.Parent != nil && (b.Parent.Kind == layout.FlexBox || b.Parent.Kind == layout.GridBox):
		return true
	case st.Position == css.PositionFixed:
		return true
	case st.Opacity < 1, len(st.Transform) > 0 && b.Kind != layout.InlineBox, st.Contain&(css.ContainPaint|css.ContainLayout) != 0:
		return true
	}
	return false
}

// clips reports whether a fragment clips its content.
func clips(f *layout.Fragment) bool {
	x, y := clipAxes(f)
	return x || y
}

// clipAxes reports the axes a fragment clips its content along: both
// for a scroll container (an axis hidden, scrolling or auto) and under
// paint containment, else those whose overflow is clip.
func clipAxes(f *layout.Fragment) (x, y bool) {
	if f.Box == nil || f.Box.Kind == layout.InlineBox || f.Text != nil {
		return false, false
	}
	st := f.Box.Style
	switch {
	case st.Contain&css.ContainPaint != 0:
		return true, true
	case st.Overflow == css.OverflowVisible:
		return false, false
	case st.Overflow != css.OverflowClip:
		return true, true
	}
	return st.OverflowX == css.OverflowClip, st.OverflowY == css.OverflowClip
}

// collect finds the layers of the stacking context ctx whose content f
// is, marking them to be skipped by the tree-order walk. A positioned
// box whose fragment sits under a containing block outside its stacking
// context (an absolutely positioned child of a translucent box, say)
// belongs to that context all the same: it waits in pending for it.
func (pt *Painter) collect(f *layout.Fragment, ctx *layout.Box, cl []*layout.Fragment, out *[]layer, owners *[]*layout.Box) {
	for _, c := range f.Children {
		if c.Text != nil {
			continue
		}
		inner := cl
		if clips(c) {
			inner = append(append([]*layout.Fragment(nil), cl...), c)
		}
		if !c.IsLine && positioned(c.Box) {
			z := 0
			if c.Box.Style.ZIndexSet {
				z = c.Box.Style.ZIndex
			}
			l := layer{f: c, z: z, clips: cl}
			if owner := pt.contextOf(c.Box); owner != nil && owner != ctx {
				pt.pending[owner] = append(pt.pending[owner], l)
				*owners = append(*owners, owner)
			} else {
				*out = insertLayer(*out, l)
			}
			pt.deferred[c] = true
			if !stacking(c.Box) {
				pt.collect(c, ctx, inner, out, owners)
			}
			continue
		}
		pt.collect(c, ctx, inner, out, owners)
	}
}

// insertLayer adds a layer in tree order: a piece of a box that goes on
// in another column or page comes right after the box's other pieces,
// before the positioned boxes inside it.
func insertLayer(ls []layer, l layer) []layer {
	for i := len(ls) - 1; i >= 0; i-- {
		if ls[i].f.Box == l.f.Box {
			ls = append(ls, layer{})
			copy(ls[i+2:], ls[i+1:])
			ls[i+1] = l
			return ls
		}
	}
	return append(ls, l)
}

// contextOf is the box of the stacking context b paints in, nil when
// its ancestry does not reach the root (anonymous table parts).
func (pt *Painter) contextOf(b *layout.Box) *layout.Box {
	if pt.root == nil || pt.root.Box == nil {
		return nil
	}
	for p := b.Parent; p != nil; p = p.Parent {
		if p == pt.root.Box || stacking(p) {
			return p
		}
	}
	return nil
}

// children paints the content of f: in tree order, or, when f starts a
// stacking context, in its layers.
func (pt *Painter) children(f *layout.Fragment, context bool) {
	if !context || f.Box == nil {
		for _, c := range f.Children {
			pt.fragment(c)
		}
		return
	}
	var ls []layer
	var owners []*layout.Box
	pt.collect(f, f.Box, nil, &ls, &owners)
	ls = append(ls, pt.pending[f.Box]...)
	delete(pt.pending, f.Box)
	if len(ls) == 0 && len(owners) == 0 {
		for _, c := range f.Children {
			pt.fragment(c)
		}
		return
	}
	sort.SliceStable(ls, func(i, j int) bool { return ls[i].z < ls[j].z })
	i := 0
	for ; i < len(ls) && ls[i].z < 0; i++ {
		pt.layer(ls[i])
	}
	for _, c := range f.Children {
		pt.fragment(c)
	}
	for ; i < len(ls); i++ {
		pt.layer(ls[i])
	}
	// Layers whose context did not paint here (it is on another page,
	// or not under f after all) paint with this one.
	var rest []layer
	for _, o := range owners {
		rest = append(rest, pt.pending[o]...)
		delete(pt.pending, o)
	}
	sort.SliceStable(rest, func(i, j int) bool { return rest[i].z < rest[j].z })
	for _, l := range rest {
		pt.layer(l)
	}
	for _, l := range append(ls, rest...) {
		delete(pt.deferred, l.f)
	}
}

// layer paints one layer under the clips of the boxes it is inside.
func (pt *Painter) layer(l layer) {
	if len(l.clips) > 0 {
		pt.page.Save()
		bounds := pt.bounds
		defer func() {
			pt.page.Restore()
			pt.bounds = bounds
		}()
		for _, c := range l.clips {
			pt.clip(c)
		}
	}
	pt.deferred[l.f] = false
	pt.fragment(l.f)
	pt.deferred[l.f] = true
}

// clip clips to the padding box of a fragment.
func (pt *Painter) clip(f *layout.Fragment) {
	st := f.Box.Style
	x, y := f.X+st.BorderWidth(css.Left), f.Y+st.BorderWidth(css.Top)
	w, h := f.W-st.BorderWidth(css.Left)-st.BorderWidth(css.Right), f.H-st.BorderWidth(css.Top)-st.BorderWidth(css.Bottom)
	// An axis left unclipped reaches far beyond the page.
	const far = 1e6
	cx, cy := clipAxes(f)
	if !cx {
		x, w = x-far, w+2*far
	}
	if !cy {
		y, h = y-far, h+2*far
	}
	pt.page.ClipRect(x, y, w, h)
	r := [4]float64{x, y, x + w, y + h}
	if b := pt.bounds; b != nil {
		r = [4]float64{max(r[0], b[0]), max(r[1], b[1]), min(r[2], b[2]), min(r[3], b[3])}
	}
	pt.bounds = &r
}

// inBounds reports whether f reaches into the clip in force: a box lying
// wholly outside it paints nothing, so its background is not drawn at
// all (rasterisers let a fill just past a clip's edge tint the pixels
// along it).
func (pt *Painter) inBounds(f *layout.Fragment) bool {
	b := pt.bounds
	if b == nil {
		return true
	}
	const eps = 0.01
	return f.X < b[2]-eps && f.X+f.W > b[0]+eps && f.Y < b[3]-eps && f.Y+f.H > b[1]+eps
}
