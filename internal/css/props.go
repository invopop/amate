package css

import (
	"strings"
)

// ctx carries what value computation needs from the surroundings.
type ctx struct {
	parent       *Style
	fontSize     float64 // of the element being computed
	rootFontSize float64
	parentFont   float64
	// sizeFixed is set once the font size is final: the main pass applies
	// font and font-size again for their other longhands without moving
	// the size that em lengths resolve against.
	sizeFixed bool
	// cur is the style being computed, with its font properties final,
	// and metrics measures its font for the ch and ex units (cached in
	// units once asked for).
	cur     *Style
	metrics FontMetrics
	units   [2]float64
	unitsOK bool
	// vp is the viewport the vw and vh units refer to: the first page's
	// page area.
	vp [2]float64
}

// fontUnit is the size of 1ch (i = 0) or 1ex (i = 1) in points: measured
// on the element's font when the resolver has the fonts, else half the
// font size.
func (c *ctx) fontUnit(i int) float64 {
	if !c.unitsOK {
		c.unitsOK = true
		c.units = [2]float64{c.fontSize * 0.5, c.fontSize * 0.5}
		if c.metrics != nil && c.cur != nil {
			if ch, ex := c.metrics(c.cur); ch > 0 && ex > 0 {
				c.units = [2]float64{ch, ex}
			}
		}
	}
	return c.units[i]
}

// length converts one token to a Value. pct allows percentages; autoWords
// lists identifiers that map to Auto.
func (c *ctx) length(t Token, pct bool, autoWords ...string) (Value, bool) {
	switch t.Type {
	case TokNumber:
		if t.Num == 0 {
			return Pt(0), true
		}
		return Value{}, false
	case TokDimension:
		f, ok := unitToPt(t.Unit)
		if ok {
			return Pt(t.Num * f), true
		}
		switch t.Unit {
		case "em":
			return Pt(t.Num * c.fontSize), true
		case "rem":
			return Pt(t.Num * c.rootFontSize), true
		case "ex":
			return Pt(t.Num * c.fontUnit(1)), true
		case "ch":
			return Pt(t.Num * c.fontUnit(0)), true
		case "lh":
			return Pt(t.Num * c.fontSize * 1.2), true
		case "vw":
			return Pt(t.Num * c.vp[0] / 100), true
		case "vh":
			return Pt(t.Num * c.vp[1] / 100), true
		case "vmin":
			return Pt(t.Num * min(c.vp[0], c.vp[1]) / 100), true
		case "vmax":
			return Pt(t.Num * max(c.vp[0], c.vp[1]) / 100), true
		}
	case TokPercentage:
		if pct {
			return Pct(t.Num), true
		}
	case TokIdent:
		for _, w := range autoWords {
			if strings.EqualFold(t.Text, w) {
				return Value{K: Auto}, true
			}
		}
		switch strings.ToLower(t.Text) {
		case "max-content":
			return Value{K: MaxContent}, true
		case "min-content":
			return Value{K: MinContent}, true
		case "fit-content":
			return Value{K: FitContent}, true
		}
	case TokFunction:
		switch name := strings.ToLower(t.Text); name {
		case "calc", "min", "max", "clamp":
			return c.calcFunc(name, t.Args, pct)
		}
	}
	return Value{}, false
}

// sides expands 1–4 values into top/right/bottom/left.
func sides(vals []Value) [4]Value {
	var out [4]Value
	switch len(vals) {
	case 1:
		out = [4]Value{vals[0], vals[0], vals[0], vals[0]}
	case 2:
		out = [4]Value{vals[0], vals[1], vals[0], vals[1]}
	case 3:
		out = [4]Value{vals[0], vals[1], vals[2], vals[1]}
	default:
		out = [4]Value{vals[0], vals[1], vals[2], vals[3]}
	}
	return out
}

var sideNames = [4]string{"top", "right", "bottom", "left"}
var cornerNames = [4]string{"top-left", "top-right", "bottom-right", "bottom-left"}

func sideIndex(name string) int {
	for i, s := range sideNames {
		if s == name {
			return i
		}
	}
	return -1
}

func borderStyleWord(t Token) (BorderStyle, bool) {
	if t.Type != TokIdent {
		return 0, false
	}
	switch strings.ToLower(t.Text) {
	case "none":
		return BorderNone, true
	case "hidden":
		return BorderHidden, true
	case "solid":
		return BorderSolid, true
	case "dashed":
		return BorderDashed, true
	case "dotted":
		return BorderDotted, true
	case "double":
		return BorderDouble, true
	case "inset":
		return BorderInset, true
	case "outset":
		return BorderOutset, true
	case "groove":
		return BorderGroove, true
	case "ridge":
		return BorderRidge, true
	}
	return 0, false
}

// medium is the width of a border whose style is set without a width
// (measured: `border: solid` draws as wide as `border: medium solid`).
const medium = 1.6875

func (c *ctx) borderWidth(t Token) (float64, bool) {
	if t.Type == TokIdent {
		switch strings.ToLower(t.Text) {
		// Measured against the reference: three quarters of a browser's
		// 1px, 3px and 5px.
		case "thin":
			return 0.5625, true
		case "medium":
			return medium, true
		case "thick":
			return 2.8125, true
		}
		return 0, false
	}
	v, ok := c.length(t, false)
	if !ok || v.K != Length {
		return 0, false
	}
	return v.V, true
}

// apply sets one property (longhand or shorthand) on st.
func (c *ctx) apply(st *Style, name string, v []Token) {
	if len(v) == 0 {
		return
	}
	name = StripVendor(name)
	if c.applyLogical(st, name, v) {
		return
	}
	if len(v) == 1 && v[0].Type == TokIdent {
		switch strings.ToLower(v[0].Text) {
		case "inherit":
			copyProp(st, c.parent, name)
			return
		case "initial":
			copyProp(st, initial(), name)
			return
		case "unset":
			if isInherited(name) {
				copyProp(st, c.parent, name)
			} else {
				copyProp(st, initial(), name)
			}
			return
		}
	}
	t := v[0]
	word := ""
	if t.Type == TokIdent {
		word = StripVendor(strings.ToLower(t.Text))
	}
	for _, group := range [...]func(*Style, string, []Token, Token, string) bool{
		c.applyDisplay, c.applyEffects, c.applySize, c.applyBorder, c.applyBackground, c.applyFont, c.applyText, c.applyWrap, c.applyFlex, c.applyGrid, c.applyColumns, c.applyPage,
	} {
		if group(st, name, v, t, word) {
			return
		}
	}
}

// applyDisplay sets the properties of display, positioning and floats; it reports whether
// name is one of them. t is the first token and word its lower-case text
// when it is an identifier.
func (c *ctx) applyDisplay(st *Style, name string, v []Token, t Token, word string) bool {
	switch name {
	case "display":
		st.Display = parseDisplay(v)
	case "position":
		if word == "footnote" {
			// The older footnote syntax.
			st.Float = FloatFootnote
			return true
		}
		switch word {
		case "static":
			st.Position = PositionStatic
		case "relative":
			st.Position = PositionRelative
		case "absolute":
			st.Position = PositionAbsolute
		case "fixed", "sticky":
			st.Position = PositionFixed
		}
		if t.Type == TokFunction && strings.EqualFold(t.Text, "running") && len(t.Args) > 0 {
			st.Position = PositionRunning
			st.Running = t.Args[0].Text
		}
	case "float":
		st.ColumnFloat, st.PageFloat = false, false
		for _, tk := range v {
			if tk.Type != TokIdent {
				continue
			}
			switch StripVendor(strings.ToLower(tk.Text)) {
			case "none":
				st.Float = FloatNone
			case "left", "inline-start":
				st.Float = FloatLeft
			case "right", "inline-end":
				st.Float = FloatRight
			case "top":
				st.Float = FloatTop
			case "bottom":
				st.Float = FloatBottom
			case "footnote":
				st.Float = FloatFootnote
			case "outside":
				st.Float = FloatOutside
			case "inside":
				st.Float = FloatInside
			case "column":
				st.ColumnFloat = true
			case "page":
				st.PageFloat = true
			}
		}
	case "footnote-style-position":
		st.FootnoteInside = word == "inside"
	case "float-defer-page":
		st.FloatDeferPage = -1
		if t.Type == TokNumber && t.Num >= 0 {
			st.FloatDeferPage = int(t.Num)
		}
	case "clear":
		switch word {
		case "none":
			st.Clear = ClearNone
		case "left":
			st.Clear = ClearLeft
		case "right":
			st.Clear = ClearRight
		case "both":
			st.Clear = ClearBoth
		}
	default:
		return false
	}
	return true
}

// applyEffects sets the properties of box sizing, visibility, overflow, offsets, transforms and opacity; it reports whether
// name is one of them. t is the first token and word its lower-case text
// when it is an identifier.
func (c *ctx) applyEffects(st *Style, name string, v []Token, t Token, word string) bool {
	switch name {
	case "box-sizing":
		if word == "border-box" {
			st.BoxSizing = BorderBox
		} else {
			st.BoxSizing = ContentBox
		}
	case "visibility":
		st.Visibility = word != "hidden" && word != "collapse"
	case "contain":
		st.Contain = 0
		for _, tk := range v {
			switch strings.ToLower(tk.Text) {
			case "strict":
				st.Contain |= ContainSize | ContainLayout | ContainPaint
			case "content":
				st.Contain |= ContainLayout | ContainPaint
			case "size":
				st.Contain |= ContainSize
			case "inline-size":
				st.Contain |= ContainInlineSize
			case "layout":
				st.Contain |= ContainLayout
			case "paint":
				st.Contain |= ContainPaint
			}
		}
	case "overflow", "overflow-x", "overflow-y":
		var vals []Overflow
		for _, tk := range v {
			if tk.Type != TokIdent {
				continue
			}
			if o, ok := overflowWord(StripVendor(strings.ToLower(tk.Text))); ok {
				vals = append(vals, o)
			}
		}
		if len(vals) == 0 {
			break
		}
		switch name {
		case "overflow-x":
			st.OverflowX = vals[0]
		case "overflow-y":
			st.OverflowY = vals[0]
		default:
			st.OverflowX, st.OverflowY = vals[0], vals[len(vals)-1]
		}
		st.Overflow = combineOverflow(st.OverflowX, st.OverflowY)
	case "object-fit":
		switch word {
		case "contain":
			st.ObjectFit = ObjectContain
		case "cover":
			st.ObjectFit = ObjectCover
		case "none":
			st.ObjectFit = ObjectNone
		case "scale-down":
			st.ObjectFit = ObjectScaleDown
		default:
			st.ObjectFit = ObjectFill
		}
	case "top", "left", "right", "bottom":
		val, ok := c.length(t, true, "auto")
		if !ok {
			return true
		}
		switch name {
		case "top":
			st.Top = val
		case "left":
			st.Left = val
		case "right":
			st.Right = val
		case "bottom":
			st.Bottom = val
		}
	case "transform":
		st.Transform = c.parseTransform(v)
	case "transform-origin":
		var vals []Value
		for _, tk := range v {
			switch StripVendor(strings.ToLower(tk.Text)) {
			case "left", "top":
				vals = append(vals, Pct(0))
			case "center":
				vals = append(vals, Pct(50))
			case "right", "bottom":
				vals = append(vals, Pct(100))
			default:
				if val, ok := c.length(tk, true); ok {
					vals = append(vals, val)
				}
			}
		}
		if len(vals) == 1 {
			st.TransformOrigin = [2]Value{vals[0], Pct(50)}
		} else if len(vals) >= 2 {
			st.TransformOrigin = [2]Value{vals[0], vals[1]}
		}
	case "box-shadow":
		st.BoxShadow = c.parseShadows(v, st.Color)
	case "opacity":
		switch t.Type {
		case TokNumber:
			st.Opacity = clamp01(t.Num)
		case TokPercentage:
			st.Opacity = clamp01(t.Num / 100)
		}
	case "z-index":
		switch {
		case t.Type == TokNumber:
			st.ZIndex, st.ZIndexSet = int(t.Num), true
		case t.Is("auto"):
			st.ZIndex, st.ZIndexSet = 0, false
		}
	default:
		return false
	}
	return true
}

// applySize sets the properties of sizes, margins and padding; it reports whether
// name is one of them. t is the first token and word its lower-case text
// when it is an identifier.
func (c *ctx) applySize(st *Style, name string, v []Token, t Token, _ string) bool {
	switch name {
	case "width":
		if val, ok := c.length(t, true, "auto"); ok {
			st.Width = val
		}
	case "height":
		if val, ok := c.length(t, true, "auto"); ok {
			st.Height = val
		}
	case "min-width":
		if val, ok := c.length(t, true, "auto"); ok {
			st.MinWidth = val
		}
	case "min-height":
		if val, ok := c.length(t, true, "auto"); ok {
			st.MinHeight = val
		}
	case "max-width":
		if val, ok := c.length(t, true, "none"); ok {
			st.MaxWidth = val
		}
	case "max-height":
		if val, ok := c.length(t, true, "none"); ok {
			st.MaxHeight = val
		}
	case "margin", "padding":
		var vals []Value
		for _, tk := range v {
			val, ok := c.length(tk, true, "auto")
			if !ok {
				return true
			}
			vals = append(vals, val)
		}
		if len(vals) == 0 || len(vals) > 4 {
			return true
		}
		if name == "margin" {
			st.Margin = sides(vals)
		} else {
			st.Padding = sides(vals)
		}
	case "margin-outside", "margin-inside":
		if val, ok := c.length(t, true, "auto"); ok {
			if strings.HasSuffix(name, "outside") {
				st.MarginOutside, st.MarginOutsideSet = val, true
			} else {
				st.MarginInside, st.MarginInsideSet = val, true
			}
		}
	case "margin-top", "margin-right", "margin-bottom", "margin-left":
		if val, ok := c.length(t, true, "auto"); ok {
			st.Margin[sideIndex(name[7:])] = val
		}
	case "padding-top", "padding-right", "padding-bottom", "padding-left":
		if val, ok := c.length(t, true); ok {
			st.Padding[sideIndex(name[8:])] = val
		}
	default:
		return false
	}
	return true
}

// applyBorder sets the properties of borders, their radii and the column rule; it reports whether
// name is one of them. t is the first token and word its lower-case text
// when it is an identifier.
func (c *ctx) applyBorder(st *Style, name string, v []Token, t Token, _ string) bool {
	switch name {
	case "border":
		c.borderShorthand(st, v, []int{Top, Right, Bottom, Left})
	case "border-top", "border-right", "border-bottom", "border-left":
		c.borderShorthand(st, v, []int{sideIndex(name[7:])})
	case "border-width":
		var ws []Value
		for _, tk := range v {
			w, ok := c.borderWidth(tk)
			if !ok {
				return true
			}
			ws = append(ws, Pt(w))
		}
		if len(ws) == 0 || len(ws) > 4 {
			return true
		}
		s := sides(ws)
		for i := range st.Border {
			st.Border[i].Width = s[i].V
		}
	case "border-style":
		var ss []BorderStyle
		for _, tk := range v {
			s, ok := borderStyleWord(tk)
			if !ok {
				return true
			}
			ss = append(ss, s)
		}
		if len(ss) == 0 || len(ss) > 4 {
			return true
		}
		var vals []Value
		for _, s := range ss {
			vals = append(vals, Num(float64(s)))
		}
		s := sides(vals)
		for i := range st.Border {
			st.Border[i].Style = BorderStyle(s[i].V)
			if st.Border[i].Width == 0 && st.Border[i].Style != BorderNone {
				st.Border[i].Width = medium
			}
		}
	case "border-color":
		var cs []Color
		for _, tk := range v {
			col, ok := parseColor([]Token{tk}, st.Color)
			if !ok {
				return true
			}
			cs = append(cs, col)
		}
		if len(cs) == 0 || len(cs) > 4 {
			return true
		}
		idx := sides([]Value{Num(0), Num(1), Num(2), Num(3)}[:len(cs)])
		for i := range st.Border {
			st.Border[i].Color = cs[int(idx[i].V)]
		}
	case "border-top-width", "border-right-width", "border-bottom-width", "border-left-width":
		if w, ok := c.borderWidth(t); ok {
			st.Border[sideIndex(strings.TrimSuffix(name[7:], "-width"))].Width = w
		}
	case "border-top-style", "border-right-style", "border-bottom-style", "border-left-style":
		if s, ok := borderStyleWord(t); ok {
			b := &st.Border[sideIndex(strings.TrimSuffix(name[7:], "-style"))]
			b.Style = s
			if b.Width == 0 && s != BorderNone {
				b.Width = medium
			}
		}
	case "border-top-color", "border-right-color", "border-bottom-color", "border-left-color":
		if col, ok := parseColor(v, st.Color); ok {
			st.Border[sideIndex(strings.TrimSuffix(name[7:], "-color"))].Color = col
		}
	case "border-radius":
		var vals []Value
		for _, tk := range v {
			if tk.Type == TokSlash {
				break
			}
			val, ok := c.length(tk, true)
			if !ok {
				return true
			}
			vals = append(vals, val)
		}
		if len(vals) == 0 || len(vals) > 4 {
			return true
		}
		s := sides(vals)
		for i := range st.Radius {
			st.Radius[i] = s[i].Resolve(0, 0)
		}
	case "border-top-left-radius", "border-top-right-radius", "border-bottom-right-radius", "border-bottom-left-radius":
		if val, ok := c.length(t, true); ok {
			for i, cn := range cornerNames {
				if name == "border-"+cn+"-radius" {
					st.Radius[i] = val.Resolve(0, 0)
				}
			}
		}
	case "column-rule", "-moz-column-rule", "-webkit-column-rule":
		tmp := &Style{Color: st.Color}
		c.borderShorthand(tmp, v, []int{Left})
		st.ColumnRule = tmp.Border[Left]
	case "column-rule-width", "-moz-column-rule-width", "-webkit-column-rule-width":
		if w, ok := c.borderWidth(t); ok {
			st.ColumnRule.Width = w
		}
	case "column-rule-style", "-moz-column-rule-style", "-webkit-column-rule-style":
		if s, ok := borderStyleWord(t); ok {
			st.ColumnRule.Style = s
		}
	case "column-rule-color", "-moz-column-rule-color", "-webkit-column-rule-color":
		if col, ok := parseColor(v, st.Color); ok {
			st.ColumnRule.Color = col
		}
	default:
		return false
	}
	return true
}

// applyBackground sets the properties of backgrounds and image resolution; it reports whether
// name is one of them. t is the first token and word its lower-case text
// when it is an identifier.
func (c *ctx) applyBackground(st *Style, name string, v []Token, _ Token, word string) bool {
	switch name {
	case "background", "background-color":
		if name == "background" {
			// A shorthand made only of things this engine does not draw
			// (vendor gradients) is left alone, as browsers ignore an
			// invalid declaration and keep the earlier one.
			known := false
			for _, tk := range v {
				switch tk.Type {
				case TokURL, TokIdent, TokHash, TokNumber, TokDimension, TokPercentage:
					known = true
				case TokFunction:
					if _, ok := parseColor([]Token{tk}, st.Color); ok || isGradient(tk) {
						known = true
					}
				}
			}
			if !known {
				return true
			}
			st.BackgroundImage, st.BackgroundGradient, st.BackgroundRepeat, st.BackgroundSizeKW = "", nil, 0, ""
			st.BackgroundSize = [2]Value{{K: Auto}, {K: Auto}}
			st.BackgroundPosition = [2]Value{Pct(0), Pct(0)}
			st.Background = Transparent
			var pos, size []Token
			afterSlash := false
			for _, tk := range v {
				low := strings.ToLower(tk.Text)
				switch {
				case tk.Type == TokURL:
					st.BackgroundImage = tk.Text
				case isGradient(tk):
					st.BackgroundGradient = c.parseGradient(tk, st.Color)
				case tk.Type == TokSlash:
					afterSlash = true
				case tk.Type == TokIdent && (low == "repeat" || low == "no-repeat" || low == "repeat-x" || low == "repeat-y"):
					st.BackgroundRepeat = parseRepeat(low)
				case tk.Type == TokIdent && (low == "cover" || low == "contain"):
					st.BackgroundSizeKW = low
				case tk.Type == TokIdent && (low == "left" || low == "center" || low == "right" || low == "top" || low == "bottom"):
					pos = append(pos, tk)
				case tk.Type == TokNumber || tk.Type == TokDimension || tk.Type == TokPercentage:
					if afterSlash {
						size = append(size, tk)
					} else {
						pos = append(pos, tk)
					}
				}
			}
			if len(pos) > 0 {
				st.BackgroundPosition = parseBgPosition(pos, c)
			}
			if len(size) > 0 {
				st.BackgroundSize = parseBgSize(size, c)
			}
		}
		if word == "none" || word == "transparent" {
			st.Background = Transparent
			return true
		}
		for i := range v {
			if col, ok := parseColor(v[i:], st.Color); ok {
				st.Background = col
				return true
			}
		}
	case "background-image":
		st.BackgroundImage, st.BackgroundGradient = "", nil
		for _, tk := range v {
			if tk.Type == TokURL {
				st.BackgroundImage = tk.Text
				break
			}
			if isGradient(tk) {
				st.BackgroundGradient = c.parseGradient(tk, st.Color)
				break
			}
		}
	case "background-repeat":
		st.BackgroundRepeat = parseRepeat(word)
	case "background-size":
		st.BackgroundSizeKW = ""
		if word == "cover" || word == "contain" {
			st.BackgroundSizeKW = word
		} else {
			st.BackgroundSize = parseBgSize(v, c)
		}
	case "background-position":
		st.BackgroundPosition = parseBgPosition(v, c)
	case "background-image-resolution":
		st.BackgroundImageResolution = 0
		for _, tk := range v {
			if tk.Type == TokDimension && strings.EqualFold(tk.Unit, "dpi") && tk.Num > 0 {
				st.BackgroundImageResolution = tk.Num
			}
		}
	case "image-resolution":
		st.ImageResolution = 0
		for _, tk := range v {
			if tk.Type == TokDimension && strings.EqualFold(tk.Unit, "dpi") && tk.Num > 0 {
				st.ImageResolution = tk.Num
			} else if tk.Type == TokDimension && strings.EqualFold(tk.Unit, "dppx") && tk.Num > 0 {
				st.ImageResolution = tk.Num * 96
			}
		}
	default:
		return false
	}
	return true
}

// applyFont sets the properties of colour, fonts, hyphenation and line height; it reports whether
// name is one of them. t is the first token and word its lower-case text
// when it is an identifier.
func (c *ctx) applyFont(st *Style, name string, v []Token, t Token, word string) bool {
	switch name {
	case "color":
		if col, ok := parseColor(v, c.parentColor()); ok {
			st.Color = col
		}
	case "font-family":
		st.FontFamily = parseFamilies(v)
	case "font-size":
		if fs, ok := c.fontSizeValue(v); ok && !c.sizeFixed {
			st.FontSize = fs
			c.fontSize = fs
		}
	case "font-weight":
		switch {
		case t.Type == TokNumber:
			st.FontWeight = clampWeight(int(t.Num))
		case word == "normal":
			st.FontWeight = 400
		case word == "bold":
			st.FontWeight = 700
		case word == "bolder":
			st.FontWeight = bolder(c.parentWeight())
		case word == "lighter":
			st.FontWeight = lighter(c.parentWeight())
		}
	case "font-style":
		switch word {
		case "italic":
			st.FontStyle = FontItalic
		case "oblique":
			st.FontStyle = FontOblique
		case "normal":
			st.FontStyle = FontNormal
		}
	case "font":
		c.fontShorthand(st, v)
	case "text-replace":
		st.TextReplace = nil
		if word == "none" {
			break
		}
		var strs []string
		for _, tk := range v {
			if tk.Type == TokString {
				strs = append(strs, tk.Text)
			}
		}
		if len(strs)%2 == 0 {
			st.TextReplace = strs
		}
	case "hyphens", "-webkit-hyphens":
		switch word {
		case "none":
			st.Hyphens = HyphensNone
		case "auto":
			st.Hyphens = HyphensAuto
		case "manual":
			st.Hyphens = HyphensManual
		}
	case "font-variant", "font-variant-caps":
		st.FontVariantCaps = word == "small-caps" || word == "all-small-caps"
		if name == "font-variant" {
			// The shorthand also carries numeric and ligature keywords.
			for _, tk := range v {
				if tk.Type == TokIdent {
					applyVariantKeyword(st, strings.ToLower(tk.Text))
				}
			}
		}
	case "font-variant-numeric":
		clearFeatures(st, "lnum", "onum", "pnum", "tnum", "frac", "afrc", "ordn", "zero")
		for _, tk := range v {
			if tk.Type == TokIdent {
				applyVariantKeyword(st, strings.ToLower(tk.Text))
			}
		}
	case "font-variant-ligatures":
		clearFeatures(st, "liga", "clig", "dlig", "hlig", "calt")
		if word == "none" {
			for _, tag := range []string{"liga", "clig", "dlig", "hlig", "calt"} {
				setFeature(st, tag, 0)
			}
		}
		for _, tk := range v {
			if tk.Type == TokIdent {
				applyVariantKeyword(st, strings.ToLower(tk.Text))
			}
		}
	case "font-kerning":
		clearFeatures(st, "kern")
		if word == "none" {
			setFeature(st, "kern", 0)
		}
	case "font-feature-settings":
		st.FontFeatures = nil
		if word == "normal" {
			return true
		}
		for _, grp := range splitArgs(v) {
			if len(grp) == 0 || grp[0].Type != TokString || len(grp[0].Text) != 4 {
				continue
			}
			value := uint32(1)
			if len(grp) > 1 {
				switch {
				case grp[1].Type == TokNumber:
					value = uint32(grp[1].Num)
				case grp[1].Is("off"):
					value = 0
				}
			}
			setFeature(st, grp[0].Text, value)
		}
	case "line-height":
		st.LineHeightNone = word == "none"
		switch {
		case word == "normal", word == "none":
			st.LineHeight = Value{K: Auto}
		case t.Type == TokNumber:
			st.LineHeight = Num(t.Num)
		case t.Type == TokPercentage:
			st.LineHeight = Pt(t.Num / 100 * c.fontSize)
		default:
			if val, ok := c.length(t, true); ok {
				if val.IsPercent() {
					val = Pt(val.Resolve(c.fontSize, 0))
				}
				st.LineHeight = val
			}
		}
	default:
		return false
	}
	return true
}

// applyText sets the properties of text alignment, decoration and spacing; it reports whether
// name is one of them. t is the first token and word its lower-case text
// when it is an identifier.
func (c *ctx) applyText(st *Style, name string, v []Token, t Token, word string) bool {
	switch name {
	case "text-align":
		switch word {
		case "left":
			st.TextAlign = AlignLeft
		case "right":
			st.TextAlign = AlignRight
		case "center":
			st.TextAlign = AlignCenter
		case "justify":
			st.TextAlign = AlignJustify
		case "start":
			st.TextAlign = AlignStart
		case "end":
			st.TextAlign = AlignEnd
		case "inside":
			st.TextAlign = AlignInside
		case "outside":
			st.TextAlign = AlignOutside
		}
	case "text-transform":
		switch word {
		case "none":
			st.TextTransform = TransformNone
		case "uppercase":
			st.TextTransform = TransformUppercase
		case "lowercase":
			st.TextTransform = TransformLowercase
		case "capitalize":
			st.TextTransform = TransformCapitalize
		}
	case "text-decoration", "text-decoration-line":
		var d TextDecoration
		for _, tk := range v {
			switch StripVendor(strings.ToLower(tk.Text)) {
			case "underline":
				d |= DecorationUnderline
			case "line-through":
				d |= DecorationLineThrough
			case "overline":
				d |= DecorationOverline
			}
		}
		st.TextDecoration = d
	case "text-indent":
		if val, ok := c.length(t, true); ok {
			st.TextIndent = val
		}
	case "letter-spacing":
		if word == "normal" {
			st.LetterSpacing = 0
		} else if val, ok := c.length(t, false); ok {
			st.LetterSpacing = val.V
		}
	case "word-spacing":
		if word == "normal" {
			st.WordSpacing = 0
		} else if val, ok := c.length(t, false); ok {
			st.WordSpacing = val.V
		}
	case "vertical-align":
		switch word {
		case "baseline":
			st.VerticalAlign = VAlignBaseline
		case "top":
			st.VerticalAlign = VAlignTop
		case "middle":
			st.VerticalAlign = VAlignMiddle
		case "bottom":
			st.VerticalAlign = VAlignBottom
		case "text-top":
			st.VerticalAlign = VAlignTextTop
		case "text-bottom":
			st.VerticalAlign = VAlignTextBottom
		case "sub":
			st.VerticalAlign = VAlignSub
		case "super":
			st.VerticalAlign = VAlignSuper
		default:
			if val, ok := c.length(t, true); ok {
				st.VerticalAlign = VAlignLength
				st.VerticalAlignLength = val
			}
		}
	default:
		return false
	}
	return true
}

// applyWrap sets the properties of white space, wrapping and writing direction; it reports whether
// name is one of them. t is the first token and word its lower-case text
// when it is an identifier.
func (c *ctx) applyWrap(st *Style, name string, _ []Token, _ Token, word string) bool {
	switch name {
	case "white-space":
		switch word {
		case "normal":
			st.WhiteSpace = WhiteSpaceNormal
		case "nowrap":
			st.WhiteSpace = WhiteSpaceNowrap
		case "pre":
			st.WhiteSpace = WhiteSpacePre
		case "pre-wrap":
			st.WhiteSpace = WhiteSpacePreWrap
		case "pre-line":
			st.WhiteSpace = WhiteSpacePreLine
		case "break-spaces":
			st.WhiteSpace = WhiteSpaceBreakSpaces
		}
	case "word-break":
		switch word {
		case "normal":
			st.WordBreak = WordBreakNormal
		case "break-all":
			st.WordBreak = WordBreakBreakAll
		case "keep-all":
			st.WordBreak = WordBreakKeepAll
		case "break-word":
			st.WordBreak = WordBreakBreakWord
		}
	case "overflow-wrap", "word-wrap":
		switch word {
		case "normal":
			st.OverflowWrap = OverflowWrapNormal
		case "break-word":
			st.OverflowWrap = OverflowWrapBreakWord
		case "anywhere":
			st.OverflowWrap = OverflowWrapAnywhere
		}
	case "text-overflow":
		if word == "ellipsis" {
			st.TextOverflow = TextOverflowEllipsis
		} else {
			st.TextOverflow = TextOverflowClip
		}
	case "text-wrap", "text-wrap-mode", "text-wrap-style":
		switch word {
		case "nowrap":
			st.TextWrap = TextWrapNoWrap
		case "balance":
			st.TextWrap = TextWrapBalance
		case "pretty":
			st.TextWrap = TextWrapPretty
		default:
			st.TextWrap = TextWrapAuto
		}
	case "writing-mode":
		if wm, ok := writingModeWord(word); ok {
			st.WritingMode = wm
			st.Sideways = strings.HasPrefix(strings.ToLower(word), "sideways")
		}
	case "text-orientation":
		switch word {
		case "mixed":
			st.TextOrientation = OrientMixed
		case "upright":
			st.TextOrientation = OrientUpright
		case "sideways", "sideways-right":
			st.TextOrientation = OrientSideways
		}
	case "direction":
		if word == "rtl" {
			st.Direction = RTL
		} else {
			st.Direction = LTR
		}
	case "unicode-bidi":
		switch word {
		case "normal":
			st.UnicodeBidi = BidiNormal
		case "embed":
			st.UnicodeBidi = BidiEmbed
		case "isolate":
			st.UnicodeBidi = BidiIsolate
		case "bidi-override":
			st.UnicodeBidi = BidiOverride
		case "isolate-override":
			st.UnicodeBidi = BidiIsolateOverride
		case "plaintext":
			st.UnicodeBidi = BidiPlaintext
		}
	default:
		return false
	}
	return true
}

// applyFlex sets the properties of flex containers and the alignment of items; it reports whether
// name is one of them. t is the first token and word its lower-case text
// when it is an identifier.
func (c *ctx) applyFlex(st *Style, name string, v []Token, t Token, word string) bool {
	switch name {
	case "flex-direction":
		if d, ok := flexDirectionWord(word); ok {
			st.FlexDirection = d
		}
	case "flex-wrap":
		if w, ok := flexWrapWord(word); ok {
			st.FlexWrap = w
		}
	case "flex-flow":
		for _, tk := range v {
			w := strings.ToLower(tk.Text)
			if d, ok := flexDirectionWord(w); ok {
				st.FlexDirection = d
			} else if fw, ok := flexWrapWord(w); ok {
				st.FlexWrap = fw
			}
		}
	case "flex":
		c.flexShorthand(st, v)
	case "flex-grow":
		if t.Type == TokNumber {
			st.FlexGrow = t.Num
		}
	case "flex-shrink":
		if t.Type == TokNumber {
			st.FlexShrink = t.Num
		}
	case "flex-basis":
		if word == "content" {
			st.FlexBasis = Value{K: MaxContent}
		} else if val, ok := c.length(t, true, "auto"); ok {
			st.FlexBasis = val
		}
	case "justify-content":
		switch word {
		case "normal", "stretch":
			st.JustifyContent = JustifyNormal
		case "flex-start", "start", "left":
			st.JustifyContent = JustifyFlexStart
		case "flex-end", "end", "right":
			st.JustifyContent = JustifyFlexEnd
		case "center":
			st.JustifyContent = JustifyCenter
		case "space-between":
			st.JustifyContent = JustifySpaceBetween
		case "space-around":
			st.JustifyContent = JustifySpaceAround
		case "space-evenly":
			st.JustifyContent = JustifySpaceEvenly
		}
	case "align-items", "align-self", "align-content":
		a, ok := alignWord(word)
		if !ok {
			return true
		}
		switch name {
		case "align-items":
			if a == AlignAuto {
				a = AlignStretch
			}
			st.AlignItems = a
		case "align-self":
			st.AlignSelf = a
		default:
			st.AlignContent = a
		}
	case "order":
		if t.Type == TokNumber {
			st.Order = int(t.Num)
		}
	case "justify-items", "justify-self":
		if a, ok := alignWord(word); ok {
			if name == "justify-items" {
				st.JustifyItems = a
			} else {
				st.JustifySelf = a
			}
		}
	default:
		return false
	}
	return true
}

// applyGrid sets the properties of grid containers and their items; it reports whether
// name is one of them. t is the first token and word its lower-case text
// when it is an identifier.
func (c *ctx) applyGrid(st *Style, name string, v []Token, t Token, word string) bool {
	switch name {
	case "grid-template-columns", "grid-template-rows", "grid-auto-columns", "grid-auto-rows":
		tracks := c.parseTracks(v)
		switch name {
		case "grid-template-columns":
			st.GridTemplateColumns = tracks
		case "grid-template-rows":
			st.GridTemplateRows = tracks
		case "grid-auto-columns":
			st.GridAutoColumns = tracks
		default:
			st.GridAutoRows = tracks
		}
	case "grid-template":
		// rows / columns (the areas form is not parsed).
		if i := indexSlash(v); i >= 0 {
			st.GridTemplateRows = c.parseTracks(v[:i])
			st.GridTemplateColumns = c.parseTracks(v[i+1:])
		} else if word == "none" {
			st.GridTemplateRows, st.GridTemplateColumns = nil, nil
		}
	case "grid-template-areas":
		st.GridTemplateAreas = nil
		for _, tk := range v {
			if tk.Type == TokString {
				st.GridTemplateAreas = append(st.GridTemplateAreas, strings.Fields(tk.Text))
			}
		}
	case "grid-auto-flow":
		st.GridAutoFlowColumn, st.GridAutoFlowDense = false, false
		for _, tk := range v {
			switch StripVendor(strings.ToLower(tk.Text)) {
			case "column":
				st.GridAutoFlowColumn = true
			case "dense":
				st.GridAutoFlowDense = true
			}
		}
	case "grid-column", "grid-row":
		start, end := AutoLine, AutoLine
		if i := indexSlash(v); i >= 0 {
			start, end = parseGridLine(v[:i]), parseGridLine(v[i+1:])
		} else {
			start = parseGridLine(v)
			// A single span or name applies to both ends; a number sets
			// the start only.
			if start.Span || start.Name != "" {
				end = start
			}
		}
		if name == "grid-column" {
			st.GridColumnStart, st.GridColumnEnd = start, end
		} else {
			st.GridRowStart, st.GridRowEnd = start, end
		}
	case "grid-column-start":
		st.GridColumnStart = parseGridLine(v)
	case "grid-column-end":
		st.GridColumnEnd = parseGridLine(v)
	case "grid-row-start":
		st.GridRowStart = parseGridLine(v)
	case "grid-row-end":
		st.GridRowEnd = parseGridLine(v)
	case "grid-area":
		var parts [][]Token
		cur := []Token{}
		for _, tk := range v {
			if tk.Type == TokSlash {
				parts = append(parts, cur)
				cur = []Token{}
				continue
			}
			cur = append(cur, tk)
		}
		parts = append(parts, cur)
		lines := make([]GridLine, 4)
		for i := range lines {
			if i < len(parts) {
				lines[i] = parseGridLine(parts[i])
			} else if parts[0] != nil && lines[0].Name != "" {
				lines[i] = lines[0]
			} else {
				lines[i] = AutoLine
			}
		}
		st.GridRowStart, st.GridColumnStart, st.GridRowEnd, st.GridColumnEnd = lines[0], lines[1], lines[2], lines[3]
	case "gap", "grid-gap":
		var vals []Value
		for _, tk := range v {
			val, ok := c.length(tk, true, "normal")
			if !ok {
				return true
			}
			vals = append(vals, val)
		}
		if len(vals) == 1 {
			st.RowGap, st.ColumnGap = vals[0], vals[0]
		} else if len(vals) == 2 {
			st.RowGap, st.ColumnGap = vals[0], vals[1]
		}
	case "row-gap":
		if val, ok := c.length(t, true, "normal"); ok {
			st.RowGap = val
		}
	default:
		return false
	}
	return true
}

// applyColumns sets the properties of multi-column, table and list layout; it reports whether
// name is one of them. t is the first token and word its lower-case text
// when it is an identifier.
func (c *ctx) applyColumns(st *Style, name string, v []Token, t Token, word string) bool {
	switch name {
	case "columns":
		st.ColumnCount, st.ColumnWidth = 0, Value{K: Auto}
		for _, tk := range v {
			switch {
			case tk.Type == TokNumber && tk.Num >= 1:
				st.ColumnCount = int(min(tk.Num, MaxColumns))
			case tk.Type == TokIdent:
			default:
				if val, ok := c.length(tk, false); ok && val.K == Length && val.V > 0 {
					st.ColumnWidth = val
				}
			}
		}
	case "column-count":
		st.ColumnCount = 0
		if t.Type == TokNumber && t.Num >= 1 {
			st.ColumnCount = int(min(t.Num, MaxColumns))
		}
	case "column-width":
		st.ColumnWidth = Value{K: Auto}
		if val, ok := c.length(t, false); ok && val.K == Length && val.V > 0 {
			st.ColumnWidth = val
		}
	case "column-span":
		st.ColumnSpan = word == "all"
	case "column-fill":
		st.ColumnFill = word
	case "column-gap":
		if val, ok := c.length(t, true, "normal"); ok {
			st.ColumnGap = val
		}
	case "column-height":
		st.ColumnHeight = Value{K: Auto}
		if val, ok := c.length(t, false); ok && val.K == Length && val.V > 0 {
			st.ColumnHeight = val
		}
	case "box-decoration-break", "-webkit-box-decoration-break":
		st.DecorationClone = word == "clone"
	case "column-wrap":
		switch word {
		case "wrap", "nowrap":
			st.ColumnWrap = word
		default:
			st.ColumnWrap = ""
		}
	case "border-collapse":
		st.BorderCollapse = word == "collapse"
	case "border-spacing":
		var vals []float64
		for _, tk := range v {
			val, ok := c.length(tk, false)
			if !ok {
				return true
			}
			vals = append(vals, val.V)
		}
		if len(vals) == 1 {
			st.BorderSpacing = [2]float64{vals[0], vals[0]}
		} else if len(vals) == 2 {
			st.BorderSpacing = [2]float64{vals[0], vals[1]}
		}
	case "table-layout":
		st.TableLayout = word
	case "caption-side":
		st.CaptionSide = word
	case "list-style-position":
		if word == "inside" || word == "outside" {
			st.ListStyleInside = word == "inside"
		}
	case "list-style", "list-style-type":
		for _, tk := range v {
			switch {
			case tk.Type == TokString:
				st.ListStyleType = tk.Text
			case tk.Type != TokIdent:
			case strings.EqualFold(tk.Text, "inside") || strings.EqualFold(tk.Text, "outside"):
				if name == "list-style" {
					st.ListStyleInside = strings.EqualFold(tk.Text, "inside")
				}
			default:
				st.ListStyleType = strings.ToLower(tk.Text)
			}
		}
	default:
		return false
	}
	return true
}

// applyPage sets the properties of paged media, fragmentation and generated content; it reports whether
// name is one of them. t is the first token and word its lower-case text
// when it is an identifier.
func (c *ctx) applyPage(st *Style, name string, v []Token, t Token, word string) bool {
	switch name {
	case "flow":
		// flow: static(name [, policy]) takes the element out of the flow
		// and lets margin boxes place it with content: flow(name), as a
		// running element.
		if t.Type == TokFunction && strings.EqualFold(t.Text, "static") && len(t.Args) > 0 {
			st.Position = PositionRunning
			st.Running = t.Args[0].Text
		} else if word == "normal" && st.Position == PositionRunning {
			st.Position = PositionStatic
		}
	case "break-inside", "page-break-inside":
		switch word {
		case "avoid", "avoid-page", "avoid-column":
			st.BreakInside = BreakAvoid
		default:
			st.BreakInside = BreakAuto
		}
	case "break-before", "page-break-before", "break-after", "page-break-after":
		b := BreakAuto
		switch word {
		case "avoid", "avoid-page", "avoid-column":
			b = BreakAvoid
		case "page", "always":
			b = BreakPage
		case "column":
			b = BreakColumn
		case "left", "verso":
			b = BreakLeft
		case "right", "recto":
			b = BreakRight
		}
		if strings.HasSuffix(name, "before") {
			st.BreakBefore = b
		} else {
			st.BreakAfter = b
		}
	case "string-set":
		st.StringSet = nil
		if word == "none" {
			break
		}
		var group []Token
		flush := func() {
			if len(group) > 1 && group[0].Type == TokIdent {
				if items, ok := parseContent(group[1:]); ok {
					st.StringSet = append(st.StringSet, StringSet{Name: group[0].Text, Content: items})
				}
			}
			group = nil
		}
		for _, tk := range v {
			if tk.Type == TokComma {
				flush()
				continue
			}
			group = append(group, tk)
		}
		flush()
	case "page":
		if word == "auto" {
			st.PageName = ""
		} else if t.Type == TokIdent {
			st.PageName = t.Text
		}
	case "page-group":
		st.PageGroupStart = word == "start"
	case "pdf-form":
		st.PDFForm = word == "enable"
	case "bookmark-level":
		st.BookmarkLevel = 0
		if t.Type == TokNumber && t.Num >= 1 {
			st.BookmarkLevel = int(t.Num)
		}
	case "bookmark-label":
		// A string is the label; content() or none means the text.
		st.BookmarkLabel = ""
		if t.Type == TokString {
			st.BookmarkLabel = t.Text
		}
	case "bookmark-state":
		// Entries are written open; the state is accepted and ignored.
	case "orphans":
		if t.Type == TokNumber {
			st.Orphans = int(t.Num)
		}
	case "widows":
		if t.Type == TokNumber {
			st.Widows = int(t.Num)
		}
	case "content":
		st.Content, st.ContentSet = parseContent(v)
	case "counter-increment", "counter-reset", "counter-set":
		ops := parseCounterOps(v, name == "counter-increment")
		if name == "counter-increment" {
			st.CounterIncrement = ops
		} else {
			st.CounterReset = ops
		}
	case "quotes":
		var qs []string
		for _, tk := range v {
			if tk.Type == TokString {
				qs = append(qs, tk.Text)
			}
		}
		switch {
		case word == "none":
			st.Quotes = []string{}
		case word == "auto":
			st.Quotes = nil
		case len(qs) >= 2:
			st.Quotes = qs[:len(qs)/2*2]
		}
	default:
		return false
	}
	return true
}

func (c *ctx) parentColor() Color {
	if c.parent != nil {
		return c.parent.Color
	}
	return Black
}

func (c *ctx) parentWeight() int {
	if c.parent != nil {
		return c.parent.FontWeight
	}
	return 400
}

func (c *ctx) borderShorthand(st *Style, v []Token, which []int) {
	width, style, color := medium, BorderNone, st.Color
	hasStyle := false
	for _, tk := range v {
		if s, ok := borderStyleWord(tk); ok {
			style = s
			hasStyle = true
			continue
		}
		if w, ok := c.borderWidth(tk); ok {
			width = w
			continue
		}
		if col, ok := parseColor([]Token{tk}, st.Color); ok {
			color = col
			continue
		}
	}
	if !hasStyle {
		width = 0
	}
	for _, i := range which {
		st.Border[i] = Border{Width: width, Style: style, Color: color}
	}
}

func (c *ctx) fontSizeValue(v []Token) (float64, bool) {
	t := v[0]
	if t.Type == TokIdent {
		px := map[string]float64{"xx-small": 9, "x-small": 10, "small": 13, "medium": 16, "large": 18, "x-large": 24, "xx-large": 32, "xxx-large": 48}
		w := strings.ToLower(t.Text)
		if p, ok := px[w]; ok {
			return p * 0.75, true
		}
		switch w {
		case "smaller":
			return c.parentFont / 1.2, true
		case "larger":
			return c.parentFont * 1.2, true
		}
		return 0, false
	}
	if t.Type == TokPercentage {
		return c.parentFont * t.Num / 100, true
	}
	if t.Type == TokDimension && t.Unit == "em" {
		return c.parentFont * t.Num, true
	}
	// em and % in a calc() are the parent's font size: the element's own
	// is still the inherited one while font-size is computed.
	val, ok := c.length(t, true)
	if !ok || (val.K != Length && !val.IsPercent()) {
		return 0, false
	}
	return val.Resolve(c.parentFont, 0), true
}

func (c *ctx) fontShorthand(st *Style, v []Token) {
	// [style || variant || weight] size [/ line-height] family. The
	// shorthand resets every font longhand it does not mention.
	st.FontStyle, st.FontWeight, st.FontVariantCaps = FontNormal, 400, false
	st.LineHeight, st.LineHeightNone = Value{K: Auto}, false
	i := 0
	for ; i < len(v); i++ {
		tk := v[i]
		w := strings.ToLower(tk.Text)
		switch {
		case tk.Is("italic") || tk.Is("oblique"):
			st.FontStyle = FontItalic
		case tk.Is("bold"):
			st.FontWeight = 700
		case tk.Type == TokNumber && tk.Num >= 100 && tk.Num <= 900:
			st.FontWeight = int(tk.Num)
		case w == "small-caps":
			st.FontVariantCaps = true
		case w == "normal":
		default:
			goto size
		}
	}
size:
	if i >= len(v) {
		return
	}
	if fs, ok := c.fontSizeValue(v[i:]); ok && !c.sizeFixed {
		st.FontSize = fs
		c.fontSize = fs
	}
	i++
	if i < len(v) && v[i].Type == TokSlash {
		i++
		if i < len(v) {
			c.apply(st, "line-height", v[i:i+1])
			i++
		}
	}
	if i < len(v) {
		st.FontFamily = parseFamilies(v[i:])
	}
}

func (c *ctx) flexShorthand(st *Style, v []Token) {
	if len(v) == 1 && v[0].Type == TokIdent {
		switch strings.ToLower(v[0].Text) {
		case "none":
			st.FlexGrow, st.FlexShrink, st.FlexBasis = 0, 0, Value{K: Auto}
			return
		case "auto":
			st.FlexGrow, st.FlexShrink, st.FlexBasis = 1, 1, Value{K: Auto}
			return
		case "initial":
			st.FlexGrow, st.FlexShrink, st.FlexBasis = 0, 1, Value{K: Auto}
			return
		}
	}
	grow, shrink := 1.0, 1.0
	basis := Pt(0)
	nums := 0
	basisSet := false
	for _, tk := range v {
		if tk.Type == TokNumber && !basisSet && (nums < 2) && !(tk.Num == 0 && nums == 2) {
			if nums == 0 {
				grow = tk.Num
			} else {
				shrink = tk.Num
			}
			nums++
			continue
		}
		if val, ok := c.length(tk, true, "auto", "content"); ok {
			basis = val
			basisSet = true
		}
	}
	st.FlexGrow, st.FlexShrink, st.FlexBasis = grow, shrink, basis
}

func flexDirectionWord(w string) (FlexDirection, bool) {
	switch w {
	case "row":
		return FlexRow, true
	case "row-reverse":
		return FlexRowReverse, true
	case "column":
		return FlexColumn, true
	case "column-reverse":
		return FlexColumnReverse, true
	}
	return 0, false
}

func flexWrapWord(w string) (FlexWrap, bool) {
	switch w {
	case "nowrap":
		return NoWrap, true
	case "wrap":
		return Wrap, true
	case "wrap-reverse":
		return WrapReverse, true
	}
	return 0, false
}

func alignWord(w string) (Align, bool) {
	switch w {
	case "auto":
		return AlignAuto, true
	case "stretch", "normal":
		return AlignStretch, true
	case "flex-start", "start", "self-start":
		return AlignFlexStart, true
	case "flex-end", "end", "self-end":
		return AlignFlexEnd, true
	case "center":
		return AlignCenterItems, true
	case "baseline", "first baseline":
		return AlignBaseline, true
	}
	return 0, false
}

func parseDisplay(v []Token) Display {
	words := make([]string, 0, 2)
	for _, tk := range v {
		if tk.Type == TokIdent {
			words = append(words, strings.ToLower(tk.Text))
		}
	}
	joined := strings.Join(words, " ")
	switch joined {
	case "inline":
		return DisplayInline
	case "block", "block flow", "flow-root", "block flow-root":
		return DisplayBlock
	case "grid", "block grid":
		return DisplayGrid
	case "inline-grid", "inline grid":
		return DisplayInlineGrid
	case "contents":
		return DisplayContents
	case "inline-block", "inline flow-root":
		return DisplayInlineBlock
	case "flex", "block flex":
		return DisplayFlex
	case "inline-flex", "inline flex":
		return DisplayInlineFlex
	case "table", "block table":
		return DisplayTable
	case "inline-table", "inline table":
		return DisplayInlineTable
	case "table-row":
		return DisplayTableRow
	case "table-cell":
		return DisplayTableCell
	case "table-row-group":
		return DisplayTableRowGroup
	case "table-header-group":
		return DisplayTableHeaderGroup
	case "table-footer-group":
		return DisplayTableFooterGroup
	case "table-column":
		return DisplayTableColumn
	case "table-column-group":
		return DisplayTableColumnGroup
	case "table-caption":
		return DisplayTableCaption
	case "list-item", "block list-item", "block flow list-item":
		return DisplayListItem
	case "none":
		return DisplayNone
	}
	return DisplayInline
}

func parseFamilies(v []Token) []string {
	var fams []string
	cur := ""
	flush := func() {
		if s := strings.TrimSpace(cur); s != "" {
			fams = append(fams, s)
		}
		cur = ""
	}
	for _, tk := range v {
		switch tk.Type {
		case TokComma:
			flush()
		case TokString:
			cur += tk.Text
		case TokIdent:
			if cur != "" {
				cur += " "
			}
			cur += tk.Text
		}
	}
	flush()
	return fams
}

func parseContent(v []Token) ([]ContentItem, bool) {
	if len(v) == 1 && v[0].Type == TokIdent {
		switch strings.ToLower(v[0].Text) {
		case "none":
			return nil, true
		case "normal":
			return nil, false
		}
	}
	var items []ContentItem
	for _, tk := range v {
		switch tk.Type {
		case TokString:
			items = append(items, ContentItem{Kind: ContentString, Text: tk.Text})
		case TokURL:
			items = append(items, ContentItem{Kind: ContentURL, Text: tk.Text})
		case TokIdent:
			switch StripVendor(strings.ToLower(tk.Text)) {
			case "open-quote":
				items = append(items, ContentItem{Kind: ContentOpenQuote})
			case "close-quote":
				items = append(items, ContentItem{Kind: ContentCloseQuote})
			case "no-open-quote":
				items = append(items, ContentItem{Kind: ContentNoOpenQuote})
			case "no-close-quote":
				items = append(items, ContentItem{Kind: ContentNoCloseQuote})
			}
		case TokFunction:
			args := withoutCommas(tk.Args)
			switch StripVendor(strings.ToLower(tk.Text)) {
			case "counter":
				if len(args) > 0 {
					it := ContentItem{Kind: ContentCounter, Text: args[0].Text, Style: "decimal"}
					if len(args) > 1 {
						it.Style = strings.ToLower(args[1].Text)
					}
					items = append(items, it)
				}
			case "counters":
				if len(args) > 1 {
					it := ContentItem{Kind: ContentCounters, Text: args[0].Text, Sep: args[1].Text, Style: "decimal"}
					if len(args) > 2 {
						it.Style = strings.ToLower(args[2].Text)
					}
					items = append(items, it)
				}
			case "attr":
				if len(args) > 0 {
					items = append(items, ContentItem{Kind: ContentAttr, Text: args[0].Text})
				}
			case "element", "flow":
				// flow(name) places a static named flow the way element()
				// places a running element.
				if len(args) > 0 {
					it := ContentItem{Kind: ContentElement, Text: args[0].Text}
					if len(args) > 1 {
						it.Policy = strings.ToLower(args[1].Text)
					}
					items = append(items, it)
				}
			case "string":
				if len(args) > 0 {
					it := ContentItem{Kind: ContentStringRef, Text: args[0].Text, Policy: "first"}
					if len(args) > 1 {
						it.Policy = strings.ToLower(args[1].Text)
					}
					items = append(items, it)
				}
			case "content":
				it := ContentItem{Kind: ContentText}
				if len(args) > 0 {
					it.Text = strings.ToLower(args[0].Text)
				}
				items = append(items, it)
			case "target-counter":
				if len(args) >= 2 {
					it := ContentItem{Kind: ContentTargetCounter, Sep: args[1].Text, Style: "decimal"}
					if a := args[0]; a.Type == TokFunction && strings.EqualFold(a.Text, "attr") && len(a.Args) > 0 {
						it.Text = "attr:" + a.Args[0].Text
					} else {
						it.Text = a.Text
					}
					if len(args) > 2 {
						it.Style = strings.ToLower(args[2].Text)
					}
					items = append(items, it)
				}
			case "leader":
				// leader('.') or leader(dotted | solid | space) fills the
				// space left on the line with the pattern.
				pat := "."
				if len(args) > 0 {
					switch strings.ToLower(args[0].Text) {
					case "dotted":
						pat = "."
					case "solid":
						pat = "_"
					case "space":
						pat = " "
					default:
						if args[0].Type == TokString && args[0].Text != "" {
							pat = args[0].Text
						}
					}
				}
				items = append(items, ContentItem{Kind: ContentLeader, Text: pat})
			}
		}
	}
	return items, true
}

func parseRepeat(word string) uint8 {
	switch word {
	case "no-repeat":
		return 1
	case "repeat-x":
		return 2
	case "repeat-y":
		return 3
	}
	return 0
}

// parseBgSize reads one or two lengths/percentages (auto keeps the ratio).
func parseBgSize(v []Token, c *ctx) [2]Value {
	out := [2]Value{{K: Auto}, {K: Auto}}
	i := 0
	for _, tk := range v {
		if i >= 2 {
			break
		}
		if tk.Type == TokIdent && strings.EqualFold(tk.Text, "auto") {
			i++
			continue
		}
		if val, ok := c.length(tk, true); ok {
			out[i] = val
			i++
		}
	}
	return out
}

// parseBgPosition reads a background-position: keywords map to
// percentages, lengths stay offsets from the top left.
func parseBgPosition(v []Token, c *ctx) [2]Value {
	out := [2]Value{Pct(0), Pct(0)}
	var xs, ys []Value
	var free []Value
	for _, tk := range v {
		if tk.Type == TokIdent {
			switch StripVendor(strings.ToLower(tk.Text)) {
			case "left":
				xs = append(xs, Pct(0))
			case "right":
				xs = append(xs, Pct(100))
			case "top":
				ys = append(ys, Pct(0))
			case "bottom":
				ys = append(ys, Pct(100))
			case "center":
				free = append(free, Pct(50))
			}
			continue
		}
		if val, ok := c.length(tk, true); ok {
			free = append(free, val)
		}
	}
	for _, f := range free {
		if len(xs) == 0 {
			xs = append(xs, f)
		} else {
			ys = append(ys, f)
		}
	}
	if len(xs) > 0 {
		out[0] = xs[0]
	}
	if len(ys) > 0 {
		out[1] = ys[0]
	} else if len(xs) > 0 && len(free) == 1 && len(xs) == 1 && xs[0].K == Percent && xs[0].V == 50 {
		out[1] = Pct(50)
	}
	return out
}

func withoutCommas(v []Token) []Token {
	out := v[:0:0]
	for _, t := range v {
		if t.Type != TokComma {
			out = append(out, t)
		}
	}
	return out
}

func parseCounterOps(v []Token, increment bool) []CounterOp {
	if len(v) == 1 && v[0].Is("none") {
		return nil
	}
	var ops []CounterOp
	for i := 0; i < len(v); i++ {
		if v[i].Type != TokIdent {
			continue
		}
		op := CounterOp{Name: v[i].Text, Value: 0}
		if increment {
			op.Value = 1
		}
		if i+1 < len(v) && v[i+1].Type == TokNumber {
			op.Value = int(v[i+1].Num)
			i++
		}
		ops = append(ops, op)
	}
	return ops
}

func (c *ctx) parseTransform(v []Token) []Transform {
	if len(v) == 1 && v[0].Is("none") {
		return nil
	}
	var out []Transform
	for _, tk := range v {
		if tk.Type != TokFunction {
			continue
		}
		args := withoutCommas(tk.Args)
		name := strings.ToLower(tk.Text)
		switch name {
		case "translate", "translatex", "translatey":
			tr := Transform{Kind: "translate", Args: []Value{Pt(0), Pt(0)}}
			vals := make([]Value, 0, 2)
			for _, a := range args {
				if val, ok := c.length(a, true); ok {
					vals = append(vals, val)
				}
			}
			switch name {
			case "translate":
				if len(vals) > 0 {
					tr.Args[0] = vals[0]
				}
				if len(vals) > 1 {
					tr.Args[1] = vals[1]
				}
			case "translatex":
				if len(vals) > 0 {
					tr.Args[0] = vals[0]
				}
			case "translatey":
				if len(vals) > 0 {
					tr.Args[1] = vals[0]
				}
			}
			out = append(out, tr)
		case "rotate":
			if len(args) > 0 {
				deg := args[0].Num
				switch args[0].Unit {
				case "rad":
					deg = deg * 180 / 3.141592653589793
				case "turn":
					deg *= 360
				case "grad":
					deg *= 0.9
				}
				out = append(out, Transform{Kind: "rotate", Deg: deg})
			}
		case "scale", "scalex", "scaley":
			sx, sy := 1.0, 1.0
			if len(args) > 0 {
				sx = args[0].Num
				sy = sx
			}
			if len(args) > 1 {
				sy = args[1].Num
			}
			if name == "scalex" {
				sy = 1
			}
			if name == "scaley" {
				sy, sx = sx, 1
			}
			out = append(out, Transform{Kind: "scale", Args: []Value{Num(sx), Num(sy)}})
		case "matrix":
			if len(args) == 6 {
				var m [6]float64
				for i := range m {
					m[i] = args[i].Num
				}
				out = append(out, Transform{Kind: "matrix", M: m})
			}
		}
	}
	return out
}

func clampWeight(w int) int {
	if w < 1 {
		return 1
	}
	if w > 1000 {
		return 1000
	}
	return w
}

func bolder(w int) int {
	switch {
	case w < 350:
		return 400
	case w < 550:
		return 700
	case w < 900:
		return 900
	}
	return w
}

func lighter(w int) int {
	switch {
	case w < 100:
		return w
	case w < 550:
		return 100
	case w < 750:
		return 400
	}
	return 700
}

// isInherited lists inherited properties for unset.
func isInherited(name string) bool {
	switch name {
	case "font-variant", "font-variant-caps", "font-variant-numeric", "font-variant-ligatures",
		"font-feature-settings", "font-kerning":
		return true
	case "color", "font-family", "font-size", "font-weight", "font-style", "font", "line-height",
		"text-align", "text-transform", "white-space", "word-break", "overflow-wrap", "word-wrap",
		"text-wrap", "text-indent", "letter-spacing", "word-spacing", "direction", "writing-mode", "text-orientation", "visibility",
		"border-collapse", "border-spacing", "caption-side", "list-style", "list-style-type", "list-style-position",
		"orphans", "widows", "quotes":
		return true
	}
	return false
}

// copyProp copies one property from src to dst (for inherit/initial).
func copyProp(dst, src *Style, name string) {
	if src == nil {
		src = initial()
	}
	switch name {
	case "z-index":
		dst.ZIndex, dst.ZIndexSet = src.ZIndex, src.ZIndexSet
	case "opacity":
		dst.Opacity = src.Opacity
	case "bookmark-level":
		dst.BookmarkLevel = src.BookmarkLevel
	case "bookmark-label":
		dst.BookmarkLabel = src.BookmarkLabel
	case "pdf-form":
		dst.PDFForm = src.PDFForm
	case "font-variant", "font-variant-caps":
		dst.FontVariantCaps, dst.FontFeatures = src.FontVariantCaps, src.FontFeatures
	case "font-variant-numeric", "font-variant-ligatures", "font-feature-settings", "font-kerning":
		dst.FontFeatures = src.FontFeatures
	case "display":
		dst.Display = src.Display
	case "color":
		dst.Color = src.Color
	case "background", "background-color":
		dst.Background = src.Background
		dst.BackgroundImage, dst.BackgroundGradient, dst.BackgroundRepeat = src.BackgroundImage, src.BackgroundGradient, src.BackgroundRepeat
		dst.BackgroundSize, dst.BackgroundSizeKW, dst.BackgroundPosition = src.BackgroundSize, src.BackgroundSizeKW, src.BackgroundPosition
	case "box-shadow":
		dst.BoxShadow = src.BoxShadow
	case "font-family":
		dst.FontFamily = src.FontFamily
	case "font-size":
		dst.FontSize = src.FontSize
	case "font-weight":
		dst.FontWeight = src.FontWeight
	case "font-style":
		dst.FontStyle = src.FontStyle
	case "line-height":
		dst.LineHeight, dst.LineHeightNone = src.LineHeight, src.LineHeightNone
	case "text-align":
		dst.TextAlign = src.TextAlign
	case "text-transform":
		dst.TextTransform = src.TextTransform
	case "text-decoration":
		dst.TextDecoration = src.TextDecoration
	case "white-space":
		dst.WhiteSpace = src.WhiteSpace
	case "direction":
		dst.Direction = src.Direction
	case "writing-mode":
		dst.WritingMode, dst.Sideways = src.WritingMode, src.Sideways
	case "text-orientation":
		dst.TextOrientation = src.TextOrientation
	case "width":
		dst.Width = src.Width
	case "height":
		dst.Height = src.Height
	case "margin":
		dst.Margin = src.Margin
	case "padding":
		dst.Padding = src.Padding
	case "border":
		dst.Border = src.Border
	case "border-radius":
		dst.Radius = src.Radius
	case "vertical-align":
		dst.VerticalAlign, dst.VerticalAlignLength = src.VerticalAlign, src.VerticalAlignLength
	case "text-overflow":
		dst.TextOverflow = src.TextOverflow
	case "overflow", "overflow-x", "overflow-y":
		dst.Overflow, dst.OverflowX, dst.OverflowY = src.Overflow, src.OverflowX, src.OverflowY
	case "contain":
		dst.Contain = src.Contain
	case "float":
		dst.Float = src.Float
	case "position":
		dst.Position, dst.Running = src.Position, src.Running
	case "border-collapse":
		dst.BorderCollapse = src.BorderCollapse
	case "border-spacing":
		dst.BorderSpacing = src.BorderSpacing
	case "list-style-type", "list-style":
		dst.ListStyleType = src.ListStyleType
		if name == "list-style" {
			dst.ListStyleInside = src.ListStyleInside
		}
	case "list-style-position":
		dst.ListStyleInside = src.ListStyleInside
	case "content":
		dst.Content, dst.ContentSet = src.Content, src.ContentSet
	}
}

// indexSlash finds the `/` separating two parts of a grid value.
func indexSlash(v []Token) int {
	for i, tk := range v {
		if tk.Type == TokSlash {
			return i
		}
	}
	return -1
}

// parseGridLine reads a grid line: auto, an integer, `span N`, `span
// name` or a name.
func parseGridLine(v []Token) GridLine {
	gl := GridLine{}
	seen := false
	for _, tk := range v {
		switch {
		case tk.Type == TokIdent && strings.EqualFold(tk.Text, "auto"):
			return AutoLine
		case tk.Type == TokIdent && strings.EqualFold(tk.Text, "span"):
			gl.Span = true
			seen = true
		case tk.Type == TokNumber:
			gl.N = int(tk.Num)
			seen = true
		case tk.Type == TokIdent:
			gl.Name = tk.Text
			seen = true
		}
	}
	if !seen {
		return AutoLine
	}
	if gl.Span && gl.N == 0 && gl.Name == "" {
		gl.N = 1
	}
	return gl
}

// parseTracks reads a track list: sizes, minmax(), repeat() and
// bracketed line names (skipped).
func (c *ctx) parseTracks(v []Token) []GridTrack {
	var out []GridTrack
	for i := 0; i < len(v); i++ {
		tk := v[i]
		switch {
		case tk.Type == TokFunction && strings.EqualFold(tk.Text, "repeat"):
			args := splitArgs(tk.Args)
			if len(args) < 2 {
				continue
			}
			r := GridTrack{Tracks: c.parseTracks(args[1])}
			if len(args[0]) > 0 && args[0][0].Type == TokNumber {
				r.Count = int(args[0][0].Num)
			} else if len(args[0]) > 0 {
				w := strings.ToLower(args[0][0].Text)
				if w == "auto-fill" || w == "auto-fit" {
					r.AutoFill = true
				}
			}
			if len(r.Tracks) > 0 && (r.Count > 0 || r.AutoFill) {
				out = append(out, r)
			}
		case tk.Type == TokFunction && strings.EqualFold(tk.Text, "minmax"):
			args := splitArgs(tk.Args)
			if len(args) == 2 && len(args[0]) > 0 && len(args[1]) > 0 {
				mn, ok1 := c.trackSize(args[0][0])
				mx, ok2 := c.trackSize(args[1][0])
				if ok1 && ok2 {
					out = append(out, GridTrack{Min: mn, Max: mx})
				}
			}
		case tk.Type == TokFunction && strings.EqualFold(tk.Text, "fit-content"):
			if len(tk.Args) > 0 {
				if mx, ok := c.trackSize(tk.Args[0]); ok {
					out = append(out, GridTrack{Min: TrackSize{Kind: TrackAuto}, Max: mx})
				}
			}
		case tk.Type == TokIdent && strings.EqualFold(tk.Text, "none"):
			return nil
		default:
			if ts, ok := c.trackSize(tk); ok {
				out = append(out, GridTrack{Min: ts, Max: ts})
			}
		}
	}
	return out
}

// trackSize reads one track size token.
func (c *ctx) trackSize(tk Token) (TrackSize, bool) {
	switch {
	case tk.Type == TokIdent:
		switch strings.ToLower(tk.Text) {
		case "auto":
			return TrackSize{Kind: TrackAuto}, true
		case "min-content":
			return TrackSize{Kind: TrackMinContent}, true
		case "max-content":
			return TrackSize{Kind: TrackMaxContent}, true
		}
	case tk.Type == TokDimension && strings.EqualFold(tk.Unit, "fr"):
		return TrackSize{Kind: TrackFr, V: tk.Num}, true
	case tk.Type == TokPercentage:
		return TrackSize{Kind: TrackPercent, V: tk.Num}, true
	default:
		if val, ok := c.length(tk, false); ok && val.K == Length {
			return TrackSize{Kind: TrackLength, V: val.V}, true
		}
	}
	return TrackSize{}, false
}

// splitArgs splits a function's arguments at commas.
func splitArgs(args []Token) [][]Token {
	var out [][]Token
	cur := []Token{}
	for _, a := range args {
		if a.Type == TokComma {
			out = append(out, cur)
			cur = []Token{}
			continue
		}
		cur = append(cur, a)
	}
	return append(out, cur)
}

// variantFeatures maps font-variant keywords to the feature they turn on
// (value 1) or off (0).
var variantFeatures = map[string]struct {
	tags  []string
	value uint32
}{
	"lining-nums": {[]string{"lnum"}, 1}, "oldstyle-nums": {[]string{"onum"}, 1},
	"proportional-nums": {[]string{"pnum"}, 1}, "tabular-nums": {[]string{"tnum"}, 1},
	"diagonal-fractions": {[]string{"frac"}, 1}, "stacked-fractions": {[]string{"afrc"}, 1},
	"ordinal": {[]string{"ordn"}, 1}, "slashed-zero": {[]string{"zero"}, 1},
	"common-ligatures": {[]string{"liga", "clig"}, 1}, "no-common-ligatures": {[]string{"liga", "clig"}, 0},
	"discretionary-ligatures": {[]string{"dlig"}, 1}, "no-discretionary-ligatures": {[]string{"dlig"}, 0},
	"historical-ligatures": {[]string{"hlig"}, 1}, "no-historical-ligatures": {[]string{"hlig"}, 0},
	"contextual": {[]string{"calt"}, 1}, "no-contextual": {[]string{"calt"}, 0},
}

func applyVariantKeyword(st *Style, word string) {
	if vf, ok := variantFeatures[word]; ok {
		for _, tag := range vf.tags {
			setFeature(st, tag, vf.value)
		}
	}
}

// setFeature records a feature setting, replacing an earlier one for
// the tag. The slice is copied first: it is shared with the parent.
func setFeature(st *Style, tag string, value uint32) {
	out := make([]FontFeature, 0, len(st.FontFeatures)+1)
	for _, f := range st.FontFeatures {
		if f.Tag != tag {
			out = append(out, f)
		}
	}
	st.FontFeatures = append(out, FontFeature{Tag: tag, Value: value})
}

// clearFeatures drops the settings for the given tags.
func clearFeatures(st *Style, tags ...string) {
	var out []FontFeature
	for _, f := range st.FontFeatures {
		keep := true
		for _, t := range tags {
			if f.Tag == t {
				keep = false
				break
			}
		}
		if keep {
			out = append(out, f)
		}
	}
	st.FontFeatures = out
}

func overflowWord(w string) (Overflow, bool) {
	switch w {
	case "hidden":
		return OverflowHidden, true
	case "clip":
		return OverflowClip, true
	case "scroll":
		return OverflowScroll, true
	case "auto", "overlay":
		return OverflowAuto, true
	case "visible":
		return OverflowVisible, true
	}
	return 0, false
}

// combineOverflow is the overflow of a box from its two axes: where one
// axis scrolls or hides, the box is a scroll container (CSS Overflow 3
// §3: the other axis's visible then acts as auto, its clip as hidden);
// else it clips if either axis does.
func combineOverflow(x, y Overflow) Overflow {
	for _, o := range []Overflow{x, y} {
		if o == OverflowHidden || o == OverflowScroll || o == OverflowAuto {
			return o
		}
	}
	if x == OverflowClip || y == OverflowClip {
		return OverflowClip
	}
	return OverflowVisible
}
