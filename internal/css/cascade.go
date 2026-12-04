package css

import (
	"fmt"
	"sort"
	"strings"

	"github.com/andybalholm/cascadia"
	"golang.org/x/net/html"
)

type origin uint8

const (
	originUA origin = iota
	originAuthor
)

type matchRule struct {
	origin origin
	sel    cascadia.Sel
	spec   cascadia.Specificity
	order  int
	pseudo string
	decls  []Declaration
}

// declRef is a declaration that applies to an element, with its cascade
// position.
type declRef struct {
	d      *Declaration
	origin origin
	inline bool
	spec   cascadia.Specificity
	order  int
}

func (a declRef) less(b declRef) bool {
	if a.d.Important != b.d.Important {
		return !a.d.Important
	}
	if a.origin != b.origin {
		return a.origin < b.origin
	}
	if a.inline != b.inline {
		return !a.inline
	}
	for i := 0; i < 3; i++ {
		if a.spec[i] != b.spec[i] {
			return a.spec[i] < b.spec[i]
		}
	}
	return a.order < b.order
}

type pseudoKey struct {
	n      *html.Node
	pseudo string
}

// FontMetrics reports the width of "0" and the x-height of a style's font
// at its size, the ch and ex units (CSS Values §6.1.1). Layout sets it on
// the resolver once it has the fonts; without it both are half the font
// size.
type FontMetrics func(st *Style) (ch, ex float64)

// Resolver computes styles for the elements of one document.
type Resolver struct {
	// Metrics resolves the ch and ex units when set.
	Metrics FontMetrics
	root    *html.Node
	rules   []matchRule
	pages   []PageRule
	faces   []FontFace
	cache   map[*html.Node]*Style
	pcache  map[pseudoKey]*Style
	// shared maps a sharing key (parent style, tag, attributes, matched
	// declarations) to the style computed for it, so elements that would
	// compute the same style share one (a long table's cells).
	shared    map[string]*Style
	pageCache map[PageSelector]*PageStyle
	order     int
	vp        [2]float64 // viewport (width, height): the first page area
	vpSet     bool
	vpFinal   bool // vp was computed with the root element's own style
	quirks    map[string]bool
}

// Quirk reports whether a stylesheet asked for a `@quirks` name
// ("line-height-12": normal line height is 1.2 times the font size).
func (r *Resolver) Quirk(name string) bool { return r.quirks[name] }

// NewResolver builds a resolver over the user agent stylesheet followed by
// the given author sheets, in cascade order.
func NewResolver(root *html.Node, sheets ...*Stylesheet) *Resolver {
	r := &Resolver{root: root, cache: map[*html.Node]*Style{}, pcache: map[pseudoKey]*Style{}, shared: map[string]*Style{}}
	ua, _ := Parse([]byte(UserAgent), nil)
	r.add(ua, originUA)
	for _, sh := range sheets {
		if sh != nil {
			r.add(sh, originAuthor)
		}
	}
	return r
}

// NoScript says the document is laid out without scripting: the content
// of noscript elements shows, as it does in the reference without
// scripting (the document must then be parsed with scripting disabled,
// so that content is elements rather than text).
func (r *Resolver) NoScript() {
	sh, _ := Parse([]byte("noscript { display: inline; }"), nil)
	r.add(sh, originUA)
}

// AddUserAgentSheet adds a stylesheet to the user agent's own, after it:
// defaults the document's style sheets override.
func (r *Resolver) AddUserAgentSheet(sh *Stylesheet) {
	r.add(sh, originUA)
}

// AddSheet appends another author stylesheet (e.g. fetched @import or
// font CSS). It invalidates nothing: call before resolving styles.
func (r *Resolver) AddSheet(sh *Stylesheet) {
	r.add(sh, originAuthor)
}

func (r *Resolver) add(sh *Stylesheet, o origin) {
	for _, q := range sh.Quirks {
		if r.quirks == nil {
			r.quirks = map[string]bool{}
		}
		r.quirks[q] = true
	}
	for i := range sh.Rules {
		rule := &sh.Rules[i]
		for _, s := range rule.Selectors {
			r.order++
			r.rules = append(r.rules, matchRule{origin: o, sel: s.Sel, spec: s.Spec, order: r.order, pseudo: s.Pseudo, decls: rule.Decls})
		}
	}
	switch o {
	case originAuthor:
		r.pages = append(r.pages, sh.Pages...)
		r.faces = append(r.faces, sh.FontFaces...)
	case originUA:
		// The user agent's page rules come before the document's, which
		// override them.
		r.pages = append(append([]PageRule(nil), sh.Pages...), r.pages...)
	}
}

// FontFaces returns every @font-face rule seen.
func (r *Resolver) FontFaces() []FontFace { return r.faces }

// Root returns the document root passed to the resolver.
func (r *Resolver) Root() *html.Node { return r.root }

func (r *Resolver) matching(n *html.Node, pseudo string) []declRef {
	var out []declRef
	for i := range r.rules {
		mr := &r.rules[i]
		if mr.pseudo != pseudo {
			continue
		}
		if !mr.sel.Match(n) {
			continue
		}
		for j := range mr.decls {
			out = append(out, declRef{d: &mr.decls[j], origin: mr.origin, spec: mr.spec, order: mr.order})
		}
	}
	if pseudo == "" {
		for _, a := range n.Attr {
			if a.Key == "style" && a.Namespace == "" {
				decls := ParseInline(a.Val)
				for j := range decls {
					out = append(out, declRef{d: &decls[j], origin: originAuthor, inline: true, order: 1 << 30})
				}
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].less(out[j]) })
	return out
}

func parentElement(n *html.Node) *html.Node {
	for p := n.Parent; p != nil; p = p.Parent {
		if p.Type == html.ElementNode {
			return p
		}
	}
	return nil
}

// Style returns the computed style of an element.
func (r *Resolver) Style(n *html.Node) *Style {
	if st, ok := r.cache[n]; ok {
		return st
	}
	var parent *Style
	if p := parentElement(n); p != nil {
		parent = r.Style(p)
	}
	decls := r.matching(n, "")
	key := ""
	if parent != nil {
		key = shareKey(parent, n, decls)
		if st, ok := r.shared[key]; ok {
			r.cache[n] = st
			return st
		}
	}
	st := r.compute(parent, decls, n, parent == nil)
	r.cache[n] = st
	if key != "" {
		r.shared[key] = st
	}
	return st
}

// shareKey identifies what an element's computed style depends on: its
// parent's style, its tag, its attributes other than id and class (they
// only matter through matching, and presentational hints read the rest)
// and the declarations that matched it. Styles are never written after
// they are computed (layout clones before changing one), so elements
// with the same key can share one.
func shareKey(parent *Style, n *html.Node, decls []declRef) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%p|%s|", parent, n.Data)
	for _, a := range n.Attr {
		if a.Namespace == "" && (a.Key == "id" || a.Key == "class") {
			continue
		}
		b.WriteString(a.Namespace)
		b.WriteByte(':')
		b.WriteString(a.Key)
		b.WriteByte('=')
		b.WriteString(a.Val)
		b.WriteByte(0)
	}
	b.WriteByte('|')
	for _, d := range decls {
		fmt.Fprintf(&b, "%p,%d,%t;", d.d, d.origin, d.inline)
	}
	return b.String()
}

// Pseudo returns the style of a ::before/::after pseudo-element, or nil
// when it generates no box.
func (r *Resolver) Pseudo(n *html.Node, pseudo string) *Style {
	key := pseudoKey{n, pseudo}
	if st, ok := r.pcache[key]; ok {
		return st
	}
	decls := r.matching(n, pseudo)
	var st *Style
	if len(decls) > 0 {
		parent := r.Style(n)
		st = r.compute(parent, decls, n, false)
		if !st.ContentSet || len(st.Content) == 0 || st.Display == DisplayNone {
			st = nil
		}
	}
	r.pcache[key] = st
	return st
}

func (r *Resolver) rootFontSize() float64 {
	if el := r.rootElement(); el != nil {
		if st, ok := r.cache[el]; ok {
			return st.FontSize
		}
	}
	return 12
}

// rootElement is the document's root element: the resolver's root when
// that is an element, else the first element child of the document.
func (r *Resolver) rootElement() *html.Node {
	n := r.root
	if n != nil && n.Type == html.DocumentNode {
		n = n.FirstChild
	}
	for ; n != nil; n = n.NextSibling {
		if n.Type == html.ElementNode {
			return n
		}
	}
	return nil
}

// compute runs the cascade for one element.
func (r *Resolver) compute(parent *Style, decls []declRef, n *html.Node, isRoot bool) *Style {
	st := inheritFrom(parent)
	// Custom properties first, in cascade order.
	for _, d := range decls {
		if strings.HasPrefix(d.d.Name, "--") {
			if st.Custom == nil {
				st.Custom = map[string]string{}
			}
			st.Custom[d.d.Name] = rawText(d.d.Value)
		}
	}
	c := &ctx{parent: parent, fontSize: st.FontSize, rootFontSize: 12, parentFont: st.FontSize, vp: r.viewport()}
	if isRoot {
		c.rootFontSize = st.FontSize
	} else {
		c.rootFontSize = r.rootFontSize()
	}
	// The font properties first, so that em, ch and ex in other properties
	// resolve against the element's own font; the font shorthand is applied
	// again below, in cascade order, so that a user agent longhand (h1 {
	// font-weight: bold }) does not override an author shorthand that comes
	// after it.
	for _, d := range decls {
		switch d.d.Name {
		case "font-size", "font", "font-family", "font-weight", "font-style", "font-stretch":
			c.apply(st, d.d.Name, substitute(d.d.Value, st.Custom, 0))
		}
	}
	c.fontSize = st.FontSize
	c.sizeFixed = true
	c.cur, c.metrics = st, r.Metrics
	if isRoot {
		c.rootFontSize = st.FontSize
	}
	for _, d := range decls {
		name := d.d.Name
		if strings.HasPrefix(name, "--") {
			continue
		}
		c.apply(st, name, substitute(d.d.Value, st.Custom, 0))
	}
	// Blockification.
	if st.Display != DisplayNone {
		if isRoot || st.Float != FloatNone || st.Position == PositionAbsolute || st.Position == PositionFixed || st.Position == PositionRunning {
			st.Inline = st.IsInlineLevel()
			st.Display = blockify(st.Display)
		}
	}
	if n != nil && n.Type == html.ElementNode {
		presentationalHints(st, n)
	}
	return st
}

func blockify(d Display) Display {
	switch d {
	case DisplayInline, DisplayInlineBlock, DisplayTableRow, DisplayTableCell, DisplayTableRowGroup,
		DisplayTableHeaderGroup, DisplayTableFooterGroup, DisplayTableColumn, DisplayTableColumnGroup, DisplayTableCaption:
		return DisplayBlock
	case DisplayInlineFlex:
		return DisplayFlex
	case DisplayInlineGrid:
		return DisplayGrid
	case DisplayInlineTable:
		return DisplayTable
	}
	return d
}

// presentationalHints applies the HTML attributes that still matter.
func presentationalHints(st *Style, n *html.Node) {
	for _, a := range n.Attr {
		switch a.Key {
		case "align":
			switch n.Data {
			case "td", "th", "tr", "p", "div", "h1", "h2", "h3", "h4", "caption":
				switch strings.ToLower(a.Val) {
				case "left":
					st.TextAlign = AlignLeft
				case "right":
					st.TextAlign = AlignRight
				case "center":
					st.TextAlign = AlignCenter
				}
			}
		case "valign":
			switch strings.ToLower(a.Val) {
			case "top":
				st.VerticalAlign = VAlignTop
			case "middle":
				st.VerticalAlign = VAlignMiddle
			case "bottom":
				st.VerticalAlign = VAlignBottom
			}
		case "width", "height":
			if n.Data == "img" || n.Data == "table" || n.Data == "td" || n.Data == "th" || n.Data == "col" {
				if v, ok := attrLength(a.Val); ok {
					if a.Key == "width" {
						st.Width = v
					} else {
						st.Height = v
					}
				}
			}
		case "bgcolor":
			if col, ok := parseColor(Tokenize(a.Val), st.Color); ok {
				st.Background = col
			}
		case "colspan", "rowspan":
			// read by layout
		}
	}
}

// attrLength parses "120" (px) or "50%".
func attrLength(s string) (Value, bool) {
	s = strings.TrimSpace(s)
	if strings.HasSuffix(s, "%") {
		v, _, ok := parseNumber(strings.TrimSuffix(s, "%"))
		if !ok {
			return Value{}, false
		}
		return Pct(v), true
	}
	v, unit, ok := parseNumber(s)
	if !ok {
		return Value{}, false
	}
	if unit == "" || unit == "px" {
		return Pt(v * 0.75), true
	}
	if f, ok := unitToPt(unit); ok {
		return Pt(v * f), true
	}
	return Value{}, false
}

func rawText(v []Token) string {
	if len(v) == 1 && v[0].Type == TokOther {
		return v[0].Text
	}
	parts := make([]string, len(v))
	for i, t := range v {
		parts[i] = t.String()
	}
	return strings.Join(parts, " ")
}

// substitute replaces var() references using the element's custom
// properties.
func substitute(v []Token, custom map[string]string, depth int) []Token {
	if depth > 8 {
		return nil
	}
	hasVar := false
	for _, t := range v {
		if t.Type == TokFunction {
			hasVar = true
			break
		}
	}
	if !hasVar {
		return v
	}
	out := make([]Token, 0, len(v))
	for _, t := range v {
		if t.Type != TokFunction {
			out = append(out, t)
			continue
		}
		if strings.EqualFold(t.Text, "var") && len(t.Args) > 0 {
			name := t.Args[0].Text
			if raw, ok := custom[name]; ok && strings.TrimSpace(raw) != "" {
				out = append(out, substitute(Tokenize(raw), custom, depth+1)...)
				continue
			}
			// fallback after the first comma
			for i, a := range t.Args {
				if a.Type == TokComma {
					out = append(out, substitute(t.Args[i+1:], custom, depth+1)...)
					break
				}
			}
			continue
		}
		t.Args = substitute(t.Args, custom, depth+1)
		out = append(out, t)
	}
	return out
}

// PageSelector names the page a @page context is computed for: its
// named page (empty for the default) and the pseudo-classes it matches.
type PageSelector struct {
	Name        string
	First       bool
	Left, Right bool
	Blank       bool
}

// Page computes the default @page context: the rules without a name or
// pseudo-class, inheriting from the root element.
func (r *Resolver) Page() *PageStyle { return r.PageFor(PageSelector{}) }

// PageFor computes the @page context of one page: every @page rule whose
// name and pseudo-classes match, cascaded in order of specificity (named
// over :first over :left/:right over unqualified) and then source order.
func (r *Resolver) PageFor(sel PageSelector) *PageStyle {
	if r.pageCache == nil {
		r.pageCache = map[PageSelector]*PageStyle{}
	}
	if ps, ok := r.pageCache[sel]; ok {
		return ps
	}
	var rootStyle *Style
	if el := r.rootElement(); el != nil {
		rootStyle = r.Style(el)
	}
	if rootStyle == nil {
		rootStyle = initial()
	}
	ps := r.pageStyle(sel, rootStyle)
	r.pageCache[sel] = ps
	return ps
}

// viewport is the size the viewport units refer to: the page area of
// the first page (CSS Paged Media 3 §3.3). Until the root element's style
// is known (its own viewport units use this) the @page rules are read
// with the initial root style; once it is, they are read again with it,
// so page margins in em, rem or var() see the root's values.
func (r *Resolver) viewport() [2]float64 {
	if r.vpFinal {
		return r.vp
	}
	var rootStyle *Style
	if el := r.rootElement(); el != nil {
		rootStyle = r.cache[el]
	}
	if rootStyle == nil && r.vpSet {
		return r.vp
	}
	if rootStyle == nil {
		rootStyle = initial()
	} else {
		r.vpFinal = true
	}
	// Letter less 54pt margins while the first page is computed, in
	// case its own rules use viewport units.
	r.vpSet, r.vp = true, [2]float64{504, 684}
	ps := r.pageStyle(PageSelector{First: true, Right: true}, rootStyle)
	r.vp = [2]float64{
		max(ps.AreaWidth(), 0),
		max(ps.AreaHeight(), 0),
	}
	return r.vp
}

// pageStyle computes the @page context of a page under a root style.
func (r *Resolver) pageStyle(sel PageSelector, rootStyle *Style) *PageStyle {
	ps := &PageStyle{Width: 612, Height: 792, MarginBoxes: map[string]*Style{}, Raw: map[string][]Declaration{}}
	type scored struct {
		rule *PageRule
		spec int
	}
	var rules []scored
	for i := range r.pages {
		pg := &r.pages[i]
		if pg.Name != "" && !strings.EqualFold(pg.Name, sel.Name) {
			continue
		}
		spec := 0
		if pg.Name != "" {
			spec += 4
		}
		switch pg.Pseudo {
		case "":
		case "first":
			if !sel.First {
				continue
			}
			spec += 2
		case "blank":
			if !sel.Blank {
				continue
			}
			spec += 2
		case "left":
			if !sel.Left {
				continue
			}
			spec++
		case "right":
			if !sel.Right {
				continue
			}
			spec++
		default:
			continue
		}
		rules = append(rules, scored{pg, spec})
	}
	sort.SliceStable(rules, func(a, b int) bool { return rules[a].spec < rules[b].spec })
	var decls []declRef
	boxes := map[string][]Declaration{}
	var overlay []Declaration
	order := 0
	for _, sr := range rules {
		pg := sr.rule
		for j := range pg.Decls {
			order++
			decls = append(decls, declRef{d: &pg.Decls[j], origin: originAuthor, order: order})
		}
		for name, ds := range pg.MarginBoxes {
			boxes[name] = append(boxes[name], ds...)
		}
		overlay = append(overlay, pg.Overlay...)
	}
	st := r.compute(rootStyle, decls, nil, false)
	st.Display = DisplayBlock
	ps.Style = st
	c := &ctx{parent: rootStyle, fontSize: st.FontSize, rootFontSize: rootStyle.FontSize, parentFont: rootStyle.FontSize, cur: st, metrics: r.Metrics, vp: r.viewport()}
	// Page margins default to 1in-ish in browsers; the reference renderer uses 54pt. The
	// templates always set them.
	margin := [4]Value{Pt(54), Pt(54), Pt(54), Pt(54)}
	padding := [4]Value{Pt(0), Pt(0), Pt(0), Pt(0)}
	ps.Bleed = -1
	for _, d := range decls {
		sub := *d.d
		sub.Value = substitute(sub.Value, st.Custom, 0)
		d.d = &sub
		switch StripVendor(d.d.Name) {
		case "marks":
			ps.MarksCrop, ps.MarksCross = false, false
			for _, tk := range d.d.Value {
				switch strings.ToLower(tk.Text) {
				case "crop":
					ps.MarksCrop = true
				case "cross":
					ps.MarksCross = true
				}
			}
		case "bleed":
			if len(d.d.Value) > 0 {
				if d.d.Value[0].Is("auto") {
					ps.Bleed = -1
				} else if val, ok := c.length(d.d.Value[0], false); ok {
					ps.Bleed = val.Resolve(0, 0)
				}
			}
		case "mark-length", "mark-offset":
			if len(d.d.Value) > 0 {
				if val, ok := c.length(d.d.Value[0], false); ok {
					if strings.HasSuffix(d.d.Name, "length") {
						ps.MarkLength = val.Resolve(0, 0)
					} else {
						ps.MarkOffset = val.Resolve(0, 0)
					}
				}
			}
		case "size":
			w, h := parsePageSize(d.d.Value, c)
			if w > 0 && h > 0 {
				ps.Width, ps.Height = w, h
			}
		case "margin":
			var vals []Value
			for _, tk := range d.d.Value {
				if val, ok := c.length(tk, true, "auto"); ok {
					vals = append(vals, val)
				}
			}
			if len(vals) > 0 && len(vals) <= 4 {
				margin = sides(vals)
			}
		case "margin-top", "margin-right", "margin-bottom", "margin-left":
			if len(d.d.Value) > 0 {
				if val, ok := c.length(d.d.Value[0], true, "auto"); ok {
					margin[sideIndex(d.d.Name[7:])] = val
				}
			}
		case "padding", "padding-top", "padding-right", "padding-bottom", "padding-left":
			pagePadding(&padding, d.d, c)
		case "border", "border-top", "border-right", "border-bottom", "border-left":
			pageBorderDecl(ps, d.d, c)
		}
	}
	// Percentages resolve against the page box once its size is known:
	// its height for the top and bottom, its width for the sides
	// (measured).
	for i := range margin {
		base := ps.Width
		if i == Top || i == Bottom {
			base = ps.Height
		}
		ps.Margin[i] = margin[i].Resolve(base, 0)
		ps.Padding[i] = padding[i].Resolve(base, 0)
	}
	ps.Counters = st.CounterIncrement
	for name, ds := range boxes {
		refs := make([]declRef, len(ds))
		for j := range ds {
			refs[j] = declRef{d: &ds[j], origin: originAuthor, order: j}
		}
		bs := r.compute(st, refs, nil, false)
		bs.Display = DisplayBlock
		ps.MarginBoxes[name] = bs
		ps.Raw[name] = ds
	}
	if len(overlay) > 0 {
		refs := make([]declRef, len(overlay))
		for j := range overlay {
			refs[j] = declRef{d: &overlay[j], origin: originAuthor, order: j}
		}
		os := r.compute(st, refs, nil, false)
		os.Display = DisplayBlock
		ps.Overlay = os
	}
	return ps
}

// parsePageSize reads `size`: lengths, a named size and an orientation.
// `auto` or an orientation alone is US Letter, the default page, in that
// orientation (measured: `size: landscape` replaces an earlier size).
func parsePageSize(v []Token, c *ctx) (float64, float64) {
	w, h := 0.0, 0.0
	orient, keyword := "", false
	var lens []float64
	for _, t := range v {
		if t.Type == TokIdent {
			name := strings.ToLower(t.Text)
			switch name {
			case "landscape", "portrait":
				orient, keyword = name, true
			case "auto":
				keyword = true
			default:
				if sz, ok := pageSizes[name]; ok {
					w, h = sz[0], sz[1]
				}
			}
			continue
		}
		if val, ok := c.length(t, false); ok && val.K == Length {
			lens = append(lens, val.V)
		}
	}
	if len(lens) == 1 {
		w, h = lens[0], lens[0]
	} else if len(lens) >= 2 {
		w, h = lens[0], lens[1]
	}
	if w == 0 && h == 0 && keyword {
		w, h = 612, 792
	}
	if orient == "landscape" && h > w || orient == "portrait" && w > h {
		w, h = h, w
	}
	return w, h
}

// pageBorder reads a page box border shorthand: width (thin, medium,
// thick or a length), style and colour in any order; a style of none or
// hidden, or no style, draws nothing (width 0).
func pageBorder(v []Token, c *ctx) (float64, Color) {
	w, col, style := medium, Color{A: 1}, false
	for _, tk := range v {
		switch strings.ToLower(tk.Text) {
		case "none", "hidden":
			return 0, col
		case "solid", "dashed", "dotted", "double", "groove", "ridge", "inset", "outset":
			style = true
			continue
		case "thin":
			w = 0.5625
			continue
		case "medium":
			w = medium
			continue
		case "thick":
			w = 2.8125
			continue
		}
		if val, ok := c.length(tk, false); ok {
			w = val.V
			continue
		}
		if cc, ok := parseColor([]Token{tk}, col); ok {
			col = cc
		}
	}
	if !style {
		return 0, col
	}
	return w, col
}

// pagePadding applies a padding declaration of the page box to its four
// sides, unresolved.
func pagePadding(padding *[4]Value, d *Declaration, c *ctx) {
	if d.Name != "padding" {
		if len(d.Value) > 0 {
			if val, ok := c.length(d.Value[0], true); ok {
				padding[sideIndex(d.Name[8:])] = val
			}
		}
		return
	}
	var vals []Value
	for _, tk := range d.Value {
		if val, ok := c.length(tk, true); ok {
			vals = append(vals, val)
		}
	}
	if len(vals) > 0 && len(vals) <= 4 {
		*padding = sides(vals)
	}
}

// pageBorderDecl applies a border declaration to the page box.
func pageBorderDecl(ps *PageStyle, d *Declaration, c *ctx) {
	w, col := pageBorder(d.Value, c)
	if d.Name == "border" {
		for i := range ps.BorderWidth {
			ps.BorderWidth[i], ps.BorderColor[i] = w, col
		}
		return
	}
	i := sideIndex(d.Name[7:])
	ps.BorderWidth[i], ps.BorderColor[i] = w, col
}
