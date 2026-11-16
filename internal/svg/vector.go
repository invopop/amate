package svg

import (
	"errors"
	"math"
	"strconv"
	"strings"

	"github.com/invopop/merino/internal/css"
	"github.com/invopop/merino/internal/pdf"
	"github.com/invopop/merino/internal/text"
)

// canvas is the part of *pdf.Page the renderer draws with.
type canvas interface {
	Save()
	Restore()
	ClipRect(x, y, w, h float64)
	ClipPathRule(ops []pdf.PathOp, evenOdd bool)
	DrawPath(ops []pdf.PathOp, st pdf.PathStyle)
	Transform(a, b, c, d, e, f float64)
	Glyphs(face *text.Face, size float64, c pdf.Color, glyphs []pdf.PlacedGlyph, skew float64)
}

// Paint draws the image as vector paths into the rectangle (x, y, w, h)
// of the page, in the page's top-left point space. The viewBox is mapped
// onto the rectangle following preserveAspectRatio and the drawing is
// clipped to the rectangle.
func (im *Image) Paint(p *pdf.Page, x, y, w, h float64) error {
	return im.paint(p, x, y, w, h)
}

func (im *Image) paint(c canvas, x, y, w, h float64) error {
	if w <= 0 || h <= 0 {
		return errors.New("svg: empty target rectangle")
	}
	r := &renderer{im: im, c: c, vw: im.viewBox[2], vh: im.viewBox[3]}
	m := viewBoxMatrix(im.viewBox, im.root.prop("preserveAspectRatio"), x, y, w, h)
	c.Save()
	c.ClipRect(x, y, w, h)
	st := defaultStyle()
	st = r.inherit(st, im.root)
	for _, ch := range im.root.children {
		r.draw(ch, m, st, 0)
	}
	c.Restore()
	return nil
}

// viewBoxMatrix maps the viewBox onto a viewport rectangle.
func viewBoxMatrix(vb [4]float64, par string, x, y, w, h float64) matrix {
	sx, sy := w/vb[2], h/vb[3]
	align, slice := "xmidymid", false
	for _, f := range strings.Fields(strings.ToLower(par)) {
		switch f {
		case "defer", "meet":
		case "slice":
			slice = true
		default:
			align = f
		}
	}
	if align != "none" {
		s := math.Min(sx, sy)
		if slice {
			s = math.Max(sx, sy)
		}
		sx, sy = s, s
	}
	tx, ty := x-vb[0]*sx, y-vb[1]*sy
	if align != "none" {
		ex, ey := w-vb[2]*sx, h-vb[3]*sy
		switch {
		case strings.HasPrefix(align, "xmid"):
			tx += ex / 2
		case strings.HasPrefix(align, "xmax"):
			tx += ex
		}
		switch {
		case strings.HasSuffix(align, "ymid"):
			ty += ey / 2
		case strings.HasSuffix(align, "ymax"):
			ty += ey
		}
	}
	return matrix{sx, 0, 0, sy, tx, ty}
}

// paintVal is a resolved fill or stroke.
type paintVal struct {
	none bool
	c    css.Color
}

// style holds the inherited properties, plus the accumulated opacity of
// the ancestors.
type style struct {
	fill, stroke               paintVal
	fillOpacity, strokeOpacity float64
	opacity                    float64
	evenOdd, clipEvenOdd       bool
	strokeWidth                float64
	lineCap, lineJoin          int
	miterLimit                 float64
	dash                       []float64
	dashOffset                 float64
	color                      css.Color
	hidden                     bool
	// text
	fontFamily []string
	fontSize   float64
	fontWeight int
	italic     bool
	anchor     string // start, middle, end
}

func defaultStyle() style {
	return style{
		fill:        paintVal{c: css.Black},
		stroke:      paintVal{none: true},
		fillOpacity: 1, strokeOpacity: 1, opacity: 1,
		strokeWidth: 1,
		miterLimit:  4,
		color:       css.Black,
		fontSize:    16,
		fontWeight:  400,
		anchor:      "start",
	}
}

type renderer struct {
	im     *Image
	c      canvas
	vw, vh float64 // viewport size in user units, for percentages
}

const maxDepth = 24

// inherit derives an element's style from its parent's.
func (r *renderer) inherit(st style, n *node) style {
	p := n.props
	if v, ok := p["color"]; ok {
		if c, ok := css.ParseColor(v, st.color); ok {
			st.color = c
		}
	}
	if v, ok := p["fill"]; ok {
		if pv, ok := r.paintValue(v, st); ok {
			st.fill = pv
		}
	}
	if v, ok := p["stroke"]; ok {
		if pv, ok := r.paintValue(v, st); ok {
			st.stroke = pv
		}
	}
	if v, ok := opacityValue(p["fill-opacity"]); ok {
		st.fillOpacity = v
	}
	if v, ok := opacityValue(p["stroke-opacity"]); ok {
		st.strokeOpacity = v
	}
	// opacity is not inherited but applies to the whole subtree; without
	// transparency groups the closest approximation is to multiply it in.
	if v, ok := opacityValue(p["opacity"]); ok {
		st.opacity *= v
	}
	switch strings.ToLower(strings.TrimSpace(p["fill-rule"])) {
	case "evenodd":
		st.evenOdd = true
	case "nonzero":
		st.evenOdd = false
	}
	switch strings.ToLower(strings.TrimSpace(p["clip-rule"])) {
	case "evenodd":
		st.clipEvenOdd = true
	case "nonzero":
		st.clipEvenOdd = false
	}
	if v, ok := userLength(p["stroke-width"], r.diagonal()); ok && v >= 0 {
		st.strokeWidth = v
	}
	switch strings.ToLower(strings.TrimSpace(p["stroke-linecap"])) {
	case "butt":
		st.lineCap = pdf.CapButt
	case "round":
		st.lineCap = pdf.CapRound
	case "square":
		st.lineCap = pdf.CapSquare
	}
	switch strings.ToLower(strings.TrimSpace(p["stroke-linejoin"])) {
	case "miter", "miter-clip", "arcs":
		st.lineJoin = pdf.JoinMiter
	case "round":
		st.lineJoin = pdf.JoinRound
	case "bevel":
		st.lineJoin = pdf.JoinBevel
	}
	if v, err := strconv.ParseFloat(strings.TrimSpace(p["stroke-miterlimit"]), 64); err == nil && v >= 1 {
		st.miterLimit = v
	}
	if v, ok := p["stroke-dasharray"]; ok {
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "inherit":
		case "none":
			st.dash = nil
		default:
			st.dash = r.dashArray(v)
		}
	}
	if v, ok := userLength(p["stroke-dashoffset"], r.diagonal()); ok {
		st.dashOffset = v
	}
	switch strings.ToLower(strings.TrimSpace(p["visibility"])) {
	case "hidden", "collapse":
		st.hidden = true
	case "visible":
		st.hidden = false
	}
	if v, ok := p["font-family"]; ok {
		st.fontFamily = nil
		for _, f := range strings.Split(v, ",") {
			if f = strings.Trim(strings.TrimSpace(f), `"'`); f != "" {
				st.fontFamily = append(st.fontFamily, f)
			}
		}
	}
	if v := strings.TrimSpace(p["font-size"]); v != "" {
		switch {
		case strings.HasSuffix(v, "em"):
			if f, err := strconv.ParseFloat(strings.TrimSuffix(v, "em"), 64); err == nil {
				st.fontSize = f * st.fontSize
			}
		default:
			if f, ok := userLength(v, st.fontSize); ok && f > 0 {
				st.fontSize = f
			}
		}
	}
	switch v := strings.ToLower(strings.TrimSpace(p["font-weight"])); v {
	case "bold", "bolder":
		st.fontWeight = 700
	case "normal", "lighter":
		st.fontWeight = 400
	default:
		if n, err := strconv.Atoi(v); err == nil && n >= 100 && n <= 900 {
			st.fontWeight = n
		}
	}
	switch strings.ToLower(strings.TrimSpace(p["font-style"])) {
	case "italic", "oblique":
		st.italic = true
	case "normal":
		st.italic = false
	}
	switch v := strings.ToLower(strings.TrimSpace(p["text-anchor"])); v {
	case "start", "middle", "end":
		st.anchor = v
	}
	return st
}

// diagonal is the reference for percentages that are not tied to an axis.
func (r *renderer) diagonal() float64 {
	return math.Sqrt((r.vw*r.vw + r.vh*r.vh) / 2)
}

func (r *renderer) dashArray(v string) []float64 {
	var out []float64
	sum := 0.0
	for _, f := range strings.FieldsFunc(v, func(c rune) bool { return c == ',' || c == ' ' || c == '\t' || c == '\n' || c == '\r' }) {
		d, ok := userLength(f, r.diagonal())
		if !ok || d < 0 {
			return nil
		}
		out = append(out, d)
		sum += d
	}
	if sum == 0 {
		return nil
	}
	if len(out)%2 == 1 {
		out = append(out, out...)
	}
	return out
}

func opacityValue(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	div := 1.0
	if strings.HasSuffix(s, "%") {
		s, div = strings.TrimSuffix(s, "%"), 100
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, false
	}
	return math.Max(0, math.Min(1, v/div)), true
}

// paintValue resolves a fill or stroke value. ok is false when the value
// should leave the inherited paint alone.
func (r *renderer) paintValue(v string, st style) (paintVal, bool) {
	v = strings.TrimSpace(v)
	low := strings.ToLower(v)
	switch {
	case low == "" || low == "inherit":
		return paintVal{}, false
	case low == "none":
		return paintVal{none: true}, true
	case strings.HasPrefix(low, "url("):
		end := strings.IndexByte(v, ')')
		if end < 0 {
			return paintVal{none: true}, true
		}
		ref := strings.Trim(strings.TrimSpace(v[4:end]), `"'`)
		if c, ok := r.gradientColor(r.im.ids[strings.TrimPrefix(ref, "#")], st, 0); ok {
			return paintVal{c: c}, true
		}
		if fb := strings.TrimSpace(v[end+1:]); fb != "" {
			return r.paintValue(fb, st)
		}
		return paintVal{none: true}, true
	}
	if c, ok := css.ParseColor(v, st.color); ok {
		return paintVal{c: c}, true
	}
	return paintVal{}, false
}

// gradientColor stands in for a gradient with its first stop colour.
func (r *renderer) gradientColor(n *node, st style, depth int) (css.Color, bool) {
	if n == nil || depth > maxDepth || (n.name != "linearGradient" && n.name != "radialGradient") {
		return css.Color{}, false
	}
	for _, ch := range n.children {
		if ch.name != "stop" {
			continue
		}
		c := css.Black
		if v, ok := ch.props["stop-color"]; ok {
			if pc, ok := css.ParseColor(v, st.color); ok {
				c = pc
			}
		}
		if o, ok := opacityValue(ch.props["stop-opacity"]); ok {
			c.A *= o
		}
		return c, true
	}
	// Stops may live on a referenced gradient.
	return r.gradientColor(r.href(n), st, depth+1)
}

func (r *renderer) href(n *node) *node {
	ref := strings.TrimSpace(n.props["href"])
	if !strings.HasPrefix(ref, "#") {
		return nil
	}
	return r.im.ids[ref[1:]]
}

func (r *renderer) lenX(n *node, name string) float64 {
	v, _ := userLength(n.props[name], r.vw)
	return v
}

func (r *renderer) lenY(n *node, name string) float64 {
	v, _ := userLength(n.props[name], r.vh)
	return v
}

// shape returns the path of a basic shape or path element in its own
// user space; ok is false for elements that are not shapes.
func (r *renderer) shape(n *node) (ops []pdf.PathOp, ok bool) {
	switch n.name {
	case "path":
		return parsePath(n.props["d"]), true
	case "rect":
		rx, okx := userLength(n.props["rx"], r.vw)
		ry, oky := userLength(n.props["ry"], r.vh)
		switch {
		case okx && !oky:
			ry = rx
		case oky && !okx:
			rx = ry
		}
		return rectOps(r.lenX(n, "x"), r.lenY(n, "y"), r.lenX(n, "width"), r.lenY(n, "height"), math.Max(rx, 0), math.Max(ry, 0)), true
	case "circle":
		rad, _ := userLength(n.props["r"], r.diagonal())
		return ellipseOps(r.lenX(n, "cx"), r.lenY(n, "cy"), rad, rad), true
	case "ellipse":
		return ellipseOps(r.lenX(n, "cx"), r.lenY(n, "cy"), r.lenX(n, "rx"), r.lenY(n, "ry")), true
	case "line":
		var b pathBuilder
		b.moveTo(r.lenX(n, "x1"), r.lenY(n, "y1"))
		b.lineTo(r.lenX(n, "x2"), r.lenY(n, "y2"))
		return b.ops, true
	case "polyline":
		return polyOps(n.props["points"], false), true
	case "polygon":
		return polyOps(n.props["points"], true), true
	}
	return nil, false
}

func hidden(n *node) bool {
	return strings.EqualFold(strings.TrimSpace(n.props["display"]), "none")
}

// draw paints an element. m maps the parent's user space to the page.
func (r *renderer) draw(n *node, m matrix, st style, depth int) {
	if depth > maxDepth || hidden(n) {
		return
	}
	switch n.name {
	case "g", "a", "switch", "svg", "use", "path", "rect", "circle", "ellipse", "line", "polyline", "polygon", "text":
	default:
		// defs, symbol, clipPath, gradients, style, metadata, text, … are
		// not rendered directly.
		return
	}
	st = r.inherit(st, n)
	if t := n.props["transform"]; t != "" {
		m = m.mul(parseTransform(t))
	}
	if cp := r.clipNode(n); cp != nil {
		ops, evenOdd := r.clipOps(cp, n, m, depth)
		r.c.Save()
		r.c.ClipPathRule(ops, evenOdd)
		defer r.c.Restore()
	}
	switch n.name {
	case "g", "a", "switch":
		for _, ch := range n.children {
			r.draw(ch, m, st, depth+1)
		}
	case "svg":
		m = m.mul(r.nestedViewport(n))
		for _, ch := range n.children {
			r.draw(ch, m, st, depth+1)
		}
	case "use":
		target := r.href(n)
		if target == nil {
			return
		}
		m = m.mul(translate(r.lenX(n, "x"), r.lenY(n, "y")))
		switch target.name {
		case "symbol":
			// A symbol is instantiated as a group; its viewBox is ignored.
			if hidden(target) {
				return
			}
			st = r.inherit(st, target)
			for _, ch := range target.children {
				r.draw(ch, m, st, depth+1)
			}
		default:
			r.draw(target, m, st, depth+1)
		}
	case "text":
		r.text(n, m, st)
	default:
		ops, _ := r.shape(n)
		r.fillStroke(ops, m, st)
	}
}

// textRun is a piece of a <text> element's content with its style.
type textRun struct {
	s  string
	st style
}

// textChunk is a positioned piece of a <text>: its own x/y (a tspan
// with x or y starts a new one) and the runs that share the anchor.
type textChunk struct {
	x, y float64
	runs []textRun
}

// text draws a <text> element: its character data and tspans, shaped
// with the image's Shaper, anchored at (x, y) on the baseline.
func (r *renderer) text(n *node, m matrix, st style) {
	sh := r.im.Shaper
	if sh == nil || st.hidden {
		return
	}
	chunks := []*textChunk{{x: r.lenX(n, "x"), y: r.lenY(n, "y")}}
	cur := chunks[0]
	var collect func(n *node, st style)
	collect = func(n *node, st style) {
		for _, ch := range n.children {
			switch ch.name {
			case "#text":
				cur.runs = append(cur.runs, textRun{ch.text, st})
			case "tspan":
				if hidden(ch) {
					continue
				}
				cst := r.inherit(st, ch)
				if _, ok := ch.props["x"]; ok {
					cur = &textChunk{x: r.lenX(ch, "x"), y: cur.y}
					chunks = append(chunks, cur)
				}
				if _, ok := ch.props["y"]; ok {
					if len(cur.runs) > 0 {
						cur = &textChunk{x: cur.x, y: 0}
						chunks = append(chunks, cur)
					}
					cur.y = r.lenY(ch, "y")
				}
				cur.x += r.lenX(ch, "dx")
				cur.y += r.lenY(ch, "dy")
				collect(ch, cst)
			}
		}
	}
	collect(n, st)
	for _, c := range chunks {
		r.textChunk(c, m, st.anchor)
	}
}

// textChunk shapes and draws one positioned chunk.
func (r *renderer) textChunk(c *textChunk, m matrix, anchor string) {
	type shaped struct {
		runs []ShapedRun
		st   style
	}
	var parts []shaped
	total := 0.0
	// Collapse whitespace as xml:space="default" does: runs of it become
	// one space, none at the chunk's ends.
	var texts []string
	for _, run := range c.runs {
		texts = append(texts, strings.Join(strings.Fields(run.s), " "))
	}
	for i, run := range c.runs {
		s := texts[i]
		if s == "" {
			continue
		}
		if i > 0 && texts[i-1] != "" && (strings.HasPrefix(run.s, " ") || strings.HasPrefix(run.s, "\n") || strings.HasPrefix(run.s, "\t")) {
			s = " " + s
		}
		if i < len(c.runs)-1 && (strings.HasSuffix(run.s, " ") || strings.HasSuffix(run.s, "\n") || strings.HasSuffix(run.s, "\t")) {
			s += " "
		}
		anchorRun := strings.TrimRight(s, " ")
		if i == len(c.runs)-1 {
			s = anchorRun
		}
		runs := r.im.Shaper.Shape(s, run.st.fontFamily, run.st.fontWeight, run.st.italic, run.st.fontSize)
		for _, sr := range runs {
			total += sr.Advance
		}
		parts = append(parts, shaped{runs, run.st})
	}
	if len(parts) == 0 {
		return
	}
	x := c.x
	switch anchor {
	case "middle":
		x -= total / 2
	case "end":
		x -= total
	}
	r.c.Save()
	r.c.Transform(m[0], m[1], m[2], m[3], m[4], m[5])
	for _, p := range parts {
		for _, sr := range p.runs {
			if p.st.fill.none || sr.Face == nil {
				x += sr.Advance
				continue
			}
			col := pdf.Color(p.st.fill.c)
			col.A *= p.st.fillOpacity * p.st.opacity
			glyphs := make([]pdf.PlacedGlyph, len(sr.Glyphs))
			for i, g := range sr.Glyphs {
				glyphs[i] = pdf.PlacedGlyph{GID: g.GID, X: x + g.X, Y: c.y + g.Y, Text: g.Text}
			}
			if col.A > 0 {
				r.c.Glyphs(sr.Face, p.st.fontSize, col, glyphs, 0)
			}
			x += sr.Advance
		}
	}
	r.c.Restore()
}

// nestedViewport is the transform an inner <svg> establishes.
func (r *renderer) nestedViewport(n *node) matrix {
	x, y := r.lenX(n, "x"), r.lenY(n, "y")
	vb := numberList(n.props["viewBox"])
	if len(vb) != 4 || vb[2] <= 0 || vb[3] <= 0 {
		return translate(x, y)
	}
	w, okw := userLength(n.props["width"], r.vw)
	h, okh := userLength(n.props["height"], r.vh)
	if !okw {
		w = r.vw
	}
	if !okh {
		h = r.vh
	}
	if w <= 0 || h <= 0 {
		return translate(x, y)
	}
	return viewBoxMatrix([4]float64{vb[0], vb[1], vb[2], vb[3]}, n.props["preserveAspectRatio"], x, y, w, h)
}

func (r *renderer) fillStroke(ops []pdf.PathOp, m matrix, st style) {
	if len(ops) == 0 || st.hidden {
		return
	}
	var ps pdf.PathStyle
	if !st.fill.none {
		c := pdf.Color(st.fill.c)
		c.A *= st.fillOpacity * st.opacity
		if c.A > 0 {
			ps.Fill = &c
			ps.EvenOdd = st.evenOdd
		}
	}
	scale := m.scale()
	if !st.stroke.none && st.strokeWidth > 0 {
		c := pdf.Color(st.stroke.c)
		c.A *= st.strokeOpacity * st.opacity
		if c.A > 0 {
			ps.Stroke = &c
			ps.Width = st.strokeWidth * scale
			ps.Cap, ps.Join, ps.MiterLimit = st.lineCap, st.lineJoin, st.miterLimit
			for _, d := range st.dash {
				ps.Dash = append(ps.Dash, d*scale)
			}
			ps.DashPhase = st.dashOffset * scale
		}
	}
	if ps.Fill == nil && ps.Stroke == nil {
		return
	}
	r.c.DrawPath(transformOps(ops, m), ps)
}

// clipNode resolves an element's clip-path reference.
func (r *renderer) clipNode(n *node) *node {
	v := strings.TrimSpace(n.props["clip-path"])
	if !strings.HasPrefix(strings.ToLower(v), "url(") {
		return nil
	}
	end := strings.IndexByte(v, ')')
	if end < 0 {
		return nil
	}
	ref := strings.Trim(strings.TrimSpace(v[4:end]), `"'`)
	cp := r.im.ids[strings.TrimPrefix(ref, "#")]
	if cp == nil || cp.name != "clipPath" {
		return nil
	}
	return cp
}

// clipOps builds the clip path of cp, applied to target, in page space.
// The children's outlines are concatenated into one path, which is their
// union as long as they do not overlap with opposite winding.
func (r *renderer) clipOps(cp, target *node, m matrix, depth int) (ops []pdf.PathOp, evenOdd bool) {
	if t := cp.props["transform"]; t != "" {
		m = m.mul(parseTransform(t))
	}
	if strings.EqualFold(strings.TrimSpace(cp.props["clipPathUnits"]), "objectBoundingBox") {
		x0, y0, x1, y1, ok := r.bbox(target, identity, depth)
		if !ok {
			return nil, false
		}
		m = m.mul(matrix{x1 - x0, 0, 0, y1 - y0, x0, y0})
	}
	st := r.inherit(defaultStyle(), cp)
	for _, ch := range cp.children {
		if hidden(ch) {
			continue
		}
		cm := m
		if t := ch.props["transform"]; t != "" {
			cm = cm.mul(parseTransform(t))
		}
		shape := ch
		if ch.name == "use" {
			if shape = r.href(ch); shape == nil {
				continue
			}
			cm = cm.mul(translate(r.lenX(ch, "x"), r.lenY(ch, "y")))
			if t := shape.props["transform"]; t != "" {
				cm = cm.mul(parseTransform(t))
			}
		}
		so, ok := r.shape(shape)
		if !ok || len(so) == 0 {
			continue
		}
		if r.inherit(r.inherit(st, ch), shape).clipEvenOdd {
			evenOdd = true
		}
		ops = append(ops, transformOps(so, cm)...)
	}
	return ops, evenOdd
}

// bbox is the bounding box of an element's geometry in the user space
// its own transform attribute applies to (transform excluded), as
// objectBoundingBox units need it. m maps descendants into that space.
func (r *renderer) bbox(n *node, m matrix, depth int) (x0, y0, x1, y1 float64, ok bool) {
	if depth > maxDepth {
		return x0, y0, x1, y1, ok
	}
	add := func(ax0, ay0, ax1, ay1 float64) {
		if !ok {
			x0, y0, x1, y1, ok = ax0, ay0, ax1, ay1, true
			return
		}
		x0, y0 = math.Min(x0, ax0), math.Min(y0, ay0)
		x1, y1 = math.Max(x1, ax1), math.Max(y1, ay1)
	}
	if ops, isShape := r.shape(n); isShape {
		if a, b, c, d, has := bounds(transformOps(ops, m)); has {
			add(a, b, c, d)
		}
		return x0, y0, x1, y1, ok
	}
	kids := n.children
	switch n.name {
	case "g", "a", "switch", "svg":
	case "use":
		t := r.href(n)
		if t == nil {
			return x0, y0, x1, y1, ok
		}
		m = m.mul(translate(r.lenX(n, "x"), r.lenY(n, "y")))
		if t.name != "symbol" {
			kids = []*node{t}
		} else {
			kids = t.children
		}
	default:
		return x0, y0, x1, y1, ok
	}
	for _, ch := range kids {
		cm := m
		if t := ch.props["transform"]; t != "" {
			cm = cm.mul(parseTransform(t))
		}
		if a, b, c, d, has := r.bbox(ch, cm, depth+1); has {
			add(a, b, c, d)
		}
	}
	return x0, y0, x1, y1, ok
}
