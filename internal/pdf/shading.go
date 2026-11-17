package pdf

import (
	"fmt"
	"strings"
)

// Shading is an axial or radial gradient in page (top-left) coordinates.
type Shading struct {
	Radial bool
	// Axial: the gradient line from (X0, Y0) to (X1, Y1). Radial: the
	// centre (X0, Y0) and the radius R of the outer circle.
	X0, Y0, X1, Y1, R float64
	// ScaleY draws a radial shading in a space scaled vertically about
	// the centre, for an ellipse; 1 or 0 leaves it round.
	ScaleY float64
	// Stops are the colours along the line, positions in 0..1 ascending.
	Stops []ShadingStop
}

// ShadingStop is a colour at a position of the gradient line.
type ShadingStop struct {
	T     float64
	Color Color
}

// FillShading paints the gradient over the rounded rectangle.
func (p *Page) FillShading(x, y, w, h float64, r [4]float64, sh Shading) {
	if w <= 0 || h <= 0 || len(sh.Stops) < 2 {
		return
	}
	obj := p.doc.alloc()
	p.doc.set(obj, []byte(shadingDict(sh)))
	name := fmt.Sprintf("Sh%d", obj)
	if p.shadings == nil {
		p.shadings = map[string]int{}
	}
	p.shadings[name] = obj
	p.Save()
	p.ClipRoundedRect(x, y, w, h, r)
	if sh.Radial && sh.ScaleY > 0 && sh.ScaleY != 1 {
		// Scale about the centre: y' = cy + (y − cy)·s.
		p.Transform(1, 0, 0, sh.ScaleY, 0, sh.Y0*(1-sh.ScaleY))
	}
	fmt.Fprintf(&p.buf, "/%s sh\n", name)
	p.Restore()
}

// shadingDict writes the shading dictionary with its colour function:
// one exponential function between two stops, or a stitching function
// over the segments. The colour is constant beyond the first and last
// stops (Extend), as CSS pads a gradient.
func shadingDict(sh Shading) string {
	stops := sh.Stops
	if stops[0].T > 0 {
		stops = append([]ShadingStop{{T: 0, Color: stops[0].Color}}, stops...)
	}
	if last := stops[len(stops)-1]; last.T < 1 {
		stops = append(stops, ShadingStop{T: 1, Color: last.Color})
	}
	rgb := func(c Color) string { return num(c.R) + " " + num(c.G) + " " + num(c.B) }
	seg := func(a, b ShadingStop) string {
		return fmt.Sprintf("<< /FunctionType 2 /Domain [0 1] /C0 [%s] /C1 [%s] /N 1 >>", rgb(a.Color), rgb(b.Color))
	}
	var fn string
	if len(stops) == 2 {
		fn = seg(stops[0], stops[1])
	} else {
		var fns, bounds, encode []string
		prev := 0.0
		for i := 1; i < len(stops); i++ {
			fns = append(fns, seg(stops[i-1], stops[i]))
			encode = append(encode, "0 1")
			if i < len(stops)-1 {
				// Bounds must increase: a hard stop (two stops at one
				// position) is nudged apart by the smallest step the
				// writer's number format keeps.
				t := stops[i].T
				if t <= prev {
					t = prev + 1e-3
				}
				if t >= 1 {
					t = 1 - 1e-3*float64(len(stops)-i)
				}
				prev = t
				bounds = append(bounds, num(t))
			}
		}
		fn = fmt.Sprintf("<< /FunctionType 3 /Domain [0 1] /Functions [%s] /Bounds [%s] /Encode [%s] >>",
			strings.Join(fns, " "), strings.Join(bounds, " "), strings.Join(encode, " "))
	}
	if sh.Radial {
		return fmt.Sprintf("<< /ShadingType 3 /ColorSpace /DeviceRGB /Coords [%s %s 0 %s %s %s] /Function %s /Extend [true true] >>",
			num(sh.X0), num(sh.Y0), num(sh.X0), num(sh.Y0), num(sh.R), fn)
	}
	return fmt.Sprintf("<< /ShadingType 2 /ColorSpace /DeviceRGB /Coords [%s %s %s %s] /Function %s /Extend [true true] >>",
		num(sh.X0), num(sh.Y0), num(sh.X1), num(sh.Y1), fn)
}

// ClipOutsideRoundedRect clips to a band of width margin around the
// rounded rectangle, minus the rectangle itself: where a shadow may
// show without covering its box. (The band, not the page: the content
// may be drawn under a translation, so the page's own rectangle is not
// where it seems.)
func (p *Page) ClipOutsideRoundedRect(x, y, w, h float64, r [4]float64, margin float64) {
	fmt.Fprintf(&p.buf, "%s %s %s %s re\n", num(x-margin), num(y-margin), num(w+2*margin), num(h+2*margin))
	if r == [4]float64{} {
		fmt.Fprintf(&p.buf, "%s %s %s %s re\n", num(x), num(y), num(w), num(h))
	} else {
		p.roundedPath(x, y, w, h, r)
	}
	p.buf.WriteString("W* n\n")
}
