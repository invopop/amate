package css

import (
	"strconv"
	"strings"
)

var namedColors = map[string]Color{
	"black": {0, 0, 0, 1}, "white": {1, 1, 1, 1}, "red": {1, 0, 0, 1}, "green": {0, 0.5, 0, 1},
	"blue": {0, 0, 1, 1}, "yellow": {1, 1, 0, 1}, "gray": {0.5, 0.5, 0.5, 1}, "grey": {0.5, 0.5, 0.5, 1},
	"silver": {0.75, 0.75, 0.75, 1}, "maroon": {0.5, 0, 0, 1}, "olive": {0.5, 0.5, 0, 1},
	"lime": {0, 1, 0, 1}, "aqua": {0, 1, 1, 1}, "cyan": {0, 1, 1, 1}, "teal": {0, 0.5, 0.5, 1},
	"navy": {0, 0, 0.5, 1}, "fuchsia": {1, 0, 1, 1}, "magenta": {1, 0, 1, 1}, "purple": {0.5, 0, 0.5, 1},
	"orange": {1, 0.647, 0, 1}, "pink": {1, 0.753, 0.796, 1}, "brown": {0.647, 0.165, 0.165, 1},
	"gold": {1, 0.843, 0, 1}, "indigo": {0.294, 0, 0.51, 1}, "violet": {0.933, 0.51, 0.933, 1},
	"tomato": {1, 0.388, 0.278, 1}, "coral": {1, 0.498, 0.314, 1}, "salmon": {0.98, 0.502, 0.447, 1},
	"crimson": {0.863, 0.078, 0.235, 1}, "firebrick": {0.698, 0.133, 0.133, 1}, "darkred": {0.545, 0, 0, 1},
	"darkgreen": {0, 0.392, 0, 1}, "darkblue": {0, 0, 0.545, 1}, "darkgray": {0.663, 0.663, 0.663, 1},
	"darkgrey": {0.663, 0.663, 0.663, 1}, "lightgray": {0.827, 0.827, 0.827, 1}, "lightgrey": {0.827, 0.827, 0.827, 1},
	"dimgray": {0.412, 0.412, 0.412, 1}, "dimgrey": {0.412, 0.412, 0.412, 1}, "gainsboro": {0.863, 0.863, 0.863, 1},
	"whitesmoke": {0.961, 0.961, 0.961, 1}, "lightblue": {0.678, 0.847, 0.902, 1}, "skyblue": {0.529, 0.808, 0.922, 1},
	"steelblue": {0.275, 0.51, 0.706, 1}, "royalblue": {0.255, 0.412, 0.882, 1}, "dodgerblue": {0.118, 0.565, 1, 1},
	"slategray": {0.439, 0.502, 0.565, 1}, "slategrey": {0.439, 0.502, 0.565, 1}, "lightslategray": {0.467, 0.533, 0.6, 1},
	"darkslategray": {0.184, 0.31, 0.31, 1}, "beige": {0.961, 0.961, 0.863, 1}, "ivory": {1, 1, 0.941, 1},
	"khaki": {0.941, 0.902, 0.549, 1}, "tan": {0.824, 0.706, 0.549, 1}, "wheat": {0.961, 0.871, 0.702, 1},
	"chocolate": {0.824, 0.412, 0.118, 1}, "sienna": {0.627, 0.322, 0.176, 1}, "peru": {0.804, 0.522, 0.247, 1},
	"orangered": {1, 0.271, 0, 1}, "darkorange": {1, 0.549, 0, 1}, "limegreen": {0.196, 0.804, 0.196, 1},
	"forestgreen": {0.133, 0.545, 0.133, 1}, "seagreen": {0.18, 0.545, 0.341, 1}, "mediumseagreen": {0.235, 0.702, 0.443, 1},
	"springgreen": {0, 1, 0.498, 1}, "lightgreen": {0.565, 0.933, 0.565, 1}, "palegreen": {0.596, 0.984, 0.596, 1},
	"turquoise": {0.251, 0.878, 0.816, 1}, "lavender": {0.902, 0.902, 0.98, 1}, "plum": {0.867, 0.627, 0.867, 1},
	"orchid": {0.855, 0.439, 0.839, 1}, "hotpink": {1, 0.412, 0.706, 1}, "deeppink": {1, 0.078, 0.576, 1},
	"rebeccapurple": {0.4, 0.2, 0.6, 1}, "mintcream": {0.961, 1, 0.98, 1}, "aliceblue": {0.941, 0.973, 1, 1},
	"ghostwhite": {0.973, 0.973, 1, 1}, "snow": {1, 0.98, 0.98, 1}, "linen": {0.98, 0.941, 0.902, 1},
	"transparent": {0, 0, 0, 0},
}

// parseColor reads a color from tokens starting at tokens[0]. currentColor
// resolves to cur.
func parseColor(tokens []Token, cur Color) (Color, bool) {
	if len(tokens) == 0 {
		return Color{}, false
	}
	t := tokens[0]
	switch t.Type {
	case TokHash:
		return parseHexColor(t.Text)
	case TokIdent:
		name := strings.ToLower(t.Text)
		if name == "currentcolor" {
			return cur, true
		}
		c, ok := namedColors[name]
		return c, ok
	case TokFunction:
		name := strings.ToLower(t.Text)
		switch name {
		case "rgb", "rgba":
			return parseRGBFunc(t.Args)
		case "hsl", "hsla":
			return parseHSLFunc(t.Args)
		case "cmyk", "device-cmyk":
			return parseCMYKFunc(t.Args)
		}
	}
	return Color{}, false
}

func parseHexColor(h string) (Color, bool) {
	h = strings.TrimPrefix(h, "#")
	var r, g, b uint64
	a := uint64(255)
	var err error
	switch len(h) {
	case 3, 4:
		if r, err = strconv.ParseUint(strings.Repeat(h[0:1], 2), 16, 8); err != nil {
			return Color{}, false
		}
		if g, err = strconv.ParseUint(strings.Repeat(h[1:2], 2), 16, 8); err != nil {
			return Color{}, false
		}
		if b, err = strconv.ParseUint(strings.Repeat(h[2:3], 2), 16, 8); err != nil {
			return Color{}, false
		}
		if len(h) == 4 {
			if a, err = strconv.ParseUint(strings.Repeat(h[3:4], 2), 16, 8); err != nil {
				return Color{}, false
			}
		}
	case 6, 8:
		if r, err = strconv.ParseUint(h[0:2], 16, 8); err != nil {
			return Color{}, false
		}
		if g, err = strconv.ParseUint(h[2:4], 16, 8); err != nil {
			return Color{}, false
		}
		if b, err = strconv.ParseUint(h[4:6], 16, 8); err != nil {
			return Color{}, false
		}
		if len(h) == 8 {
			if a, err = strconv.ParseUint(h[6:8], 16, 8); err != nil {
				return Color{}, false
			}
		}
	default:
		return Color{}, false
	}
	return Color{float64(r) / 255, float64(g) / 255, float64(b) / 255, float64(a) / 255}, true
}

// numericArgs collects numbers/percentages from function arguments,
// accepting both comma and space separated syntax (and a slash before
// alpha).
func numericArgs(args []Token) []Token {
	var out []Token
	for _, a := range args {
		switch a.Type {
		case TokNumber, TokPercentage, TokDimension:
			out = append(out, a)
		}
	}
	return out
}

func parseRGBFunc(args []Token) (Color, bool) {
	nums := numericArgs(args)
	if len(nums) < 3 {
		return Color{}, false
	}
	ch := func(t Token) float64 {
		if t.Type == TokPercentage {
			return clamp01(t.Num / 100)
		}
		return clamp01(t.Num / 255)
	}
	c := Color{ch(nums[0]), ch(nums[1]), ch(nums[2]), 1}
	if len(nums) > 3 {
		if nums[3].Type == TokPercentage {
			c.A = clamp01(nums[3].Num / 100)
		} else {
			c.A = clamp01(nums[3].Num)
		}
	}
	return c, true
}

func parseHSLFunc(args []Token) (Color, bool) {
	nums := numericArgs(args)
	if len(nums) < 3 {
		return Color{}, false
	}
	h := nums[0].Num
	if nums[0].Type == TokDimension {
		switch strings.ToLower(nums[0].Unit) {
		case "rad":
			h = h * 180 / 3.141592653589793
		case "turn":
			h *= 360
		case "grad":
			h *= 0.9
		}
	}
	s := clamp01(nums[1].Num / 100)
	l := clamp01(nums[2].Num / 100)
	a := 1.0
	if len(nums) > 3 {
		a = nums[3].Num
		if nums[3].Type == TokPercentage {
			a /= 100
		}
	}
	r, g, b := hslToRGB(h, s, l)
	return Color{r, g, b, clamp01(a)}, true
}

func hslToRGB(h, s, l float64) (float64, float64, float64) {
	h = h - 360*float64(int(h/360))
	if h < 0 {
		h += 360
	}
	c := (1 - abs(2*l-1)) * s
	x := c * (1 - abs(mod(h/60, 2)-1))
	m := l - c/2
	var r, g, b float64
	switch {
	case h < 60:
		r, g, b = c, x, 0
	case h < 120:
		r, g, b = x, c, 0
	case h < 180:
		r, g, b = 0, c, x
	case h < 240:
		r, g, b = 0, x, c
	case h < 300:
		r, g, b = x, 0, c
	default:
		r, g, b = c, 0, x
	}
	return r + m, g + m, b + m
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func abs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

func mod(a, b float64) float64 { return a - b*float64(int(a/b)) }

// ParseColor reads a CSS color value (hex, named, rgb(), hsl()) from a
// string. currentColor resolves to cur.
func ParseColor(s string, cur Color) (Color, bool) {
	toks := Tokenize(strings.TrimSpace(s))
	if len(toks) != 1 {
		return Color{}, false
	}
	return parseColor(toks, cur)
}

// parseCMYKFunc converts cmyk(c, m, y, k) (fractions or percentages) to
// RGB the naive way; the reference writes CMYK to the PDF, which this
// approximates on screen.
func parseCMYKFunc(args []Token) (Color, bool) {
	nums := numericArgs(args)
	if len(nums) < 4 {
		return Color{}, false
	}
	ch := func(t Token) float64 {
		if t.Type == TokPercentage {
			return clamp01(t.Num / 100)
		}
		return clamp01(t.Num)
	}
	c, m, y, k := ch(nums[0]), ch(nums[1]), ch(nums[2]), ch(nums[3])
	col := Color{(1 - c) * (1 - k), (1 - m) * (1 - k), (1 - y) * (1 - k), 1}
	if len(nums) > 4 {
		col.A = ch(nums[4])
	}
	return col, true
}
