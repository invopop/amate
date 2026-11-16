package css

// Style is the computed style of an element or pseudo-element. Lengths
// are in points. Fields that are not meaningful for a property's current
// keyword hold their zero value.
type Style struct {
	Display        Display
	Position       Position
	Running        string // running(name) for position: running
	Float          Float
	FloatDeferPage bool
	Clear          Clear
	BoxSizing      BoxSizing
	Visibility     bool // true = visible

	Width, Height       Value
	MinWidth, MinHeight Value
	MaxWidth, MaxHeight Value // Auto means none

	Margin  [4]Value
	Padding [4]Value
	Border  [4]Border
	Radius  [4]float64

	Background Color
	Color      Color

	FontFamily []string
	FontSize   float64
	FontWeight int
	FontStyle  FontStyle
	LineHeight Value // Auto = normal, Number = multiple, Length = points

	TextAlign           TextAlign
	TextTransform       TextTransform
	TextDecoration      TextDecoration
	WhiteSpace          WhiteSpace
	WordBreak           WordBreak
	OverflowWrap        OverflowWrap
	TextOverflow        TextOverflow
	TextWrap            TextWrap
	TextIndent          Value
	LetterSpacing       float64
	WordSpacing         float64
	VerticalAlign       VerticalAlign
	VerticalAlignLength Value
	Direction           Direction
	UnicodeBidi         UnicodeBidi

	FlexDirection  FlexDirection
	FlexWrap       FlexWrap
	JustifyContent Justify
	AlignItems     Align
	AlignSelf      Align
	AlignContent   Align
	FlexGrow       float64
	FlexShrink     float64
	FlexBasis      Value
	Order          int
	RowGap         Value
	ColumnGap      Value

	BorderCollapse bool
	BorderSpacing  [2]float64
	TableLayout    string
	CaptionSide    string

	ListStyleType string

	BreakInside Break
	BreakBefore Break
	BreakAfter  Break
	Orphans     int
	Widows      int

	Content          []ContentItem
	ContentSet       bool // content was specified (not normal)
	CounterIncrement []CounterOp
	CounterReset     []CounterOp
	Quotes           []string

	Overflow                 Overflow
	ObjectFit                ObjectFit
	Top, Left, Right, Bottom Value
	Transform                []Transform
	TransformOrigin          [2]Value
	Opacity                  float64
	ZIndex                   int

	Custom map[string]string
}

// initial returns the initial value of every property.
func initial() *Style {
	st := &Style{
		Display:         DisplayInline,
		Visibility:      true,
		Width:           Value{K: Auto},
		Height:          Value{K: Auto},
		MinWidth:        Value{K: Auto},
		MinHeight:       Value{K: Auto},
		MaxWidth:        Value{K: Auto},
		MaxHeight:       Value{K: Auto},
		Color:           Black,
		Background:      Transparent,
		FontFamily:      []string{"serif"},
		FontSize:        12,
		FontWeight:      400,
		LineHeight:      Value{K: Auto},
		FlexShrink:      1,
		FlexBasis:       Value{K: Auto},
		Opacity:         1,
		Orphans:         2,
		Widows:          2,
		BorderSpacing:   [2]float64{0, 0},
		TableLayout:     "auto",
		CaptionSide:     "top",
		ListStyleType:   "disc",
		TransformOrigin: [2]Value{Pct(50), Pct(50)},
		Top:             Value{K: Auto},
		Left:            Value{K: Auto},
		Right:           Value{K: Auto},
		Bottom:          Value{K: Auto},
		TextIndent:      Pt(0),
		Quotes:          []string{"“", "”", "‘", "’"},
	}
	for i := range st.Margin {
		st.Margin[i] = Pt(0)
		st.Padding[i] = Pt(0)
		st.Border[i] = Border{Width: 0, Style: BorderNone, Color: Black}
	}
	return st
}

// inheritFrom copies the inherited properties from the parent into a new
// style whose other properties are initial.
func inheritFrom(parent *Style) *Style {
	st := initial()
	if parent == nil {
		return st
	}
	st.Color = parent.Color
	st.FontFamily = parent.FontFamily
	st.FontSize = parent.FontSize
	st.FontWeight = parent.FontWeight
	st.FontStyle = parent.FontStyle
	st.LineHeight = parent.LineHeight
	st.TextAlign = parent.TextAlign
	st.TextTransform = parent.TextTransform
	st.TextDecoration = parent.TextDecoration // propagated to text, close enough
	st.WhiteSpace = parent.WhiteSpace
	st.WordBreak = parent.WordBreak
	st.OverflowWrap = parent.OverflowWrap
	st.TextWrap = parent.TextWrap
	st.TextIndent = parent.TextIndent
	st.LetterSpacing = parent.LetterSpacing
	st.WordSpacing = parent.WordSpacing
	st.Direction = parent.Direction
	st.Visibility = parent.Visibility
	st.BorderCollapse = parent.BorderCollapse
	st.BorderSpacing = parent.BorderSpacing
	st.CaptionSide = parent.CaptionSide
	st.ListStyleType = parent.ListStyleType
	st.Orphans = parent.Orphans
	st.Widows = parent.Widows
	st.Quotes = parent.Quotes
	if len(parent.Custom) > 0 {
		st.Custom = make(map[string]string, len(parent.Custom))
		for k, v := range parent.Custom {
			st.Custom[k] = v
		}
	}
	return st
}

// Clone returns a copy that can be modified independently.
func (s *Style) Clone() *Style {
	c := *s
	if s.Custom != nil {
		c.Custom = make(map[string]string, len(s.Custom))
		for k, v := range s.Custom {
			c.Custom[k] = v
		}
	}
	return &c
}

// IsInlineLevel reports whether the box participates in inline layout.
func (s *Style) IsInlineLevel() bool {
	switch s.Display {
	case DisplayInline, DisplayInlineBlock, DisplayInlineFlex, DisplayInlineTable:
		return true
	}
	return false
}

// BorderWidth is the computed width of a side (0 when none/hidden).
func (s *Style) BorderWidth(side int) float64 {
	b := s.Border[side]
	if b.Style == BorderNone || b.Style == BorderHidden {
		return 0
	}
	return b.Width
}

// LineHeightPt resolves line-height for this style's font: normal uses the
// font's own line gap through the given fallback (ascent+descent+gap).
func (s *Style) LineHeightPt(normal float64) float64 {
	switch s.LineHeight.K {
	case Number:
		return s.LineHeight.V * s.FontSize
	case Length:
		return s.LineHeight.V
	case Percent:
		return s.LineHeight.V / 100 * s.FontSize
	}
	return normal
}

// PageStyle is the computed @page context.
type PageStyle struct {
	Width, Height float64
	Margin        [4]float64
	Style         *Style                   // page context style (font, color…), inherits from root
	MarginBoxes   map[string]*Style        // name → style with Content
	Overlay       *Style                   // @prince-overlay content
	Decls         map[string][]Token       // raw page declarations, for size etc.
	Counters      []CounterOp              // counter-increment on the page
	Raw           map[string][]Declaration // raw margin box declarations by name
}
