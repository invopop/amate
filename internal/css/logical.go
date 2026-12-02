package css

import (
	"regexp"
	"strings"
)

// Flow-relative properties (CSS Logical Properties) name a side by the
// direction text flows in: block-start and block-end across the lines,
// inline-start and inline-end along them. They set the physical
// property of the side the writing mode and direction map them to, as
// if that property had been written.

var (
	logicalSide   = regexp.MustCompile(`^(margin|padding|inset|border)-(block|inline)(?:-(start|end))?(?:-(width|style|color))?$`)
	logicalSize   = regexp.MustCompile(`^(min-|max-)?(inline|block)-size$`)
	logicalRadius = regexp.MustCompile(`^border-(start|end)-(start|end)-radius$`)
)

// flowSides gives the physical sides of the block-start, block-end,
// inline-start and inline-end edges for the writing mode and direction
// the element inherits.
func (c *ctx) flowSides() [4]string {
	wm, dir := WritingHorizontal, LTR
	if c.parent != nil {
		wm, dir = c.parent.WritingMode, c.parent.Direction
	}
	var s [4]string
	switch wm {
	case WritingVerticalRL:
		s = [4]string{"right", "left", "top", "bottom"}
	case WritingVerticalLR:
		s = [4]string{"left", "right", "top", "bottom"}
	default:
		s = [4]string{"top", "bottom", "left", "right"}
	}
	if dir == RTL {
		s[2], s[3] = s[3], s[2]
	}
	return s
}

// applyLogical sets the physical properties a flow-relative one stands
// for; it reports whether name is one.
func (c *ctx) applyLogical(st *Style, name string, v []Token) bool {
	if name == "inset" {
		// The four physical offsets, in margin order.
		if len(v) == 0 || len(v) > 4 {
			return true
		}
		idx := [4][4]int{{0, 0, 0, 0}, {0, 1, 0, 1}, {0, 1, 2, 1}, {0, 1, 2, 3}}[len(v)-1]
		for i, side := range sideNames {
			c.apply(st, side, v[idx[i]:idx[i]+1])
		}
		return true
	}
	if m := logicalSize.FindStringSubmatch(name); m != nil {
		sides := c.flowSides()
		vertical := sides[0] == "left" || sides[0] == "right"
		dim := "width"
		if (m[2] == "block") != vertical {
			dim = "height"
		}
		c.apply(st, m[1]+dim, v)
		return true
	}
	if m := logicalRadius.FindStringSubmatch(name); m != nil {
		sides := c.flowSides()
		block, inline := sides[0], sides[2]
		if m[1] == "end" {
			block = sides[1]
		}
		if m[2] == "end" {
			inline = sides[3]
		}
		if block == "left" || block == "right" {
			block, inline = inline, block
		}
		c.apply(st, "border-"+block+"-"+inline+"-radius", v)
		return true
	}
	m := logicalSide.FindStringSubmatch(name)
	if m == nil {
		return false
	}
	prop, axis, edge, part := m[1], m[2], m[3], m[4]
	if prop != "border" && part != "" {
		return false
	}
	sides := c.flowSides()
	start, end := sides[0], sides[1]
	if axis == "inline" {
		start, end = sides[2], sides[3]
	}
	physical := func(side string) string {
		switch {
		case prop == "inset":
			return side
		case part != "":
			return prop + "-" + side + "-" + part
		}
		return prop + "-" + side
	}
	switch {
	case edge == "start":
		c.apply(st, physical(start), v)
	case edge == "end":
		c.apply(st, physical(end), v)
	case prop == "border" && part == "":
		// border-block: one border for both sides.
		c.apply(st, physical(start), v)
		c.apply(st, physical(end), v)
	case len(v) == 1:
		c.apply(st, physical(start), v)
		c.apply(st, physical(end), v)
	case len(v) == 2:
		c.apply(st, physical(start), v[:1])
		c.apply(st, physical(end), v[1:])
	}
	return true
}

// writingModeWord reads writing-mode; the sideways values lay text out
// as the vertical ones do.
func writingModeWord(word string) (WritingMode, bool) {
	switch strings.ToLower(word) {
	case "horizontal-tb", "lr", "lr-tb", "rl", "rl-tb":
		return WritingHorizontal, true
	case "vertical-rl", "tb", "tb-rl", "sideways-rl":
		return WritingVerticalRL, true
	case "vertical-lr", "sideways-lr":
		return WritingVerticalLR, true
	}
	return WritingHorizontal, false
}
