package css

import (
	"math"
	"strings"
)

// Gradient is a linear or radial gradient used as a background image
// (CSS Images §3).
type Gradient struct {
	Radial bool
	// Angle is a linear gradient's direction in degrees, 0 pointing up
	// and 90 right. Corner is set instead for "to top right" and the
	// like: the horizontal (-1 left, 1 right) and vertical (-1 top, 1
	// bottom) sides the gradient runs to, the angle then depending on
	// the box.
	Angle  float64
	Corner [2]int
	// A radial gradient's shape, size and centre.
	Circle   bool
	Size     string // closest-side, farthest-side, closest-corner or farthest-corner
	Position [2]Value
	Stops    []GradientStop
}

// GradientStop is a colour and where it sits on the gradient line (a
// percentage or length; HasPos false means not given).
type GradientStop struct {
	Color  Color
	Pos    Value
	HasPos bool
}

// Shadow is one box-shadow: offsets, blur radius and spread in points.
type Shadow struct {
	X, Y, Blur, Spread float64
	Color              Color
	Inset              bool
}

// isGradient reports a gradient function token.
func isGradient(t Token) bool {
	if t.Type != TokFunction {
		return false
	}
	switch strings.ToLower(StripVendor(t.Text)) {
	case "linear-gradient", "radial-gradient":
		return true
	}
	return false
}

// parseGradient reads linear-gradient(…) or radial-gradient(…). It
// returns nil for anything it cannot read (repeating gradients, fewer
// than one colour).
func (c *ctx) parseGradient(t Token, cur Color) *Gradient {
	g := &Gradient{Angle: 180, Size: "farthest-corner", Position: [2]Value{Pct(50), Pct(50)}}
	g.Radial = strings.EqualFold(StripVendor(t.Text), "radial-gradient")
	groups := splitArgs(t.Args)
	if len(groups) == 0 {
		return nil
	}
	first := groups[0]
	if _, isColor := parseColor(first, cur); !isColor && len(first) > 0 {
		// The first argument describes the gradient, not a stop.
		if g.Radial {
			c.radialShape(g, first)
		} else if !c.linearDirection(g, first) {
			return nil
		}
		groups = groups[1:]
	}
	for _, grp := range groups {
		if len(grp) == 0 {
			continue
		}
		col, ok := parseColor(grp[:1], cur)
		if !ok {
			return nil
		}
		stop := GradientStop{Color: col}
		if len(grp) > 1 {
			if v, ok := c.length(grp[1], true); ok {
				stop.Pos, stop.HasPos = v, true
			}
		}
		g.Stops = append(g.Stops, stop)
	}
	if len(g.Stops) == 0 {
		return nil
	}
	if len(g.Stops) == 1 {
		g.Stops = append(g.Stops, g.Stops[0])
	}
	return g
}

// linearDirection reads an angle or "to <side> [<side>]".
func (c *ctx) linearDirection(g *Gradient, toks []Token) bool {
	if len(toks) == 1 {
		t := toks[0]
		switch t.Type {
		case TokNumber:
			g.Angle = t.Num
			return t.Num == 0
		case TokDimension:
			switch strings.ToLower(t.Unit) {
			case "deg":
				g.Angle = t.Num
			case "grad":
				g.Angle = t.Num * 0.9
			case "rad":
				g.Angle = t.Num * 180 / math.Pi
			case "turn":
				g.Angle = t.Num * 360
			default:
				return false
			}
			return true
		}
		return false
	}
	if len(toks) < 2 || !toks[0].Is("to") {
		return false
	}
	var h, v int
	for _, t := range toks[1:] {
		switch strings.ToLower(t.Text) {
		case "left":
			h = -1
		case "right":
			h = 1
		case "top":
			v = -1
		case "bottom":
			v = 1
		default:
			return false
		}
	}
	switch {
	case h != 0 && v != 0:
		g.Corner = [2]int{h, v}
	case h == -1:
		g.Angle = 270
	case h == 1:
		g.Angle = 90
	case v == -1:
		g.Angle = 0
	default:
		g.Angle = 180
	}
	return true
}

// radialShape reads "[circle|ellipse] [<size keyword>] [at <position>]".
func (c *ctx) radialShape(g *Gradient, toks []Token) {
	var pos []Token
	at := false
	for _, t := range toks {
		if at {
			pos = append(pos, t)
			continue
		}
		switch strings.ToLower(t.Text) {
		case "circle":
			g.Circle = true
		case "ellipse":
			g.Circle = false
		case "closest-side", "farthest-side", "closest-corner", "farthest-corner":
			g.Size = strings.ToLower(t.Text)
		case "at":
			at = true
		}
	}
	if len(pos) > 0 {
		g.Position = parseBgPosition(pos, c)
	}
}

// parseShadows reads a box-shadow list: per shadow, two to four lengths
// (offsets, blur, spread), an optional colour and "inset".
func (c *ctx) parseShadows(v []Token, cur Color) []Shadow {
	if len(v) == 1 && v[0].Is("none") {
		return nil
	}
	var out []Shadow
	for _, grp := range splitArgs(v) {
		var sh Shadow
		var lengths []float64
		colorSet := false
		for i := 0; i < len(grp); i++ {
			t := grp[i]
			if t.Is("inset") {
				sh.Inset = true
				continue
			}
			if l, ok := c.length(t, false); ok && (t.Type == TokDimension || t.Type == TokNumber) {
				lengths = append(lengths, l.V)
				continue
			}
			if col, ok := parseColor(grp[i:], cur); ok {
				sh.Color, colorSet = col, true
			}
		}
		if len(lengths) < 2 {
			continue
		}
		sh.X, sh.Y = lengths[0], lengths[1]
		if len(lengths) > 2 {
			sh.Blur = math.Max(lengths[2], 0)
		}
		if len(lengths) > 3 {
			sh.Spread = lengths[3]
		}
		if !colorSet {
			sh.Color = cur
		}
		out = append(out, sh)
	}
	return out
}
