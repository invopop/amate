package layout

import "github.com/invopop/amate/internal/css"

// The static position of an absolutely positioned box (CSS 2.1 §10.3.7,
// §10.6.4): where its top-left margin edge would have been had it stayed
// in flow. An inset left auto on both sides of an axis puts the box
// there. It is read off the laid-out fragments of the box it follows
// (Box.After) once its containing block is laid out, so every later
// move of the content (flex and table alignment, columns) is included:
// a box that was inline-level stands right after that box on its line,
// a block-level one below it, at the start of its parent's content; a
// child of a flex or grid container at the start of the container.

// placed is a fragment and the line it sits on, if any.
type placed struct {
	f, line *Fragment
}

// placements maps every box under root to its fragments, in order.
func placements(root *Fragment) map[*Box][]placed {
	out := map[*Box][]placed{}
	var walk func(f, line *Fragment)
	walk = func(f, line *Fragment) {
		if f.IsLine {
			line = f
		}
		if f.Box != nil && !f.IsLine {
			out[f.Box] = append(out[f.Box], placed{f, line})
		}
		for _, c := range f.Children {
			walk(c, line)
		}
	}
	walk(root, nil)
	return out
}

// before is the in-flow box before b among its parent's children,
// stepping out of an anonymous wrapper at its start.
func before(b *Box) *Box {
	for b != nil && b.Parent != nil {
		kids := b.Parent.Children
		for i, c := range kids {
			if c == b {
				if i > 0 {
					return kids[i-1]
				}
				break
			}
		}
		if !b.Parent.Anonymous {
			return nil
		}
		b = b.Parent
	}
	return nil
}

// staticPosition is the static position of ab, false when the boxes it
// is placed by have no fragment under the containing block.
func staticPosition(ab *Box, at map[*Box][]placed) (x, y float64, ok bool) {
	if p := ab.Parent; p != nil && (p.Kind == FlexBox || p.Kind == GridBox) {
		// A child of a flex container stands as if it were the only
		// item, at the start of the content (CSS Flexbox §4.1); one of a
		// grid container in a grid area of its padding box (CSS Grid
		// §9.2).
		x, y, ok = contentStart(p, at)
		if ok && p.Kind == GridBox {
			e := resolveEdges(p.Style, at[p][0].f.W)
			x, y = x-e.padding[css.Left], y-e.padding[css.Top]
		}
		return x, y, ok
	}
	inline := ab.Style != nil && ab.Style.Inline
	for p := ab.After; p != nil; p = before(p) {
		ps := at[p]
		if len(ps) == 0 {
			continue
		}
		last := ps[len(ps)-1]
		cx, _, found := contentStart(ab.Parent, at)
		switch {
		case inline && last.line != nil:
			return last.f.X + last.f.W, last.line.Y, true
		case last.line != nil:
			if !found {
				cx = last.line.X
			}
			return cx, last.line.Y + last.line.H, true
		default:
			e := resolveEdges(p.Style, last.f.W)
			if !found {
				cx = last.f.X - e.margin[css.Left]
			}
			return cx, last.f.Y + last.f.H + e.margin[css.Bottom], true
		}
	}
	// First in its parent: at the start of the parent's content, on its
	// first line when an inline-level box opens it.
	x, y, ok = contentStart(ab.Parent, at)
	if ok && inline {
		for _, c := range ab.Parent.Children {
			if ps := at[c]; len(ps) > 0 && ps[0].line != nil {
				return ps[0].line.X, ps[0].line.Y, true
			}
		}
	}
	return x, y, ok
}

// contentStart is the top-left corner of the content of b's first
// fragment.
func contentStart(b *Box, at map[*Box][]placed) (x, y float64, ok bool) {
	if b == nil || len(at[b]) == 0 || b.Style == nil {
		return 0, 0, false
	}
	f := at[b][0].f
	e := resolveEdges(b.Style, f.W)
	if b.Kind == InlineBox {
		return f.X + e.border[css.Left] + e.padding[css.Left], f.Y, true
	}
	return f.X + e.border[css.Left] + e.padding[css.Left], f.Y + e.border[css.Top] + e.padding[css.Top], true
}
