package css

// MaxColumns bounds the column count of a multi-column container (from
// column-count, or from a column width far narrower than the box), as
// Firefox bounds it: each column is laid out, so a count in the billions
// would exhaust memory.
const MaxColumns = 1000

// Style is the computed style of an element or pseudo-element. Lengths
// are in points. Fields that are not meaningful for a property's current
// keyword hold their zero value.
type Style struct {
	Display  Display
	Position Position
	Running  string // running(name) for position: running
	// PageName is the named page (`page: body`), inherited; PageGroupStart
	// starts a page group whose first page matches :first.
	PageName       string
	PageGroupStart bool
	// BookmarkLevel puts the element in the PDF outline at that level
	// (0: none); BookmarkLabel is its title when set, else its text.
	BookmarkLevel int
	BookmarkLabel string
	// PDFForm (`pdf-form: enable`, not inherited) makes a form element a PDF form field.
	PDFForm bool
	Float   Float
	// Inline says the display was inline-level before blockification (a
	// floated or positioned span, inline-block or image): the reference
	// places such a float on the line it is met on when it fits there.
	Inline bool
	// MarginOutside and MarginInside (`margin-outside`, `margin-inside`)
	// replace the right or left margin depending on the page side the box
	// lands on; the Set flags say they were given.
	MarginOutside, MarginInside       Value
	MarginOutsideSet, MarginInsideSet bool
	// PageFloat marks `float: page top | bottom`, a page float even inside
	// columns.
	PageFloat bool
	// FootnoteInside is `footnote-style-position: inside`: the footnote
	// marker starts the first line instead of hanging left of it.
	FootnoteInside bool
	// ColumnRule is the rule drawn in the gaps of a multi-column container.
	ColumnRule Border
	// ColumnFloat marks `float: column top | bottom | footnote`.
	ColumnFloat bool
	// FloatDeferPage is the 0-based page a page float is deferred to
	// (`float-defer-page`), or -1.
	FloatDeferPage int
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
	// BoxShadow lists the box's shadows, the first on top.
	BoxShadow []Shadow

	Background Color
	// BackgroundImage is the url of the background image (empty for none);
	// BackgroundRepeat is 0 repeat, 1 no-repeat, 2 repeat-x, 3 repeat-y;
	// BackgroundSize is auto, lengths/percentages or the cover/contain
	// keyword; BackgroundPosition places the image (percentages position
	// both the image and the box).
	BackgroundImage    string
	BackgroundGradient *Gradient // a gradient in place of the image
	BackgroundRepeat   uint8
	BackgroundSize     [2]Value
	BackgroundSizeKW   string
	BackgroundPosition [2]Value
	Color              Color

	FontFamily []string
	FontSize   float64
	FontWeight int
	FontStyle  FontStyle
	LineHeight Value // Auto = normal, Number = multiple, Length = points
	// Hyphens says where words may break with a hyphen.
	Hyphens Hyphens
	// ImageResolution is the dots per inch images are sized at (0: the
	// image's own, 96 for raster data without one);
	// BackgroundImageResolution the same for background images.
	ImageResolution           float64
	BackgroundImageResolution float64
	// TextReplace lists from/to pairs applied to the element's text
	// (`text-replace`).
	TextReplace []string
	// FontVariantCaps is `font-variant: small-caps`, synthesised from
	// capitals at 80% of the size (measured against the reference).
	FontVariantCaps bool
	// FontFeatures are the OpenType features to apply when shaping,
	// inherited; the slice is shared with the parent until changed.
	FontFeatures []FontFeature
	// LineHeightNone is the reference's `line-height: none`: the inline box
	// contributes nothing to the height of its line (footnote calls).
	LineHeightNone bool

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
	WritingMode         WritingMode
	Sideways            bool // a sideways-* writing mode: every character turned
	TextOrientation     TextOrientation
	UnicodeBidi         UnicodeBidi

	FlexDirection  FlexDirection
	FlexWrap       FlexWrap
	JustifyContent Justify
	// Grid container and item properties.
	GridTemplateColumns, GridTemplateRows []GridTrack
	GridAutoColumns, GridAutoRows         []GridTrack
	GridTemplateAreas                     [][]string // rows of area names ("." for none)
	GridAutoFlowColumn, GridAutoFlowDense bool
	GridColumnStart, GridColumnEnd        GridLine
	GridRowStart, GridRowEnd              GridLine
	JustifyItems, JustifySelf             Align
	AlignItems                            Align
	AlignSelf                             Align
	AlignContent                          Align
	FlexGrow                              float64
	FlexShrink                            float64
	FlexBasis                             Value
	Order                                 int
	RowGap                                Value
	ColumnGap                             Value
	// Multi-column layout: ColumnCount 0 is auto, at most MaxColumns; ColumnWidth auto or a
	// length; ColumnSpan all; ColumnFill balance (default) or auto.
	// ColumnHeight (auto or a length) fixes the height of the columns;
	// ColumnWrap ("", nowrap or wrap) says whether columns past the
	// count start a new row below or overflow to the side, "" (auto)
	// wrapping when ColumnHeight is set.
	ColumnCount  int
	ColumnWidth  Value
	ColumnHeight Value
	ColumnWrap   string
	ColumnSpan   bool
	ColumnFill   string
	// DecorationClone (box-decoration-break: clone) draws a box's
	// borders, padding edge and radius on every piece a break makes.
	DecorationClone bool

	BorderCollapse bool
	BorderSpacing  [2]float64
	TableLayout    string
	CaptionSide    string

	ListStyleType string
	// ListStyleInside is `list-style-position: inside`: the marker is the
	// first inline content of the item instead of hanging left of it.
	ListStyleInside bool

	BreakInside Break
	BreakBefore Break
	BreakAfter  Break
	Orphans     int
	Widows      int

	Content          []ContentItem
	StringSet        []StringSet // string-set assignments
	ContentSet       bool        // content was specified (not normal)
	CounterIncrement []CounterOp
	CounterReset     []CounterOp
	Quotes           []string

	Overflow Overflow
	// OverflowX and OverflowY are overflow per axis, what the painter
	// clips; Overflow is the one that clips most, what layout reads.
	OverflowX, OverflowY     Overflow
	Contain                  Contain
	ObjectFit                ObjectFit
	Top, Left, Right, Bottom Value
	Transform                []Transform
	TransformOrigin          [2]Value
	Opacity                  float64
	ZIndex                   int
	ZIndexSet                bool // z-index is a number, not auto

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
		ColumnWidth:     Value{K: Auto},
		ColumnHeight:    Value{K: Auto},
		FloatDeferPage:  -1,
		MaxHeight:       Value{K: Auto},
		Color:           Black,
		Background:      Transparent,
		FontFamily:      []string{"serif"},
		FontSize:        12,
		FontWeight:      400,
		LineHeight:      Value{K: Auto},
		JustifyContent:  JustifyNormal,
		GridColumnStart: AutoLine, GridColumnEnd: AutoLine, GridRowStart: AutoLine, GridRowEnd: AutoLine,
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
	st.LineHeightNone = parent.LineHeightNone
	st.FontVariantCaps = parent.FontVariantCaps
	st.FontFeatures = parent.FontFeatures
	st.Hyphens = parent.Hyphens
	st.ImageResolution = parent.ImageResolution
	st.TextReplace = parent.TextReplace
	st.TextAlign = parent.TextAlign
	st.TextTransform = parent.TextTransform
	st.PageName = parent.PageName
	st.TextDecoration = parent.TextDecoration // propagated to text, close enough
	st.WhiteSpace = parent.WhiteSpace
	st.WordBreak = parent.WordBreak
	st.OverflowWrap = parent.OverflowWrap
	st.TextWrap = parent.TextWrap
	st.TextIndent = parent.TextIndent
	st.LetterSpacing = parent.LetterSpacing
	st.WordSpacing = parent.WordSpacing
	st.Direction = parent.Direction
	st.WritingMode, st.Sideways = parent.WritingMode, parent.Sideways
	st.TextOrientation = parent.TextOrientation
	st.Visibility = parent.Visibility
	st.BorderCollapse = parent.BorderCollapse
	st.BorderSpacing = parent.BorderSpacing
	st.CaptionSide = parent.CaptionSide
	st.ListStyleType = parent.ListStyleType
	st.ListStyleInside = parent.ListStyleInside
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

// Orientation is how the characters of vertical text are set: all turned
// in a sideways writing mode, whatever text-orientation says.
func (s *Style) Orientation() TextOrientation {
	if s.Sideways {
		return OrientSideways
	}
	return s.TextOrientation
}

// IsInlineLevel reports whether the box participates in inline layout.
func (s *Style) IsInlineLevel() bool {
	switch s.Display {
	case DisplayInline, DisplayInlineBlock, DisplayInlineFlex, DisplayInlineTable, DisplayInlineGrid:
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
	case Calc:
		return s.LineHeight.X.Eval(s.FontSize)
	}
	return normal
}

// PageStyle is the computed @page context.
type PageStyle struct {
	Width, Height float64
	Margin        [4]float64
	Style         *Style                   // page context style (font, color…), inherits from root
	MarginBoxes   map[string]*Style        // name → style with Content
	Overlay       *Style                   // @overlay content
	Decls         map[string][]Token       // raw page declarations, for size etc.
	Counters      []CounterOp              // counter-increment on the page
	Raw           map[string][]Declaration // raw margin box declarations by name
	// Marks: crop and cross marks outside the page box; Bleed is the
	// bleed area (negative: auto, 6pt when there are marks); MarkLength
	// and MarkOffset override the marks' geometry when positive.
	MarksCrop, MarksCross  bool
	Bleed                  float64
	MarkLength, MarkOffset float64
	// Padding and borders of the page box (CSS Paged Media §4): they
	// shrink the page area, which sits inside margin, border and
	// padding; the border is drawn around it (measured).
	Padding     [4]float64
	BorderWidth [4]float64
	BorderColor [4]Color
}

// Inset is the distance from the page edge to the page area on side i:
// margin, border and padding.
func (ps *PageStyle) Inset(i int) float64 { return ps.Margin[i] + ps.BorderWidth[i] + ps.Padding[i] }

// Insets returns the four insets.
func (ps *PageStyle) Insets() [4]float64 {
	return [4]float64{ps.Inset(0), ps.Inset(1), ps.Inset(2), ps.Inset(3)}
}

// AreaWidth is the page area's width.
func (ps *PageStyle) AreaWidth() float64 { return ps.Width - ps.Inset(Left) - ps.Inset(Right) }

// AreaHeight is the page area's height.
func (ps *PageStyle) AreaHeight() float64 { return ps.Height - ps.Inset(Top) - ps.Inset(Bottom) }

// PrintMarks reports whether the page box is surrounded by marks.
func (ps *PageStyle) PrintMarks() bool { return ps.MarksCrop || ps.MarksCross }

// BleedWidth is the bleed around the page box: the given one, or 6pt
// when there are marks (measured against the reference).
func (ps *PageStyle) BleedWidth() float64 {
	if ps.Bleed >= 0 {
		return ps.Bleed
	}
	if ps.PrintMarks() {
		return 6
	}
	return 0
}
