package pdf

import (
	"bytes"
	"fmt"
	"math"
	"strings"

	"github.com/invopop/amate/internal/text"
)

// Page collects drawing operations. Coordinates are points with the
// origin at the top-left corner and y growing downwards.
type Page struct {
	doc  *Document
	W, H float64
	// TrimBox and BleedBox, in PDF (bottom-up) coordinates, when the
	// page carries printer's marks; nil otherwise.
	TrimBox, BleedBox *[4]float64
	buf               bytes.Buffer
	fonts             map[string]*fontRes
	xobjs             map[string]*Image
	alphas            map[string]string
	shadings          map[string]int // gradient shadings, by resource name
	annots            []int          // annotation objects
	// obj is the page's object number, reserved when the page is added
	// so structure elements can refer to it.
	obj int
	// bodyObj is the content stream EndBody wrote; buf then collects
	// what is drawn afterwards, as a second stream.
	bodyObj int
	// marks are the marked-content sequences of a tagged document: the
	// structure element each MCID belongs to. artifact counts the open
	// artifacts; inContent is set inside a marked-content sequence and
	// contentOpen while BeginContent's is open.
	marks       []int
	artifact    int
	inContent   bool
	contentOpen bool
	// current graphics state (for de-duplication)
	fill, stroke Color
	fillSet      bool
	strokeSet    bool
	lineWidth    float64
	alpha        float64
	savedAlpha   []float64 // alpha at each open Save, restored by Restore
	// Group opacity (group.go): the groups being collected, the forms
	// they became, and in a tagged document the opacity scaling alpha.
	groups  []group
	forms   map[string]form
	opacity float64
	// Form fields (field.go): where the drawing of the field being collected starts, and the text fields' appearances.
	fieldStart  int
	appearances []appearance
}

// PlacedGlyph is one glyph at an absolute baseline position.
type PlacedGlyph struct {
	GID  uint32
	X, Y float64
	Text string // the characters this glyph represents, for text extraction
}

const hexDigits = "0123456789ABCDEF"

// EndBody writes the page's content so far as its first content stream
// (compressed, and out to the document's output when it is streaming).
// Drawing may go on: it lands in a second stream that follows the first,
// with the graphics state carried over. Calling it again does nothing.
func (p *Page) EndBody() {
	if p.bodyObj != 0 {
		return
	}
	p.bodyObj = p.doc.alloc()
	if p.doc.out != nil && p.doc.opts.Compress {
		// Compressed on another goroutine, written when ready.
		p.doc.setAsync(p.bodyObj, map[string]string{}, p.buf.Bytes())
	} else {
		p.doc.set(p.bodyObj, p.doc.stream(map[string]string{}, p.buf.Bytes(), true))
	}
	p.buf = bytes.Buffer{}
}

// PathOp is one path construction step.
type PathOp struct {
	Op  byte // 'M' move, 'L' line, 'C' cubic, 'Q' quadratic, 'Z' close
	Pts [3][2]float64
}

func (p *Page) setFill(c Color) {
	if p.fillSet && p.fill == c {
		return
	}
	p.fill, p.fillSet = c, true
	fmt.Fprintf(&p.buf, "%s %s %s rg\n", num(c.R), num(c.G), num(c.B))
	p.setAlpha(c.A)
}

func (p *Page) setStroke(c Color) {
	if p.strokeSet && p.stroke == c {
		return
	}
	p.stroke, p.strokeSet = c, true
	fmt.Fprintf(&p.buf, "%s %s %s RG\n", num(c.R), num(c.G), num(c.B))
	p.setAlpha(c.A)
}

func (p *Page) setAlpha(a float64) {
	a *= p.mult()
	if a <= 0 {
		a = 0
	}
	if a > 1 {
		a = 1
	}
	if p.alpha == 0 && a == 1 && len(p.alphas) == 0 {
		p.alpha = 1
		return
	}
	if p.alpha == a {
		return
	}
	p.alpha = a
	name := fmt.Sprintf("GS%d", int(math.Round(a*100)))
	p.alphas[name] = fmt.Sprintf("<< /Type /ExtGState /ca %s /CA %s >>", num(a), num(a))
	fmt.Fprintf(&p.buf, "/%s gs\n", name)
}

func (p *Page) setLineWidth(w float64) {
	if p.lineWidth == w {
		return
	}
	p.lineWidth = w
	fmt.Fprintf(&p.buf, "%s w\n", num(w))
}

// Save pushes the graphics state.
func (p *Page) Save() {
	p.buf.WriteString("q\n")
	p.savedAlpha = append(p.savedAlpha, p.alpha)
}

// Restore pops the graphics state; cached state is invalidated.
func (p *Page) Restore() {
	p.buf.WriteString("Q\n")
	p.fillSet, p.strokeSet = false, false
	p.lineWidth = 0
	// Q brings back the alpha that was current at the matching q.
	if n := len(p.savedAlpha); n > 0 {
		p.alpha = p.savedAlpha[n-1]
		p.savedAlpha = p.savedAlpha[:n-1]
	} else {
		p.alpha = 1
	}
}

// Transform concatenates a matrix [a b c d e f] in top-left space.
func (p *Page) Transform(a, b, c, d, e, f float64) {
	fmt.Fprintf(&p.buf, "%s %s %s %s %s %s cm\n", num(a), num(b), num(c), num(d), num(e), num(f))
}

// ClipRect intersects the clip with a rectangle.
func (p *Page) ClipRect(x, y, w, h float64) {
	fmt.Fprintf(&p.buf, "%s %s %s %s re W n\n", num(x), num(y), num(w), num(h))
}

// FillRect fills a rectangle.
func (p *Page) FillRect(x, y, w, h float64, c Color) {
	if c.A <= 0 || w <= 0 || h <= 0 {
		return
	}
	p.setFill(c)
	fmt.Fprintf(&p.buf, "%s %s %s %s re f\n", num(x), num(y), num(w), num(h))
}

// FillRoundedRect fills a rectangle with per-corner radii (tl, tr, br, bl).
func (p *Page) FillRoundedRect(x, y, w, h float64, r [4]float64, c Color) {
	if c.A <= 0 || w <= 0 || h <= 0 {
		return
	}
	if r == [4]float64{} {
		p.FillRect(x, y, w, h, c)
		return
	}
	p.setFill(c)
	p.roundedPath(x, y, w, h, r)
	p.buf.WriteString("f\n")
}

// ClipRoundedRect clips to a rounded rectangle.
func (p *Page) ClipRoundedRect(x, y, w, h float64, r [4]float64) {
	if r == [4]float64{} {
		p.ClipRect(x, y, w, h)
		return
	}
	p.roundedPath(x, y, w, h, r)
	p.buf.WriteString("W n\n")
}

const kappa = 0.5522847498

func (p *Page) roundedPath(x, y, w, h float64, r [4]float64) {
	// clamp radii
	m := math.Min(w, h) / 2
	for i := range r {
		if r[i] > m {
			r[i] = m
		}
		if r[i] < 0 {
			r[i] = 0
		}
	}
	tl, tr, br, bl := r[0], r[1], r[2], r[3]
	b := &p.buf
	fmt.Fprintf(b, "%s %s m\n", num(x+tl), num(y))
	fmt.Fprintf(b, "%s %s l\n", num(x+w-tr), num(y))
	if tr > 0 {
		fmt.Fprintf(b, "%s %s %s %s %s %s c\n", num(x+w-tr+tr*kappa), num(y), num(x+w), num(y+tr-tr*kappa), num(x+w), num(y+tr))
	}
	fmt.Fprintf(b, "%s %s l\n", num(x+w), num(y+h-br))
	if br > 0 {
		fmt.Fprintf(b, "%s %s %s %s %s %s c\n", num(x+w), num(y+h-br+br*kappa), num(x+w-br+br*kappa), num(y+h), num(x+w-br), num(y+h))
	}
	fmt.Fprintf(b, "%s %s l\n", num(x+bl), num(y+h))
	if bl > 0 {
		fmt.Fprintf(b, "%s %s %s %s %s %s c\n", num(x+bl-bl*kappa), num(y+h), num(x), num(y+h-bl+bl*kappa), num(x), num(y+h-bl))
	}
	fmt.Fprintf(b, "%s %s l\n", num(x), num(y+tl))
	if tl > 0 {
		fmt.Fprintf(b, "%s %s %s %s %s %s c\n", num(x), num(y+tl-tl*kappa), num(x+tl-tl*kappa), num(y), num(x+tl), num(y))
	}
	b.WriteString("h\n")
}

// StrokeLine draws a straight line.
func (p *Page) StrokeLine(x1, y1, x2, y2, width float64, c Color, dash []float64) {
	if c.A <= 0 || width <= 0 {
		return
	}
	p.setStroke(c)
	p.setLineWidth(width)
	if len(dash) > 0 {
		parts := make([]string, len(dash))
		for i, d := range dash {
			parts[i] = num(d)
		}
		fmt.Fprintf(&p.buf, "[%s] 0 d\n", strings.Join(parts, " "))
	}
	fmt.Fprintf(&p.buf, "%s %s m %s %s l S\n", num(x1), num(y1), num(x2), num(y2))
	if len(dash) > 0 {
		p.buf.WriteString("[] 0 d\n")
	}
}

// Path fills and/or strokes a path.
func (p *Page) Path(ops []PathOp, fill *Color, stroke *Color, width float64) {
	if len(ops) == 0 {
		return
	}
	if fill != nil && fill.A > 0 {
		p.setFill(*fill)
	} else {
		fill = nil
	}
	if stroke != nil && stroke.A > 0 && width > 0 {
		p.setStroke(*stroke)
		p.setLineWidth(width)
	} else {
		stroke = nil
	}
	if fill == nil && stroke == nil {
		return
	}
	p.writePath(ops)
	switch {
	case fill != nil && stroke != nil:
		p.buf.WriteString("B\n")
	case fill != nil:
		p.buf.WriteString("f\n")
	default:
		p.buf.WriteString("S\n")
	}
}

// ClipPath intersects the clip with a path.
func (p *Page) ClipPath(ops []PathOp) {
	p.writePath(ops)
	p.buf.WriteString("W n\n")
}

func (p *Page) writePath(ops []PathOp) {
	var cx, cy float64
	for _, o := range ops {
		switch o.Op {
		case 'M':
			fmt.Fprintf(&p.buf, "%s %s m\n", num(o.Pts[0][0]), num(o.Pts[0][1]))
			cx, cy = o.Pts[0][0], o.Pts[0][1]
		case 'L':
			fmt.Fprintf(&p.buf, "%s %s l\n", num(o.Pts[0][0]), num(o.Pts[0][1]))
			cx, cy = o.Pts[0][0], o.Pts[0][1]
		case 'C':
			fmt.Fprintf(&p.buf, "%s %s %s %s %s %s c\n", num(o.Pts[0][0]), num(o.Pts[0][1]), num(o.Pts[1][0]), num(o.Pts[1][1]), num(o.Pts[2][0]), num(o.Pts[2][1]))
			cx, cy = o.Pts[2][0], o.Pts[2][1]
		case 'Q':
			// Elevate quadratic to cubic.
			qx, qy := o.Pts[0][0], o.Pts[0][1]
			ex, ey := o.Pts[1][0], o.Pts[1][1]
			c1x, c1y := cx+2.0/3*(qx-cx), cy+2.0/3*(qy-cy)
			c2x, c2y := ex+2.0/3*(qx-ex), ey+2.0/3*(qy-ey)
			fmt.Fprintf(&p.buf, "%s %s %s %s %s %s c\n", num(c1x), num(c1y), num(c2x), num(c2y), num(ex), num(ey))
			cx, cy = ex, ey
		case 'Z':
			p.buf.WriteString("h\n")
		}
	}
}

// Glyphs draws positioned glyphs of one face and size. skew shears the
// glyphs horizontally (x += skew·y) for a synthetic oblique; 0 draws them
// upright.
func (p *Page) Glyphs(face *text.Face, size float64, c Color, glyphs []PlacedGlyph, skew float64) {
	if len(glyphs) == 0 || size <= 0 {
		return
	}
	f := p.doc.font(face)
	p.fonts[f.name] = f
	p.setFill(c)
	marked := p.mark()
	fmt.Fprintf(&p.buf, "BT /%s %s Tf\n", f.name, num(size))
	scale := size / face.Upem()
	i := 0
	for i < len(glyphs) {
		// One TJ array per baseline run.
		y := glyphs[i].Y
		x0 := glyphs[i].X
		fmt.Fprintf(&p.buf, "1 0 %s -1 %s %s Tm [", num(skew), num(x0), num(y))
		pen := x0
		var pending []PlacedGlyph
		flush := func() {
			if len(pending) > 0 {
				p.buf.WriteByte('<')
				for _, pg := range pending {
					c := f.code(pg.GID, pg.Text)
					p.buf.Write([]byte{hexDigits[c>>12], hexDigits[c>>8&15], hexDigits[c>>4&15], hexDigits[c&15]})
				}
				p.buf.WriteByte('>')
				pending = pending[:0]
			}
		}
		for i < len(glyphs) && glyphs[i].Y == y {
			g := glyphs[i]
			gap := g.X - pen
			if math.Abs(gap) > 0.001 {
				flush()
				p.buf.WriteString(num(-gap * 1000 / size))
			}
			pending = append(pending, g)
			pen = g.X + glyphAdvance(face, g.GID)*scale
			i++
		}
		flush()
		p.buf.WriteString("] TJ\n")
	}
	p.buf.WriteString("ET\n")
	p.unmark(marked)
}

// Image draws an image into the rectangle.
func (p *Page) Image(im *Image, x, y, w, h float64) {
	if im == nil || w <= 0 || h <= 0 {
		return
	}
	name := fmt.Sprintf("Im%d", im.index)
	p.xobjs[name] = im
	if m := p.mult(); m < 1 {
		// Inside a tagged document's group: the image takes its opacity.
		p.Save()
		p.setAlpha(1)
		fmt.Fprintf(&p.buf, "%s 0 0 %s %s %s cm /%s Do\n", num(w), num(-h), num(x), num(y+h), name)
		p.Restore()
		return
	}
	fmt.Fprintf(&p.buf, "q %s 0 0 %s %s %s cm /%s Do Q\n", num(w), num(-h), num(x), num(y+h), name)
}

// Link adds a URI link annotation over the rectangle.
func (p *Page) Link(x, y, w, h float64, uri string) {
	if uri == "" || w <= 0 || h <= 0 {
		return
	}
	// Annotation rects are in default (bottom-left) space.
	y1 := p.H - (y + h)
	y2 := p.H - y
	an := p.doc.alloc()
	p.doc.set(an, []byte(fmt.Sprintf("<< /Type /Annot /Subtype /Link /F 4 /Rect [%s %s %s %s] /Border [0 0 0] /A << /S /URI /URI %s >>%s >>",
		num(x), num(y1), num(x+w), num(y2), textString(uri), p.annotRef(an))))
	p.annots = append(p.annots, an)
}
