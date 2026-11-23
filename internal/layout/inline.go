package layout

import (
	"sort"
	"strings"
	"unicode"

	"github.com/invopop/amate/internal/css"
	"github.com/invopop/amate/internal/guard"
	"github.com/invopop/amate/internal/text"
)

// itemKind classifies inline items.
type itemKind uint8

const (
	itemText   itemKind = iota
	itemOpen            // start edge of an inline box
	itemClose           // end edge of an inline box
	itemAtomic          // inline-block, image
	itemBreak           // forced line break
	itemFloat           // float to place
)

// item is one flattened piece of inline content.
type item struct {
	kind  itemKind
	box   *Box
	style *css.Style
	// text
	runes  []rune // after white-space processing and text-transform
	start  int    // offset of runes[0] in the paragraph
	runs   []text.Run
	prefix []float64 // prefix[i] = advance of runes[:i]
	nowrap bool
	// edges for open/close (margin+border+padding on that side), and the
	// box's edges resolved against the containing block (percentages
	// included) for placing it on the line
	edge  float64
	edges edges
	// leader marks a leader(pattern) item: it takes the width left on
	// its line, filled with the pattern.
	leader bool
	// atomic
	frag                    *Fragment
	w, h                    float64
	base                    float64 // baseline from top (atomic)
	marginTop, marginBottom float64
}

// paragraph is the flattened inline content of a block container.
type paragraph struct {
	items []*item
	text  []rune
	// map paragraph rune index → item index
	owner  []int
	breaks []text.Break
	rtl    bool
}

// breakAt reports whether the paragraph has a break opportunity at
// rune position pos.
func (p *paragraph) breakAt(pos int) bool {
	i := sort.Search(len(p.breaks), func(i int) bool { return p.breaks[i].Pos >= pos })
	return i < len(p.breaks) && p.breaks[i].Pos == pos
}

// flatten walks the inline content of a block container.
// paraFuture is a paragraph being shaped by another goroutine; done
// closes when p is set, or fail when the shaping panicked.
type paraFuture struct {
	done chan struct{}
	p    *paragraph
	fail *guard.PanicError
}

// flatten turns the box's inline content into a paragraph, taking the
// one a prefetcher shaped ahead when there is one (plain text only, so
// the containing block's size cannot matter).
func (d *Doc) flatten(b *Box, cbW, cbH float64, cbHKnown bool) *paragraph {
	if f := b.para; f != nil {
		b.para = nil
		<-f.done
		if f.fail != nil {
			panic(f.fail)
		}
		if f.p != nil {
			return f.p
		}
	}
	return d.flattenNow(b, cbW, cbH, cbHKnown)
}

// plainText reports a box whose content is text boxes of real text:
// no inline boxes, generated content or small caps, so its paragraph
// depends on nothing but the text and the fonts.
func plainText(b *Box) bool {
	if b.Style != nil && b.Style.FontVariantCaps {
		return false
	}
	for _, c := range b.Children {
		if c.Kind != TextBox && c.Kind != LineBreakBox {
			return false
		}
		if c.Pseudo != "" || (c.Style != nil && c.Style.FontVariantCaps) {
			return false
		}
	}
	return len(b.Children) > 0
}

func (d *Doc) flattenNow(b *Box, cbW, cbH float64, cbHKnown bool) *paragraph {
	p := &paragraph{rtl: b.Style.Direction == css.RTL}
	var prevSpace = true // collapse leading spaces
	var walk func(n *Box)
	walk = func(n *Box) {
		for _, c := range n.Children {
			switch c.Kind {
			case TextBox:
				if len(c.Text) == 0 {
					continue
				}
				it := &item{kind: itemText, box: c, style: c.Style, leader: c.Pseudo == "leader"}
				if txt, ok := d.dynamicText(c); ok {
					it.runes = []rune(txt)
					prevSpace = false
				} else if it.leader {
					it.runes = append([]rune(nil), c.Text...)
					prevSpace = false
				} else {
					it.runes, prevSpace = processWhiteSpace(replaceText(c.Text, c.Style.TextReplace), c.Style, prevSpace)
				}
				if c.Style.TextTransform != css.TransformNone {
					it.runes = transformText(it.runes, c.Style.TextTransform)
				}
				if len(it.runes) == 0 {
					continue
				}
				items := []*item{it}
				if c.Style.FontVariantCaps {
					items = d.smallCapsItems(it)
				}
				for _, it := range items {
					it.nowrap = !c.Style.WhiteSpace.Wraps() || c.Style.TextWrap == css.TextWrapNoWrap
					it.start = len(p.text)
					p.text = append(p.text, it.runes...)
					for range it.runes {
						p.owner = append(p.owner, len(p.items))
					}
					p.items = append(p.items, it)
				}
			case InlineBox:
				if c.Style.Float != css.FloatNone {
					p.items = append(p.items, &item{kind: itemFloat, box: c, style: c.Style})
					continue
				}
				e := resolveEdges(c.Style, cbW)
				p.items = append(p.items, &item{kind: itemOpen, box: c, style: c.Style, edges: e,
					edge: e.margin[css.Left] + e.border[css.Left] + e.padding[css.Left]})
				walk(c)
				p.items = append(p.items, &item{kind: itemClose, box: c, style: c.Style, edges: e,
					edge: e.margin[css.Right] + e.border[css.Right] + e.padding[css.Right]})
			case AtomicInlineBox:
				if c.Style.Float != css.FloatNone {
					p.items = append(p.items, &item{kind: itemFloat, box: c, style: c.Style})
					continue
				}
				it := &item{kind: itemAtomic, box: c, style: c.Style}
				d.measureAtomic(it, cbW, cbH, cbHKnown)
				// An atomic inline breaks the space-collapsing chain like a character.
				prevSpace = false
				it.start = len(p.text)
				p.text = append(p.text, '￼')
				p.owner = append(p.owner, len(p.items))
				p.items = append(p.items, it)
			case LineBreakBox:
				it := &item{kind: itemBreak, box: c, style: c.Style, start: len(p.text)}
				p.text = append(p.text, '\n')
				p.owner = append(p.owner, len(p.items))
				p.items = append(p.items, it)
				prevSpace = true
			default:
				// Block-level boxes inside inline content (floats, or
				// misnested blocks): floats are placed, others ignored here.
				if c.Style.Float != css.FloatNone {
					p.items = append(p.items, &item{kind: itemFloat, box: c, style: c.Style})
				}
			}
		}
	}
	walk(b)
	// Trailing collapsible space of the paragraph is removed at line end.
	p.breaks = text.Breaks(p.text)
	for _, it := range p.items {
		if it.kind == itemText && it.style.Hyphens == css.HyphensAuto {
			p.breaks = text.Hyphenate(p.breaks, p.text, it.start, it.start+len(it.runes), text.HyphenatorFor(d.lang))
		}
	}
	// word-break: break-all adds an opportunity at every grapheme boundary.
	extra := false
	for _, it := range p.items {
		if it.kind == itemText && it.style.WordBreak == css.WordBreakBreakAll {
			extra = true
			break
		}
	}
	if extra {
		pos := map[int]bool{}
		for _, br := range p.breaks {
			pos[br.Pos] = true
		}
		var all []text.Break
		all = append(all, p.breaks...)
		for _, it := range p.items {
			if it.kind != itemText || it.style.WordBreak != css.WordBreakBreakAll {
				continue
			}
			for _, g := range text.Graphemes(it.runes) {
				if g == 0 {
					continue
				}
				if !pos[it.start+g] {
					pos[it.start+g] = true
					all = append(all, text.Break{Pos: it.start + g})
				}
			}
		}
		sort.Slice(all, func(i, j int) bool { return all[i].Pos < all[j].Pos })
		p.breaks = all
	}
	// Resolve bidi over the whole paragraph, then shape each item with
	// its share of the runs.
	para := text.BidiRuns(p.text, p.rtl)
	for _, it := range p.items {
		if it.kind != itemText {
			continue
		}
		var spans []text.BidiSpan
		for _, b := range para {
			lo, hi := maxInt(b.Start, it.start), minInt(b.End, it.start+len(it.runes))
			if hi > lo {
				spans = append(spans, text.BidiSpan{Start: lo - it.start, End: hi - it.start, RTL: b.RTL, Level: b.Level})
			}
		}
		if spans == nil {
			spans = []text.BidiSpan{{Start: 0, End: len(it.runes), RTL: p.rtl, Level: paraLevel(p.rtl)}}
		}
		// The paragraph's break opportunities inside the item (not the
		// hyphenator's: a word stays one run for kerning) spare shaping
		// its own search for them.
		brk := []int{}
		for _, b := range p.breaks {
			rel := b.Pos - it.start
			if rel <= 0 || rel >= len(it.runes) {
				continue
			}
			if b.Hyphen && it.runes[rel-1] != '\u00ad' {
				continue
			}
			brk = append(brk, rel)
		}
		it.runs = d.fonts.Shape(text.Item{Text: it.runes, Families: it.style.FontFamily, Weight: it.style.FontWeight,
			Style: it.style.FontStyle, Size: it.style.FontSize, RTL: p.rtl, Lang: d.lang,
			Override: it.style.UnicodeBidi == css.BidiOverride, Bidi: spans, Breaks: brk, Features: it.style.FontFeatures,
			Vertical: d.turned, Orientation: it.style.Orientation()})
		it.prefix = prefixAdvances(it.runs, len(it.runes), it.style.LetterSpacing)
	}
	return p
}

// prefixAdvances builds cumulative advances by rune index from shaped runs.
func prefixAdvances(runs []text.Run, n int, letterSpacing float64) []float64 {
	per := make([]float64, n)
	for _, r := range runs {
		for _, g := range r.Glyphs {
			if g.Cluster >= 0 && g.Cluster < n {
				per[g.Cluster] += g.Advance + letterSpacing
			}
		}
	}
	prefix := make([]float64, n+1)
	for i := 0; i < n; i++ {
		prefix[i+1] = prefix[i] + per[i]
	}
	return prefix
}

func (it *item) width(from, to int) float64 {
	if it.kind != itemText || from >= to {
		return 0
	}
	if to > len(it.prefix)-1 {
		to = len(it.prefix) - 1
	}
	if from < 0 {
		from = 0
	}
	return it.prefix[to] - it.prefix[from]
}

// processWhiteSpace applies the white-space property to a text node.
func processWhiteSpace(src []rune, st *css.Style, prevSpace bool) ([]rune, bool) {
	ws := st.WhiteSpace
	out := make([]rune, 0, len(src))
	for _, r := range src {
		switch r {
		case '\r':
			continue
		case '\n':
			if ws.PreservesNewlines() {
				out = append(out, '\n')
				prevSpace = true
				continue
			}
			if prevSpace {
				continue
			}
			out = append(out, ' ')
			prevSpace = true
		case ' ', '\t', '\f':
			if ws == css.WhiteSpacePre || ws == css.WhiteSpacePreWrap || ws == css.WhiteSpaceBreakSpaces {
				if r == '\t' {
					out = append(out, ' ', ' ', ' ', ' ')
				} else {
					out = append(out, ' ')
				}
				prevSpace = false
				continue
			}
			if prevSpace {
				continue
			}
			out = append(out, ' ')
			prevSpace = true
		default:
			out = append(out, r)
			prevSpace = false
		}
	}
	return out, prevSpace
}

func transformText(src []rune, t css.TextTransform) []rune {
	switch t {
	case css.TransformUppercase:
		return []rune(strings.ToUpper(string(src)))
	case css.TransformLowercase:
		return []rune(strings.ToLower(string(src)))
	case css.TransformCapitalize:
		out := make([]rune, len(src))
		start := true
		for i, r := range src {
			if start && unicode.IsLetter(r) {
				out[i] = unicode.ToUpper(r)
				start = false
				continue
			}
			out[i] = r
			if unicode.IsSpace(r) || r == '-' || r == '(' {
				start = true
			}
		}
		return out
	}
	return src
}

// line is one line box under construction.
type line struct {
	y      float64
	left   float64
	width  float64
	pieces []piece
	// vertical metrics
	ascent, descent float64
	// align is the line's text-align with inside/outside resolved for
	// its page.
	align css.TextAlign
	// below holds the inline-level floats met on the line that did not
	// fit beside its content: they go under the line once it ends.
	below []*readyFloat
}

// piece is an item slice placed on a line.
type piece struct {
	it       *item
	from, to int // rune range within item (text)
	w        float64
	rtl      bool  // resolved bidi direction of the piece
	level    uint8 // its bidi embedding level, odd when rtl
	// hyphAt marks a piece ending at a hyphenation point; hyphen says the
	// line ends there and the piece shows the hyphen (w includes it).
	hyphAt, hyphen bool
	// leader pieces are sized when the line is complete.
	leader bool
}

// runEnd returns the end (exclusive) of the shaped runs that continue at
// one bidi level from rune index pos of a text item, and that level:
// pieces are cut per level, not per shaping run, so a word keeps the
// space after it in its fragment.
func (it *item) runEnd(pos int) (int, uint8) {
	for i, r := range it.runs {
		if pos >= r.Start && pos < r.End {
			end := r.End
			for j := i + 1; j < len(it.runs) && it.runs[j].Start == end && it.runs[j].Level == r.Level; j++ {
				end = it.runs[j].End
			}
			return end, r.Level
		}
	}
	return len(it.runes), 0
}

// paraLevel is the embedding level of a paragraph's base direction.
func paraLevel(rtl bool) uint8 {
	if rtl {
		return 1
	}
	return 0
}

// lineBuilder breaks a paragraph's items into lines: the state of the
// line being filled and of the lines made so far.
type lineBuilder struct {
	d              *Doc
	b              *Box
	st             *css.Style
	p              *paragraph
	x, y, width    float64
	fl             *floatCtx
	pg             *pager
	strutA, strutD float64
	indent         float64
	frags          []*Fragment
	curY           float64
	lastBaseline   float64
	footnotes      bool    // a line placed footnotes, which keepLines leaves be
	ln             *line   // the line being filled
	open           []*item // inline boxes carried across lines
	forceLine      bool    // the next flush emits a line even without content
}

// layoutInline lays out the inline content of b into line fragments
// starting at (x, y) with the given width. Returns the fragments (lines),
// the total height, and the last baseline.
func (d *Doc) layoutInline(b *Box, x, y, width, cbH float64, cbHKnown bool, fl *floatCtx, pg *pager) ([]*Fragment, float64, float64) {
	lb := &lineBuilder{d: d, b: b, st: b.Style, x: x, y: y, width: width, fl: fl, pg: pg, curY: y}
	lb.p = d.flatten(b, width, cbH, cbHKnown)
	lb.strutA, lb.strutD = d.strut(b.Style)
	lb.indent = b.Style.TextIndent.Resolve(width, 0)
	lb.newLine()
	// Text items are split at break opportunities.
	for idx, it := range lb.p.items {
		switch it.kind {
		case itemOpen:
			lb.open = append(lb.open, it)
			lb.addPiece(piece{it: it, w: it.edge})
		case itemClose:
			if len(lb.open) > 0 {
				lb.open = lb.open[:len(lb.open)-1]
			}
			lb.addPiece(piece{it: it, w: it.edge})
		case itemFloat:
			lb.placeFloat(it)
		case itemBreak:
			lb.lineBreak(idx)
		case itemAtomic:
			if lb.lineWidth()+it.w > lb.room()+0.01 && len(lb.ln.pieces) > 0 && hasContent(lb.ln) {
				lb.flushLine(false)
			}
			if !hasContent(lb.ln) {
				lb.clearFloatsFor(it.w)
			}
			lb.addPiece(piece{it: it, w: it.w})
		case itemText:
			lb.text(it)
		}
	}
	lb.flushLine(true)
	lb.keepLines()
	total := lb.curY - y
	if len(lb.frags) == 0 {
		total = 0
	}
	return lb.frags, total, lb.lastBaseline
}

// newLine starts a line at curY, beside the floats there.
func (lb *lineBuilder) newLine() {
	ln := &line{y: lb.curY}
	avail := lb.width
	left := lb.x
	if lb.fl != nil {
		l, r := lb.fl.available(lb.curY, lb.strutA+lb.strutD, lb.x, lb.width)
		left, avail = l, r-l
	}
	ln.left, ln.width = left, avail
	if len(lb.frags) == 0 {
		// The first line is indented, and extends left over an outside
		// marker's width so the marker hangs beside it.
		ln.left += lb.indent - lb.b.Hang
		ln.width += lb.b.Hang - lb.indent
	}
	ln.ascent, ln.descent = lb.strutA, lb.strutD
	ln.align = lb.st.TextAlign
	if ln.align == css.AlignInside || ln.align == css.AlignOutside {
		left := lb.d.lastLeft
		if lb.pg.active() {
			left = leftPageAt(lb.pg, lb.curY)
		}
		ln.align = alignFor(ln.align, left)
	}
	lb.ln = ln
}

func (lb *lineBuilder) lineWidth() float64 {
	w := 0.0
	for _, pc := range lb.ln.pieces {
		w += pc.w
	}
	return w
}

// room is the width a segment may still take: the line's width, plus
// what justified spaces may give up (measured: the reference pulls a
// word or a hyphenated part onto a justified line when the spaces
// shrink by no more than 15%; left-aligned lines never shrink).
func (lb *lineBuilder) room() float64 {
	r := lb.ln.width
	if lb.ln.align == css.AlignJustify {
		r += spaceShrink * spaceWidth(lb.ln.pieces)
	}
	return r
}

func (lb *lineBuilder) addPiece(pc piece) {
	lb.ln.pieces = append(lb.ln.pieces, pc)
}

// flushLine ends the line being filled: trailing spaces go, a hyphen
// shows where the line breaks a word, the line is built, placed on its
// page and recorded, and a new line starts. last marks the paragraph's
// last line or one ended by a forced break, which is not justified.
func (lb *lineBuilder) flushLine(last bool) {
	d, ln, fl, pg := lb.d, lb.ln, lb.fl, lb.pg
	// A leader takes whatever width the line has left.
	for i := range ln.pieces {
		if pc := &ln.pieces[i]; pc.leader {
			pc.w = maxf(ln.width-lb.lineWidth(), 0)
		}
	}
	// A line ending at a hyphenation point shows the hyphen.
	if n := len(ln.pieces); n > 0 && ln.pieces[n-1].hyphAt && !last {
		pc := &ln.pieces[n-1]
		pc.hyphen = true
		pc.w += d.hyphen(pc.it.style).w
	}
	// Drop trailing collapsible spaces.
	for len(ln.pieces) > 0 {
		pc := &ln.pieces[len(ln.pieces)-1]
		if pc.it.kind == itemText && pc.to > pc.from && pc.it.runes[pc.to-1] == ' ' && pc.it.style.WhiteSpace.Collapses() {
			pc.to--
			pc.w = pc.it.width(pc.from, pc.to)
			if pc.to == pc.from {
				ln.pieces = ln.pieces[:len(ln.pieces)-1]
				continue
			}
		}
		break
	}
	// CSS draws no end edge on continued lines, so boxes still open at
	// the line's end add nothing.
	empty := true
	for _, pc := range ln.pieces {
		if pc.it.kind == itemText || pc.it.kind == itemAtomic {
			empty = false
			break
		}
	}
	var frag *Fragment
	if empty {
		// No text or atomic content: no line box (CSS 2.1 §9.4.2),
		// except for a forced break with content after it, which
		// leaves an empty line of the strut's height ("<br><br>").
		if !lb.forceLine {
			for _, rf := range ln.below {
				fl.put(rf, lb.curY, lb.x, lb.width)
			}
			ln.below = nil
			return
		}
		frag = &Fragment{IsLine: true, X: lb.x + ln.left, Y: lb.curY, W: ln.width, H: lb.strutA + lb.strutD, Baseline: lb.strutA}
	} else {
		frag = d.buildLine(lb.b, ln, lb.strutA, lb.strutD, last)
	}
	lb.forceLine = false
	// Pagination: a line is atomic.
	if pg != nil {
		fitH := frag.H
		tall := pg.seq != nil && lineHasImage(frag) && frag.H > pg.usable(frag.Y)+0.01
		if tall {
			// Taller than a page because of an image: it still moves
			// off a page that holds content before it.
			fitH = pg.usable(frag.Y)
		}
		ny := pg.fit(frag.Y, fitH)
		if fns := lineFootnotes(ln); len(fns) > 0 {
			ny = d.placeFootnotes(pg, ny, frag.H, fns)
			lb.footnotes = true
		}
		if ny != frag.Y {
			shiftFragment(frag, 0, ny-frag.Y)
		}
		if tall {
			// Monolithic: the page shows what fits of the image down
			// to its edge, the rest is dropped and the flow resumes on
			// the next page (measured).
			for _, c := range frag.Children {
				if c.Image != nil {
					c.FullH = c.H
					c.Pinned, c.Page = true, pg.pageOf(frag.Y)
				}
			}
			frag.H = maxf(pg.limit(frag.Y)-frag.Y, 0)
		}
	}
	lb.frags = append(lb.frags, frag)
	lb.curY = frag.Y + frag.H
	lb.lastBaseline = frag.Y + frag.Baseline
	for _, rf := range ln.below {
		fl.put(rf, lb.curY, lb.x, lb.width)
	}
	lb.newLine()
}

// placeFloat places a float met among the inline content.
func (lb *lineBuilder) placeFloat(it *item) {
	fl, ln := lb.fl, lb.ln
	if fl == nil {
		return
	}
	rf := fl.prepare(lb.d, it.box, lb.curY, lb.x, lb.width, lb.pg)
	switch {
	case !hasContent(ln):
		// Before any content: the float sits at the line's top with
		// the text beside it.
	case !it.box.Style.Inline:
		// A block-level float after content on the line ends that
		// line: the float goes below it and the inline content that
		// follows starts a new line beside the float, even when both
		// would have fit (measured: a div floated after text).
		lb.flushLine(false)
	case lb.room()-lb.lineWidth() >= rf.outerW-0.01:
		// An inline-level float (a floated span, image or inline-block)
		// stays on its line when it fits beside the content so far,
		// which a left float shifts right (measured).
	default:
		// Otherwise it goes under the line, and the content after it
		// carries on along the line (measured).
		ln.below = append(ln.below, rf)
		return
	}
	fl.put(rf, lb.curY, lb.x, lb.width)
	ln = lb.ln // flushLine may have started a new one
	l, r := fl.available(lb.curY, maxf(ln.ascent+ln.descent, 1), lb.x, lb.width)
	ln.left, ln.width = l, r-l
}

// clearFloatsFor moves an empty line down past float edges until w fits
// beside the floats or none narrows it (CSS 2.1 §9.5: a line box with no
// room next to a float is shifted down).
func (lb *lineBuilder) clearFloatsFor(w float64) {
	for lb.ln.width < lb.lineWidth()+w-0.01 && lb.ln.width < lb.width-0.01 {
		y, ok := lb.fl.nextEdge(lb.curY, maxf(lb.strutA+lb.strutD, 1), lb.x, lb.width)
		if !ok {
			return
		}
		pieces, below := lb.ln.pieces, lb.ln.below
		lb.curY = y
		lb.newLine()
		lb.ln.pieces, lb.ln.below = pieces, below
	}
}

// lineBreak ends the line at a <br>: with content after it even when
// the line is empty; a trailing one adds nothing.
func (lb *lineBuilder) lineBreak(idx int) {
	for _, nx := range lb.p.items[idx+1:] {
		if nx.kind == itemAtomic || nx.kind == itemBreak || nx.kind == itemText && strings.TrimSpace(string(nx.runes)) != "" {
			lb.forceLine = true
			break
		}
	}
	// The line it ends is aligned like a last line, not justified
	// (CSS Text §7.2; measured: an address block of <br> lines keeps its
	// words together).
	lb.flushLine(true)
}

// segment finds the end of the segment of it starting at pos: the next
// break opportunity, whether it is mandatory and whether it is a
// hyphenation point.
func (lb *lineBuilder) segment(it *item, pos int) (segEnd int, mandatory, hyph bool) {
	n := len(it.runes)
	segEnd = n
	absPos := it.start + pos
	for _, br := range lb.p.breaks {
		if br.Pos > absPos {
			rel := br.Pos - it.start
			if rel < n {
				segEnd = rel
				mandatory = br.Mandatory
				hyph = br.Hyphen && it.style.Hyphens != css.HyphensNone
			} else {
				segEnd = n
				mandatory = br.Mandatory && br.Pos == it.start+n
			}
			break
		}
	}
	if it.nowrap && !mandatory {
		// No soft breaks inside: extend to the end of the item
		// (mandatory breaks still split).
		segEnd = n
		for _, br := range lb.p.breaks {
			if br.Pos > absPos && br.Mandatory && br.Pos-it.start <= n {
				segEnd = br.Pos - it.start
				mandatory = true
				break
			}
		}
	}
	return segEnd, mandatory, hyph
}

// breakInWord cuts a word wider than its line inside the word, when
// overflow-wrap or word-break allows it, and ends the line there. It
// returns the position to go on from, or pos when it did nothing.
func (lb *lineBuilder) breakInWord(it *item, pos, measEnd int) int {
	ln := lb.ln
	cut := pos
	for g := pos + 1; g <= measEnd; g++ {
		if it.width(pos, g) > ln.width+0.01 {
			break
		}
		cut = g
	}
	if cut == pos {
		return pos
	}
	_, lvl := it.runEnd(pos)
	lb.addPiece(piece{it: it, from: pos, to: cut, w: it.width(pos, cut), rtl: lvl%2 == 1, level: lvl})
	lb.flushLine(false)
	return cut
}

// text places a text item, segment by segment.
func (lb *lineBuilder) text(it *item) {
	if it.leader {
		lb.addPiece(piece{it: it, from: 0, to: len(it.runes), leader: true})
		return
	}
	d := lb.d
	pos := 0
	n := len(it.runes)
	for pos < n {
		// Segment [pos, segEnd) up to the next break opportunity.
		segEnd, mandatory, hyph := lb.segment(it, pos)
		absPos := it.start + pos
		// Trailing spaces of the segment hang: measure without them.
		measEnd := segEnd
		for measEnd > pos && it.runes[measEnd-1] == ' ' && it.style.WhiteSpace.Collapses() {
			measEnd--
		}
		segW := it.width(pos, measEnd)
		need := segW
		if hyph {
			// A segment ending at a hyphenation point must leave room
			// for the hyphen it may end the line with.
			need += d.hyphen(it.style).w
		}
		if measEnd > pos && !hasContent(lb.ln) {
			lb.clearFloatsFor(segW)
		}
		if lb.lineWidth()+need > lb.room()+0.01 && hasContent(lb.ln) && (absPos == 0 || lb.p.breakAt(absPos)) {
			// Only at a break opportunity: an inline boundary with no
			// space is none (measured: `<em>Drylab</em>News` stays on
			// one line and overflows, like a word wider than its line).
			lb.flushLine(false)
		}
		breakAnywhere := it.style.OverflowWrap == css.OverflowWrapAnywhere || it.style.OverflowWrap == css.OverflowWrapBreakWord || it.style.WordBreak == css.WordBreakBreakAll
		if segW > lb.ln.width+0.01 && !hasContent(lb.ln) && it.style.WhiteSpace.Wraps() && breakAnywhere {
			// A word wider than the line breaks inside the word only
			// when overflow-wrap or word-break allows it (measured: the
			// reference lets the word overflow otherwise, in blocks,
			// cells, flex items and inline-blocks alike).
			if cut := lb.breakInWord(it, pos, measEnd); cut > pos {
				pos = cut
				continue
			}
		}
		if measEnd == pos && segEnd > pos && it.style.WhiteSpace.Collapses() && !hasContent(lb.ln) {
			// Collapsible spaces at the start of a line are removed (CSS
			// Text §4.1.3): the space before text that a block-level
			// float moved to the next line.
			pos = segEnd
			continue
		}
		// Emit the segment as one piece per bidi run so lines can be
		// reordered visually.
		for sp := pos; sp < segEnd; {
			re, lvl := it.runEnd(sp)
			if re > segEnd {
				re = segEnd
			}
			if re <= sp {
				re = segEnd
			}
			lb.addPiece(piece{it: it, from: sp, to: re, w: it.width(sp, re), rtl: lvl%2 == 1, level: lvl, hyphAt: hyph && re == segEnd})
			sp = re
		}
		pos = segEnd
		if mandatory && segEnd > 0 && it.runes[segEnd-1] == '\n' {
			// Remove the newline rune from the piece. A line ended by a
			// forced break is aligned like a last line, not justified
			// (CSS Text §7.2; measured).
			pc := &lb.ln.pieces[len(lb.ln.pieces)-1]
			pc.to--
			pc.w = it.width(pc.from, pc.to)
			lb.flushLine(true)
		} else if mandatory {
			lb.flushLine(true)
		}
	}
}

func hasContent(ln *line) bool {
	for _, pc := range ln.pieces {
		if pc.it.kind == itemAtomic {
			return true
		}
		if pc.it.kind == itemText && pc.to > pc.from {
			for _, r := range pc.it.runes[pc.from:pc.to] {
				if r != ' ' {
					return true
				}
			}
		}
	}
	return false
}

// buildLine computes vertical metrics, aligns horizontally and emits the
// line fragment with text and inline box fragments.
func (d *Doc) buildLine(b *Box, ln *line, strutA, strutD float64, last bool) *Fragment {
	st := b.Style
	// Vertical metrics: baseline-aligned items extend ascent/descent;
	// top/bottom aligned items handled after.
	ascent, descent := strutA, strutD
	type vinfo struct {
		a, d  float64
		shift float64 // baseline shift (positive = up)
	}
	infos := make([]vinfo, len(ln.pieces))
	for i, pc := range ln.pieces {
		switch pc.it.kind {
		case itemText, itemOpen, itemClose:
			a, dd := d.strut(pc.it.style)
			shift := 0.0
			va := pc.it.style.VerticalAlign
			if pc.it.style == st {
				// Text directly in the container sits on the root inline
				// box; the container's own vertical-align is for its parent.
				va = css.VAlignBaseline
			} else {
				shift = baselineShift(pc.it.style, d, st)
			}
			infos[i] = vinfo{a, dd, shift}
			if va != css.VAlignTop && va != css.VAlignBottom && !pc.it.style.LineHeightNone {
				ascent = maxf(ascent, a+shift)
				descent = maxf(descent, dd-shift)
			}
		case itemAtomic:
			it := pc.it
			a := it.base + it.marginTop
			dd := it.h + it.marginTop + it.marginBottom - a
			shift := 0.0
			switch it.style.VerticalAlign {
			case css.VAlignMiddle:
				// Align the midpoint with baseline + x-height/2 of the parent.
				xh := d.xHeight(st)
				shift = -(a - (it.h+it.marginTop+it.marginBottom)/2) + xh/2
			case css.VAlignTextTop:
				pa, _ := d.strut(st)
				shift = -(a - pa)
			case css.VAlignTextBottom:
				_, pd := d.strut(st)
				shift = dd - pd
			case css.VAlignLength:
				shift = it.style.VerticalAlignLength.Resolve(d.lineHeight(st), 0)
			case css.VAlignSub:
				_, pd := d.fontExtent(st)
				shift = -pd / 2
			case css.VAlignSuper:
				pa, _ := d.fontExtent(st)
				shift = pa / 2
			}
			infos[i] = vinfo{a, dd, shift}
			if it.style.VerticalAlign != css.VAlignTop && it.style.VerticalAlign != css.VAlignBottom && !it.style.LineHeightNone {
				ascent = maxf(ascent, a+shift)
				descent = maxf(descent, dd-shift)
			}
		}
	}
	// top/bottom aligned items may enlarge the line box.
	for i, pc := range ln.pieces {
		va := pc.it.style.VerticalAlign
		if pc.it.style == st && pc.it.kind == itemText {
			va = css.VAlignBaseline
		}
		if (va == css.VAlignTop || va == css.VAlignBottom) && !pc.it.style.LineHeightNone {
			h := infos[i].a + infos[i].d
			if h > ascent+descent {
				if va == css.VAlignTop {
					descent = h - ascent
				} else {
					ascent = h - descent
				}
			}
		}
	}
	lineH := ascent + descent
	frag := &Fragment{Box: b, X: ln.left, Y: ln.y, W: ln.width, H: lineH, IsLine: true, Baseline: ascent}

	// Horizontal alignment.
	total := 0.0
	for _, pc := range ln.pieces {
		total += pc.w
	}
	rtl := st.Direction == css.RTL
	startX, justifyExtra := lineAlignment(ln, ln.width-total, rtl, last)
	// Visual order (UAX #9 L2 with two levels): the paragraph direction
	// orders the runs; embedded runs of the other direction keep their own
	// internal order.
	order := visualOrder(ln.pieces, rtl)

	pen := startX
	baseline := ascent
	// Inline box fragments: track open boxes to produce background rects.
	type openBox struct {
		box   *Box
		x     float64
		first bool
		shift float64
		e     edges
	}
	var opens []openBox
	var boxFrags []*Fragment
	closeBox := func(ob openBox, endX float64, lastEdge bool) {
		bf := &Fragment{Box: ob.box, X: ob.x, W: endX - ob.x, First: ob.first, Last: lastEdge}
		e := ob.e
		f := d.face(ob.box.Style)
		var fa, fd float64
		if f != nil {
			m := f.Metrics(ob.box.Style.FontSize)
			fa, fd = m.Ascent, m.Descent
		} else {
			fa, fd = ob.box.Style.FontSize*0.8, ob.box.Style.FontSize*0.2
		}
		top := baseline - ob.shift - fa - e.padding[css.Top] - e.border[css.Top]
		bottom := baseline - ob.shift + fd + e.padding[css.Bottom] + e.border[css.Bottom]
		bf.Y = top
		bf.H = bottom - top
		boxFrags = append(boxFrags, bf)
	}

	for _, idx := range order {
		pc := ln.pieces[idx]
		it := pc.it
		switch it.kind {
		case itemOpen:
			e := it.edges
			opens = append(opens, openBox{box: it.box, x: pen + e.margin[css.Left], first: true, shift: infos[idx].shift, e: e})
			pen += pc.w
		case itemClose:
			e := it.edges
			// find matching open
			for k := len(opens) - 1; k >= 0; k-- {
				if opens[k].box == it.box {
					closeBox(opens[k], pen+pc.w-e.margin[css.Right], true)
					opens = append(opens[:k], opens[k+1:]...)
					break
				}
			}
			pen += pc.w
		case itemAtomic:
			it := pc.it
			af := it.frag
			shift := infos[idx].shift
			var top float64
			switch it.style.VerticalAlign {
			case css.VAlignTop:
				top = it.marginTop
			case css.VAlignBottom:
				top = lineH - it.h - it.marginBottom
			default:
				top = baseline - shift - infos[idx].a + it.marginTop
			}
			if af != nil {
				shiftFragment(af, pen+it.edges.margin[css.Left]-af.X, ln.y+top-af.Y)
				frag.Children = append(frag.Children, af)
			}
			pen += pc.w
		case itemText:
			if pc.to <= pc.from {
				continue
			}
			var tf *TextFrag
			if pc.leader {
				tf = d.leaderFragment(it, pc.w)
			} else {
				tf = d.textFragment(it, pc.from, pc.to, justifyExtra, pc.rtl)
			}
			if pc.hyphen {
				d.addHyphen(tf, it.style)
			}
			shift := infos[idx].shift
			var top float64
			a, dd := infos[idx].a, infos[idx].d
			va := it.style.VerticalAlign
			if it.style == st {
				va = css.VAlignBaseline
			}
			switch va {
			case css.VAlignTop:
				top = 0
				tf.Baseline = a
			case css.VAlignBottom:
				top = lineH - (a + dd)
				tf.Baseline = a
			default:
				top = baseline - shift - a
				tf.Baseline = a
			}
			tfrag := &Fragment{Box: it.box, X: pen, Y: ln.y + top, W: tf.Width, H: a + dd, Text: tf}
			frag.Children = append(frag.Children, tfrag)
			pen += tf.Width
		}
	}
	// Boxes still open at the end of the line: draw without end edge.
	for _, ob := range opens {
		closeBox(ob, pen, false)
	}
	// Line-relative → absolute coordinates for box fragments; put them
	// before text so they paint underneath.
	for _, bf := range boxFrags {
		bf.X += ln.left
		bf.Y += ln.y
	}
	// Text and atomic fragments were placed relative to the line start.
	for _, c := range frag.Children {
		if c.Text != nil {
			c.X += ln.left
		} else {
			shiftFragment(c, ln.left, 0)
		}
	}
	frag.Children = append(boxFrags, frag.Children...)
	return frag
}

// visualOrder returns the indexes of the pieces in visual (left to right)
// order (UAX #9 rule L2): from the highest bidi level down to the lowest
// odd one, every sequence of pieces at that level or above is reversed.
// Edge pieces take the level of the content they wrap and atomic pieces
// the paragraph's.
func visualOrder(pieces []piece, paraRTL bool) []int {
	n := len(pieces)
	lvl := make([]uint8, n)
	for i, pc := range pieces {
		switch pc.it.kind {
		case itemText:
			lvl[i] = pc.level
		default:
			lvl[i] = paraLevel(paraRTL)
		}
	}
	// Edges follow their neighbouring text.
	for i, pc := range pieces {
		switch pc.it.kind {
		case itemOpen:
			for j := i + 1; j < n; j++ {
				if pieces[j].it.kind == itemText {
					lvl[i] = lvl[j]
					break
				}
			}
		case itemClose:
			for j := i - 1; j >= 0; j-- {
				if pieces[j].it.kind == itemText {
					lvl[i] = lvl[j]
					break
				}
			}
		}
	}
	order := make([]int, n)
	var hi, lo uint8 = 0, 255
	for i := range order {
		order[i] = i
		hi = max(hi, lvl[i])
		if lvl[i]%2 == 1 {
			lo = min(lo, lvl[i])
		}
	}
	for l := hi; l >= lo && l > 0; l-- {
		for i := 0; i < n; {
			if lvl[order[i]] < l {
				i++
				continue
			}
			j := i
			for j < n && lvl[order[j]] >= l {
				j++
			}
			for a, b := i, j-1; a < b; a, b = a+1, b-1 {
				order[a], order[b] = order[b], order[a]
			}
			i = j
		}
	}
	return order
}

// baselineShift returns how far an inline item's baseline moves up for
// vertical-align values other than top/bottom. `super` raises by half the
// parent font's ascent and `sub` lowers by half its descent (measured
// against the reference with two fonts and two sizes).
func baselineShift(st *css.Style, d *Doc, parent *css.Style) float64 {
	switch st.VerticalAlign {
	case css.VAlignSub:
		_, pd := d.fontExtent(parent)
		return -pd / 2
	case css.VAlignSuper:
		pa, _ := d.fontExtent(parent)
		return pa / 2
	case css.VAlignLength:
		return st.VerticalAlignLength.Resolve(d.lineHeight(st), 0)
	case css.VAlignMiddle:
		a, dd := d.strut(st)
		return -(a-dd)/2 + d.xHeight(parent)/2
	case css.VAlignTextTop:
		pa, _ := d.strut(parent)
		a, _ := d.strut(st)
		return pa - a
	case css.VAlignTextBottom:
		_, pd := d.strut(parent)
		_, dd := d.strut(st)
		return dd - pd
	}
	return 0
}

// fontExtent returns the ascent and descent of a style's font at its size,
// without leading.
func (d *Doc) fontExtent(st *css.Style) (ascent, descent float64) {
	if f := d.face(st); f != nil {
		m := f.Metrics(st.FontSize)
		return m.Ascent, m.Descent
	}
	return st.FontSize * 0.8, st.FontSize * 0.2
}

func (d *Doc) xHeight(st *css.Style) float64 {
	f := d.face(st)
	if f == nil {
		return st.FontSize * 0.5
	}
	return f.Metrics(st.FontSize).XHeight
}

// textFragment builds the glyphs for runes [from, to) of a text item.
// The range lies within one bidi run; it may span several face or script
// runs, which are laid out right to left when the text is.
func (d *Doc) textFragment(it *item, from, to int, justify float64, rtl bool) *TextFrag {
	st := it.style
	tf := &TextFrag{Size: st.FontSize, Color: st.Color, Decoration: st.TextDecoration, Runes: it.runes[from:to],
		Italic: st.FontStyle != css.FontNormal}
	pen := 0.0
	var runs []text.Run
	for _, run := range it.runs {
		if run.End <= from || run.Start >= to {
			continue
		}
		runs = append(runs, run)
	}
	if rtl {
		for i, j := 0, len(runs)-1; i < j; i, j = i+1, j-1 {
			runs[i], runs[j] = runs[j], runs[i]
		}
	}
	// Within a run HarfBuzz already returns glyphs in visual order.
	for _, run := range runs {
		if tf.Face == nil {
			tf.Face = run.Face
		}
		texts := text.ClusterTexts(run, it.runes)
		for gi, g := range run.Glyphs {
			if g.Cluster < from || g.Cluster >= to {
				continue
			}
			txt := texts[gi]
			tf.Glyphs = append(tf.Glyphs, PlacedGlyph{GID: g.GID, X: pen + g.XOffset, Y: -g.YOffset, Text: txt})
			pen += g.Advance + st.LetterSpacing
			if justify != 0 && g.Cluster < len(it.runes) && it.runes[g.Cluster] == ' ' {
				pen += justify
			}
			if run.Face != tf.Face {
				tf.mixed = append(tf.mixed, mixedGlyph{len(tf.Glyphs) - 1, run.Face})
			}
		}
	}
	tf.Width = pen
	return tf
}

// lineHasImage reports whether a line holds an inline image.
func lineHasImage(ln *Fragment) bool {
	for _, c := range ln.Children {
		if c.Image != nil {
			return true
		}
	}
	return false
}

// shiftFragment moves a fragment tree.
func shiftFragment(f *Fragment, dx, dy float64) {
	f.X += dx
	f.Y += dy
	for _, c := range f.Children {
		shiftFragment(c, dx, dy)
	}
}

// textIntrinsic returns the min/max content widths of a text box.
func (d *Doc) textIntrinsic(b *Box) (float64, float64) {
	runes, _ := processWhiteSpace(b.Text, b.Style, true)
	if b.Style.TextTransform != css.TransformNone {
		runes = transformText(runes, b.Style.TextTransform)
	}
	if txt, ok := d.dynamicText(b); ok {
		runes = []rune(txt)
	}
	// Trim trailing space.
	for len(runes) > 0 && runes[len(runes)-1] == ' ' && b.Style.WhiteSpace.Collapses() {
		runes = runes[:len(runes)-1]
	}
	if len(runes) == 0 {
		return 0, 0
	}
	runs := d.fonts.Shape(text.Item{Text: runes, Families: b.Style.FontFamily, Weight: b.Style.FontWeight,
		Style: b.Style.FontStyle, Size: b.Style.FontSize, RTL: b.Style.Direction == css.RTL, Lang: d.lang,
		Features: b.Style.FontFeatures, Vertical: d.turned, Orientation: b.Style.Orientation()})
	prefix := prefixAdvances(runs, len(runes), b.Style.LetterSpacing)
	total := prefix[len(runes)]
	if !b.Style.WhiteSpace.Wraps() {
		return total, total
	}
	// Max: longest segment between mandatory breaks; min: longest piece
	// between any breaks.
	brs := text.Breaks(runes)
	mn, mx := 0.0, 0.0
	segStart, lineStart := 0, 0
	for _, br := range brs {
		end := br.Pos
		mend := end
		for mend > segStart && runes[mend-1] == ' ' {
			mend--
		}
		mn = maxf(mn, prefix[mend]-prefix[segStart])
		segStart = end
		if br.Mandatory {
			lend := end
			for lend > lineStart && (runes[lend-1] == ' ' || runes[lend-1] == '\n') {
				lend--
			}
			mx = maxf(mx, prefix[lend]-prefix[lineStart])
			lineStart = end
		}
	}
	lend := len(runes)
	for lend > lineStart && runes[lend-1] == ' ' {
		lend--
	}
	mx = maxf(mx, prefix[lend]-prefix[lineStart])
	if d.breakable || b.Style.OverflowWrap == css.OverflowWrapAnywhere || b.Style.WordBreak == css.WordBreakBreakAll {
		// Words may break anywhere: the minimum is the widest grapheme.
		mn = 0
		for i := 0; i < len(runes); i++ {
			mn = maxf(mn, prefix[i+1]-prefix[i])
		}
	}
	return mn, mx
}

// inlineContentIntrinsic measures the inline content of a block/inline
// box as a paragraph.
func (d *Doc) inlineContentIntrinsic(b *Box) (float64, float64) {
	p := d.flatten(b, 0, 0, false)
	mn, mx := 0.0, 0.0
	// Max: sum of all widths between forced breaks. Min: widest
	// unbreakable run (text segments glued to adjacent open/close edges
	// and atomics without a break opportunity between).
	lineW := 0.0    // width of the current line including trailing spaces
	lineTrim := 0.0 // width up to the last non-space content
	segW := 0.0
	for _, it := range p.items {
		switch it.kind {
		case itemOpen, itemClose:
			lineW += it.edge
			lineTrim = lineW
			segW += it.edge
		case itemAtomic:
			// An atomic inline contributes its own min/max content (plus
			// margins), not the width it was laid out at: an inline-block
			// its content widths, an image its natural size.
			e := resolveEdges(it.box.Style, 0)
			m := e.margin[css.Left] + e.margin[css.Right]
			imin, imax := d.intrinsic(it.box)
			amin, amax := imin+m, imax+m
			lineW += amax
			lineTrim = lineW
			segW += amin
			mn = maxf(mn, segW)
			segW = 0
		case itemBreak:
			mx = maxf(mx, lineTrim)
			lineW, lineTrim = 0, 0
			mn = maxf(mn, segW)
			segW = 0
		case itemText:
			n := len(it.runes)
			pos := 0
			for pos < n {
				segEnd := n
				mand := false
				for _, br := range p.breaks {
					if br.Pos > it.start+pos {
						if br.Pos-it.start < n {
							segEnd = br.Pos - it.start
							mand = br.Mandatory
						}
						break
					}
				}
				if it.nowrap && !mand {
					segEnd = n
				}
				measEnd := segEnd
				for measEnd > pos && it.runes[measEnd-1] == ' ' {
					measEnd--
				}
				w := it.width(pos, measEnd)
				full := it.width(pos, segEnd)
				segW += w
				anywhere := d.breakable || it.style.OverflowWrap == css.OverflowWrapAnywhere || it.style.WordBreak == css.WordBreakBreakAll
				if anywhere && !it.nowrap {
					for g := pos; g < measEnd; g++ {
						mn = maxf(mn, it.width(g, g+1))
					}
					segW = 0
				}
				if segEnd < n || !it.nowrap {
					mn = maxf(mn, segW)
					segW = 0
				}
				if measEnd > pos {
					lineTrim = lineW + w
				}
				lineW += full
				if mand {
					mx = maxf(mx, lineTrim)
					lineW, lineTrim = 0, 0
				}
				pos = segEnd
			}
		}
	}
	mn = maxf(mn, segW)
	mx = maxf(mx, lineTrim)
	return mn, mx
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// smallCapsItems splits a small-caps text item into runs: lowercase
// letters become capitals at 80% of the size, the rest keeps the style
// (measured against the reference: the spaces keep their full width).
func (d *Doc) smallCapsItems(it *item) []*item {
	small := d.smallCaps[it.style]
	if small == nil {
		small = it.style.Clone()
		small.FontSize = it.style.FontSize * 0.8
		small.FontVariantCaps = false
		// The smaller letters stay in their inline box's line: they add
		// nothing to the line height (measured).
		small.LineHeightNone = true
		if d.smallCaps == nil {
			d.smallCaps = map[*css.Style]*css.Style{}
		}
		d.smallCaps[it.style] = small
	}
	var out []*item
	start := 0
	flush := func(end int, lower bool) {
		if end <= start {
			return
		}
		n := &item{kind: itemText, box: it.box, style: it.style}
		runes := append([]rune(nil), it.runes[start:end]...)
		if lower {
			n.style = small
			for i, r := range runes {
				runes[i] = unicode.ToUpper(r)
			}
		}
		n.runes = runes
		out = append(out, n)
		start = end
	}
	lower := false
	for i, r := range it.runes {
		l := unicode.IsLower(r)
		if i > 0 && l != lower {
			flush(i, lower)
		}
		lower = l
	}
	flush(len(it.runes), lower)
	return out
}

// hyphen returns the hyphen glyph of a style's font.
func (d *Doc) hyphen(st *css.Style) hyphenGlyph {
	if g, ok := d.hyphenGlyphs[st]; ok {
		return g
	}
	var g hyphenGlyph
	runs := d.fonts.Shape(text.Item{Text: []rune{'-'}, Families: st.FontFamily, Weight: st.FontWeight,
		Style: st.FontStyle, Size: st.FontSize, Lang: d.lang})
	if len(runs) > 0 && len(runs[0].Glyphs) > 0 {
		g = hyphenGlyph{face: runs[0].Face, gid: runs[0].Glyphs[0].GID, w: runs[0].Glyphs[0].Advance}
	}
	if d.hyphenGlyphs == nil {
		d.hyphenGlyphs = map[*css.Style]hyphenGlyph{}
	}
	d.hyphenGlyphs[st] = g
	return g
}

// addHyphen appends the hyphen a line break inside a word shows.
func (d *Doc) addHyphen(tf *TextFrag, st *css.Style) {
	g := d.hyphen(st)
	if g.face == nil {
		return
	}
	tf.Glyphs = append(tf.Glyphs, PlacedGlyph{GID: g.gid, X: tf.Width, Text: "-"})
	if tf.Face == nil {
		tf.Face = g.face
	} else if g.face != tf.Face {
		tf.mixed = append(tf.mixed, mixedGlyph{len(tf.Glyphs) - 1, g.face})
	}
	tf.Width += g.w
	tf.Runes = append(append([]rune(nil), tf.Runes...), '-')
}

// spaceShrink is how much of their width justified spaces may give up to
// pull more onto a line (measured: 15% fits, 16% does not).
const spaceShrink = 0.15

// spaceWidth sums the advances of the spaces in a line's pieces.
func spaceWidth(pieces []piece) float64 {
	w := 0.0
	for _, pc := range pieces {
		if pc.it.kind != itemText {
			continue
		}
		for i := pc.from; i < pc.to; i++ {
			if pc.it.runes[i] == ' ' {
				w += pc.it.width(i, i+1)
			}
		}
	}
	return w
}

// lineAlignment resolves a line's text-align into where its content
// starts and what each space gains (or gives up) with free space left.
func lineAlignment(ln *line, free float64, rtl, last bool) (startX, justifyExtra float64) {
	align := ln.align
	switch align {
	case css.AlignStart:
		if rtl {
			align = css.AlignRight
		} else {
			align = css.AlignLeft
		}
	case css.AlignEnd:
		if rtl {
			align = css.AlignLeft
		} else {
			align = css.AlignRight
		}
	}
	spaces := 0
	for _, pc := range ln.pieces {
		if pc.it.kind == itemText {
			for _, r := range pc.it.runes[pc.from:pc.to] {
				if r == ' ' {
					spaces++
				}
			}
		}
	}
	switch {
	case free > 0 && align == css.AlignRight:
		startX = free
	case free > 0 && align == css.AlignCenter:
		startX = free / 2
	case free > 0 && align == css.AlignJustify && !last && spaces > 0:
		justifyExtra = free / float64(spaces)
	case free < 0 && align == css.AlignJustify && spaces > 0:
		// The line was filled on the strength of its spaces shrinking.
		justifyExtra = free / float64(spaces)
	}
	return startX, justifyExtra
}

// replaceText applies text-replace pairs to a text node's characters.
func replaceText(text []rune, pairs []string) []rune {
	if len(pairs) < 2 {
		return text
	}
	s := string(text)
	for i := 0; i+1 < len(pairs); i += 2 {
		s = strings.ReplaceAll(s, pairs[i], pairs[i+1])
	}
	return []rune(s)
}

// leaderFragment repeats a leader's pattern across width w, the copies
// ending at the right edge so dot leaders line up down a list.
func (d *Doc) leaderFragment(it *item, w float64) *TextFrag {
	one := d.textFragment(it, 0, len(it.runes), 0, false)
	tf := &TextFrag{Face: one.Face, Size: one.Size, Color: one.Color, Decoration: one.Decoration, Baseline: one.Baseline, Italic: one.Italic, Width: w}
	pw := one.Width
	if pw <= 0 || w <= 0 {
		return tf
	}
	n := int(w / pw)
	start := w - float64(n)*pw
	for k := 0; k < n; k++ {
		for _, g := range one.Glyphs {
			tf.Glyphs = append(tf.Glyphs, PlacedGlyph{GID: g.GID, X: start + float64(k)*pw + g.X, Y: g.Y, Text: g.Text})
		}
		tf.Runes = append(tf.Runes, it.runes...)
	}
	return tf
}

// keepLines moves the page and column breaks between a block's lines so
// that at least orphans lines stay before each break and widows lines
// go after it (CSS Fragmentation §4.4): a break leaving too few lines
// after it comes that many lines earlier, as long as enough stay before
// it; one leaving too few before it, at the block's first line, takes
// the whole block to the next page unless it starts a page already or
// avoids a break before it, which comes first (CSS Fragmentation §4.4),
// or is the anonymous part of a paragraph a block inside it split. The
// lines from the moved break on are placed again, one below the other.
func (lb *lineBuilder) keepLines() {
	pg, ls := lb.pg, lb.frags
	n := len(ls)
	if pg == nil || pg.seq == nil && pg.cols == nil || n < 2 || lb.footnotes {
		return
	}
	orphans, widows := max(lb.st.Orphans, 1), max(lb.st.Widows, 1)
	if orphans == 1 && widows == 1 {
		return
	}
	for _, l := range ls {
		if l.H > pg.usable(l.Y)+0.01 {
			return
		}
	}
	page := func(i int) int { return pg.pageOf(ls[i].Y) }
	gaps := make([]float64, n)
	for i := 1; i < n; i++ {
		if page(i) == page(i-1) {
			gaps[i] = maxf(ls[i].Y-(ls[i-1].Y+ls[i-1].H), 0)
		}
	}
	start := 0
	for k := 1; k < n; k++ {
		if page(k) == page(k-1) {
			continue
		}
		e := k + 1
		for e < n && page(e) == page(k) {
			e++
		}
		nk := k
		if e-k < widows {
			nk = k - (widows - (e - k))
		}
		if nk-start < orphans {
			nk = k
			if start == 0 && ls[0].Y > pg.flowTop(ls[0].Y)+0.01 && k < orphans && lb.st.BreakBefore != css.BreakAvoid && !lb.b.Anonymous {
				nk = 0
			}
		}
		if nk >= k || nk < start {
			start = k
			continue
		}
		y := pg.pageStart(pg.bottom(ls[nk].Y))
		for i := nk; i < n; i++ {
			if i > nk {
				y = pg.fit(ls[i-1].Y+ls[i-1].H+gaps[i], ls[i].H)
			}
			shiftFragment(ls[i], 0, y-ls[i].Y)
		}
		start, k = nk, nk
	}
	last := ls[n-1]
	lb.curY = last.Y + last.H
	lb.lastBaseline = last.Y + last.Baseline
}
