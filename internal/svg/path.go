package svg

import (
	"math"
	"strconv"
	"strings"

	"github.com/invopop/merino/internal/pdf"
)

// matrix is an affine transform [a b c d e f]:
// x' = a·x + c·y + e, y' = b·x + d·y + f.
type matrix [6]float64

var identity = matrix{1, 0, 0, 1, 0, 0}

// mul returns m∘t: t is applied first, then m.
func (m matrix) mul(t matrix) matrix {
	return matrix{
		m[0]*t[0] + m[2]*t[1],
		m[1]*t[0] + m[3]*t[1],
		m[0]*t[2] + m[2]*t[3],
		m[1]*t[2] + m[3]*t[3],
		m[0]*t[4] + m[2]*t[5] + m[4],
		m[1]*t[4] + m[3]*t[5] + m[5],
	}
}

func (m matrix) apply(x, y float64) (float64, float64) {
	return m[0]*x + m[2]*y + m[4], m[1]*x + m[3]*y + m[5]
}

// scale is the uniform scale factor used for stroke widths.
func (m matrix) scale() float64 {
	return math.Sqrt(math.Abs(m[0]*m[3] - m[1]*m[2]))
}

func translate(x, y float64) matrix { return matrix{1, 0, 0, 1, x, y} }

func transformOps(ops []pdf.PathOp, m matrix) []pdf.PathOp {
	out := make([]pdf.PathOp, len(ops))
	for i, o := range ops {
		out[i].Op = o.Op
		for j := 0; j < opPoints(o.Op); j++ {
			out[i].Pts[j][0], out[i].Pts[j][1] = m.apply(o.Pts[j][0], o.Pts[j][1])
		}
	}
	return out
}

func opPoints(op byte) int {
	switch op {
	case 'M', 'L':
		return 1
	case 'Q':
		return 2
	case 'C':
		return 3
	}
	return 0
}

// bounds is the control-point bounding box of a path.
func bounds(ops []pdf.PathOp) (x0, y0, x1, y1 float64, ok bool) {
	for _, o := range ops {
		for j := 0; j < opPoints(o.Op); j++ {
			x, y := o.Pts[j][0], o.Pts[j][1]
			if !ok {
				x0, y0, x1, y1, ok = x, y, x, y, true
				continue
			}
			x0, y0 = math.Min(x0, x), math.Min(y0, y)
			x1, y1 = math.Max(x1, x), math.Max(y1, y)
		}
	}
	return
}

// parseTransform reads an SVG transform list.
func parseTransform(s string) matrix {
	m := identity
	for {
		s = strings.TrimLeft(s, " \t\r\n,")
		open := strings.IndexByte(s, '(')
		if open < 0 {
			break
		}
		end := strings.IndexByte(s[open:], ')')
		if end < 0 {
			break
		}
		name := strings.ToLower(strings.TrimSpace(s[:open]))
		a := numberList(s[open+1 : open+end])
		s = s[open+end+1:]
		arg := func(i int, def float64) float64 {
			if i < len(a) {
				return a[i]
			}
			return def
		}
		t := identity
		switch name {
		case "matrix":
			if len(a) == 6 {
				copy(t[:], a)
			}
		case "translate":
			t = translate(arg(0, 0), arg(1, 0))
		case "scale":
			sx := arg(0, 1)
			t = matrix{sx, 0, 0, arg(1, sx), 0, 0}
		case "rotate":
			sin, cos := math.Sincos(arg(0, 0) * math.Pi / 180)
			t = matrix{cos, sin, -sin, cos, 0, 0}
			if len(a) >= 3 {
				t = translate(a[1], a[2]).mul(t).mul(translate(-a[1], -a[2]))
			}
		case "skewx":
			t = matrix{1, 0, math.Tan(arg(0, 0) * math.Pi / 180), 1, 0, 0}
		case "skewy":
			t = matrix{1, math.Tan(arg(0, 0) * math.Pi / 180), 0, 1, 0, 0}
		}
		m = m.mul(t)
	}
	return m
}

// numberList reads numbers separated by whitespace and/or commas.
func numberList(s string) []float64 {
	sc := scanner{s: s}
	var out []float64
	for {
		v, ok := sc.number()
		if !ok {
			return out
		}
		out = append(out, v)
	}
}

// scanner reads the number syntax shared by path data, point lists and
// transforms: separators are optional where the next number is
// unambiguous ("1-2", ".5.5").
type scanner struct {
	s string
	i int
}

func (sc *scanner) skip() {
	for sc.i < len(sc.s) {
		switch sc.s[sc.i] {
		case ' ', '\t', '\r', '\n', '\f', ',':
			sc.i++
		default:
			return
		}
	}
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func (sc *scanner) number() (float64, bool) {
	sc.skip()
	s, i := sc.s, sc.i
	start := i
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		i++
	}
	digits := 0
	for i < len(s) && isDigit(s[i]) {
		i++
		digits++
	}
	if i < len(s) && s[i] == '.' {
		i++
		for i < len(s) && isDigit(s[i]) {
			i++
			digits++
		}
	}
	if digits == 0 {
		return 0, false
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		j := i + 1
		if j < len(s) && (s[j] == '+' || s[j] == '-') {
			j++
		}
		if j < len(s) && isDigit(s[j]) {
			for j < len(s) && isDigit(s[j]) {
				j++
			}
			i = j
		}
	}
	v, err := strconv.ParseFloat(s[start:i], 64)
	if err != nil {
		return 0, false
	}
	sc.i = i
	return v, true
}

// flag reads an arc flag: a single 0 or 1, possibly glued to what follows.
func (sc *scanner) flag() (bool, bool) {
	sc.skip()
	if sc.i < len(sc.s) && (sc.s[sc.i] == '0' || sc.s[sc.i] == '1') {
		sc.i++
		return sc.s[sc.i-1] == '1', true
	}
	return false, false
}

// pathBuilder accumulates absolute path operations.
type pathBuilder struct {
	ops           []pdf.PathOp
	x, y          float64 // current point
	sx, sy        float64 // subpath start
	open          bool    // a subpath has been started and not closed
	started       bool    // any moveto seen
	cx, cy        float64 // last control point, for smooth curves
	lastCubic     bool
	lastQuadratic bool
}

func (b *pathBuilder) moveTo(x, y float64) {
	b.ops = append(b.ops, pdf.PathOp{Op: 'M', Pts: [3][2]float64{{x, y}}})
	b.x, b.y, b.sx, b.sy = x, y, x, y
	b.open, b.started = true, true
	b.lastCubic, b.lastQuadratic = false, false
}

// begin makes sure a subpath is open before a drawing command; after a
// closepath the next segment starts a new subpath at the old start.
func (b *pathBuilder) begin() {
	if !b.open {
		b.ops = append(b.ops, pdf.PathOp{Op: 'M', Pts: [3][2]float64{{b.x, b.y}}})
		b.sx, b.sy = b.x, b.y
		b.open = true
	}
}

func (b *pathBuilder) lineTo(x, y float64) {
	b.begin()
	b.ops = append(b.ops, pdf.PathOp{Op: 'L', Pts: [3][2]float64{{x, y}}})
	b.x, b.y = x, y
	b.lastCubic, b.lastQuadratic = false, false
}

func (b *pathBuilder) cubicTo(x1, y1, x2, y2, x, y float64) {
	b.begin()
	b.ops = append(b.ops, pdf.PathOp{Op: 'C', Pts: [3][2]float64{{x1, y1}, {x2, y2}, {x, y}}})
	b.x, b.y, b.cx, b.cy = x, y, x2, y2
	b.lastCubic, b.lastQuadratic = true, false
}

func (b *pathBuilder) quadTo(qx, qy, x, y float64) {
	x0, y0 := b.x, b.y
	b.cubicTo(x0+2.0/3*(qx-x0), y0+2.0/3*(qy-y0), x+2.0/3*(qx-x), y+2.0/3*(qy-y), x, y)
	b.cx, b.cy = qx, qy
	b.lastCubic, b.lastQuadratic = false, true
}

func (b *pathBuilder) close() {
	if !b.open {
		return
	}
	b.ops = append(b.ops, pdf.PathOp{Op: 'Z'})
	b.x, b.y = b.sx, b.sy
	b.open = false
	b.lastCubic, b.lastQuadratic = false, false
}

// arcTo appends an elliptical arc in SVG endpoint parameterisation as
// cubic Béziers (SVG 1.1 implementation notes, F.6).
func (b *pathBuilder) arcTo(rx, ry, rot float64, large, sweep bool, x2, y2 float64) {
	x1, y1 := b.x, b.y
	if x1 == x2 && y1 == y2 {
		return
	}
	rx, ry = math.Abs(rx), math.Abs(ry)
	if rx == 0 || ry == 0 {
		b.lineTo(x2, y2)
		return
	}
	sin, cos := math.Sincos(rot * math.Pi / 180)
	dx, dy := (x1-x2)/2, (y1-y2)/2
	x1p, y1p := cos*dx+sin*dy, -sin*dx+cos*dy
	if lam := x1p*x1p/(rx*rx) + y1p*y1p/(ry*ry); lam > 1 {
		s := math.Sqrt(lam)
		rx, ry = rx*s, ry*s
	}
	den := rx*rx*y1p*y1p + ry*ry*x1p*x1p
	coef := 0.0
	if den != 0 {
		coef = math.Sqrt(math.Max(0, (rx*rx*ry*ry-den)/den))
	}
	if large == sweep {
		coef = -coef
	}
	cxp, cyp := coef*rx*y1p/ry, -coef*ry*x1p/rx
	cx := cos*cxp - sin*cyp + (x1+x2)/2
	cy := sin*cxp + cos*cyp + (y1+y2)/2
	th1 := math.Atan2((y1p-cyp)/ry, (x1p-cxp)/rx)
	th2 := math.Atan2((-y1p-cyp)/ry, (-x1p-cxp)/rx)
	dth := th2 - th1
	if sweep && dth < 0 {
		dth += 2 * math.Pi
	} else if !sweep && dth > 0 {
		dth -= 2 * math.Pi
	}
	n := int(math.Ceil(math.Abs(dth)/(math.Pi/2) - 1e-9))
	if n < 1 {
		n = 1
	}
	delta := dth / float64(n)
	t := 4.0 / 3 * math.Tan(delta/4)
	pt := func(px, py float64) (float64, float64) {
		return cx + rx*px*cos - ry*py*sin, cy + rx*px*sin + ry*py*cos
	}
	a1 := th1
	for i := 0; i < n; i++ {
		a2 := a1 + delta
		s1, c1 := math.Sincos(a1)
		s2, c2 := math.Sincos(a2)
		p1x, p1y := pt(c1-t*s1, s1+t*c1)
		p2x, p2y := pt(c2+t*s2, s2-t*c2)
		ex, ey := pt(c2, s2)
		if i == n-1 {
			ex, ey = x2, y2
		}
		b.cubicTo(p1x, p1y, p2x, p2y, ex, ey)
		a1 = a2
	}
	b.lastCubic = false
}

// parsePath converts SVG path data to absolute M/L/C/Z operations. As the
// specification asks, a path with an error is rendered up to the error.
func parsePath(d string) []pdf.PathOp {
	sc := scanner{s: d}
	var b pathBuilder
	for {
		sc.skip()
		if sc.i >= len(sc.s) {
			break
		}
		c := sc.s[sc.i]
		if !strings.ContainsRune("MmZzLlHhVvCcSsQqTtAa", rune(c)) {
			break
		}
		sc.i++
		rel := c >= 'a'
		cmd := c &^ 0x20 // upper case
		if cmd == 'Z' {
			b.close()
			continue
		}
		if cmd != 'M' && !b.started {
			break
		}
		need := argCount[cmd]
		for first := true; ; first = false {
			if !first {
				// Implicit repeat only when another number follows.
				save := sc.i
				if _, more := sc.number(); !more {
					break
				}
				sc.i = save
			}
			var a [7]float64 // arcs: rx ry rotation (flags) x y
			var large, sweep bool
			ok := true
			for i := 0; i < need && ok; i++ {
				if cmd == 'A' && (i == 3 || i == 4) {
					var f bool
					if f, ok = sc.flag(); i == 3 {
						large = f
					} else {
						sweep = f
					}
					continue
				}
				a[i], ok = sc.number()
			}
			if !ok {
				return b.ops // incomplete arguments: render up to the error
			}
			ox, oy := 0.0, 0.0
			if rel {
				ox, oy = b.x, b.y
			}
			switch cmd {
			case 'M':
				if first {
					b.moveTo(a[0]+ox, a[1]+oy)
				} else {
					b.lineTo(a[0]+ox, a[1]+oy)
				}
			case 'L':
				b.lineTo(a[0]+ox, a[1]+oy)
			case 'H':
				b.lineTo(a[0]+ox, b.y)
			case 'V':
				b.lineTo(b.x, a[0]+oy)
			case 'C':
				b.cubicTo(a[0]+ox, a[1]+oy, a[2]+ox, a[3]+oy, a[4]+ox, a[5]+oy)
			case 'S':
				x1, y1 := b.x, b.y
				if b.lastCubic {
					x1, y1 = 2*b.x-b.cx, 2*b.y-b.cy
				}
				b.cubicTo(x1, y1, a[0]+ox, a[1]+oy, a[2]+ox, a[3]+oy)
			case 'Q':
				b.quadTo(a[0]+ox, a[1]+oy, a[2]+ox, a[3]+oy)
			case 'T':
				qx, qy := b.x, b.y
				if b.lastQuadratic {
					qx, qy = 2*b.x-b.cx, 2*b.y-b.cy
				}
				b.quadTo(qx, qy, a[0]+ox, a[1]+oy)
			case 'A':
				b.arcTo(a[0], a[1], a[2], large, sweep, a[5]+ox, a[6]+oy)
			}
		}
	}
	return b.ops
}

var argCount = map[byte]int{'M': 2, 'L': 2, 'H': 1, 'V': 1, 'C': 6, 'S': 4, 'Q': 4, 'T': 2, 'A': 7}

const kappa = 0.5522847498307936

func ellipseOps(cx, cy, rx, ry float64) []pdf.PathOp {
	if rx <= 0 || ry <= 0 {
		return nil
	}
	var b pathBuilder
	kx, ky := rx*kappa, ry*kappa
	b.moveTo(cx+rx, cy)
	b.cubicTo(cx+rx, cy+ky, cx+kx, cy+ry, cx, cy+ry)
	b.cubicTo(cx-kx, cy+ry, cx-rx, cy+ky, cx-rx, cy)
	b.cubicTo(cx-rx, cy-ky, cx-kx, cy-ry, cx, cy-ry)
	b.cubicTo(cx+kx, cy-ry, cx+rx, cy-ky, cx+rx, cy)
	b.close()
	return b.ops
}

func rectOps(x, y, w, h, rx, ry float64) []pdf.PathOp {
	if w <= 0 || h <= 0 {
		return nil
	}
	rx, ry = math.Min(rx, w/2), math.Min(ry, h/2)
	var b pathBuilder
	if rx <= 0 || ry <= 0 {
		b.moveTo(x, y)
		b.lineTo(x+w, y)
		b.lineTo(x+w, y+h)
		b.lineTo(x, y+h)
		b.close()
		return b.ops
	}
	kx, ky := rx*(1-kappa), ry*(1-kappa)
	b.moveTo(x+rx, y)
	b.lineTo(x+w-rx, y)
	b.cubicTo(x+w-kx, y, x+w, y+ky, x+w, y+ry)
	b.lineTo(x+w, y+h-ry)
	b.cubicTo(x+w, y+h-ky, x+w-kx, y+h, x+w-rx, y+h)
	b.lineTo(x+rx, y+h)
	b.cubicTo(x+kx, y+h, x, y+h-ky, x, y+h-ry)
	b.lineTo(x, y+ry)
	b.cubicTo(x, y+ky, x+kx, y, x+rx, y)
	b.close()
	return b.ops
}

func polyOps(points string, closed bool) []pdf.PathOp {
	p := numberList(points)
	if len(p) < 4 {
		return nil
	}
	var b pathBuilder
	b.moveTo(p[0], p[1])
	for i := 2; i+1 < len(p); i += 2 {
		b.lineTo(p[i], p[i+1])
	}
	if closed {
		b.close()
	}
	return b.ops
}
