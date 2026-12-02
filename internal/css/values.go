// Package css parses stylesheets and computes the style of every element
// of a document: the subset of CSS 2.1, Flexbox, Paged Media and the
// vendor-prefixed paged-media extensions that gobl.html's templates use.
package css

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Kind tells what a Value holds.
type Kind uint8

// Kinds of a length value.
const (
	Auto       Kind = iota // auto / normal / none, depending on property
	Length                 // absolute length in points
	Percent                // percentage, V in 0..100
	Number                 // unitless number
	MaxContent             // intrinsic keywords (rare)
	MinContent
	FitContent
	Calc // a calc() mixing percentages and lengths, in X
)

// Value is a computed length-like value. Lengths are already in points;
// em and rem were resolved against the element's font size when computing.
// A Calc keeps the expression in X until the layout can resolve it.
type Value struct {
	K Kind
	V float64
	X *Expr
}

// Pt builds a length value.
func Pt(v float64) Value { return Value{K: Length, V: v} }

// Pct builds a percentage value.
func Pct(v float64) Value { return Value{K: Percent, V: v} }

// Num builds a unitless number.
func Num(v float64) Value { return Value{K: Number, V: v} }

// IsAuto reports the auto/normal/none state.
func (v Value) IsAuto() bool { return v.K == Auto }

// IsPercent reports a value that needs its reference length: a
// percentage, or a calc() mixing percentages and lengths.
func (v Value) IsPercent() bool { return v.K == Percent || v.K == Calc }

// Resolve turns the value into points against a reference length for
// percentages. Auto resolves to def.
func (v Value) Resolve(ref, def float64) float64 {
	switch v.K {
	case Length:
		return v.V
	case Percent:
		return ref * v.V / 100
	case Number:
		return v.V
	case Calc:
		return v.X.Eval(ref)
	}
	return def
}

// ResolveOr resolves a value whose percentage reference may be unknown
// (indefinite container size): percentages then become def.
func (v Value) ResolveOr(ref float64, refKnown bool, def float64) float64 {
	if v.IsPercent() && !refKnown {
		return def
	}
	return v.Resolve(ref, def)
}

func (v Value) String() string {
	switch v.K {
	case Length:
		return fmt.Sprintf("%.3gpt", v.V)
	case Percent:
		return fmt.Sprintf("%.3g%%", v.V)
	case Number:
		return fmt.Sprintf("%.3g", v.V)
	case Calc:
		return v.X.String()
	case MaxContent:
		return "max-content"
	case MinContent:
		return "min-content"
	case FitContent:
		return "fit-content"
	}
	return "auto"
}

// Color is an sRGB color with alpha in 0..1.
type Color struct {
	R, G, B, A float64
}

// Colours used by the default stylesheet.
var (
	Black       = Color{0, 0, 0, 1}
	White       = Color{1, 1, 1, 1}
	Transparent = Color{0, 0, 0, 0}
)

// Visible reports whether painting the color changes anything.
func (c Color) Visible() bool { return c.A > 0 }

func (c Color) String() string {
	if c.A == 1 {
		return fmt.Sprintf("#%02x%02x%02x", int(c.R*255+0.5), int(c.G*255+0.5), int(c.B*255+0.5))
	}
	return fmt.Sprintf("rgba(%d,%d,%d,%.2f)", int(c.R*255+0.5), int(c.G*255+0.5), int(c.B*255+0.5), c.A)
}

// Side indexes four-sided properties.
const (
	Top = iota
	Right
	Bottom
	Left
)

// Corner indexes border radii.
const (
	TopLeft = iota
	TopRight
	BottomRight
	BottomLeft
)

// Display values.
type Display uint8

// Display values.
const (
	DisplayInline Display = iota
	DisplayBlock
	DisplayInlineBlock
	DisplayFlex
	DisplayInlineFlex
	DisplayGrid
	DisplayInlineGrid
	DisplayContents
	DisplayTable
	DisplayInlineTable
	DisplayTableRow
	DisplayTableCell
	DisplayTableRowGroup
	DisplayTableHeaderGroup
	DisplayTableFooterGroup
	DisplayTableColumn
	DisplayTableColumnGroup
	DisplayTableCaption
	DisplayListItem
	DisplayNone
)

func (d Display) String() string {
	return [...]string{"inline", "block", "inline-block", "flex", "inline-flex", "table", "inline-table",
		"table-row", "table-cell", "table-row-group", "table-header-group", "table-footer-group",
		"table-column", "table-column-group", "table-caption", "list-item", "none"}[d]
}

// IsBlockLevel reports whether the box takes part in block layout as a
// block-level box (its outer display type is block).
func (d Display) IsBlockLevel() bool {
	switch d {
	case DisplayBlock, DisplayFlex, DisplayGrid, DisplayTable, DisplayListItem:
		return true
	}
	return false
}

// Position values.
type Position uint8

// Position values.
const (
	PositionStatic Position = iota
	PositionRelative
	PositionAbsolute
	PositionFixed
	PositionRunning // GCPM: position: running(name)
)

// Float values, including page floats (float: top | bottom).
type Float uint8

// Float values.
const (
	FloatNone Float = iota
	FloatLeft
	FloatRight
	FloatTop
	FloatBottom
	FloatFootnote // float: footnote: the box moves to the page's footnote area
	FloatOutside  // float: outside: to the outer page margin side
	FloatInside
)

// Clear values.
type Clear uint8

// Clear values.
const (
	ClearNone Clear = iota
	ClearLeft
	ClearRight
	ClearBoth
)

// BoxSizing values.
type BoxSizing uint8

// Box-sizing values.
const (
	ContentBox BoxSizing = iota
	BorderBox
)

// BorderStyle values.
type BorderStyle uint8

// Border styles.
const (
	BorderNone BorderStyle = iota
	BorderHidden
	BorderSolid
	BorderDashed
	BorderDotted
	BorderDouble
	// The 3D styles shade each side of the border colour: inset and
	// outset whole sides, groove and ridge each half of a side.
	BorderInset
	BorderOutset
	BorderGroove
	BorderRidge
)

// Border is one computed side.
type Border struct {
	Width float64 // points; zero when the style is none/hidden
	Style BorderStyle
	Color Color
}

// FontFeature is an OpenType feature setting: font-feature-settings,
// font-variant-numeric, font-variant-ligatures and font-kerning all
// come down to tags turned on (1), off (0) or set to an alternate.
type FontFeature struct {
	Tag   string // four ASCII characters
	Value uint32
}

// FontStyle values.
type FontStyle uint8

// Font styles.
const (
	FontNormal FontStyle = iota
	FontItalic
	FontOblique
)

// TextAlign values.
type TextAlign uint8

// Text-align values.
const (
	AlignStart TextAlign = iota
	AlignEnd
	AlignLeft
	AlignRight
	AlignCenter
	AlignJustify
	AlignInside  // towards the binding edge: left on right pages
	AlignOutside // towards the outer edge
)

// Hyphens is the `hyphens` property.
type Hyphens uint8

// Hyphens values.
const (
	HyphensManual Hyphens = iota // break at soft hyphens only
	HyphensNone
	HyphensAuto // and at the language's hyphenation points
)

// TextTransform values.
type TextTransform uint8

// Text-transform values.
const (
	TransformNone TextTransform = iota
	TransformUppercase
	TransformLowercase
	TransformCapitalize
)

// TextDecoration flags.
type TextDecoration uint8

// Text-decoration flags.
const (
	DecorationUnderline TextDecoration = 1 << iota
	DecorationLineThrough
	DecorationOverline
)

// WhiteSpace values.
type WhiteSpace uint8

// White-space values.
const (
	WhiteSpaceNormal WhiteSpace = iota
	WhiteSpaceNowrap
	WhiteSpacePre
	WhiteSpacePreWrap
	WhiteSpacePreLine
	WhiteSpaceBreakSpaces
)

// Collapses reports whether runs of white space collapse.
func (w WhiteSpace) Collapses() bool {
	return w == WhiteSpaceNormal || w == WhiteSpaceNowrap || w == WhiteSpacePreLine
}

// Wraps reports whether lines may break at soft opportunities.
func (w WhiteSpace) Wraps() bool {
	return w != WhiteSpaceNowrap && w != WhiteSpacePre
}

// PreservesNewlines reports whether segment breaks are kept.
func (w WhiteSpace) PreservesNewlines() bool {
	return w == WhiteSpacePre || w == WhiteSpacePreWrap || w == WhiteSpacePreLine || w == WhiteSpaceBreakSpaces
}

// WordBreak values.
type WordBreak uint8

// Word-break values.
const (
	WordBreakNormal WordBreak = iota
	WordBreakBreakAll
	WordBreakKeepAll
	WordBreakBreakWord
)

// OverflowWrap values.
type OverflowWrap uint8

// Overflow-wrap values.
const (
	OverflowWrapNormal OverflowWrap = iota
	OverflowWrapBreakWord
	OverflowWrapAnywhere
)

// TextOverflow values.
type TextOverflow uint8

// Text-overflow values.
const (
	TextOverflowClip TextOverflow = iota
	TextOverflowEllipsis
)

// VerticalAlign values; VerticalAlignLength carries a length/percentage.
type VerticalAlign uint8

// Vertical-align values.
const (
	VAlignBaseline VerticalAlign = iota
	VAlignTop
	VAlignMiddle
	VAlignBottom
	VAlignTextTop
	VAlignTextBottom
	VAlignSub
	VAlignSuper
	VAlignLength
)

// Direction values.
type Direction uint8

// Direction values.
const (
	LTR Direction = iota
	RTL
)

// WritingMode values: the direction lines stack in.
type WritingMode uint8

// WritingMode values.
const (
	WritingHorizontal WritingMode = iota // horizontal-tb
	WritingVerticalRL                    // vertical-rl: lines top to bottom, stacked right to left
	WritingVerticalLR                    // vertical-lr: stacked left to right
)

// TextOrientation values: how characters of vertical text are set.
type TextOrientation uint8

// TextOrientation values.
const (
	OrientMixed    TextOrientation = iota // CJK upright, the rest turned
	OrientUpright                         // every character upright
	OrientSideways                        // every character turned
)

// UnicodeBidi values.
type UnicodeBidi uint8

// Unicode-bidi values.
const (
	BidiNormal UnicodeBidi = iota
	BidiEmbed
	BidiIsolate
	BidiOverride
	BidiIsolateOverride
	BidiPlaintext
)

// FlexDirection values.
type FlexDirection uint8

// Flex-direction values.
const (
	FlexRow FlexDirection = iota
	FlexRowReverse
	FlexColumn
	FlexColumnReverse
)

// IsRow reports a horizontal main axis.
func (d FlexDirection) IsRow() bool { return d == FlexRow || d == FlexRowReverse }

// FlexWrap values.
type FlexWrap uint8

// Flex-wrap values.
const (
	NoWrap FlexWrap = iota
	Wrap
	WrapReverse
)

// Justify values (justify-content).
type Justify uint8

// Justify-content values.
const (
	JustifyFlexStart Justify = iota
	JustifyFlexEnd
	JustifyCenter
	JustifySpaceBetween
	JustifySpaceAround
	JustifySpaceEvenly
	JustifyNormal // the initial value: flex-start for flex, stretch for grid tracks
)

// Align values (align-items, align-self, align-content).
type Align uint8

// Align-items and align-self values.
const (
	AlignAuto Align = iota
	AlignStretch
	AlignFlexStart
	AlignFlexEnd
	AlignCenterItems
	AlignBaseline
)

// Break values for break-before/after/inside.
type Break uint8

// Break-before, break-after and break-inside values.
const (
	BreakAuto Break = iota
	BreakAvoid
	BreakAvoidPage
	BreakPage
	BreakLeft
	BreakRight
	BreakAlways
	BreakColumn // breaks only inside a multi-column box
)

// Contain is the set of containments a box applies (CSS Containment 2).
type Contain uint8

// Containment types.
const (
	ContainSize       Contain = 1 << iota // sized as if empty, monolithic
	ContainInlineSize                     // width sized as if empty
	ContainLayout                         // own formatting context and containing block
	ContainPaint                          // clipped to its padding box
)

// Overflow values.
type Overflow uint8

// Overflow values.
const (
	OverflowVisible Overflow = iota
	OverflowHidden
	OverflowScroll
	OverflowAuto
	OverflowClip
)

// ObjectFit values.
type ObjectFit uint8

// Object-fit values.
const (
	ObjectFill ObjectFit = iota
	ObjectContain
	ObjectCover
	ObjectNone
	ObjectScaleDown
)

// TextWrap values.
type TextWrap uint8

// Text-wrap values.
const (
	TextWrapAuto TextWrap = iota
	TextWrapNoWrap
	TextWrapBalance
	TextWrapPretty
)

// ContentKind distinguishes items of the content property.
type ContentKind uint8

// Kinds of item in a content property.
const (
	ContentString ContentKind = iota
	ContentCounter
	ContentCounters
	ContentLeader // leader(pattern): fills the rest of the line
	ContentAttr
	ContentElement // GCPM: element(name)
	ContentURL
	ContentOpenQuote
	ContentCloseQuote
	ContentText          // content(): the element's own text, in string-set
	ContentStringRef     // string(name, policy): a running string
	ContentTargetCounter // target-counter(url, counter, style): a cross-reference
	ContentNoOpenQuote   // no-open-quote: a level deeper, no mark
	ContentNoCloseQuote  // no-close-quote: a level out, no mark
)

// ContentItem is one piece of a content list.
type ContentItem struct {
	Kind   ContentKind
	Text   string // string value, counter/element/attr name, url
	Style  string // counter style, e.g. decimal, upper-roman
	Sep    string // counters() separator
	Policy string // element() policy: start, first, last, first-except
}

// StringSet is one assignment of the string-set property.
type StringSet struct {
	Name    string
	Content []ContentItem
}

// CounterOp is one entry of counter-increment / counter-reset.
type CounterOp struct {
	Name  string
	Value int
}

// Transform is one transform function.
type Transform struct {
	Kind string     // translate, rotate, scale, matrix
	Args []Value    // translate: x,y (length/percent); scale: sx,sy (numbers)
	Deg  float64    // rotate angle in degrees
	M    [6]float64 // matrix
}

// PageSize names.
var pageSizes = map[string][2]float64{
	"a3":     {841.89, 1190.55},
	"a4":     {595.276, 841.89},
	"a5":     {419.528, 595.276},
	"letter": {612, 792},
	"legal":  {612, 1008},
	"ledger": {792, 1224},
}

// Units in points.
func unitToPt(unit string) (float64, bool) {
	switch strings.ToLower(unit) {
	case "pt":
		return 1, true
	case "px":
		return 0.75, true
	case "mm":
		return 72 / 25.4, true
	case "cm":
		return 72 / 2.54, true
	case "q":
		return 72 / 25.4 / 4, true
	case "in":
		return 72, true
	case "pc":
		return 12, true
	}
	return 0, false
}

// parseNumber splits a CSS numeric token into value and unit.
func parseNumber(s string) (float64, string, bool) {
	i := 0
	for i < len(s) && (s[i] == '+' || s[i] == '-' || s[i] == '.' || s[i] == 'e' || s[i] == 'E' || (s[i] >= '0' && s[i] <= '9')) {
		// 'e' only counts when followed by digit/sign, as in 1e3.
		if (s[i] == 'e' || s[i] == 'E') && (i+1 >= len(s) || (s[i+1] != '-' && s[i+1] != '+' && (s[i+1] < '0' || s[i+1] > '9'))) {
			break
		}
		i++
	}
	if i == 0 {
		return 0, "", false
	}
	v, err := strconv.ParseFloat(s[:i], 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, "", false
	}
	return v, s[i:], true
}

// TrackKind is how one bound of a grid track size is given.
type TrackKind uint8

// Track size kinds.
const (
	TrackAuto    TrackKind = iota
	TrackLength            // V points
	TrackPercent           // V percent of the container
	TrackFr                // V flex factor
	TrackMinContent
	TrackMaxContent
)

// TrackSize is one bound of a grid track: minmax(Min, Max) in general, a
// single size setting both.
type TrackSize struct {
	Kind TrackKind
	V    float64
}

// GridTrack is one track of a track list, or a repeat() of tracks.
type GridTrack struct {
	Min, Max TrackSize
	// Repeat: Count copies of Tracks (Count 0 with AutoFill: as many as
	// fit the container).
	Count    int
	AutoFill bool
	Tracks   []GridTrack
}

// GridLine is a grid-row-start / grid-column-start / -end value.
type GridLine struct {
	Auto bool
	Span bool   // `span N` (N lines) or `span name`
	N    int    // line number, or span count; 0 when a name is used
	Name string // named area or line
}

// AutoLine is the initial grid line value.
var AutoLine = GridLine{Auto: true}
