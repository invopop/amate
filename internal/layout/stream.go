package layout

import (
	"context"

	"github.com/invopop/merino/internal/css"
	"github.com/invopop/merino/internal/text"
	"golang.org/x/net/html"
)

// Streaming
//
// A long document need not keep its whole fragment tree until the end.
// While laying out, the containers being filled form a stack of open
// frames. At a safe point (after a block child or a table row has been
// attached), everything laid out so far hangs off those frames, so a page
// the flow has left behind (by a page of lag, as a block may still be
// moved to the next page) is final: it is handed to the sink to be
// painted, and the fragments that end on it are dropped.
//
// What could still change an earlier page rules streaming out for the
// whole document, which then lays out as usual: top and bottom page
// floats, footnotes, columns, cross-references to page numbers, absolutely
// or relatively positioned boxes, and side floats outside cells, flex and
// grid items and inline blocks (they are attached when their formatting
// context ends). Margin boxes need the page count and running strings, so
// the sink paints a page's body and the margin boxes come at the end.

// Sink receives each page whose body is final while layout goes on. The
// page carries its content (a view of the open containers) and the
// fragments pinned to it; Page.Streamed is set on it.
type Sink func(p *Page, pinned []*Fragment)

// Streaming lays the document out like Layout, handing each page to
// sink as soon as its body is final when the document allows it (see
// above). The pages handed out are marked Streamed in the result, whose
// fragment tree no longer holds their content; their margin boxes and
// overlays are still in the result.
func Streaming(ctx context.Context, doc *html.Node, res *css.Resolver, fonts *text.Fonts, images ImageLoader, lang string, sink Sink) (out *Result, err error) {
	defer func() {
		if r := recover(); r != nil {
			c, ok := r.(cancelled)
			if !ok {
				panic(r)
			}
			out, err = nil, c.err
		}
	}()
	return layoutDocStream(ctx, doc, res, fonts, images, lang, sink), nil
}

// frame is a container being filled.
type frame struct {
	box  *Box
	frag *Fragment
	// flow frames attach their children as they go (block containers in
	// block mode, tables); any other frame on the stack holds its content
	// back until it ends, so no page is final while it is open.
	flow bool
	// busy counts the regions where the frame's newest content is not
	// attached yet or may still move (inline layout, an atomic child, a
	// table row being laid out).
	busy int
	// restartPending marks a box with a top edge whose first content may
	// still turn out to be on the next page, which lays the box out again
	// from there.
	restartPending bool
	// y reports a block container's top once resolved.
	y func() (float64, bool)
	// groups lists a table's row group fragments, attached at its end.
	groups func() []*Fragment
}

// prunedInfo is what a frame's fragment lost to flushed pages.
type prunedInfo struct {
	firstContent float64 // first line, text or image among the dropped children (-1: none)
	top          float64 // top of the first dropped child
}

func (d *Doc) pushFrame(b *Box, flow bool) *frame {
	if d.stream == nil {
		return nil
	}
	fr := &frame{box: b, flow: flow}
	d.frames = append(d.frames, fr)
	return fr
}

func (d *Doc) popFrame(fr *frame) {
	if fr != nil {
		d.frames = d.frames[:len(d.frames)-1]
	}
}

// safePoint flushes the pages the flow at y has left behind, when every
// open frame has its content attached.
func (d *Doc) safePoint(pg *pager, y float64) {
	if d.stream == nil || pg == nil || pg.seq == nil || pg.cols != nil {
		return
	}
	for _, fr := range d.frames {
		if !fr.flow || fr.busy > 0 || fr.restartPending || fr.frag == nil {
			return
		}
	}
	for k := pg.seq.pageOf(y); d.flushed < k-1; d.flushed++ {
		d.flushPage(d.flushed)
	}
}

// flushPage paints page j through the sink and drops the fragments that
// end on it.
func (d *Doc) flushPage(j int) {
	seq := d.seq
	st := seq.styles[j]
	bottom := seq.tops[j+1]

	// A view of the open containers: each frame's fragment gets the next
	// one (a table its row groups) as its last child, and extends past the
	// page, as it does once finished.
	type saved struct {
		f    *Fragment
		n    int
		y, h float64
	}
	var undo []saved
	open := func(f *Fragment, y float64) {
		undo = append(undo, saved{f, len(f.Children), f.Y, f.H})
		f.Y = y
		f.H = 1e9
	}
	for i, fr := range d.frames {
		y := fr.frag.Y
		if fr.y != nil {
			if by, ok := fr.y(); ok {
				y = by
			}
		}
		open(fr.frag, y)
		if fr.groups != nil {
			for _, g := range fr.groups() {
				gy := g.Y
				if len(g.Children) > 0 {
					gy = g.Children[0].Y
				}
				if pi, ok := d.pruned[g]; ok {
					gy = pi.top
				}
				open(g, gy)
				fr.frag.Children = append(fr.frag.Children, g)
			}
		}
		if i+1 < len(d.frames) {
			fr.frag.Children = append(fr.frag.Children, d.frames[i+1].frag)
		}
	}
	root := d.frames[0].frag
	p := &Page{Index: j, W: st.Width, H: st.Height, Margins: st.Insets(), OffsetY: seq.tops[j],
		Content: []*Fragment{root}, Style: st.Style, PageStyle: st, Streamed: true}
	if st.Style != nil && st.Style.BackgroundImage != "" && d.images != nil {
		p.BgImage = d.images(st.Style.BackgroundImage)
	}
	d.stream(p, pinnedIn(root, j))
	for i := len(undo) - 1; i >= 0; i-- {
		u := undo[i]
		u.f.Children = u.f.Children[:u.n]
		u.f.Y, u.f.H = u.y, u.h
	}

	// Drop what ends on the page.
	prune := func(f *Fragment) {
		keep := f.Children[:0]
		var dropped []*Fragment
		for _, c := range f.Children {
			if subtreeBottom(c) <= bottom+0.01 && (!c.Pinned || c.Page <= j) {
				dropped = append(dropped, c)
				continue
			}
			keep = append(keep, c)
		}
		if len(dropped) == 0 {
			return
		}
		// Clear the tail so the dropped fragments can be collected.
		for i := len(keep); i < len(f.Children); i++ {
			f.Children[i] = nil
		}
		f.Children = keep
		pi, ok := d.pruned[f]
		if !ok {
			pi = prunedInfo{firstContent: -1, top: dropped[0].Y}
		}
		for _, c := range dropped {
			if fc := firstContentY(c); fc >= 0 && (pi.firstContent < 0 || fc < pi.firstContent) {
				pi.firstContent = fc
			}
			pi.top = minf(pi.top, c.Y)
			d.notePruned(c)
		}
		d.pruned[f] = pi
	}
	for _, fr := range d.frames {
		prune(fr.frag)
		if fr.groups != nil {
			for _, g := range fr.groups() {
				prune(g)
			}
		}
	}
}

// notePruned keeps what the passes after layout need from a dropped
// subtree: its bottom (the page count) and the tops of the boxes that set
// strings, counters or page groups.
func (d *Doc) notePruned(f *Fragment) {
	d.prunedBottom = maxf(d.prunedBottom, f.Y+f.H)
	if b := f.Box; b != nil && b.Kind != TextBox {
		st := b.Style
		if len(st.StringSet) > 0 || b.CounterVals != nil || len(st.CounterReset) > 0 || len(st.CounterIncrement) > 0 || st.PageGroupStart {
			if y, ok := d.prunedTops[b]; !ok || f.Y < y {
				d.prunedTops[b] = f.Y
			}
		}
	}
	for _, c := range f.Children {
		d.notePruned(c)
	}
}

// allTops is fragmentTops over the remaining tree and the dropped one.
func (d *Doc) allTops(root *Fragment) map[*Box]float64 {
	tops := fragmentTops(root)
	for b, y := range d.prunedTops {
		if t, ok := tops[b]; !ok || y < t {
			tops[b] = y
		}
	}
	return tops
}

// firstContent is firstContentY counting children dropped by streaming.
func (d *Doc) firstContent(f *Fragment) float64 {
	fc := firstContentY(f)
	if pi, ok := d.pruned[f]; ok && pi.firstContent >= 0 && (fc < 0 || pi.firstContent < fc) {
		fc = pi.firstContent
	}
	return fc
}

// subtreeBottom is the lowest edge in f's subtree.
func subtreeBottom(f *Fragment) float64 {
	b := f.Y + f.H
	for _, c := range f.Children {
		b = maxf(b, subtreeBottom(c))
	}
	return b
}

// pinnedIn lists the fragments pinned to page index n under f.
func pinnedIn(f *Fragment, n int) []*Fragment {
	if f.Pinned {
		if f.Page == n {
			return []*Fragment{f}
		}
		return nil
	}
	var out []*Fragment
	for _, c := range f.Children {
		out = append(out, pinnedIn(c, n)...)
	}
	return out
}

// streamable reports whether nothing in the document can change a page
// once the flow has left it (see the package comment above).
func streamable(root *Box) bool {
	ok := true
	var walk func(b *Box, contained bool)
	walk = func(b *Box, contained bool) {
		if !ok {
			return
		}
		if b.Kind == TextBox {
			if len(b.Pseudo) > 7 && b.Pseudo[:7] == "target:" {
				ok = false
			}
			return
		}
		st := b.Style
		switch {
		case b.Footnote != nil,
			st.Float == css.FloatTop, st.Float == css.FloatBottom, st.Float == css.FloatFootnote,
			st.PageFloat, st.ColumnFloat, st.FloatDeferPage >= 0,
			st.Position == css.PositionRelative,
			isMulticol(b),
			isSideFloat(st) && !contained:
			ok = false
			return
		}
		for _, ab := range b.Abs {
			if !ab.Fixed {
				ok = false
				return
			}
		}
		inner := contained || b.Kind == TableCellBox || b.Kind == FlexBox || b.Kind == GridBox || b.Kind == AtomicInlineBox
		for _, c := range b.Children {
			walk(c, inner)
		}
	}
	walk(root, false)
	return ok
}
