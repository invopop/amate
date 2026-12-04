# amate — design notes

A paged HTML+CSS renderer in Go that produces the PDFs pdf.go sends to
customers today. Scope is what gobl.html's templates use: flexbox,
tables, floats, inline text with a few fonts, SVG images, `@page` with a
running footer and page counters, PDF/A-3 with embedded files.

The templates write some paged-media properties, values, at-rules and
input types with the vendor prefix of the renderer they were written for.
`css.StripVendor` removes it once, so the names read unprefixed here and
in the code, and the unprefixed forms are accepted too. The two
scripting API names the multipage template calls live in
`internal/script/api.go`.

## Pipeline

```
HTML bytes
  → charset    decoded by its BOM or meta charset (valid UTF-8 as is, windows-1252 otherwise; single-byte encodings and UTF-16 only)
  → dom        golang.org/x/net/html tree
  → css        parse <style>, cascade, computed Style per element (+ ::before/::after, @page, @font-face)
  → text       fonts (woff2/ttf, variable instances, fallback), shaping, break opportunities
  → layout     box tree → fragments laid out on pages (block, inline, flex, table, floats, running elements)
  → paint      fragments → display list (rects, glyph runs, images, links, clips, transforms)
  → pdf        display list → PDF (synthesised TrueType subsets, images, links, bookmarks, XMP, PDF/A-3)
```

Units: everything after CSS parsing is in points (1/72 in), float64,
origin top-left. The pdf package flips to PDF space.

## Package contracts

- `css.Resolver`: `Style(node)`, `Pseudo(node, "before"|"after")`,
  `Page()`, `FontFaces()`. `css.Style` is the computed style: typed
  fields, lengths already in points, percentages kept as percentages.
  `calc()`, `min()`, `max()` and `clamp()` (sums, products and
  quotients by numbers, nested) are folded when computing the value
  when nothing in them, or everything, is a percentage; a mix of
  percentages and lengths (`calc(100% - 2rem)`, `min(100%, 25rem)`)
  needs a base only the layout has, so the value keeps the expression
  (`css.Expr`, kind `Calc`) and `Value.Resolve` evaluates it against
  the reference length; where layout asks whether a value depends on
  its container (`Value.IsPercent`) such an expression answers as a
  percentage does. As a table column's width it still counts as auto.
- `text.Fonts`: `Match(families, weight, style) *Face`, per-rune
  fallback, `Shape(run) []Glyph` (advances in points at the run's size,
  cluster → rune index), `Breaks(text) []Break` (UAX#14 opportunities).
- `layout.Document`: `Layout(ctx, dom, resolver, fonts, page) → []Page, error` (the context ends the layout early, checked per page and per table row); `Streaming` adds a sink that receives each page as it becomes final
  where a Page holds positioned fragments.
- `paint.List`: ordered drawing ops; one list per page.
- `pdf.Document`: `AddPage(w, h) *Page`, page ops in top-left points
  (`FillRect`, `Path`/`DrawPath`, `Glyphs`, `Image`, `Link`, clips and
  transforms), `Anchor`/`LinkTo`/`Bookmark` for named places, internal
  links and the outline (resolved by `Finish`, since a target may lie on
  a later page), `AddImage`, `StreamTo(io.Writer)` + `Finish()` (or
  `Write(io.Writer)` for both at once). Fonts are embedded as TrueType
  subsets synthesised from `text.Face` outlines at the variation
  instance; PDF/A-3 (B, U, or A with the structure tree described under
  "Tagging") adds the sRGB output intent, merged XMP (Factur-X extension
  schema kept) and associated files.
- `svg.Image`: parsed SVG painted as vector paths into a page, its
  `<text>` and `<tspan>` shaped with the document's fonts through
  `Image.Shaper` (x/y, dx/dy, text-anchor, font properties, fill);
  `Rasterize` is the fallback. An `<svg>` element inline in the
  document is serialised back to markup and drawn the same way
  (`layout.inlineSVG`), sized by its width, height and viewBox like an
  `<img>` of an SVG file (probe `inlinesvg.html` matches).

## Streaming

A long document need not keep its whole fragment tree until the end.
`layout.Streaming` lays the document out like `Layout` but hands each
page to a sink as soon as its body is final, and drops the fragments
that end on it; `Render` uses it whenever scripting is off, painting the
page body at once (`paint.Body`) and finishing every page with its
margin boxes, overlays and marks after layout (`paint.Extras`), when the
page count and the running strings are known.

While laying out, the containers being filled form a stack of frames
(block containers and tables; `stream.go`). At a safe point, after a
block child or a table row has been attached, everything laid out so far
hangs off those frames, so a page the flow has left behind by one page
(a block may still move to the next page) is final. The sink sees a view
of the open containers extended past the page, then the fragments ending
on the page are pruned; what later passes need from them is kept apart
(the lowest bottom for the page count, and the tops of boxes that set
strings or counters). A frame is busy, and nothing is flushed, while a
child without a frame of its own (flex, grid, a replaced box, a
multi-column container) is laid out, while a container has inline
content, and while a box with a top edge may still restart on the next
page.

`streamable` turns streaming off for the whole document when anything
could change a page the flow has left: top and bottom page floats,
footnotes, columns, cross-references to page numbers, absolutely,
fixed or relatively positioned boxes, and side floats outside table
cells, flex and grid items and inline blocks. Such documents lay out as before.

The PDF writer streams too (`pdf.Document.StreamTo`): every object is
written to the output the moment it is final. The painter ends each
page's body with `Page.EndBody`, which compresses the content so far and
writes it as the page's first content stream; the margin boxes painted
after layout go into a second stream (`/Contents [body extras]`, the
graphics state carrying over). Images go out when they are added. Glyph
codes are assigned in the order the content first draws each glyph and
the subset is built in that order, so nothing in a written stream needs
rewriting once the fonts are known; only fonts, page dictionaries,
metadata and the cross-reference table wait for `Finish`. The file
identifier is a digest of the bytes written.

Objects go out in the order they are set: a page body compressed on
another goroutine takes its turn in that order (`queued`, `flush`), so
compressions finishing early or late under load do not change the
file, and a document renders to the same bytes every time (dates
aside). A panic on one of those goroutines, or on the ones that
measure a long table's cells, is carried to the waiting goroutine
(`internal/guard`) and comes out of `Render` as an error with the
worker's stack: a bug fails the document, not the process.

## Tagging

A PDF/A-3a document carries a structure tree, which the painter builds
from the HTML elements behind the boxes as it draws (`paint/structure.go`,
`pdf/struct.go`): headings become `H1`–`H6`, `p` and `pre` `P`, lists `L`
with an `LI` per item holding the marker as `Lbl` and the rest as
`LBody` (`dt` is an `LI` whose content is its `Lbl`, `dd` one whose
content is its `LBody`), tables `Table`/`THead`/`TBody`/`TFoot`/`TR`/
`TD`/`TH` with `ColSpan`, `RowSpan` and the header's `Scope`, images
`Figure` with the `alt` text, links `Link` owning their annotation,
`section` `Sect`, `article` `Art`, the other sectioning elements `Div`,
`blockquote` `BlockQuote`, `code` `Code`, footnote bodies `Note`. Inline
styling elements are transparent. Text in a grouping element (the
document, a `div`, a list body, a cell with blocks) goes into a `P` of
its own, which mirrors the anonymous block that holds it; a `P` that
ends up with nothing drawn is dropped. Every text run, image and vector
drawing is a marked-content sequence of the element it belongs to;
backgrounds, borders, text decoration, page margin boxes, overlays and
printer's marks are artifacts. An element is written as soon as its box
has been painted to its bottom, so a streamed document keeps only the
open ones; a box that continues on later pages (a table body) collects
marked-content references to those pages.

Measured on a 30,000-row, six-column table (613 pages): peak memory
1.8 GB before sharing computed styles, 1.2 GB after, 1.0 GB with the
streaming layout and 650 MB with the streaming writer (peak live heap
385 MB to 286 MB). What remains is mostly the DOM and the box tree,
which are built whole before the layout starts, plus the garbage
collector's headroom.

Time on the same table went from 10 s to 6 s (a 10,000-row one from
3.5 s to 2.2 s) by shaping less and shaping on every core. Less: the
face a rune gets in a font set is remembered (`Fonts.runeFaces`), the
paragraph's break opportunities are handed to the shaper instead of
found again per item, glyph texts and PDF numbers are built without
`fmt`, and `Shape` memoises recent requests. On every core: each face
lends shaping slots (a go-text face of its own, since faces cache and
are not safe to share, plus a harfbuzz shaper), a table with 256 or
more plain-text cells measures their intrinsic widths in parallel
before the column algorithm reads them (`measureCells`), and while its
rows are laid out a prefetcher shapes the plain-text cells of the next
64 rows (`prefetchCells`; `flatten` takes the ready paragraph). Page
bodies are compressed on other goroutines and written when ready
(`Page.EndBody`, `Document.setAsync`), which Finish waits for. What is
left is sequential: building the box tree, building lines, painting.

## Paged-media extensions we reproduce

- `position: running(name)` + `@page { @bottom-center { content: element(name) } }`
- `@overlay { content: element(watermark) }`
- `counter(page)`, `counter(pages)` in `content`, resolved after pagination
- `float: top | bottom` page floats, `float-defer-page`
- Default `orphans`/`widows` of 2, table header repetition on page breaks

## Reference behaviours measured

Each of these was measured with a small HTML probe rendered by the
production renderer image and is mirrored in the code noted.

- **Bookmarks, internal links and head metadata** (probe `meta.html`;
  `paint.place`, `pdf/outline.go`, `collectSheets`): every `h1`–`h6`
  makes an outline entry at its level by default (`bookmark-level`
  1–6 in the UA sheet; `bookmark-level: none` and `bookmark-label`
  override), entries are written open and nest under the nearest
  earlier heading of a lower level; an `href="#id"` becomes a link
  annotation with a `/Dest [page /XYZ 0 top 0]` destination to the
  element's top, as does each bookmark. The head's `author` and
  `keywords` metas go to Author and Keywords, `generator` to Creator;
  `description` is not mapped.

- **Page breaks reserve the bottom edges of open boxes.** Content fits a
  page only above the sum of the bottom padding and border of every
  ancestor that continues past the break (`box-decoration-break: clone`
  behaviour); margins are not reserved. `pager.reserve`, pushed in
  `layoutBlockBox`.
- **`break-inside: avoid` blocks taller than a page** still start on a
  fresh page and then break inside. Floats inside count towards the
  height that must fit.
- **Flex automatic minimum is the word-based min-content** (a long email
  widens its column); the earlier "character-based" reading came from a
  collapsed table whose own padding we wrongly counted. `intrinsic()` drops
  table padding under `border-collapse: collapse`.
- **Auto table columns share width in proportion to max-content**, both
  with spare room and when over-constrained; a column that would drop
  below its minimum is pinned there and the rest reshared (`columnWidths`).
- **A replaced element's specified height stays** when `max-width` clamps
  its width (the image is stretched, CSS 2.1 §10.4).
- **Line breaking tailors UAX#14** (`text.tailorBreaks`): no break after a
  hyphen that follows a digit (`9078-cb1e`), after U+2010, after `?`/`!`
  before a letter, or after `|` before a word; a break before an en dash;
  and a break after any space even before `/`, `!` or `)` (LB13 does not
  apply).
- **No kerning across a break opportunity**: each unbreakable segment is
  shaped on its own, so `L-T` keeps the `L-` pair but not `-T`
  (`Shape` splits runs at break positions).
- **Google Fonts are fetched as the woff2 subsets with `unicode-range`**
  that Google serves the production renderer's UA (`… Firefox/999.0`). A rune outside every
  subset (→ U+2192 is not in Inter's `latin` range) falls back to the
  bundled Liberation fonts exactly as the reference does; fonts are matched per
  rune (`Fonts.MatchRune`).
- **Whitespace draws no glyph**, so a fallback font used only for an em
  space never appears in the PDF.
- **A `<br>` with content after it leaves an empty line**; a trailing one
  does not. Floats placed directly in the page's formatting context are
  painted with the root fragment.
- The reference drops a `ul`'s top margin when its items are all empty
  (mirrored, see the list rule below; seen in a note generated from
  Markdown).
- **Where a float met after content on a line goes depends on what it
  was.** A block-level float (a `div`) ends the line: it is placed below
  it and the inline content that follows starts a new line beside it,
  without the space before it, even when both would have fit. An
  inline-level float (a floated `span`, inline-block or image) stays on
  the line when it fits beside the content so far, which a left float
  shifts right; when it does not fit it goes under the line and the
  content after it carries on along the line. A float before any content
  sits at the line's top with the text beside it (`layoutInline`,
  `itemFloat`; `Style.Inline` remembers the display before
  blockification). This is where the footer logo (a `div` with `float:
  left; margin-top: -7mm` after the "Powered by" text) gets its position,
  and where the menu sample's floated price inputs stay on their line.
- **Floats do not extend a running element's auto height.** They overflow
  the page margin box instead (`layoutBlockContainer`, the
  `PositionRunning` exception); other formatting-context roots grow to
  contain their floats.
- **Percentage column widths inflate an auto table's max-content** the
  way browsers do (`percentMax`), so `td:last-child { width: 1% }` makes
  the totals table fill its half of the page with the label column taking
  the slack. Inside a shrink-to-fit container (inline-block, float) the
  table keeps its plain content width.
- **The margin at the top of a page collapses with the page margin**:
  the collapsed top margin of the document's first box, whether it comes
  from `body`, a heading or nested blocks, until a border or padding stops
  the collapse, puts the box at the larger of it and the page's top margin
  from the page edge (a 50pt margin under a 54pt or 1in page margin is
  swallowed; under `@page { margin: 0 }` or 20pt it is kept whole, and
  100pt under 54pt leaves 46pt). The same holds after a forced break. A
  page with a `@top-left`, `@top-center` or `@top-right` box with content
  keeps the margin whole (`margins.top`, `pager.topLimit`).
- **`font-style: italic` without an italic face is synthesised** by
  shearing the upright face with a text matrix of `1 0 0.2 1`
  (`paint.syntheticSlant`).
- **Media queries are evaluated for the page** (`css.MediaFor`): type
  `print` or `all`; `width`/`height` features (including the range
  syntax) measure the page box in CSS px; `orientation` follows;
  `prefers-color-scheme: light` is true and `dark` false; resolution
  features are true; hover and pointer features and anything unknown are
  false. Sheets are parsed for the default page first and again when
  `@page` sets another size. The default page is Letter with 54pt
  margins, the reference's without a locale (measured; gobl.html sets
  its sizes explicitly).
- **Each inline element child of a flex container is a flex item**; only
  runs of text share an anonymous item and whitespace between items is
  dropped (`blockifyFlexItems`). `<span>` pairs under
  `justify-content: space-between` spread as expected.
- **Replaced elements with percentage widths** contribute zero to
  min-content and their natural width (under a fixed `max-width`) to
  max-content (`intrinsic`): a `width: 100%; max-width: 300px` logo sizes
  its auto table column, a `max-width: 100%` logo does not widen its flex
  column. Inside a shrink-to-fit box (float, absolute, inline-block) the
  percentage instead resolves against the box's available width, the
  containing block less an absolute box's insets, and the image then
  resolves against the box's width: a `width: 50%` image in an absolute
  box with `left: 20pt` in a 400pt block makes the box 190pt and the image
  95pt, and an inline-block in that box compounds to 95pt and 47.5pt
  (`pctAvail`). The catalogue sample's cover title depends on it.
- **Only the first `<thead>` and `<tfoot>` are header and footer**; later
  ones stay in place as row groups (CSS 2.1 §17.2.1), which is where a
  second `<thead>` holding the totals goes.
- Generated content with `display: table` (the classic clearfix) is an
  empty block that honours `clear`; `width: max-content | min-content |
  fit-content` and `height: fit-content` size on the intrinsic widths.
- **`vertical-align: super` raises by half the parent font's ascent and
  `sub` lowers by half its descent** (two fonts, two sizes measured), the
  raised box growing the line as CSS says; **`line-height: none`** (a
  reference extension used on footnote calls) keeps an inline box out of
  the line's height altogether (`buildLine`, `baselineShift`).
- **No kerning across a space**: the reference shapes "A x" with the
  space at its full advance although the font kerns A and space. Words
  and the spaces after them are shaped apart (`text.Shape`).
- **Top floats push earlier content down**: `float: top` met with content
  above it on the page (or column) goes to the top of that page when
  everything still fits, the content moving below it; otherwise it starts
  the next page. Inside columns `top` means the column; `float: page top`
  spans the columns at the page top. Moving content takes another layout
  round with the space reserved (`floatPlan`, `topFloat`).
- **Margins after a forced break collapse with the page margin** like
  those at the top of the first page (above), on the element with the
  break and on its first child alike; margins before a forced break are
  truncated.
- **Collapsed table borders**: the border on each horizontal grid line is
  the widest of those meeting there, a row is that border plus its
  content (the content a full border below the line), and the last line
  closes the table; rows and the table collapse their own borders into
  the lines. A row still has to fit on its page together with the line
  below it. `thin`, `medium` and `thick` are 0.5625, 1.6875 and
  2.8125 pt.
- **`font-variant: small-caps` is synthesised**: lowercase letters become
  capitals at 80% of the size, spaces keep their width, and the smaller
  letters add nothing to the line height.
- **Hyphenation** uses Liang's patterns with two letters kept on each side
  of the hyphen ("late-ly", "re-ceptors"), English when the document
  names no language, and without the pattern files' exception lists (the
  reference leaves "table" whole and breaks "ca-ble", which is what the
  patterns alone give).
- **Footnotes**: the default marker is `counter(footnote) ". "` at full
  size hanging outside the footnote text (`footnote-style-position:
  inside` starts the text with it), the call is superscript at 83% with
  no line height, an element's own `counter-increment: footnote` does
  not count twice, and the area's `@footnotes` edges apply per page.
- **Page margin boxes**: the boxes along each edge are
  sized by their content (see below); left, center and right boxes align their text that way,
  side boxes centre and sit at their top, middle or bottom, corner boxes
  align towards the content; a box's margins move its edges, so
  `margin-right: -60mm` on `@top-right` lets a running head reach into
  the margin.
- A `column-span: all` element is a formatting-context root: its
  children's margins do not collapse through it.
- **Justified lines shrink their spaces by up to 15%** to pull in a word
  or a hyphenated part that would otherwise start the next line (16%
  does not fit; measured at two sizes and with few spaces); the last
  line of a paragraph does too, and left-aligned text never does
  (`room`, `spaceShrink`, `lineAlignment`).

## Paged-media features beyond gobl.html

Rendering the reference renderer's own sample documents (a thesis, a
textbook, a newsletter, a W3C specification, catalogues and invoices)
against its output added these, each checked against the sample's
reference PDF:

- **Page selectors and named pages** (`css.PageFor`, `layout.pageSeq`):
  `@page :first`, `:left`, `:right`, `:blank`, `@page name` and
  `name:first`, the `page` property (inherited) and `page-group:
  start`, which makes a group's first page match `:first`. Pages are
  materialised in order as layout reaches them, each with its own size,
  margins and margin boxes, so the flow strip is cut at per-page content
  heights; the flow keeps the first page's content width (left and right
  pages mirror their margins), the first page being the one the content
  starts on. A box starts on the named page of its first child when both
  are blocks (the start page value, `startPage`; a flex container's
  first item does not name its page), so an outer name that gives way at
  once to the current one breaks nothing. `break-before: left | right` (`verso` | `recto`) inserts a
  blank page when needed. A forced break on a page that holds no box
  yet (only ancestors' top edges) takes effect in place; any box placed
  on the page before it, an empty block, a zero-height one or an
  absolutely positioned sibling, counts as content and the break is
  honoured (measured; `Doc.boxMax`, `Box.AfterOutOfFlow`, tracked in the
  page flow only since column strips have their own coordinates). Floats
  count as boxes; an empty anonymous block (around an empty inline) does
  not. Likewise a box placed after a forced break makes its page even
  when it is empty, where nothing, whitespace or an empty inline makes
  none. Margins
  before a forced break are truncated while those after it are kept
  (CSS Fragmentation §5.2); measured since: margins after a forced break
  collapse with the page's top margin, see above, and a break taken in
  place leaves the margins collapsing as before.
- **The open ancestors' top padding and border repeat after a forced
  break**: content starting a new page because of a forced break (or the
  parity of a `right`/`left` break) sits below the top edges of every
  box still open, and from then on a box the break split repeats its
  edge at the top of every later page it continues onto; natural breaks
  in a box no forced break has split repeat nothing, and a margin under
  a repeated edge stays whole (measured with breaks before, inside and
  after padded boxes; `pager.edges`, `splitEdge`, `markSplit`,
  `Doc.forcedTo`). A box whose first content moved for such a break
  starts afresh on the new page under its ancestors' edges, so its own
  edge is not a repeated one, and the layout state of its first attempt
  is dropped (`layoutSnap`) so the break is not taken twice.
- **An image taller than its page is monolithic**: block-level or on a
  line, it moves off a page that holds content before it, the page shows
  what fits of it down to the page edge (not just the page area), the
  rest is dropped and the flow resumes at the top of the next page
  (measured with 400pt and 600pt images on a 260pt page area;
  `Fragment.FullH`, pinned to its page so the page area clip does not
  cut it). The Wind in the Willows cover depends on it.
- **The page box's padding and border shrink the page area** (CSS Paged
  Media §4): content starts inside margin, border and padding, and the
  border is drawn around the page area (measured: `margin: 54pt;
  border: 4pt solid; padding: 10pt` starts content at 68pt on a
  400×300pt page and fits twelve 13pt lines). The W3C print stylesheet
  depends on it (`PageStyle.Padding`, `BorderWidth`, `Inset`).
  Percentages in the page's margin and padding resolve against the page
  height for the top and bottom and its width for the sides, once the
  rule's `size` is known wherever it comes; `em`, `rem` and `var()` in
  @page rules take the root element's values. A `size` of `auto` or an
  orientation alone is US Letter in that orientation, replacing an
  earlier size (all measured).
- **Margin boxes share their edge by their content** (CSS Paged Media 3
  §6.3.2, measured in eight configurations; `edgeShares`). A lone box
  takes the whole edge. Otherwise the boxes share it as the items of a
  flex line do: each starts at its max-content size and grows or shrinks
  in proportion to it, never below its min-content size. A centre (or
  middle) box shares the edge with a box twice as large as the larger of
  its two neighbours, and those take equal halves of what it leaves.
  Along the top and bottom the sizes are outer widths, padding and
  margins included, and a box's `width` fixes its share: the centre
  box's, or else a side box's, the centre box then taking what twice the
  larger side leaves. Along the left and right the sizes are content
  heights alone. Margin boxes take no `height`, side boxes no `width`,
  and a lone top or bottom box keeps its `width` at its end of the edge
  (`sizedMarginBox`). Every margin box fills its area, border and
  background included, with vertical-align placing its content inside.
- **The root's background paints the page box inside its border**,
  padding included, on every page, over the page context's background
  and under the content, in place of the root box's own; the body's does
  when the root has none (`canvasBox`).
- **A border with a style and no width is `medium`**, 1.6875pt, whether
  `border`, `border-style` or a side's longhand sets it.
- **3D borders shade the border colour**: the dark shade is the colour
  halved, the light one halfway to white. `inset` draws the top and left
  dark and the bottom and right light, `outset` the reverse; `groove`
  shades the outer half of each side like `inset` and the inner half the
  other way, `ridge` the reverse (`shades`). The default `hr` is a 1pt
  inset border, black over grey.
- **List markers hang outside the item** by default: the marker's right
  edge, its trailing space included, meets the start of the item's first
  line, like an outside footnote marker (`Box.Hang`). An item whose
  content starts with a block carries its marker on that block's first
  line (`sinkMarker`). Numbered markers are the `list-item` counter and
  `. `, counting from an `ol`'s `start`; `list-style-position: inside`
  makes the marker the line's first text. Links with an `href` are blue.
- **Anonymous blocks and markers take none of their parent's
  background or shadow**, so a gradient on a block mixing blocks and
  text is painted once, by the block.
- **`@page` selector lists** (`@page chapter1, chapter2:left { … }`) give
  one rule per selector sharing the declarations; `:recto` and `:verso`
  read as `:right` and `:left`.
- **An inline boundary with no space is not a break opportunity**:
  `<em>Drylab</em>News` stays on one line and overflows like a word
  wider than its line; the line breaks only at the next real opportunity
  (measured; `paragraph.breakAt`). The newsletter's title depends on it.
- **`float: page bottom` met inside columns** sits at the bottom of the
  page across all the columns, and every column of that page stops
  above it. It stays on the page it is met on when the content met so
  far on that page, spread over all its columns, still fits above it
  (a float met at the foot of the first column takes the page bottom and
  the column text flows on); otherwise it takes the next page's bottom
  (measured in four configurations). The space is reserved on the page
  through the float plan (`pageBot`) for the next layout round, like a
  top float's; the newsletter's meetings box depends on it. Column
  balancing trials restore the plan's page reservations, not zero.
- **A list whose items are all empty loses its top margin** (measured
  with one, two and whitespace-only items and with an explicit margin;
  an item with text keeps it; the bottom margin stays). One production
  invoice depends on it (`emptyList`).
- **Form controls are drawn**: the reference's own output for its form
  samples carries no PDF fields (they lack `pdf-form`), and its user agent stylesheet
  draws inputs, buttons, check boxes, radio buttons, text areas and
  selects as styled inline-blocks whose content comes from attributes.
  amate's stylesheet has the same rules, and `formControl` supplies what
  the attributes decide: the value text, `size`/`cols`/`rows` as widths
  and heights in `ch` and `lh`, the selected option of a drop-down, and
  the rows of a list box, which aligns on its first row as the inline
  table it is in the reference (measured: the probe's controls land on
  the reference's positions to the point).
- **A control's stylesheet size wins**: a `width` or `height` the
  stylesheet sets on an input or text area replaces the one `size`,
  `cols` and `rows` decide (measured: the reference lays a 21px-wide
  day field out 21px wide).
- **Text and signature inputs become form fields with `pdf-form:
  enable`**: as in the reference, `pdf-form` is not inherited and is off
  by default (the reference's command-line switch for it has no
  counterpart here). Fields are widgets over the input's box, listed in
  the catalogue's `/AcroForm`, named by the input's `name` (numbered
  when taken), else numbered as the reference numbers them.
  - An `<input type="pdf-signature">`, sized like a text input, becomes
    an empty `/FT /Sig` field (`Signature1`…) with an empty appearance
    stream as PDF/A requires of widgets, so a signer can sign into it
    with a certificate. Under a transform its rectangle is the box the
    transform moves it to, as in the reference.
  - A text input becomes a `/FT /Tx` field (`Text1`…) holding its
    `value` (`/V`, `/DV`), `maxlength` (`/MaxLen`) and `text-align`
    (`/Q`). Its drawing (borders, background, value) moves off the page
    into the field's appearance, as the reference draws it, so a value
    the reader edits does not show over the one drawn. The default
    appearance names the standard font closest to the input's family
    (Times-Roman, Helvetica or Courier, in `/DR`) and its colour, and
    `/BS`/`/MK` carry an underline or solid border so a viewer redraws
    it after an edit (measured: the reference's day and month fields).
    `/BS` holds one width, colour and style, so it is only written for
    four sides alike (solid, or dashed and dotted with the dash the page
    draws) or a solid bottom alone. Any other border is left to the
    appearance.
  - Text inputs stay drawn on the page, without a field, in PDF/A,
    whose fonts must be embedded (the reference embeds one in `/DR`
    instead), and under a transform or opacity, which the appearance
    would lose. Check boxes, radio buttons, selects and text areas are
    drawn only.
- **`ch` and `ex` are measured on the element's font**: 1ch is the
  advance of "0" (0.556em in Liberation Sans, 0.5em in Liberation Serif,
  0.6em in Liberation Mono) and 1ex the x-height (0.528em and 0.459em in
  the first two), so a `size="20"` input is wider in a sans face than in
  a serif one, as measured. Layout gives the resolver the fonts
  (`Resolver.Metrics`), and the cascade settles the font properties
  before the other lengths so a family declared after a `ch` length
  still counts.
- **A drop-down is its text and an arrow between the borders**: the
  shown option, a space and U+25BC in the element's font, with no
  padding (measured: 1pt of padding or a different arrow moves the text
  after it); a list box has no padding either. An unchecked check box
  or radio button holds a space that forms no line, so it aligns on its
  bottom edge (measured: the text after it sits on the box's bottom).
- **Percentage margins on inline-level boxes resolve against the
  containing block** (CSS 2.1 §8.3; measured on the menu sample, whose
  heading inputs sit at `margin-left: 35%`).
- **`noscript` content shows without scripting**, as in a browser with
  scripts off (measured: the fruit stand form's "requires JavaScript"
  line). The document is then parsed with scripting disabled, so the
  content is elements, and `Resolver.NoScript` lets them display; with
  scripting the content is text and stays hidden.
- **An inline-block aligns on its last line's baseline whatever its
  overflow** (measured; CSS 2.1 would use the bottom edge under
  `overflow: hidden`), and on its bottom edge only when it has no line.
- **A margin box without area draws nothing**: a page with `margin: 0`
  shows no running header even when `@top-left` has content (measured;
  the cover of the CSS book sample and the blank page after it).
- **`:first` matches the document's first page only**: a named page
  group started with `page-group: start` does not make its first
  page match `name:first` (measured in nine configurations; the thesis
  sample's `@page body:first` never applies). The group start still
  forces the break.
- **An element counter in a page margin box** shows the value from the
  first reset or increment on the page, else the one carried from the
  pages before (measured with chapters starting mid-page;
  `counterAssignments`, `Doc.counterPages`).
- **Running strings**: `string-set` with `content()`, strings, counters
  and `attr()`; `string(name, start | first | last | first-except)` in
  margin boxes, resolved per page like page counters. `<title>` assigns
  from page one.
- **Page counter resets** (`counter-reset: page n` restarts numbering on
  the element's page; `counter-increment: page n` in @page sets each
  page's step) and **cross-references**: `target-counter(attr(href),
  page)` lays the document out a second time with the page numbers filled
  in; other counters read a snapshot taken at the target element. A
  counter that @page rules increment belongs to the page context: it
  counts pages from 0 whatever the document sets, a margin box's own
  `counter-reset` nests an instance inside it and its increments add to
  the innermost (`pageCounter`, measured).
  `content: leader(pattern)` takes the width left on its line and fills
  it with the pattern, the copies ending at the right edge.
- **Page floats**: `float: bottom` sits at the bottom of the current page
  (the next one when it does not fit) and the page keeps that space;
  `float: top` starts the page it is on or the next one.
- **Absolute and fixed positioning**: the containing block is the nearest
  positioned ancestor, else a page area; `left`/`right` pin the
  width when both are set, otherwise shrink-to-fit. A box positioned
  against the initial containing block, fixed ones included, is placed
  once, against the page area of the page its static position falls on,
  and drawn on that page only, down to the page's edge, never continued
  on the next (measured: a box after a three-page block is on the third
  page; a fixed box does not repeat). Stray table cells of a positioned row get an anonymous
  full-width table.
- **Background images** on boxes and on `@page` (`background-image`,
  `-repeat`, `-position`, `-size`, the shorthand; an SVG without
  dimensions fills the box). A shorthand made only of vendor-prefixed
  gradients is ignored, keeping the earlier colour.
- **Gradients and box shadows** (`css.parseGradient`, `paint/effects.go`,
  `pdf.FillShading`), drawn as the reference draws them (probe
  `effects.html`: six boxes, indistinguishable): `linear-gradient` and
  `radial-gradient` backgrounds are axial and radial shadings clipped to
  the box, with the gradient line, corner directions, ellipse sizes and
  stop fix-up of CSS Images §3 (an ellipse is a circle in a space scaled
  about its centre); `box-shadow` draws behind the box and clipped out
  from under it, a sharp shadow as a filled copy of the shape grown by
  the spread, a blurred one as a raster image with a soft mask, the
  coverage blurred by a Gaussian of half the blur radius at two pixels
  per point. An inset shadow fills the padding box outside the inner
  shape (the padding box moved by the offsets and shrunk by the spread),
  over the background, sharp or blurred the same way (probe
  `inset.html`, two pages, matches).
- **Multi-column layout** (`layoutMulticol`): `columns`, `column-count`,
  `column-width`, `column-gap`, `column-span: all` (a block whose content
  is nothing but spanning boxes spans too) and `column-fill`. A segment's
  content is laid out in a column-wide strip that an inner pager cuts at
  the column heights (what is left of the current page, then whole
  pages); every fragment is then moved to its column, and content that
  fits on the last page of the columns is balanced (a trial that cuts a
  column shorter than a line is rejected). `float: column top | bottom`
  and `float: column footnote` work on the column; `column-rule` draws
  in every gap for the height of the column row. `break-inside:
  avoid-column` is not implemented.
- Margin box shorthands `@top`, `@bottom`, `@left`, `@right`.

- **Footnotes** (`internal/layout/footnote.go`): `float: footnote` (and
  the older `position: footnote`) turns the
  element into a call in the text (`::footnote-call`) and a body opened
  by `::footnote-marker` in the page's footnote area, styled by
  `@footnotes`; the area grows from the page bottom as lines with calls
  are placed, and a line whose footnote no longer fits moves to the next
  page with it. `float: column footnote` uses the call's column. The
  area box spans its bodies with the `@footnotes` edges on both ends. A
  page footnote met inside columns sits across the page bottom but only
  the call's column ends above it: the next column on that page runs
  its full height (measured, the reference does the same).
- **Page-side layout**: `float: outside | inside`, `margin-outside` /
  `margin-inside` and `text-align: inside | outside` resolve against the
  page the box lands on (left pages are the even-numbered ones of the
  sequence), on `@footnotes` too; the painter no longer clips the flow to
  the content box's width, so boxes with negative outside margins reach
  into the side margins as the reference lets them.
- **Keep with next**: `break-after: avoid` (the user agent sets it on
  headings) moves a block to the next page or column when the first line
  of the next block would not fit under it.
- **Counters** follow CSS Lists 3 scoping (`assignCounters`): a reset
  creates an instance shared with the element's following siblings and
  nested inside an ancestor's, so `counters(section, ".")` numbers nested
  sections "3.1"; `counter-reset: none` and `counter-increment: none`
  clear. Absolutely positioned boxes, kept in their containing block's
  `Abs` rather than among their parent's children, are numbered where
  they occur in the document (after the box they follow, a `::before`
  first and an `::after` last), so a section number in a positioned
  `::before` reads its section's counter.
- `@quirks line-height-12`: normal line height is 1.2 times the font
  size; `image-resolution` sizes a raster image at the given dpi;
  `text-replace` swaps characters in an element's text; `cmyk()` colours
  convert to RGB.

- **Printer's marks** (`paint.marks`): `@page { marks: crop cross;
  bleed: … }` grows the media box by the bleed (6pt by default) plus
  48pt left and right and 57pt top and bottom (measured), writes the
  trim and bleed boxes, and draws the marks: crop marks are 24pt lines
  starting a bleed's width out from each corner, cross marks a 60pt
  line, a 24pt line and a 6pt circle centred 18pt out from each side,
  0.1pt wide; `mark-length` and `mark-offset` override.
  The page background covers the bleed.

- **Static named flows**: `flow: static(name [, policy])` takes an element out of the flow and `content:
  flow(name [, policy])` places it in a margin box, exactly as
  `position: running(name)` and `element(name)` do; the magazine page
  and the blue-sky poster use nothing else of named flows.
- **Transforms on boxes** (`paint.applyTransform`): `transform` with
  `rotate`, `scale`, `translate` and `matrix` paints a block-level or
  replaced box and its subtree under the transform about
  `transform-origin` (50% 50% by default); layout is unaffected, as CSS
  Transforms says. `background-image-resolution` sizes a background
  image at the given dpi.
- A `::before` or `::after` with `display: table-cell` is a cell in its
  element's row, so a heading laid out as a table row gets its number
  in the first cell. **A word wider than its line is not broken** unless
  `overflow-wrap` or `word-break` allows it (measured: the reference
  lets it overflow in blocks, cells, flex items and inline-blocks
  alike).

- **CSS Grid** (`internal/layout/grid.go`): `display: grid` and
  `inline-grid`, `grid-template-columns` / `-rows` with lengths,
  percentages, `auto`, `min-content`, `max-content`, `fr`, `minmax()`,
  `fit-content()` and `repeat()` (counted or `auto-fill`),
  `grid-auto-columns` / `-rows`, `grid-auto-flow` (row, with `dense`),
  `grid-template-areas` with `grid-area`, `grid-column` / `grid-row`
  (lines, negative lines, `span`), `gap`, `justify-items` /
  `justify-self`, `align-items` / `align-self`, `justify-content` and
  `align-content`. Placement follows CSS Grid §8.5; track sizing is
  §11 simplified: content-sized tracks take their items' min- and
  max-content, spanning items spread what they still need over the
  content-sized tracks they span, tracks grow to their limits, flexible
  tracks share the rest, and auto tracks stretch under `justify-content:
  normal`. Rows are laid out from the items at their column widths. A
  row that reaches past the page breaks inside: its items are laid out
  in place with the pager, so their content flows on and items stretched
  to the row follow it across the pages (measured: the reference splits
  a row even when it would fit whole on the next page, probe
  `gridsplit.html`/`gridfit.html`); a row spanned by an item, or with
  `break-inside: avoid` (or a size-contained item), moves to the next
  page whole. A forced break before an item, or after one in the row
  above, starts its row on the next page. `display: contents` hoists an
  element's children into its parent.
- **CSS Nesting** (`css.flattenNesting`): nested rules are flattened
  before tokenizing (the tokenizer cannot read a nested rule that starts
  with `#`, a combinator or `&`): a nested selector is combined with
  each parent selector, `&` standing for the parent; rules nested in
  `@media` and the like are handled inside them.

Not implemented from those samples: continuous named flows
(`flow-into`/`flow()` that pour across pages), MathML, the fonts built
into the reference binary, script-defined content functions, a column count that
follows each page's width (`columns: 25em` on a landscape first page
followed by portrait pages), column-flow auto-placement and subgrids.

## From the web-platform-tests

These came from the reftests under `testdata/examples/wpt`.

- **Column height.** A multi-column box with a height, a max-height or
  `column-height` gives its columns that height instead of what the page
  leaves (`columnRows`): columns past the count overflow to the side,
  or start a new row below with `column-wrap: wrap` (the default when
  `column-height` is set), `row-gap` apart. A box that runs past the foot
  of a column goes on in the next one: the column code adds a piece of
  it in every column it reaches (`colSeq.remap`), whose cut edges are not
  drawn (`Fragment.CutTop`, `CutBottom`) unless `box-decoration-break:
  clone` asks for them on every piece.
- **Heights across breaks.** A box whose height is its own (a height,
  a min-height raising it, a flex or grid container's) runs across a
  break as its content would: what does not fit above the column's or
  page's limit goes on below the next one's start, so the box takes
  more of the strip than its height (`pager.span`). In columns only
  cloned bottom edges and repeated table footers are kept clear here,
  not the sliced edges lines keep clear of (`hardLimit`); on pages the
  box keeps clear of them all, as lines do (measured against the
  reference: a 190px block in a box with 20px of bottom padding breaks
  20px above the page bottom). A cloning box with a height of its own stops repeating
  its edges once that height runs out, and what overflows it goes on
  without them (`pager.clones`). A cloning border-box height is the sum
  of the pieces, edges included, so it is not spanned. A box crossing
  bands it does not fill (the edges of the boxes around it, the space
  kept at a column's top) records them as gaps (`Fragment.gaps`), and
  its column pieces end above a gap and start below it.
- **Positioned boxes in columns.** An absolutely positioned box whose
  containing block is inside columns is placed as its unbroken layout
  puts it, then laid out there again across the columns, so its content
  breaks as flow content does. The columns are balanced and added for
  such boxes too, unless a box clips them (`columnsBottom`). The columns
  before a spanner are balanced whatever `column-fill` says.
- **`display: flow-root` and one-column boxes are plain blocks.** The
  reference collapses margins through them (measured: a paragraph's
  20pt margins between two of them give one 20pt gap), so they do not
  start a formatting context here either.
- **Flow-relative properties** (`css/logical.go`): `inline-size`,
  `block-size` and their min and max, the block and inline margins,
  paddings, borders and insets (start, end, and the two-value
  shorthands), `inset`, and the logical corner radii set the physical
  property their side maps to under the inherited writing mode and
  direction.
- **Quotation marks.** `quotes: auto` (the initial value) takes the
  marks of the element's language from CLDR's table (`css/quotes.go`,
  nearest `lang` attribute, subtags dropped one at a time); nested quotes
  take the next pair and the deepest pair serves any deeper level;
  `no-open-quote` and `no-close-quote` move the depth without a mark; `q`
  has its marks in the default stylesheet.
- **Viewport units** refer to the page area of the first page (inside
  its margins, border and padding), computed from the @page rules under
  the root element's style once it is known; the root's own viewport
  units see the page computed under the initial style
  (`Resolver.viewport`).
- **A line with no room beside floats moves down** past their bottom
  edges until its first word or atomic inline fits, or no float narrows
  it (CSS 2.1 §9.5; `clearFloatsFor`).
- **Vertical writing modes** (`layout/orthogonal.go`). A box whose
  writing mode is vertical inside a horizontal flow is laid out by the
  horizontal layout in rotated coordinates: its subtree's styles are
  turned a quarter for that layout (widths become heights; in
  vertical-rl the top side becomes the right one), the box's height, or
  else the page area's, is the line length, and every fragment is turned
  back, text drawn rotated a quarter clockwise. Lines stack right to left
  in vertical-rl and left to right in vertical-lr. Under
  `text-orientation: mixed` the characters Unicode sets upright (CJK,
  kana, Hangul, fullwidth forms, symbols; UAX #50's U, Tu and Tr
  classes, `text.Upright`) are drawn unturned, one below the other: the
  shaper gives each a full em along the line and applies the font's
  `vert` forms (brackets, the long vowel mark, punctuation in the
  corner), and `turnText` centres each across the line. `upright` sets
  every character so, `sideways` none, and the `sideways-*` writing
  modes none whatever `text-orientation` says (`Style.Orientation`). Images keep their natural size upright. A vertical flow is not
  split across pages, and a horizontal box inside a vertical one is
  laid out as part of the vertical flow.
- **Flex containers break across pages and columns**
  (`flexContainer.pageColumnItem`, `rowBreak`). In a column container
  each item that reaches past a break is laid out again in place with
  the pager at its flexed size, so its content breaks as in block flow;
  an item sized by its content grows by however far the breaks pushed
  that content, and the items after it move down. In a row container
  a line crossing a break lays its items out with the pager, and the
  tallest decides where the next line starts. A forced break before an
  item (or after the one before it) moves a column item, and the whole
  line in a row container, to the next page; a line holding an item that
  must not split moves whole when it does not fit. A container takes
  its first item's `break-before` and its last item's `break-after`
  when it sets none itself (`breakBeforeOf`, CSS Fragmentation §3.1).
  `break-before` / `break-after: column` break only inside columns.
- **`contain`** (CSS Containment 2): `size` sizes the box as if empty
  and makes it monolithic (it moves to the next page whole, counting as
  content of its own), `inline-size` its width alone, `layout` and
  `paint` start a formatting context and a containing block for
  absolutely positioned boxes, and `paint` clips to the padding box.
- **Painting order** (CSS 2 Appendix E, `paint/stack.go`): a stacking
  context (the root; a positioned box, or a flex or grid item, with a
  z-index; fixed position; opacity below 1; a transform; `contain:
  layout` or `paint`) paints its background and borders, its layers
  with a negative z-index, its in-flow content in tree order, its
  positioned boxes with z-index auto or 0 in tree order, then the
  positive layers. A layer belongs to the nearest stacking context in
  the box tree, not the fragment tree, so an absolutely positioned box
  placed by a containing block outside a translucent parent still paints
  in that parent's group; it keeps the overflow clips between it and its
  context. Floats and block backgrounds are not yet separated from
  inline content.
- **Rows taller than the page**: a table row that still crosses a
  page or column break once moved is laid out again with its cells
  paginated, so their lines break at the break rather than being cut by
  it, and the header rows repeat at the top of every page it reaches
  (`pager.repeat` keeps their height free below the page top). Header
  rows repeat only when they take at most a quarter of the page or
  column the table starts in, as browsers do.
- **Border spacing at page breaks** (measured): a row moves to the next
  page unless it fits with the vertical border spacing below it, and
  the table goes on below that spacing at the top of the next page,
  repeated header rows included. In columns the spacing is truncated at
  the break, as browsers do.
- **Repeated footers**: the footer rows close every page or column a
  table breaks out of, under the last row placed there (or at the foot
  of a row running across the break), on the same quarter rule. While
  the body rows are placed their height is kept free, for lines and
  boxes' own heights alike (`pager.hardReserve`). Each repeated header
  or footer copy has row group fragments of its own. Tables and their
  rows, groups and cells go on in the next column as pieces, like
  blocks.
- **Widows and orphans** (CSS Fragmentation §4.4, `keepLines`): once
  a block's lines are placed, a page or column break leaving fewer than
  `widows` lines after it comes earlier, as long as `orphans` lines stay
  before it, and one leaving fewer than `orphans` before it at the
  block's first line takes the block to the next page, unless the block
  starts its page, avoids a break before it (which comes first) or is
  the anonymous rest of a paragraph a block inside it split. The lines
  from the moved break on are placed again.
- **Multi-column intrinsic width** (`multicolIntrinsic`): a
  shrink-to-fit multi-column box is its columns side by side with the
  gaps, each as wide as its content; boxes that span the columns count
  once, at the full width.
- **Static position** (CSS 2.1 §10.3.7, §10.6.4, `layout/static.go`):
  an absolutely positioned box with both insets of an axis auto goes
  where it would have been in flow, read off the final fragments of the
  in-flow box it follows (`Box.After`) once its containing block is laid
  out: an inline-level box right after that box on its line, a
  block-level one below it, or at the start of its parent's content;
  the child of a flex container at the start of its content, as the
  only item would stand, and that of a grid container at the start of
  its padding box.
- **Overflow per axis** (CSS Overflow 3): `overflow-x` and
  `overflow-y` are kept apart for painting, which clips only the axes
  set to `clip` (the other reaches far past the page); a box hiding,
  scrolling or auto in either axis clips both. `clip` alone does not
  start a formatting context. The pieces of a box that goes on in later
  columns hold the pieces of its children in those columns, and the
  children pushed into those columns, so they stay under it and its
  clip there, and paint together in its layer. A box wholly outside the
  clip in force draws no background (rasterisers tint the pixels along
  a clip's edge with a fill just past it).
- **Column content trackers**: whether a column holds content yet (a
  box that cannot split and fills a column stays only on an empty one)
  is tracked per column strip (`pager.contentMax`, `boxMax`), as the
  document tracks it per page.
- **Opacity** paints the box and everything in its stacking context as
  one transparency group (`pdf/group.go`), a form XObject drawn with the
  opacity. A tagged document scales each drawing's alpha instead, since
  its marked content must stay in the page's content stream.

## Text

Emoji and the symbols no other font has fall back to the bundled Noto
Emoji, monochrome (the weight-400 instance of Google Fonts' variable
font, 0.5 MB compressed), last in the fallback order so that the
symbols Liberation covers (©, →, €) keep their metrics; its GSUB
handles the flags, skin tones and joiner sequences. A character no font
covers at all is drawn with the primary face's `.notdef` glyph, under a
glyph code of its own whose ToUnicode entry is the character, so the
text survives extraction and search; the reference draws its own
replacement glyph (U+2BD1) with a warning instead. Colour emoji fonts
(CBDT, COLR) are not supported.

`text.Fonts.Shape` memoises its results by the whole request (text,
families, weight, style, size, direction, language, bidi spans) in two
generations of 8,192 entries, dropping what is not asked for again: a
document repeats its codes, amounts and headings, and layout shapes
every text twice in close succession (the intrinsic widths of a table,
then its lines). Callers never change the runs they get.

`hyphens: auto` adds hyphenation points to the words of a text item
(`text.Hyphenate`): Liang's algorithm over the TeX patterns bundled in
`internal/text/hyph` (English, German, French, Spanish, Portuguese,
Italian, Dutch; each file keeps its licence header), picked by the
document's language (`<html lang>`), English when none. A segment ending
at a hyphenation point must leave room for the hyphen; a line that ends
there shows the font's "-". Soft hyphens (U+00AD) break the same way
under `hyphens: manual`, the default; `hyphens: none` turns both off.

`font-variant: small-caps` splits a text item into runs
(`smallCapsItems`): lowercase letters are set as capitals at 80% of the
size with no contribution to the line height, the rest keeps the style.

## Scripting

`Options.Scripting` (CLI `-scripting`, or `javascript: true` in a job
file) runs the document's `<script>` elements on goja, a JavaScript engine
in Go, the way the reference does (`internal/script`): the scripts
execute once against a small DOM (`document`, `getElementById`,
`querySelector(All)`, `getElementsByTagName`, `cloneNode`, `insertBefore`,
`appendChild`, `removeChild`, attributes, `style.x`, `dataset`,
`textContent`, `innerHTML`, `classList`, offset and client sizes) and
the functions they pass to the post-layout hook run after each layout, with the element box query
reporting the page number and page-relative rectangle of each fragment
of the element (both names in `internal/script/api.go`). Before the
first of those rounds the browser's event loop runs to the end
(`script/window.go`): the `DOMContentLoaded` and `load` listeners,
`window.onload` and the body's `onload` fire, then every `setTimeout`,
`setInterval`, `requestAnimationFrame` and `queueMicrotask` callback in
the order of a clock that jumps from one to the next (at most 10,000),
and elements with an id are globals. A document the scripts changed is
laid out again before the post-layout functions run. The document is laid out
again after every round that changed the DOM or registered more
functions, at most ten rounds. gobl.html's multipage template uses this
to insert "Carried forward" / "Brought forward" blocks: clones of
templates placed with `float-defer-page: n`, which deferred page
floats honour (the block goes to the top or bottom of page n and the
flow keeps clear of it). Page floats are pinned to their page and painted
unclipped, so a footer may hang into the bottom margin as the reference
lets it.

## Fonts

Precedence when matching a family: the document's `@font-face` rules,
then the caller's fonts (`Options.FontDirs`: directories scanned for
TrueType, OpenType, WOFF and WOFF2 files registered under the family,
weight and style their own tables declare; `Options.Fonts`: files given
in memory; CLI `-fonts dir`, repeatable, and `AMATE_FONTS` with
colon-separated directories), then the bundled Liberation and Noto Sans
Arabic faces, then system fonts when enabled. A family nobody provides
falls back to the generic family's bundled face, so a document that
names fonts only the reference ships with still renders, in Liberation.

A glyph no requested family has goes through a fallback chain
(`internal/text/system.go`) measured on the production image, which
ships Debian's fonts-noto-core, Lohit, TLWG, KhmerOS, LKLUG, Baekmuk,
AR PL UMing and OpenSymbol (probes: every script in sans-serif, serif
and monospace, then gobl.html's own family lists, with and without
Inter loaded). The family list picks the chain: the first of `serif`
and `sans-serif` in it decides, and a list with neither (`Inter` alone,
`"Geist Mono", monospace`, `system-ui`) takes the serif chain. The sans
chain is Liberation Sans, Noto Sans Arabic, Liberation Serif, then the
installed Noto Sans face of each script (Thai, the Indic scripts,
Sinhala, Khmer, Lao, Myanmar), OpenSymbol, Baekmuk Gulim and AR PL
UMing CN; the serif chain is Liberation Serif, Noto Naskh Arabic, Noto
Sans Arabic, Liberation Sans, then Garuda, the Lohit faces, Noto Serif
Gurmukhi, LKLUG, Khmer OS, Noto Serif Lao and Myanmar, OpenSymbol, AR
PL UMing CN and Baekmuk Batang; Noto Emoji closes both. Bundled faces
serve on any machine; installed ones need `Options.SystemFonts` and the
fonts present, so production's image keeps the font packages the
reference image has. A rune the chain does not reach takes any
installed face that covers it, families in name order: the reference
draws its replacement glyph for Georgian, Armenian, Ethiopic and emoji,
amate draws the text. Installed fonts are indexed once per process by
go-text's scanner (the usual directories plus those a fontconfig
configuration names, `FONTCONFIG_FILE`), parsed once and shared across
renders, and named in the PDF by their own PostScript name
(`Baekmuk-Gulim`, `UMingCN`), as the reference names them.

The text layer maps each glyph to text by cluster
(`text.ClusterTexts`): a glyph the font's cmap maps from one of the
cluster's runes takes that rune, so a vowel sign drawn before its
consonant (Bengali ি, Devanagari ि) or a reph reads back where it is
drawn, as the reference's text does; what no glyph claims (a ligature,
a contextual or half form) goes to the first glyph without a rune of
its own; a cluster with more glyphs than runes is retried on its
compatibility decomposition, so Thai sara am's two glyphs read ํ and า.
A glyph's text is therefore the same wherever it appears, which the PDF
needs: a ToUnicode map has one entry per glyph. Measured on a corpus of
invoices with Thai, Hindi, Bengali, Chinese, Japanese, Korean, Hebrew
and Arabic names: text, fonts and ink match the reference.

## Resources

`Options.Fetch` serves http(s) URLs and `Options.Base` resolves relative
references: a directory (the CLI passes the input file's directory or the
job directory) or an http(s) URL. Without a Base, local files are refused,
so a document rendered by a service can only reach `data:` and http(s)
URLs. `<link rel=stylesheet>`, `@import` (top level, nested to depth 8,
media evaluated), `@font-face` sources and images all go through the same
memoised loader. References inside a linked or imported sheet (its own
imports and font sources) resolve against that sheet's location, so a
remote font stylesheet's relative font files are found.

## Binary size

The CLI went from 35 MB to 23 MB (`mage build`) in three steps, each
measured on the stripped binary. `-ldflags="-s -w"` drops the symbol
tables and DWARF data, 8 MB (`go build` keeps them for profiling). The
bundled fonts are stored as one brotli-compressed tar instead of raw
TrueType (4.9 MB → 1.6 MB; one stream, since the Liberation faces share
most of their tables and compress 0.5 MB better together than one by
one, which also keeps the brotli-served WebAssembly module at 8 MB) and
the hyphenation patterns likewise (480 KB → 190 KB), both decoded on
first use, 50 ms once per process. The document's charset is sniffed
with HTML's own algorithm over `x/text/encoding/charmap` and UTF-16
(`charset.go`) instead of `x/net/html/charset`, whose encoding index
links every legacy multi-byte table (0.8 MB) for Shift_JIS, GBK, Big5
and EUC-KR documents that gobl.html never produces; such a document now
falls to the UTF-8/windows-1252 sniffing, which checks the whole
document for valid UTF-8 rather than its first kilobyte, so an ASCII
head followed by UTF-8 text no longer decodes as windows-1252. Without
scripting (`-tags noscript`, 15 MB) the JavaScript engine and the
collation tables it pulls in are gone too; what remains is the text
shaper, the Go runtime and the standard library's HTTP and TLS stacks.

## Evaluation

The evaluation harness is a separate, private tool: it holds customer
documents and the production renderer's output for them, and compares a
candidate's PDFs with those on text, word positions, pagination, fonts
and rasterised ink. It takes `bin/amate` as a command-line candidate.
The difference between two versions of the production renderer is the
bar: p95 drift ≤ 3 pt, ≤ 10% of words moved more than 2 pt, ink
difference ≤ 25%.

Fuzz targets cover the parsers that see customer bytes (`css.Parse`
and the cascade over a small document, `css.ParseColor`, `svg.Parse`,
`svg.Rasterize`, `text.Fonts.AddFontFile`, the hyphenators, the
charset sniffer) and `Render` itself, offline and without scripting,
where a recovered panic counts as a failure; the inputs they found are
kept under `testdata/fuzz` as regression seeds. Their first hours
found an unterminated `url(` that sliced past the token, a grid
auto-placement loop that never ended when an item's span exceeded the
implicit grid's columns, and a font whose directory claimed a 4 GB
table, which the OpenType loader allocated before reading: fonts are
now checked against their file before they reach it, and WOFF files
against what they say they decode to.

`testdata/examples` holds documents rendered by `mage examples`
(`internal/gallery`): gobl.html's examples and Gotenberg's QA documents
with a preview of their pages, and five web-platform-tests folders
(paged media, fragmentation, GCPM, generated content, multi-column)
whose reftests are rasterised and compared with their references. The
first run of the crash tests found two ways a document could take the
machine down. A column count in the billions (`columns: 2800509010`)
made a column each, so the count is capped at `css.MaxColumns` (1000, as
Firefox caps it). A box billions of points tall made a page for every
page height down to its bottom, so `layout.MaxPages` (10,000) ends the
layout with an error. On the way to that limit the columns of a
multi-column container on every page were located by walking the pages
from the first one each time; the walk now carries on from the
previous page (`pageCursor`), and that test fails in 0.03 s rather
than a minute.
