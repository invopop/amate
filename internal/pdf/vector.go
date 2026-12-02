package pdf

import (
	"fmt"
	"strings"
)

// Line cap and join styles, with the values PDF uses.
const (
	CapButt   = 0
	CapRound  = 1
	CapSquare = 2

	JoinMiter = 0
	JoinRound = 1
	JoinBevel = 2
)

// PathStyle describes how DrawPath paints a path.
type PathStyle struct {
	Fill    *Color // nil: no fill
	Stroke  *Color // nil: no stroke
	EvenOdd bool   // fill with the even-odd rule instead of nonzero winding

	Width      float64
	Cap, Join  int       // CapButt…, JoinMiter…
	MiterLimit float64   // 0 keeps the PDF default (10)
	Dash       []float64 // empty: solid
	DashPhase  float64
}

// DrawPath fills and/or strokes a path with the full set of stroke
// options. Stroke parameters other than colour and width are scoped to
// this call.
func (p *Page) DrawPath(ops []PathOp, st PathStyle) {
	if len(ops) == 0 {
		return
	}
	fill, stroke := st.Fill, st.Stroke
	if fill != nil && fill.A <= 0 {
		fill = nil
	}
	if stroke != nil && (stroke.A <= 0 || st.Width <= 0) {
		stroke = nil
	}
	if fill == nil && stroke == nil {
		return
	}
	// Fill and stroke share one alpha in the graphics state, so paint
	// them separately when their alphas differ.
	if fill != nil && stroke != nil && fill.A != stroke.A {
		fs, ss := st, st
		fs.Stroke, ss.Fill = nil, nil
		p.DrawPath(ops, fs)
		p.DrawPath(ops, ss)
		return
	}
	if fill != nil {
		p.setFill(*fill)
	}
	if stroke != nil {
		p.setStroke(*stroke)
		p.setLineWidth(st.Width)
	}
	// Cap, join, miter limit and dash are not tracked by the page, so they
	// are set inside a q/Q pair. Nothing the page caches changes in there.
	scoped := stroke != nil && (st.Cap != CapButt || st.Join != JoinMiter || len(st.Dash) > 0 ||
		(st.MiterLimit > 0 && st.MiterLimit != 10))
	if scoped {
		p.buf.WriteString("q\n")
		if st.Cap != CapButt {
			fmt.Fprintf(&p.buf, "%d J\n", st.Cap)
		}
		if st.Join != JoinMiter {
			fmt.Fprintf(&p.buf, "%d j\n", st.Join)
		}
		if st.MiterLimit > 0 && st.MiterLimit != 10 {
			fmt.Fprintf(&p.buf, "%s M\n", num(st.MiterLimit))
		}
		if len(st.Dash) > 0 {
			parts := make([]string, len(st.Dash))
			for i, d := range st.Dash {
				parts[i] = num(d)
			}
			fmt.Fprintf(&p.buf, "[%s] %s d\n", strings.Join(parts, " "), num(st.DashPhase))
		}
	}
	p.writePathRects(ops)
	op := "S"
	switch {
	case fill != nil && stroke != nil:
		op = "B"
	case fill != nil:
		op = "f"
	}
	if st.EvenOdd && fill != nil {
		op += "*"
	}
	p.buf.WriteString(op + "\n")
	if scoped {
		p.buf.WriteString("Q\n")
	}
}

// ClipPathRule intersects the clip with a path, using the even-odd rule
// when evenOdd is set. An empty path clips everything.
func (p *Page) ClipPathRule(ops []PathOp, evenOdd bool) {
	if len(ops) == 0 {
		p.buf.WriteString("0 0 0 0 re W n\n")
		return
	}
	p.writePathRects(ops)
	if evenOdd {
		p.buf.WriteString("W* n\n")
	} else {
		p.buf.WriteString("W n\n")
	}
}

// writePathRects writes a path like writePath, but emits closed
// axis-aligned rectangles (M L L L Z) with the shorter re operator, which
// draws the same four corners in the same order. QR codes are made of
// thousands of them.
func (p *Page) writePathRects(ops []PathOp) {
	start := 0
	flush := func(end int) {
		if end > start {
			p.writePath(ops[start:end])
		}
	}
	for i := 0; i+4 < len(ops); i++ {
		if ops[i].Op != 'M' || ops[i+1].Op != 'L' || ops[i+2].Op != 'L' || ops[i+3].Op != 'L' || ops[i+4].Op != 'Z' {
			continue
		}
		a, b, c, d := ops[i].Pts[0], ops[i+1].Pts[0], ops[i+2].Pts[0], ops[i+3].Pts[0]
		if a[1] != b[1] || b[0] != c[0] || c[1] != d[1] || d[0] != a[0] {
			continue
		}
		flush(i)
		fmt.Fprintf(&p.buf, "%s %s %s %s re\n", num(a[0]), num(a[1]), num(b[0]-a[0]), num(c[1]-b[1]))
		start = i + 5
		i += 4
	}
	flush(len(ops))
}
