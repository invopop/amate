// Package layout turns a styled DOM into positioned fragments on pages.
package layout

import (
	"bytes"
	"slices"
	"strconv"
	"strings"

	"github.com/invopop/amate/internal/svg"

	"golang.org/x/net/html"

	"github.com/invopop/amate/internal/css"
)

// BoxKind classifies boxes for layout.
type BoxKind uint8

// Box kinds.
const (
	BlockBox         BoxKind = iota // block container (block, list-item, anonymous)
	InlineBox                       // non-replaced inline element
	TextBox                         // text run
	AtomicInlineBox                 // inline-block, inline-flex, inline-table, inline replaced
	FlexBox                         // flex container
	GridBox                         // grid container
	TableBox                        // table wrapper
	TableRowGroupBox                // thead/tbody/tfoot
	TableRowBox                     // tr
	TableCellBox                    // td/th
	ReplacedBox                     // block-level img
	LineBreakBox                    // <br>
)

func (k BoxKind) String() string {
	return [...]string{"block", "inline", "text", "atomic", "flex", "grid", "table", "rowgroup", "row", "cell", "replaced", "br"}[k]
}

// Box is a node of the box tree.
type Box struct {
	Kind      BoxKind
	Node      *html.Node
	Style     *css.Style
	Parent    *Box
	Children  []*Box
	Text      []rune
	Image     *Image
	Pseudo    string
	Anonymous bool
	// para is the box's inline content shaped ahead of its layout by a
	// table's prefetcher (see layoutTable); flatten takes it, once.
	para *paraFuture
	// BaselineFirst makes an inline-block align on its first line's
	// baseline, as an inline table does (a list box).
	BaselineFirst bool
	// AfterOutOfFlow marks a box preceded by an absolutely positioned or
	// fixed sibling, which counts as content on its page for forced
	// breaks (measured).
	AfterOutOfFlow bool
	Href           string
	// Field is the PDF form field an input that pdf-form enables becomes, nil for none.
	Field   *Field
	ColSpan int
	RowSpan int
	Marker  bool // list-item marker box
	// Contents marks a display: contents element, whose children are
	// hoisted into its parent at build time.
	Contents bool
	// lastStray is the anonymous row collecting a table's stray cells.
	lastStray *Box
	// Hang is the width of an outside footnote marker drawn left of the
	// first line, which the line keeps its full width beside.
	Hang float64
	// Strings are the resolved string-set values (one per Style.StringSet
	// entry) and Counters the counter values at an element with an id,
	// both filled by assignCounters.
	Strings  []string
	Counters map[string]int
	// CounterVals holds, for a box that resets or increments counters,
	// their values after its own operations (what a page margin box
	// shows for the page the box starts on).
	CounterVals map[string]int
	// BgImage is the loaded background image. Abs lists the absolutely
	// positioned boxes whose containing block this box is; Fixed marks a
	// position: fixed box, repeated on every page.
	BgImage *Image
	Abs     []*Box
	Fixed   bool
	// After is, for an absolutely positioned box, the in-flow box before
	// it among its parent's children (nil when it comes first): where it
	// would have been, its static position, follows that box.
	After *Box
	// FootnoteNo numbers a float: footnote box, from assignCounters; a
	// call box points at its footnote body through Footnote.
	FootnoteNo int
	Footnote   *Box
	// Inline content of a block or cell is a single anonymous block child
	// when mixed with blocks; otherwise inline children live directly.

	// intrinsic size caches (word-based, and character-based for flex minimums)
	minW, maxW    float64
	intrinsicSet  bool
	minWB, maxWB  float64
	intrinsicSetB bool
	// the shrink-to-fit available width the caches were measured under
	// (percentage widths of replaced boxes resolve against it)
	intrAvail, intrAvailB float64
}

// IsInline reports whether the box takes part in inline formatting.
func (b *Box) IsInline() bool {
	switch b.Kind {
	case InlineBox, TextBox, AtomicInlineBox, LineBreakBox:
		return true
	}
	return false
}

func (b *Box) add(c *Box) {
	c.Parent = b
	b.Children = append(b.Children, c)
}

// Tag returns the element name, or "" for anonymous/text boxes.
func (b *Box) Tag() string {
	if b.Node != nil && b.Node.Type == html.ElementNode {
		return b.Node.Data
	}
	return ""
}

func attr(n *html.Node, key string) string {
	if n == nil {
		return ""
	}
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

// builder constructs the box tree.
type builder struct {
	// oofPending is set once an out-of-flow box has been registered since
	// the last in-flow sibling (see Box.AfterOutOfFlow).
	oofPending bool
	// parents is the stack of boxes whose children are being built, so an
	// out-of-flow box can keep its parent (it is not among the children).
	parents []*Box
	res     *css.Resolver
	images  ImageLoader
	running map[string]*Box
	// units sizes form controls: 1ch and 1lh of a style (form.go).
	units func(st *css.Style) (ch, lh float64)
	// targets holds resolved target-counter(…, page) texts from an
	// earlier layout pass, keyed "page:<style>:<id>".
	targets map[string]string
	// cbs is the stack of containing blocks for absolutely positioned
	// boxes: the root and every positioned ancestor.
	cbs []*Box
	// quoteDepth is how many quotes are open where the builder is.
	quoteDepth int
}

// quoteMark is the opening (side 0) or closing (side 1) mark of a quote
// depth levels deep: the deepest pair of quotes serves any deeper
// level, and quotes: auto takes the pairs of the element's language.
func quoteMark(st *css.Style, n *html.Node, depth, side int) string {
	qs := st.Quotes
	if qs == nil {
		qs = css.QuotesFor(langOf(n))
	}
	pairs := len(qs) / 2
	if pairs == 0 {
		return ""
	}
	return qs[2*min(depth, pairs-1)+side]
}

// langOf is the language of a node: the lang attribute of the node or
// its nearest ancestor that has one.
func langOf(n *html.Node) string {
	for ; n != nil; n = n.Parent {
		if n.Type != html.ElementNode {
			continue
		}
		for _, a := range n.Attr {
			if a.Key == "lang" || a.Key == "xml:lang" || a.Namespace == "xml" && a.Key == "lang" {
				return a.Val
			}
		}
	}
	return ""
}

// ImageLoader resolves an image source to a decoded image, or nil.
type ImageLoader func(src string) *Image

// BuildTree creates the box tree for the document body. Running elements
// are removed from the flow and returned by name.
func BuildTree(doc *html.Node, res *css.Resolver, images ImageLoader) (root *Box, running map[string]*Box) {
	return buildTree(doc, res, images, nil, nil)
}

func buildTree(doc *html.Node, res *css.Resolver, images ImageLoader, targets map[string]string, units func(*css.Style) (float64, float64)) (root *Box, running map[string]*Box) {
	b := &builder{res: res, images: images, running: map[string]*Box{}, targets: targets, units: units}
	var htmlEl *html.Node
	for c := doc.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && c.Data == "html" {
			htmlEl = c
		}
	}
	if htmlEl == nil {
		htmlEl = doc
	}
	root = b.element(htmlEl)
	if root == nil {
		root = &Box{Kind: BlockBox, Style: res.Style(htmlEl), Node: htmlEl}
	}
	fixupTree(root)
	for _, rb := range b.running {
		fixupTree(rb)
	}
	return root, b.running
}

// element builds the box for an element and its subtree.
func (b *builder) element(n *html.Node) *Box {
	st := b.res.Style(n)
	if st.Display == css.DisplayNone {
		return nil
	}
	box := &Box{Node: n, Style: st}
	if st.BackgroundImage != "" && b.images != nil {
		box.BgImage = b.images(st.BackgroundImage)
	}
	if len(b.cbs) == 0 || st.Position != css.PositionStatic || st.Contain&(css.ContainLayout|css.ContainPaint) != 0 {
		b.cbs = append(b.cbs, box)
		defer func() { b.cbs = b.cbs[:len(b.cbs)-1] }()
	}
	switch n.Data {
	case "br":
		box.Kind = LineBreakBox
		return box
	case "img", "svg":
		if n.Data == "svg" && n.Namespace != "svg" {
			break
		}
		box.Kind = ReplacedBox
		if st.IsInlineLevel() {
			box.Kind = AtomicInlineBox
		}
		if n.Data == "svg" {
			// An inline SVG element: serialised back to markup and drawn
			// like an image of it, its children never becoming boxes.
			box.Image = inlineSVG(n)
		} else if b.images != nil {
			box.Image = b.images(attr(n, "src"))
		}
		if box.Image == nil {
			box.Image = &Image{W: 0, H: 0, Missing: true}
		}
		if st.Position == css.PositionFixed || st.Position == css.PositionAbsolute {
			box.Kind = ReplacedBox
			b.outOfFlow(box, st)
			return nil
		}
		return box
	case "input", "textarea", "select":
		box.Kind = kindFor(st.Display)
		if b.formControl(n, box) {
			return box
		}
		if st.ContentSet && len(st.Content) > 0 {
			// Content replaces the children; the pseudo-elements still
			// apply (the radio button's dot is a ::before).
			b.pseudo(n, box, "before")
			b.generated(box, st.Content, st)
			b.pseudo(n, box, "after")
			return box
		}
		b.children(n, box)
		return box
	case "a":
		box.Href = attr(n, "href")
	case "td", "th":
		box.ColSpan, _ = strconv.Atoi(attr(n, "colspan"))
		box.RowSpan, _ = strconv.Atoi(attr(n, "rowspan"))
		if box.ColSpan < 1 {
			box.ColSpan = 1
		}
		if box.RowSpan < 1 {
			box.RowSpan = 1
		}
	}
	box.Kind = kindFor(st.Display)
	if st.Display == css.DisplayContents {
		// The element itself generates no box: its children take its
		// place in the parent.
		box.Kind = BlockBox
		box.Contents = true
		b.children(n, box)
		return box
	}
	if st.Position == css.PositionRunning {
		// Out of flow: becomes the content of page margin boxes.
		box.Kind = BlockBox
		b.children(n, box)
		b.running[st.Running] = box
		return nil
	}
	if st.Position == css.PositionFixed || st.Position == css.PositionAbsolute {
		// Out of flow: laid out against its containing block (the nearest
		// positioned ancestor, else the first page area) once that block's
		// size is known; fixed boxes repeat on every page.
		if box.Kind != FlexBox && box.Kind != GridBox && box.Kind != TableBox && box.Kind != ReplacedBox {
			box.Kind = BlockBox // blockified; stray cells get an anonymous table
		}
		b.children(n, box)
		b.outOfFlow(box, st)
		return nil
	}
	if st.Float == css.FloatFootnote {
		// A footnote: the body, opened by its marker, is laid out as a block
		// in the page's footnote area when the line holding the call is
		// placed; the call takes the element's place in the text.
		box.Kind = BlockBox
		b.children(n, box)
		marker := b.footnotePseudo(n, st, "footnote-marker")
		box.Children = append([]*Box{marker}, box.Children...)
		marker.Parent = box
		call := b.footnotePseudo(n, st, "footnote-call")
		call.Footnote = box
		return call
	}
	// `content` on an element replaces its children (GCPM).
	if st.ContentSet && len(st.Content) > 0 && n.Data != "img" {
		b.generated(box, st.Content, st)
		return box
	}
	b.children(n, box)
	return box
}

func kindFor(d css.Display) BoxKind {
	switch d {
	case css.DisplayInline:
		return InlineBox
	case css.DisplayInlineBlock, css.DisplayInlineFlex, css.DisplayInlineTable:
		return AtomicInlineBox
	case css.DisplayFlex:
		return FlexBox
	case css.DisplayGrid:
		return GridBox
	case css.DisplayTable:
		return TableBox
	case css.DisplayTableRow:
		return TableRowBox
	case css.DisplayTableCell:
		return TableCellBox
	case css.DisplayTableRowGroup, css.DisplayTableHeaderGroup, css.DisplayTableFooterGroup:
		return TableRowGroupBox
	case css.DisplayTableColumn, css.DisplayTableColumnGroup, css.DisplayTableCaption:
		return BlockBox
	}
	return BlockBox
}

// children appends the ::before box, child boxes and the ::after box.
func (b *builder) children(n *html.Node, box *Box) {
	b.pseudo(n, box, "before")
	if box.Style.Display == css.DisplayListItem {
		marker := &Box{Node: n, Style: markerStyle(box.Style), Kind: InlineBox, Marker: true, Pseudo: "marker"}
		if t := box.Style.ListStyleType; numbered(t) {
			marker.add(&Box{Kind: TextBox, Text: []rune("0"), Style: marker.Style, Node: n, Pseudo: "counter:list-item:" + t})
			marker.add(&Box{Kind: TextBox, Text: []rune(". "), Style: marker.Style, Node: n})
			box.add(marker)
		} else if txt := markerText(t); txt != "" {
			marker.add(&Box{Kind: TextBox, Text: []rune(txt), Style: marker.Style, Node: n})
			box.add(marker)
		}
	}
	savedOOF := b.oofPending
	b.oofPending = false
	b.parents = append(b.parents, box)
	defer func() {
		b.oofPending = savedOOF
		b.parents = b.parents[:len(b.parents)-1]
	}()
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		switch c.Type {
		case html.ElementNode:
			if cb := b.element(c); cb != nil {
				cb.AfterOutOfFlow = b.oofPending
				b.oofPending = false
				if cb.Contents {
					for _, gc := range cb.Children {
						box.add(gc)
					}
				} else {
					box.add(cb)
				}
			}
		case html.TextNode:
			if c.Data == "" {
				continue
			}
			box.add(&Box{Kind: TextBox, Text: []rune(c.Data), Style: box.Style, Node: c})
		}
	}
	b.pseudo(n, box, "after")
	if box.Style.Display == css.DisplayListItem {
		sinkMarker(box)
	}
}

// sinkMarker moves a list item's marker into the block its content starts
// with, so the marker sits on that block's first line rather than on a
// line of its own.
func sinkMarker(li *Box) {
	i := slices.IndexFunc(li.Children, func(c *Box) bool { return c.Marker })
	if i < 0 {
		return
	}
	marker := li.Children[i]
	target := li
	for {
		first := firstInFlow(target.Children, marker)
		if first == nil || first.Kind != BlockBox {
			break
		}
		target = first
	}
	if target == li {
		return
	}
	li.Children = slices.Delete(li.Children, i, i+1)
	marker.Parent = target
	target.Children = slices.Insert(target.Children, 0, marker)
}

// firstInFlow returns the first child that is neither skip, collapsible
// whitespace, a float nor positioned out of flow.
func firstInFlow(children []*Box, skip *Box) *Box {
	for _, c := range children {
		switch {
		case c == skip, isWhitespaceText(c):
		case c.Kind != TextBox && (c.Style.Float != css.FloatNone || c.Style.Position == css.PositionAbsolute || c.Style.Position == css.PositionFixed):
		default:
			return c
		}
	}
	return nil
}

// pseudo builds the ::before or ::after box of n, when it generates one.
func (b *builder) pseudo(n *html.Node, box *Box, which string) {
	if ps := b.res.Pseudo(n, which); ps != nil && ps.Display != css.DisplayNone {
		pb := &Box{Node: n, Style: ps, Pseudo: which, Kind: pseudoKind(ps.Display)}
		b.generated(pb, ps.Content, ps)
		b.addPseudo(box, pb, ps)
	}
}

// addPseudo attaches a ::before/::after box: in flow, or out of it when
// it is absolutely positioned (the element itself is on the containing
// block stack while its children are built).
func (b *builder) addPseudo(box, pb *Box, ps *css.Style) {
	if ps.Position == css.PositionAbsolute || ps.Position == css.PositionFixed {
		pb.Kind = BlockBox
		pb.Parent = box
		cb := b.cbs[0]
		if ps.Position == css.PositionAbsolute && len(b.cbs) > 0 && b.cbs[len(b.cbs)-1] == box {
			cb = box
		} else if ps.Position == css.PositionAbsolute && len(b.cbs) > 1 {
			cb = b.cbs[len(b.cbs)-1]
		}
		pb.Fixed = ps.Position == css.PositionFixed
		cb.Abs = append(cb.Abs, pb)
		return
	}
	box.add(pb)
}

// pseudoKind picks the box kind of generated content: inline stays
// inline, everything else (block, and the `display: table` of the
// classic clearfix, which has no rows to be a table) is a block that
// still honours `clear`.
func pseudoKind(d css.Display) BoxKind {
	switch kindFor(d) {
	case InlineBox:
		return InlineBox
	case TableCellBox:
		// A ::before cell sits in its row beside the element's own
		// content (a heading laid out as a table row with its number
		// in the first cell).
		return TableCellBox
	}
	return BlockBox
}

// generated fills a box from a content list. Counters are resolved later
// (page counters need pagination), so counter items become TextBoxes
// flagged through Box.Pseudo == "counter:<name>".
func (b *builder) generated(box *Box, items []css.ContentItem, st *css.Style) {
	for _, it := range items {
		switch it.Kind {
		case css.ContentString:
			box.add(&Box{Kind: TextBox, Text: []rune(it.Text), Style: st, Node: box.Node})
		case css.ContentCounter:
			cb := &Box{Kind: TextBox, Text: []rune("0"), Style: st, Node: box.Node, Pseudo: "counter:" + it.Text + ":" + it.Style}
			box.add(cb)
		case css.ContentCounters:
			cb := &Box{Kind: TextBox, Text: []rune("0"), Style: st, Node: box.Node, Pseudo: "counters:" + it.Text + ":" + it.Style + ":" + it.Sep}
			box.add(cb)
		case css.ContentAttr:
			if box.Node != nil {
				box.add(&Box{Kind: TextBox, Text: []rune(attr(box.Node, it.Text)), Style: st, Node: box.Node})
			}
		case css.ContentURL:
			ib := &Box{Kind: AtomicInlineBox, Style: st, Node: box.Node}
			if b.images != nil {
				ib.Image = b.images(it.Text)
			}
			if ib.Image != nil {
				box.add(ib)
			}
		case css.ContentOpenQuote, css.ContentNoOpenQuote:
			if q := quoteMark(st, box.Node, b.quoteDepth, 0); q != "" && it.Kind == css.ContentOpenQuote {
				box.add(&Box{Kind: TextBox, Text: []rune(q), Style: st, Node: box.Node})
			}
			b.quoteDepth++
		case css.ContentCloseQuote, css.ContentNoCloseQuote:
			if b.quoteDepth == 0 {
				break // a close with nothing open draws nothing
			}
			b.quoteDepth--
			if q := quoteMark(st, box.Node, b.quoteDepth, 1); q != "" && it.Kind == css.ContentCloseQuote {
				box.add(&Box{Kind: TextBox, Text: []rune(q), Style: st, Node: box.Node})
			}
		case css.ContentLeader:
			box.add(&Box{Kind: TextBox, Text: []rune(it.Text), Style: st, Node: box.Node, Pseudo: "leader"})
		case css.ContentElement:
			// Only valid in page margin boxes; handled by the page layout.
			box.Pseudo = "element:" + it.Text
		case css.ContentText:
			box.add(&Box{Kind: TextBox, Text: []rune(textContent(box.Node)), Style: st, Node: box.Node})
		case css.ContentStringRef:
			// Resolved per page by the page layout, like page counters.
			box.add(&Box{Kind: TextBox, Text: []rune("x"), Style: st, Node: box.Node, Pseudo: "string:" + it.Text + ":" + it.Policy})
		case css.ContentTargetCounter:
			href := it.Text
			if strings.HasPrefix(href, "attr:") && box.Node != nil {
				href = attr(box.Node, href[5:])
			}
			key := it.Sep + ":" + it.Style + ":" + strings.TrimPrefix(href, "#")
			txt := "0"
			if v, ok := b.targets[key]; ok {
				txt = v
			}
			box.add(&Box{Kind: TextBox, Text: []rune(txt), Style: st, Node: box.Node, Pseudo: "target:" + key})
		}
	}
}

// textContent is the element's text with whitespace collapsed, what
// content() in string-set yields.
func textContent(n *html.Node) string {
	if n == nil {
		return ""
	}
	var sb strings.Builder
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.TextNode {
			sb.WriteString(n.Data)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return strings.Join(strings.Fields(sb.String()), " ")
}

func markerStyle(parent *css.Style) *css.Style {
	st := parent.Clone()
	st.Display = css.DisplayInline
	st.Margin = [4]css.Value{css.Pt(0), css.Pt(0), css.Pt(0), css.Pt(0)}
	st.Padding = st.Margin
	for i := range st.Border {
		st.Border[i] = css.Border{}
	}
	st.Background = css.Transparent
	st.BackgroundImage, st.BackgroundGradient = "", nil
	st.BoxShadow = nil
	st.ContentSet = false
	st.Content = nil
	return st
}

// numbered reports a list-style-type whose marker is the item's number.
func numbered(t string) bool {
	switch t {
	case "decimal", "decimal-leading-zero", "lower-alpha", "upper-alpha", "lower-roman", "upper-roman", "lower-latin", "upper-latin":
		return true
	}
	return false
}

func markerText(t string) string {
	switch t {
	case "none", "":
		return ""
	case "disc":
		return "• "
	case "circle":
		return "◦ "
	case "square":
		return "▪ "
	}
	if len(t) > 0 && !strings.ContainsAny(t, " ") && len([]rune(t)) <= 3 {
		return t + " "
	}
	return ""
}

// fixupTree wraps mixed inline/block children in anonymous blocks, builds
// anonymous table parts and blockifies flex items.
func fixupTree(b *Box) {
	for _, c := range b.Children {
		fixupTree(c)
	}
	for _, a := range b.Abs {
		fixupTree(a)
	}
	switch b.Kind {
	case BlockBox, TableCellBox:
		wrapTableParts(b)
		wrapInlines(b)
	case FlexBox, GridBox:
		blockifyFlexItems(b)
	case TableBox:
		fixupTable(b)
	case TableRowGroupBox:
		fixupRowGroup(b)
	case TableRowBox:
		fixupRow(b)
	case InlineBox:
		// Block inside inline: treat the inline as a block container for
		// simplicity (rare in the templates: <a><img> is inline-level).
		for _, c := range b.Children {
			if !c.IsInline() {
				b.Kind = BlockBox
				wrapInlines(b)
				break
			}
		}
	}
}

func isWhitespaceText(c *Box) bool {
	if c.Kind != TextBox {
		return false
	}
	for _, r := range c.Text {
		if r != ' ' && r != '\n' && r != '\t' && r != '\r' && r != '\f' {
			return false
		}
	}
	return c.Style.WhiteSpace.Collapses()
}

// inlineLevel reports boxes that belong to an inline run: inline boxes
// and out-of-flow floats, which do not break the run (CSS 2.1 §9.2.1.1).
func inlineLevel(c *Box) bool {
	return c.IsInline() || isSideFloat(c.Style)
}

// wrapTableParts wraps table rows, cells and row groups that sit directly
// in a block (the content of an absolutely positioned <tr>, say) in an
// anonymous table (CSS 2.1 §17.2.1).
func wrapTableParts(b *Box) {
	has := false
	for _, c := range b.Children {
		if isTablePart(c) {
			has = true
			break
		}
	}
	if !has {
		return
	}
	var out, run []*Box
	flush := func() {
		if len(run) == 0 {
			return
		}
		t := &Box{Kind: TableBox, Style: anonymousStyle(b.Style), Anonymous: true, Parent: b}
		t.Style.Display = css.DisplayTable
		// The cells lost their table; give them the block's full width, as
		// a row of the table they came from would have had.
		t.Style.Width = css.Pct(100)
		for _, c := range run {
			if !isWhitespaceText(c) {
				t.add(c)
			}
		}
		fixupTable(t)
		out = append(out, t)
		run = nil
	}
	for _, c := range b.Children {
		if isTablePart(c) || (len(run) > 0 && isWhitespaceText(c)) {
			run = append(run, c)
		} else {
			flush()
			out = append(out, c)
		}
	}
	flush()
	b.Children = out
}

func isTablePart(c *Box) bool {
	return c.Kind == TableRowBox || c.Kind == TableCellBox || c.Kind == TableRowGroupBox
}

// wrapInlines ensures a block container has either only inline children
// or only block-level children (anonymous blocks around inline runs).
func wrapInlines(b *Box) {
	hasBlock := false
	for _, c := range b.Children {
		if !inlineLevel(c) {
			hasBlock = true
			break
		}
	}
	if !hasBlock {
		return
	}
	var out []*Box
	var run []*Box
	flush := func() {
		if len(run) == 0 {
			return
		}
		onlySpace := true
		for _, c := range run {
			if !isWhitespaceText(c) {
				onlySpace = false
				break
			}
		}
		if !onlySpace {
			anon := &Box{Kind: BlockBox, Style: anonymousStyle(b.Style), Anonymous: true, Parent: b}
			for _, c := range run {
				anon.add(c)
			}
			out = append(out, anon)
		}
		run = nil
	}
	for _, c := range b.Children {
		if inlineLevel(c) {
			run = append(run, c)
		} else {
			flush()
			out = append(out, c)
		}
	}
	flush()
	b.Children = out
}

// outOfFlow registers an absolutely positioned or fixed box with its
// containing block: the nearest positioned ancestor (the box itself is on
// the stack), else the first page area.
func (b *builder) outOfFlow(box *Box, st *css.Style) {
	cb := b.cbs[0]
	if st.Position == css.PositionAbsolute && len(b.cbs) > 1 {
		cb = b.cbs[len(b.cbs)-2]
	}
	box.Fixed = st.Position == css.PositionFixed
	cb.Abs = append(cb.Abs, box)
	b.oofPending = true
	if n := len(b.parents); n > 0 {
		// White space between blocks goes away; the box follows what
		// came before it.
		kids := b.parents[n-1].Children
		for i := len(kids) - 1; i >= 0 && box.After == nil; i-- {
			if !isWhitespaceText(kids[i]) {
				box.After = kids[i]
			}
		}
	}
	if n := len(b.parents); n > 0 && box.Parent == nil {
		// Not among its parent's children, but it still belongs there (the
		// page it lands on is its parent's).
		box.Parent = b.parents[n-1]
	}
}

// anonymousStyle inherits from the parent with box properties reset.
func anonymousStyle(parent *css.Style) *css.Style {
	st := parent.Clone()
	st.Display = css.DisplayBlock
	st.Position = css.PositionStatic
	st.Float = css.FloatNone
	st.Width = css.Value{K: css.Auto}
	st.Height = css.Value{K: css.Auto}
	st.MinWidth, st.MinHeight = css.Pt(0), css.Pt(0)
	st.MaxWidth, st.MaxHeight = css.Value{K: css.Auto}, css.Value{K: css.Auto}
	zero := [4]css.Value{css.Pt(0), css.Pt(0), css.Pt(0), css.Pt(0)}
	st.Margin, st.Padding = zero, zero
	st.MarginOutsideSet, st.MarginInsideSet = false, false
	st.PageFloat, st.ColumnFloat = false, false
	for i := range st.Border {
		st.Border[i] = css.Border{}
	}
	st.Radius = [4]float64{}
	st.Background = css.Transparent
	st.BackgroundImage, st.BackgroundGradient = "", nil
	st.BoxShadow = nil
	st.ContentSet, st.Content = false, nil
	st.BreakInside, st.BreakBefore, st.BreakAfter = css.BreakAuto, css.BreakAuto, css.BreakAuto
	st.PageGroupStart = false
	st.ColumnCount, st.ColumnWidth, st.ColumnSpan = 0, css.Value{K: css.Auto}, false
	st.ColumnHeight, st.ColumnWrap = css.Value{K: css.Auto}, ""
	st.StringSet = nil
	st.CounterReset, st.CounterIncrement = nil, nil
	st.Transform = nil
	st.Opacity, st.ZIndex, st.ZIndexSet = 1, 0, false
	st.Overflow, st.OverflowX, st.OverflowY = css.OverflowVisible, css.OverflowVisible, css.OverflowVisible
	st.Contain = 0
	st.FlexGrow, st.FlexShrink, st.FlexBasis = 0, 1, css.Value{K: css.Auto}
	st.Order = 0
	st.AlignSelf = css.AlignAuto
	return st
}

func blockifyFlexItems(b *Box) {
	var out []*Box
	var run []*Box
	flush := func() {
		if len(run) == 0 {
			return
		}
		onlySpace := true
		for _, c := range run {
			if !isWhitespaceText(c) {
				onlySpace = false
			}
		}
		if !onlySpace {
			anon := &Box{Kind: BlockBox, Style: anonymousStyle(b.Style), Anonymous: true, Parent: b}
			for _, c := range run {
				anon.add(c)
			}
			out = append(out, anon)
		}
		run = nil
	}
	for _, c := range b.Children {
		switch c.Kind {
		case TextBox:
			run = append(run, c)
		case LineBreakBox:
			// A <br> between flex items separates nothing.
			flush()
		case InlineBox:
			// Each inline element child is a flex item of its own; only
			// contiguous text runs share an anonymous item (Flexbox §4).
			flush()
			c.Kind = BlockBox
			out = append(out, c)
		case AtomicInlineBox:
			flush()
			c.Kind = blockKindOf(c)
			out = append(out, c)
		default:
			flush()
			out = append(out, c)
		}
	}
	flush()
	b.Children = out
}

func blockKindOf(c *Box) BoxKind {
	switch c.Style.Display {
	case css.DisplayInlineFlex:
		return FlexBox
	case css.DisplayInlineGrid:
		return GridBox
	case css.DisplayInlineTable:
		return TableBox
	}
	if c.Image != nil {
		return ReplacedBox
	}
	return BlockBox
}

// fixupTable makes the table's children row groups (wrapping stray rows),
// dropping anything else that is not a caption.
func fixupTable(t *Box) {
	var out []*Box
	var rows []*Box
	flushRows := func() {
		if len(rows) == 0 {
			return
		}
		g := &Box{Kind: TableRowGroupBox, Style: anonymousStyle(t.Style), Anonymous: true, Parent: t}
		g.Style.Display = css.DisplayTableRowGroup
		for _, r := range rows {
			g.add(r)
		}
		fixupRowGroup(g)
		out = append(out, g)
		rows = nil
	}
	for _, c := range t.Children {
		switch c.Kind {
		case TableRowGroupBox:
			flushRows()
			out = append(out, c)
		case TableRowBox:
			rows = append(rows, c)
		case TableCellBox:
			// Cells straight in a table share an anonymous row until a
			// row or group interrupts them.
			if n := len(rows); n > 0 && rows[n-1].Anonymous && rows[n-1].Kind == TableRowBox && t.lastStray == rows[n-1] {
				rows[n-1].add(c)
			} else {
				r := wrapCellInRow(t, c)
				t.lastStray = r
				rows = append(rows, r)
			}
		default:
			if isWhitespaceText(c) {
				continue
			}
			if c.Style.Display == css.DisplayTableCaption {
				flushRows()
				out = append(out, c)
				continue
			}
			// Misplaced content: put it in a cell of its own row.
			cell := &Box{Kind: TableCellBox, Style: anonymousStyle(t.Style), Anonymous: true, ColSpan: 1, RowSpan: 1}
			cell.Style.Display = css.DisplayTableCell
			cell.add(c)
			wrapInlines(cell)
			rows = append(rows, wrapCellInRow(t, cell))
		}
	}
	flushRows()
	t.Children = out
}

func wrapCellInRow(t *Box, cell *Box) *Box {
	r := &Box{Kind: TableRowBox, Style: anonymousStyle(t.Style), Anonymous: true, Parent: t}
	r.Style.Display = css.DisplayTableRow
	r.add(cell)
	return r
}

func fixupRowGroup(g *Box) {
	var out []*Box
	var cells []*Box
	flush := func() {
		if len(cells) == 0 {
			return
		}
		r := &Box{Kind: TableRowBox, Style: anonymousStyle(g.Style), Anonymous: true, Parent: g}
		r.Style.Display = css.DisplayTableRow
		for _, c := range cells {
			r.add(c)
		}
		out = append(out, r)
		cells = nil
	}
	for _, c := range g.Children {
		switch c.Kind {
		case TableRowBox:
			flush()
			out = append(out, c)
			fixupRow(c)
		case TableCellBox:
			cells = append(cells, c)
		default:
			if isWhitespaceText(c) {
				continue
			}
			cell := &Box{Kind: TableCellBox, Style: anonymousStyle(g.Style), Anonymous: true, ColSpan: 1, RowSpan: 1}
			cell.Style.Display = css.DisplayTableCell
			cell.add(c)
			wrapInlines(cell)
			cells = append(cells, cell)
		}
	}
	flush()
	g.Children = out
}

func fixupRow(r *Box) {
	var out []*Box
	var loose []*Box
	flush := func() {
		if len(loose) == 0 {
			return
		}
		cell := &Box{Kind: TableCellBox, Style: anonymousStyle(r.Style), Anonymous: true, ColSpan: 1, RowSpan: 1}
		cell.Style.Display = css.DisplayTableCell
		for _, c := range loose {
			cell.add(c)
		}
		wrapInlines(cell)
		out = append(out, cell)
		loose = nil
	}
	for _, c := range r.Children {
		if c.Kind == TableCellBox {
			flush()
			out = append(out, c)
			continue
		}
		if isWhitespaceText(c) {
			continue
		}
		loose = append(loose, c)
	}
	flush()
	r.Children = out
}

// footnotePseudo builds the ::footnote-call or ::footnote-marker box of a
// footnote element from the rules for that pseudo-element; the user agent
// sheet supplies the reference's defaults (the call superscript at 83%
// contributing no line height, the marker the counter and ". ").
func (b *builder) footnotePseudo(n *html.Node, st *css.Style, name string) *Box {
	ps := b.res.Pseudo(n, name)
	if ps == nil {
		ps = st.Clone()
		ps.Float, ps.Display, ps.ColumnFloat = css.FloatNone, css.DisplayInline, false
	}
	content := ps.Content
	if !ps.ContentSet || len(content) == 0 {
		content = []css.ContentItem{{Kind: css.ContentCounter, Text: "footnote", Style: "decimal"}}
	}
	box := &Box{Kind: InlineBox, Style: ps, Node: n, Pseudo: name}
	b.generated(box, content, ps)
	return box
}

// inlineSVG turns an svg element of the document into an image: the
// parser keeps its subtree as SVG-namespace nodes, which serialise back
// to the markup the SVG renderer reads. The size comes from the width,
// height and viewBox attributes, as for an SVG file.
func inlineSVG(n *html.Node) *Image {
	var buf bytes.Buffer
	if err := html.Render(&buf, n); err != nil {
		return &Image{Missing: true}
	}
	img := &Image{Data: buf.Bytes(), MIME: "image/svg+xml", SVG: true}
	img.W, img.H, _ = svg.Size(img.Data)
	return img
}
