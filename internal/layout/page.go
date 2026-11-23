package layout

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"golang.org/x/net/html"

	"github.com/invopop/amate/internal/css"
	"github.com/invopop/amate/internal/text"
)

// Result is the output of a layout run.
type Result struct {
	Pages     []*Page
	PageStyle *css.PageStyle
	Root      *Fragment
	pinned    map[int][]*Fragment // page index → fragments pinned to it (PinnedOn)
}

// Layout lays the document out on pages. Cross-references to page
// numbers (target-counter) need the layout they refer to, so a document
// using them is laid out twice, the second time with the numbers filled
// in.
func Layout(ctx context.Context, doc *html.Node, res *css.Resolver, fonts *text.Fonts, images ImageLoader, lang string) (out *Result, err error) {
	defer func() {
		if r := recover(); r != nil {
			c, ok := r.(cancelled)
			if !ok {
				panic(r)
			}
			out, err = nil, c.err
		}
	}()
	return layoutDocStream(ctx, doc, res, fonts, images, lang, nil), nil
}

// cancelled unwinds the layout when its context ends or the document
// passes MaxPages.
type cancelled struct{ err error }

// MaxPages bounds a document's length. Sixteen times the longest
// document measured (a 30,000-row table, 613 pages), it stops a box
// billions of points tall from making a page for every page height on
// the way down.
const MaxPages = 10000

var errTooManyPages = fmt.Errorf("the document is longer than %d pages", MaxPages)

// checkCtx stops the layout when its context has ended.
func (d *Doc) checkCtx() {
	if d.ctx != nil {
		if err := d.ctx.Err(); err != nil {
			panic(cancelled{err})
		}
	}
}

func layoutDocStream(ctx context.Context, doc *html.Node, res *css.Resolver, fonts *text.Fonts, images ImageLoader, lang string, sink Sink) *Result {
	res.Metrics = fontUnits(fonts)
	units := controlUnits(fonts, res)
	ps := res.Page()
	targets := map[string]string{}
	var (
		d        *Doc
		seq      *pageSeq
		rootFrag *Fragment
		pages    int
	)
	plan := newFloatPlan()
	for pass := 0; pass < 6; pass++ {
		plan.frozen = pass == 5
		root, running := buildTree(doc, res, images, targets, units)
		ids := assignCounters(root)
		for _, rb := range running {
			assignCounters(rb)
		}
		d = &Doc{ctx: ctx, fonts: fonts, res: res, page: ps, root: root, running: running, lang: lang,
			counters: map[string]int{}, fnPage: map[int][]*Fragment{}, floats: plan, boxMax: -1, forcedTo: -1,
			lineHeight12: res.Quirk("line-height-12")}
		d.images = images
		if sink != nil && pass == 0 && streamable(root) {
			d.stream = sink
			d.pruned = map[*Fragment]prunedInfo{}
			d.prunedTops = map[*Box]float64{}
		}
		seq = newPageSeq(d)
		d.seq = seq
		// The flow keeps the width of the first page's content box (left
		// and right pages mirror their margins; the width stays).
		first := seq.styles[0]
		d.cw = first.AreaWidth()
		d.ch = first.AreaHeight()
		pg := &pager{seq: seq}
		// The margin at the top of the first page collapses with the page
		// margin unless a top margin box with content sits above it (measured).
		P := &margins{top: true, limit: pg.topLimit(0)}
		fl := &floatCtx{}
		rootFrag = d.layoutBlockBox(root, 0, 0, d.cw, d.ch, true, fl, pg, P, layoutOpts{forceW: -1, forceH: -1})
		bottom := rootFrag.Y + rootFrag.H
		// Floats placed directly in the page's formatting context (the root
		// and body are not BFC roots of their own) are painted with the root.
		rootFrag.Children = append(rootFrag.Children, fl.frags...)
		rootFrag.Children = append(rootFrag.Children, d.pinned...)
		bottom = maxf(maxf(bottom, deepestBottom(rootFrag)), d.prunedBottom)
		// A point of overhang does not make a page.
		pages = seq.pageOf(maxf(bottom-1, 0)) + 1
		d.pages = pages
		tops := d.allTops(rootFrag)
		d.pageNumbers = pageNumbers(root, tops, seq, pages)
		d.strings = stringAssignments(doc, res, root, tops, seq)
		again := resolveTargetPages(root, ids, tops, seq, d.pageNumbers, targets)
		if plan.changed {
			// A top float asked for space at the top of its page or column:
			// lay out again with that space kept free.
			plan.changed = false
			again = true
		}
		if !again || d.flushed > 0 {
			// A streamed document takes one pass (streamable rules out
			// what would ask for another).
			break
		}
	}
	d.counters["pages"] = pages
	relativeOffsets(rootFrag, d.cw, d.ch, true)
	d.counterPages = counterAssignments(d.root, d.allTops(rootFrag), seq)
	extents(rootFrag)

	out := &Result{PageStyle: ps, Root: rootFrag}
	for n := 0; n < pages; n++ {
		st := seq.styles[n]
		p := &Page{Index: n, W: st.Width, H: st.Height, Margins: st.Insets(), OffsetY: seq.tops[n]}
		p.Content = []*Fragment{rootFrag}
		p.Streamed = n < d.flushed
		p.Style = st.Style
		p.PageStyle = st
		if st.Style != nil && st.Style.BackgroundImage != "" && images != nil {
			p.BgImage = images(st.Style.BackgroundImage)
		}
		d.curPage = n
		d.counters["page"] = d.pageNumbers[n]
		for _, op := range st.Counters {
			if op.Name != "page" {
				if d.pageCtx == nil {
					d.pageCtx = map[string]int{}
				}
				d.pageCtx[op.Name] += op.Value
			}
		}
		p.MarginBox = d.layoutMarginBoxes(st)
		// Fixed boxes repeat on every page, placed against its page area.
		for _, ab := range d.root.Abs {
			if !ab.Fixed {
				continue
			}
			f := d.placeAbs(ab, 0, 0, st.AreaWidth(), st.AreaHeight(), nil, nil)
			shiftFragment(f, st.Inset(css.Left), st.Inset(css.Top))
			relativeOffsets(f, f.W, f.H, true)
			p.MarginBox = append(p.MarginBox, f)
		}
		p.Overlay = d.layoutOverlay(st)
		out.Pages = append(out.Pages, p)
	}
	return out
}

// relativeOffsets shifts relatively positioned boxes by their insets once
// layout is done, since the offsets do not affect it (CSS 2.1 §9.4.3): a
// block moves with its subtree; inline-level content moves with its
// relatively positioned inline ancestors (a line holds its inlines and
// text flat). cbW and cbH are the containing block's size for
// percentages, cbH counting only when known.
func relativeOffsets(f *Fragment, cbW, cbH float64, cbHKnown bool) {
	for _, c := range f.Children {
		w, h, known := cbW, cbH, cbHKnown
		if f.IsLine && c.Box != nil {
			start := c.Box
			if c.Box.Kind != InlineBox && c.Box.Kind != TextBox {
				start = c.Box.Parent
			}
			if dx, dy := inlineOffsets(start, cbW, cbH, cbHKnown); dx != 0 || dy != 0 {
				shiftFragment(c, dx, dy)
			}
		}
		if c.Box != nil && c.Text == nil && !c.IsLine && !c.Box.Anonymous && c.Box.Kind != TextBox && c.Box.Kind != InlineBox {
			st := c.Box.Style
			if st.Position == css.PositionRelative {
				if dx, dy := relativeOffset(st, cbW, cbH, cbHKnown); dx != 0 || dy != 0 {
					shiftFragment(c, dx, dy)
				}
			}
			e := resolveEdges(st, cbW)
			w, h = c.W-e.bpHorizontal(), c.H-e.bpVertical()
			known = st.Height.K == css.Length || (st.Height.IsPercent() && cbHKnown)
		}
		relativeOffsets(c, w, h, known)
	}
}

// inlineOffsets sums the relative offsets of b and its inline ancestors
// up to the block container.
func inlineOffsets(b *Box, cbW, cbH float64, cbHKnown bool) (dx, dy float64) {
	for ; b != nil && (b.Kind == InlineBox || b.Kind == TextBox); b = b.Parent {
		if b.Kind == InlineBox && b.Style.Position == css.PositionRelative {
			x, y := relativeOffset(b.Style, cbW, cbH, cbHKnown)
			dx, dy = dx+x, dy+y
		}
	}
	return dx, dy
}

// relativeOffset resolves a relatively positioned box's insets: left wins
// over right and top over bottom; a percentage top or bottom against an
// unknown containing block height is auto.
func relativeOffset(st *css.Style, cbW, cbH float64, cbHKnown bool) (dx, dy float64) {
	switch {
	case !st.Left.IsAuto():
		dx = st.Left.Resolve(cbW, 0)
	case !st.Right.IsAuto():
		dx = -st.Right.Resolve(cbW, 0)
	}
	switch {
	case !st.Top.IsAuto() && (!st.Top.IsPercent() || cbHKnown):
		dy = st.Top.Resolve(cbH, 0)
	case !st.Bottom.IsAuto() && (!st.Bottom.IsPercent() || cbHKnown):
		dy = -st.Bottom.Resolve(cbH, 0)
	}
	return dx, dy
}

// PageIndexOf returns the index of the page holding strip position y.
func (r *Result) PageIndexOf(y float64) int {
	i := sort.Search(len(r.Pages), func(k int) bool { return r.Pages[k].OffsetY > y+1e-7 }) - 1
	if i < 0 {
		return 0
	}
	return i
}

// fragmentTops maps each box to the strip position of its first
// fragment.
func fragmentTops(root *Fragment) map[*Box]float64 {
	tops := map[*Box]float64{}
	var walk func(f *Fragment)
	walk = func(f *Fragment) {
		if f.Box != nil {
			if y, ok := tops[f.Box]; !ok || f.Y < y {
				tops[f.Box] = f.Y
			}
		}
		for _, c := range f.Children {
			walk(c)
		}
	}
	walk(root)
	return tops
}

// pageNumbers gives each page its page counter: each page adds the
// increment its @page rules give the page counter (1 without one), and
// an element's counter-reset: page sets the value on the page it starts.
func pageNumbers(root *Box, tops map[*Box]float64, seq *pageSeq, pages int) []int {
	resets := map[int]int{}
	var walk func(b *Box)
	walk = func(b *Box) {
		for _, op := range b.Style.CounterReset {
			if op.Name != "page" || b.Kind == TextBox || b.Anonymous {
				continue
			}
			if y, ok := tops[b]; ok {
				resets[seq.pageOf(y)] = op.Value
			}
		}
		for _, c := range b.Children {
			walk(c)
		}
	}
	walk(root)
	seq.ensure(pages - 1)
	nums := make([]int, pages)
	cur := 0
	for i := range nums {
		inc := 1
		for _, op := range seq.styles[i].Counters {
			if op.Name == "page" {
				inc = op.Value
			}
		}
		cur += inc
		if v, ok := resets[i]; ok {
			cur = v
		}
		nums[i] = cur
	}
	return nums
}

// stringAssignments collects the string-set assignments by name in
// document order with the page each one lands on. The <title> element
// has no box; its assignment applies from the first page.
func stringAssignments(doc *html.Node, res *css.Resolver, root *Box, tops map[*Box]float64, seq *pageSeq) map[string][]stringAssign {
	out := map[string][]stringAssign{}
	var findTitle func(n *html.Node) *html.Node
	findTitle = func(n *html.Node) *html.Node {
		if n.Type == html.ElementNode && n.Data == "title" {
			return n
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if t := findTitle(c); t != nil {
				return t
			}
		}
		return nil
	}
	if t := findTitle(doc); t != nil {
		for _, ss := range res.Style(t).StringSet {
			out[ss.Name] = append(out[ss.Name], stringAssign{0, contentValue(&Box{Node: t}, ss.Content, nil)})
		}
	}
	var walk func(b *Box)
	walk = func(b *Box) {
		// Text and anonymous boxes share their element's style; only the
		// element itself assigns.
		if b.Kind != TextBox && !b.Anonymous && len(b.Style.StringSet) > 0 {
			if y, ok := tops[b]; ok {
				page := seq.pageOf(y)
				for i, ss := range b.Style.StringSet {
					v := ""
					if i < len(b.Strings) {
						v = b.Strings[i]
					}
					out[ss.Name] = append(out[ss.Name], stringAssign{page, v})
				}
			}
		}
		for _, c := range b.Children {
			walk(c)
		}
	}
	walk(root)
	return out
}

// extents fills every fragment's SubTop and SubBottom from its own box
// and its descendants'.
func extents(f *Fragment) (lo, hi float64) {
	lo, hi = f.Y, f.Y+f.H
	for _, c := range f.Children {
		clo, chi := extents(c)
		lo, hi = minf(lo, clo), maxf(hi, chi)
	}
	f.SubTop, f.SubBottom = lo, hi
	return lo, hi
}

// PinnedOn lists the fragments pinned to page index n anywhere under the
// result's root, in document order.
func (r *Result) PinnedOn(n int) []*Fragment {
	if r.pinned == nil {
		r.pinned = map[int][]*Fragment{}
		var walk func(f *Fragment)
		walk = func(f *Fragment) {
			if f.Pinned {
				r.pinned[f.Page] = append(r.pinned[f.Page], f)
				return
			}
			for _, c := range f.Children {
				walk(c)
			}
		}
		walk(r.Root)
	}
	return r.pinned[n]
}

// counterAssignments lists the element counters' resets and increments
// by the page their box starts on, in document order.
func counterAssignments(root *Box, tops map[*Box]float64, seq *pageSeq) map[string][]counterAssign {
	out := map[string][]counterAssign{}
	var walk func(b *Box)
	walk = func(b *Box) {
		if b.CounterVals != nil {
			if y, ok := tops[b]; ok {
				page := seq.pageOf(y)
				for name, v := range b.CounterVals {
					out[name] = append(out[name], counterAssign{page, v})
				}
			}
		}
		for _, c := range b.Children {
			walk(c)
		}
	}
	walk(root)
	return out
}

// resolveTargetPages fills targets with the page numbers that
// target-counter(…, page) references point at and reports whether any
// changed, which calls for another layout pass.
func resolveTargetPages(root *Box, ids map[string]*Box, tops map[*Box]float64, seq *pageSeq, nums []int, targets map[string]string) bool {
	changed := false
	var walk func(b *Box)
	walk = func(b *Box) {
		if b.Kind == TextBox && strings.HasPrefix(b.Pseudo, "target:page:") {
			parts := strings.SplitN(strings.TrimPrefix(b.Pseudo, "target:page:"), ":", 2)
			if len(parts) == 2 {
				if tb := ids[parts[1]]; tb != nil {
					if y, ok := tops[tb]; ok {
						if page := seq.pageOf(y); page < len(nums) {
							txt := formatCounter(nums[page], parts[0])
							key := "page:" + parts[0] + ":" + parts[1]
							if targets[key] != txt {
								targets[key] = txt
								changed = true
							}
						}
					}
				}
			}
		}
		for _, c := range b.Children {
			walk(c)
		}
	}
	walk(root)
	return changed
}

// pageSeq is the sequence of pages the flow is cut into. Pages are
// materialised in order as layout reaches them, each with the @page
// context its name and pseudo-classes select, so their content heights
// can differ; tops[i] is the strip position where page i starts.
type pageSeq struct {
	d        *Doc
	tops     []float64
	styles   []*css.PageStyle
	names    []string
	blanks   []bool
	reserves []float64 // space bottom page floats took on each page
	topRes   []float64 // space top page floats took on each page
	// state for the pages still to come
	curName   string
	nextFirst bool
	nextBlank bool
}

func newPageSeq(d *Doc) *pageSeq {
	// The first page is the one the document's content starts on, so
	// the flow takes its size.
	s := &pageSeq{d: d, tops: []float64{0}, nextFirst: true, curName: startPage(d.root)}
	s.materialise()
	return s
}

func (s *pageSeq) materialise() {
	s.d.checkCtx()
	n := len(s.styles)
	if n >= MaxPages {
		panic(cancelled{errTooManyPages})
	}
	sel := css.PageSelector{Name: s.curName, First: s.nextFirst, Blank: s.nextBlank, Left: n%2 == 1, Right: n%2 == 0}
	ps := s.d.res.PageFor(sel)
	h := ps.AreaHeight()
	if h < 1 {
		h = 1
	}
	s.styles = append(s.styles, ps)
	s.names = append(s.names, s.curName)
	s.blanks = append(s.blanks, s.nextBlank)
	s.reserves = append(s.reserves, s.d.floats.pageBot[n])
	s.topRes = append(s.topRes, s.d.floats.pageRes[n])
	s.tops = append(s.tops, s.tops[n]+h)
	s.nextFirst, s.nextBlank = false, false
}

// pageOf returns the page containing strip position y, materialising
// pages up to it.
func (s *pageSeq) pageOf(y float64) int {
	for s.tops[len(s.tops)-1] <= y+1e-7 {
		s.materialise()
	}
	i := sort.Search(len(s.tops), func(k int) bool { return s.tops[k] > y+1e-7 }) - 1
	if i < 0 {
		i = 0
	}
	return i
}

func (s *pageSeq) nameAt(y float64) string { return s.names[s.pageOf(y)] }

// ensure materialises pages up to and including i.
func (s *pageSeq) ensure(i int) {
	for len(s.styles) <= i {
		s.materialise()
	}
}

// truncate forgets page i and the pages after it, which hold nothing yet.
func (s *pageSeq) truncate(i int) {
	for len(s.styles) <= i {
		s.materialise()
	}
	s.styles, s.names, s.blanks, s.reserves, s.topRes, s.tops = s.styles[:i], s.names[:i], s.blanks[:i], s.reserves[:i], s.topRes[:i], s.tops[:i+1]
}

// restart continues the sequence from page i with a named page and, when
// first is set, as the start of a page group (its first page matches
// :first). An empty name is the default page.
func (s *pageSeq) restart(i int, name string, first bool) {
	s.truncate(i)
	s.curName = name
	// The document's first page always matches :first.
	s.nextFirst = first || i == 0
	s.materialise()
}

// reserveBottom keeps h points at the bottom of page i free of flow.
func (s *pageSeq) reserveBottom(i int, h float64) {
	for len(s.reserves) <= i {
		s.materialise()
	}
	s.reserves[i] += h
}

// reserveTop keeps h points at the top of page i free of flow.
func (s *pageSeq) reserveTop(i int, h float64) {
	for len(s.topRes) <= i {
		s.materialise()
	}
	s.topRes[i] += h
}

// parity moves the page top y to the next right (or left) page, marking
// the page skipped on the way as blank.
func (s *pageSeq) parity(y float64, right bool) float64 {
	i := s.pageOf(y)
	if (i%2 == 0) == right {
		return y
	}
	first := s.nextFirst
	s.truncate(i)
	s.nextBlank, s.nextFirst = true, false
	s.materialise()
	s.nextFirst = first
	return s.tops[i+1]
}

// deepestBottom finds the lowest fragment edge (lines moved to later
// pages can extend past their parent's computed height).
func deepestBottom(f *Fragment) float64 {
	if f.OutOfFlow || f.Pinned {
		// Floats and positioned boxes may hang off the page; they do not
		// make one.
		return 0
	}
	b := f.Y + f.H
	for _, c := range f.Children {
		b = maxf(b, deepestBottom(c))
	}
	return b
}

// marginArea returns the rectangle of a page margin box.
func (d *Doc) marginArea(ps *css.PageStyle, name string) (x, y, w, h float64, ok bool) {
	ml, mr, mt, mb := ps.Margin[css.Left], ps.Margin[css.Right], ps.Margin[css.Top], ps.Margin[css.Bottom]
	cw := ps.Width - ml - mr
	switch name {
	case "top":
		// The reference's shorthands for the centre boxes.
		return ml, 0, cw, mt, true
	case "bottom":
		return ml, ps.Height - mb, cw, mb, true
	case "left":
		return 0, mt, ml, ps.Height - mt - mb, true
	case "right":
		return ps.Width - mr, mt, mr, ps.Height - mt - mb, true
	case "top-left":
		return ml, 0, cw / 3, mt, true
	case "top-center":
		return ml, 0, cw, mt, true
	case "top-right":
		return ml + cw*2/3, 0, cw / 3, mt, true
	case "bottom-left":
		return ml, ps.Height - mb, cw / 3, mb, true
	case "bottom-center":
		return ml, ps.Height - mb, cw, mb, true
	case "bottom-right":
		return ml + cw*2/3, ps.Height - mb, cw / 3, mb, true
	case "top-left-corner":
		return 0, 0, ml, mt, true
	case "top-right-corner":
		return ps.Width - mr, 0, mr, mt, true
	case "bottom-left-corner":
		return 0, ps.Height - mb, ml, mb, true
	case "bottom-right-corner":
		return ps.Width - mr, ps.Height - mb, mr, mb, true
	case "left-top":
		return 0, mt, ml, (ps.Height - mt - mb) / 3, true
	case "left-middle":
		return 0, mt, ml, ps.Height - mt - mb, true
	case "left-bottom":
		return 0, ps.Height - mb - (ps.Height-mt-mb)/3, ml, (ps.Height - mt - mb) / 3, true
	case "right-top":
		return ps.Width - mr, mt, mr, (ps.Height - mt - mb) / 3, true
	case "right-middle":
		return ps.Width - mr, mt, mr, ps.Height - mt - mb, true
	case "right-bottom":
		return ps.Width - mr, ps.Height - mb - (ps.Height-mt-mb)/3, mr, (ps.Height - mt - mb) / 3, true
	}
	return 0, 0, 0, 0, false
}

// marginBoxOrder is the order the margin boxes paint in (CSS Paged
// Media, painting order): clockwise round the page from the top left
// corner. A box spanning a whole edge paints before that edge's others.
var marginBoxOrder = []string{
	"top", "top-left-corner", "top-left", "top-center", "top-right", "top-right-corner",
	"right", "right-top", "right-middle", "right-bottom",
	"bottom", "bottom-right-corner", "bottom-right", "bottom-center", "bottom-left", "bottom-left-corner",
	"left", "left-bottom", "left-middle", "left-top",
}

// layoutMarginBoxes lays out the page margin boxes for the current page
// counters, in page coordinates and painting order.
func (d *Doc) layoutMarginBoxes(ps *css.PageStyle) []*Fragment {
	var out []*Fragment
	shares := map[string][2]float64{}
	for _, edge := range []string{"top", "right", "bottom", "left"} {
		for name, s := range d.edgeShares(ps, edge) {
			shares[name] = s
		}
	}
	for _, name := range marginBoxOrder {
		mst, ok := ps.MarginBoxes[name]
		if !ok {
			continue
		}
		x, y, w, h, ok := d.marginArea(ps, name)
		if !ok || w <= 0.01 || h <= 0.01 {
			// A margin box without area shows nothing (measured: a page
			// with `margin: 0` draws no running header).
			continue
		}
		if s, ok := shares[name]; ok {
			if edge := edgeOf(name); edge == "top" || edge == "bottom" {
				x, w = s[0], s[1]
			} else {
				y, h = s[0], s[1]
			}
		}
		box := d.marginBoxContent(mst)
		if box == nil {
			continue
		}
		forceW := -1.0
		if edge := edgeOf(name); (edge == "top" || edge == "bottom") && edgeCount(ps, edge) == 1 {
			x, w, forceW = sizedMarginBox(ps, name, mst, x, w)
		}
		// A box's own text-align and vertical-align (CSS Paged Media
		// §7.2): left, center and right boxes align that way, side boxes
		// centre and sit at their top, middle or bottom, corner boxes
		// align towards the content.
		if box.Style.TextAlign == css.AlignStart {
			box.Style.TextAlign = marginBoxAlign(name)
		}
		if box.Style.VerticalAlign == css.VAlignBaseline {
			box.Style.VerticalAlign = marginBoxVAlign(name)
		}
		// Margins move the box's edges: a negative margin-right lets a
		// right-aligned running head reach into the margin (measured).
		e := resolveEdges(box.Style, w)
		if forceW < 0 {
			forceW = w - e.horizontal()
		}
		P := &margins{}
		frag := d.layoutBlockBox(box, x, y, w, h, true, nil, nil, P, layoutOpts{forceW: forceW, forceH: -1})
		// Vertical alignment inside the margin area: middle by default.
		total := frag.H + e.margin[css.Top] + e.margin[css.Bottom]
		dy := 0.0
		switch box.Style.VerticalAlign {
		case css.VAlignTop:
			dy = 0
		case css.VAlignBottom:
			dy = h - total
		default:
			dy = (h - total) / 2
		}
		if dy < 0 {
			dy = 0
		}
		// The box fills its area (its border and background too) and
		// vertical-align places the content inside it.
		shiftFragment(frag, 0, y+e.margin[css.Top]-frag.Y)
		for _, c := range frag.Children {
			shiftFragment(c, 0, dy)
		}
		frag.H = maxf(frag.H, h-e.margin[css.Top]-e.margin[css.Bottom])
		out = append(out, frag)
	}
	return out
}

// edgeNames are the margin boxes along an edge, from its start: the
// start box, the centre (or middle) box and the end box.
func edgeNames(edge string) [3]string {
	if edge == "left" || edge == "right" {
		return [3]string{edge + "-top", edge + "-middle", edge + "-bottom"}
	}
	return [3]string{edge + "-left", edge + "-center", edge + "-right"}
}

// generates reports whether a margin box style generates a box.
func generates(mst *css.Style) bool {
	return mst != nil && mst.ContentSet && len(mst.Content) > 0
}

// edgeCount is the number of an edge's margin boxes with content.
func edgeCount(ps *css.PageStyle, edge string) int {
	n := 0
	for _, name := range edgeNames(edge) {
		if generates(ps.MarginBoxes[name]) {
			n++
		}
	}
	return n
}

// sizedMarginBox applies the width of the only box along a top or
// bottom edge: a percentage refers to the page area's width, and the
// box keeps its place along the edge, a left box at the start, a right
// one at the end, a centre one in the middle. It returns the box's area
// and its content width, or -1 when the width is the area's. Margin
// boxes take no height of their own, and side boxes no width (measured).
func sizedMarginBox(ps *css.PageStyle, name string, mst *css.Style, x, w float64) (float64, float64, float64) {
	areaW := ps.Width - ps.Margin[css.Left] - ps.Margin[css.Right]
	if !fixedWidth(mst) {
		return x, w, -1
	}
	e := resolveEdges(mst, areaW)
	cw := mst.Width.Resolve(areaW, 0)
	if mst.BoxSizing == css.BorderBox {
		cw -= e.bpHorizontal()
	}
	cw = maxf(cw, 0)
	outer := cw + e.horizontal()
	switch {
	case strings.HasSuffix(name, "-right"):
		x += w - outer
	case strings.HasSuffix(name, "-center"):
		x += (w - outer) / 2
	}
	return x, outer, cw
}

// fixedWidth reports whether a margin box sets its width.
func fixedWidth(mst *css.Style) bool {
	switch mst.Width.K {
	case css.Auto, css.MaxContent, css.MinContent, css.FitContent:
		return false
	}
	return true
}

// edgeBox is a margin box as its edge shares out its length: its outer
// size along the edge at min-content and at max-content, and the size
// its width fixes (-1 when it has none).
type edgeBox struct {
	present        bool
	min, max, size float64
}

// edgeShares shares the length of a page edge among its margin boxes
// (CSS Paged Media 3 §6.3.2, measured), returning each box's start and
// length along the edge. A lone box takes the whole edge. Otherwise the
// boxes share it as the items of a flex line do: each starts at its
// max-content size and grows or shrinks in proportion to it, down to its
// min-content size at most. A centre box shares the edge with a box
// twice as large as the larger of the two beside it, and those two take
// equal halves of what it leaves. A box's width fixes its share along the
// top and bottom edges: the centre box's, or else the side box's, the
// centre box then taking what twice the larger leaves. Along the left and
// right edges a box counts its content height alone.
func (d *Doc) edgeShares(ps *css.PageStyle, edge string) map[string][2]float64 {
	names := edgeNames(edge)
	start, length := ps.Margin[css.Left], ps.Width-ps.Margin[css.Left]-ps.Margin[css.Right]
	vertical := edge == "left" || edge == "right"
	if vertical {
		start, length = ps.Margin[css.Top], ps.Height-ps.Margin[css.Top]-ps.Margin[css.Bottom]
	}
	bs := [3]edgeBox{{size: -1}, {size: -1}, {size: -1}}
	n := 0
	for i, name := range names {
		mst := ps.MarginBoxes[name]
		if !generates(mst) {
			continue
		}
		box := d.marginBoxContent(mst)
		if box == nil {
			continue
		}
		bs[i] = d.measureEdgeBox(ps, edge, mst, box, length)
		n++
	}
	out := map[string][2]float64{}
	if n <= 1 {
		for _, name := range names {
			out[name] = [2]float64{start, length}
		}
		return out
	}
	a, b, c := bs[0], bs[1], bs[2]
	if b.present {
		var mid float64
		switch {
		case b.size >= 0:
			mid = b.size
		case a.size >= 0 || c.size >= 0:
			mid = length - 2*maxf(a.fixedOrMax(), c.fixedOrMax())
		default:
			ac := edgeBox{min: 2 * maxf(a.min, c.min), max: 2 * maxf(a.max, c.max)}
			mid, _ = flexShares(length, b, ac)
		}
		side := (length - mid) / 2
		out[names[0]] = [2]float64{start, side}
		out[names[1]] = [2]float64{start + side, mid}
		out[names[2]] = [2]float64{start + side + mid, side}
		return out
	}
	var first, last float64
	switch {
	case a.size >= 0 && c.size >= 0:
		first, last = a.size, c.size
	case a.size >= 0:
		first, last = a.size, length-a.size
	case c.size >= 0:
		first, last = length-c.size, c.size
	default:
		first, last = flexShares(length, a, c)
	}
	out[names[0]] = [2]float64{start, first}
	out[names[2]] = [2]float64{start + length - last, last}
	return out
}

// fixedOrMax is the size a box's width fixes, or else its max-content
// size.
func (b edgeBox) fixedOrMax() float64 {
	if b.size >= 0 {
		return b.size
	}
	return b.max
}

// flexShares divides length between two boxes in proportion to their
// max-content sizes, neither going below its min-content size.
func flexShares(length float64, x, y edgeBox) (float64, float64) {
	if x.min+y.min >= length {
		return x.min, y.min
	}
	sx := length / 2
	if t := x.max + y.max; t > 0 {
		sx = length * x.max / t
	}
	sx = minf(maxf(sx, x.min), length-y.min)
	return sx, length - sx
}

// measureEdgeBox measures a margin box with content for edgeShares.
func (d *Doc) measureEdgeBox(ps *css.PageStyle, edge string, mst *css.Style, box *Box, length float64) edgeBox {
	if edge == "left" || edge == "right" {
		mw := ps.Margin[css.Left]
		if edge == "right" {
			mw = ps.Margin[css.Right]
		}
		e := resolveEdges(box.Style, mw)
		f := d.layoutBlockBox(box, 0, 0, mw, length, true, nil, nil, &margins{}, layoutOpts{forceW: maxf(mw-e.horizontal(), 0), forceH: -1})
		h := maxf(f.H-e.bpVertical(), 0)
		return edgeBox{present: true, min: h, max: h, size: -1}
	}
	e := resolveEdges(mst, length)
	m := e.margin[css.Left] + e.margin[css.Right]
	if fixedWidth(mst) {
		cw := mst.Width.Resolve(length, 0)
		if mst.BoxSizing == css.BorderBox {
			cw -= e.bpHorizontal()
		}
		s := maxf(cw, 0) + e.horizontal()
		return edgeBox{present: true, min: s, max: s, size: s}
	}
	mn, mx := d.intrinsic(box)
	return edgeBox{present: true, min: mn + m, max: mx + m, size: -1}
}

// marginBoxContent builds the box for a margin box style: generated
// content, or the running element it names.
func (d *Doc) marginBoxContent(mst *css.Style) *Box {
	box := &Box{Kind: BlockBox, Style: mst.Clone()}
	box.Style.Width, box.Style.Height = css.Value{K: css.Auto}, css.Value{K: css.Auto}
	for _, it := range mst.Content {
		if it.Kind == css.ContentElement {
			rb := d.running[it.Text]
			if rb == nil {
				continue
			}
			// Fresh parent link; the running box keeps its own style.
			rb.Parent = box
			box.Children = append(box.Children, rb)
		}
	}
	if len(box.Children) == 0 {
		b := &builder{res: d.res, running: map[string]*Box{}, units: controlUnits(d.fonts, d.res)}
		b.generated(box, mst.Content, box.Style)
		if len(box.Children) == 0 {
			return nil
		}
		fixupTree(box)
	}
	return box
}

// layoutOverlay lays out the @overlay content centred on the page.
func (d *Doc) layoutOverlay(ps *css.PageStyle) []*Fragment {
	ost := ps.Overlay
	if ost == nil {
		return nil
	}
	var rb *Box
	for _, it := range ost.Content {
		if it.Kind == css.ContentElement {
			rb = d.running[it.Text]
		}
	}
	if rb == nil {
		return nil
	}
	P := &margins{}
	frag := d.layoutBlockBox(rb, 0, 0, ps.Width, ps.Height, true, nil, nil, P, layoutOpts{forceW: -1, forceH: -1, shrink: true, avail: ps.Width})
	// Centre on the page unless positioned explicitly.
	st := rb.Style
	cx := (ps.Width - frag.W) / 2
	cy := (ps.Height - frag.H) / 2
	if !st.Left.IsAuto() {
		cx = st.Left.Resolve(ps.Width, 0)
	}
	if !st.Top.IsAuto() {
		cy = st.Top.Resolve(ps.Height, 0)
	}
	shiftFragment(frag, cx-frag.X, cy-frag.Y)
	frag.Transform = st.Transform
	return []*Fragment{frag}
}

// DebugString dumps a fragment tree.
func DebugString(f *Fragment, depth int) string {
	var sb strings.Builder
	var walk func(fr *Fragment, dep int)
	walk = func(fr *Fragment, dep int) {
		sb.WriteString(strings.Repeat("  ", dep))
		tag := "anon"
		if fr.Box != nil {
			tag = fr.Box.Kind.String()
			if t := fr.Box.Tag(); t != "" {
				tag += ":" + t
				if cls := attr(fr.Box.Node, "class"); cls != "" {
					tag += "." + strings.ReplaceAll(cls, " ", ".")
				}
			}
		}
		if fr.IsLine {
			tag = "line"
		}
		if fr.Text != nil {
			tag = "text " + strings.TrimSpace(string(fr.Text.Runes))
			if len(tag) > 40 {
				tag = tag[:40] + "…"
			}
			if fr.Text.Face != nil {
				tag += " {" + fr.Text.Face.Family + " " + itoa(int64(fr.Text.Face.Weight)) + "}"
			}
		}
		sb.WriteString(tag)
		sb.WriteString(" ")
		sb.WriteString(fmtRect(fr))
		sb.WriteString("\n")
		for _, c := range fr.Children {
			walk(c, dep+1)
		}
	}
	walk(f, depth)
	return sb.String()
}

func fmtRect(f *Fragment) string {
	return "[" + ftoa(f.X) + "," + ftoa(f.Y) + " " + ftoa(f.W) + "x" + ftoa(f.H) + "]"
}

func ftoa(v float64) string {
	s := strings.TrimRight(strings.TrimRight(formatFloat(v), "0"), ".")
	if s == "" || s == "-0" {
		return "0"
	}
	return s
}

func formatFloat(v float64) string {
	return strings.TrimSpace(strings.Replace(strings.Replace(
		string(appendFloat(nil, v)), "+", "", 1), "e0", "", 1))
}

func appendFloat(b []byte, v float64) []byte {
	// two decimals
	neg := v < 0
	if neg {
		v = -v
	}
	i := int64(v)
	frac := int64((v - float64(i)) * 100)
	if neg {
		b = append(b, '-')
	}
	b = append(b, []byte(itoa(i))...)
	b = append(b, '.')
	if frac < 10 {
		b = append(b, '0')
	}
	b = append(b, []byte(itoa(frac))...)
	return b
}

func itoa(i int64) string {
	if i == 0 {
		return "0"
	}
	var buf [20]byte
	n := len(buf)
	for i > 0 {
		n--
		buf[n] = byte('0' + i%10)
		i /= 10
	}
	return string(buf[n:])
}

// hasTopMarginBox reports whether a page has a @top-left, @top-center or
// @top-right box with generated content.
func hasTopMarginBox(ps *css.PageStyle) bool {
	for _, name := range []string{"top-left", "top-center", "top-right"} {
		if generates(ps.MarginBoxes[name]) {
			return true
		}
	}
	return false
}

// edgeOf names the page edge a margin box sits on.
func edgeOf(name string) string {
	switch {
	case strings.HasSuffix(name, "-corner"):
		return "corner"
	case strings.HasPrefix(name, "top-"):
		return "top"
	case strings.HasPrefix(name, "bottom-"):
		return "bottom"
	case strings.HasPrefix(name, "left-"):
		return "left"
	case strings.HasPrefix(name, "right-"):
		return "right"
	}
	return name
}

func marginBoxAlign(name string) css.TextAlign {
	switch name {
	case "top-center", "bottom-center", "left-top", "left-middle", "left-bottom", "right-top", "right-middle", "right-bottom":
		return css.AlignCenter
	case "top-right", "bottom-right", "top-left-corner", "bottom-left-corner":
		return css.AlignRight
	}
	return css.AlignLeft
}

func marginBoxVAlign(name string) css.VerticalAlign {
	switch name {
	case "left-top", "right-top":
		return css.VAlignTop
	case "left-bottom", "right-bottom":
		return css.VAlignBottom
	}
	return css.VAlignMiddle
}
