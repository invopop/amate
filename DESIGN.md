# merino — design notes

A paged HTML+CSS renderer in Go that produces the PDFs pdf.go sends to
customers today. Scope is what gobl.html's templates use (see
`pdf-eval/FEATURES.md`): flexbox, tables, floats, inline text with a few
fonts, SVG images, `@page` with a running footer and page counters,
PDF/A-3 with embedded files.

## Pipeline

```
HTML bytes
  → dom        golang.org/x/net/html tree
  → css        parse <style>, cascade, computed Style per element (+ ::before/::after, @page, @font-face)
  → text       fonts (woff2/ttf, variable instances, fallback), shaping, break opportunities
  → layout     box tree → fragments laid out on pages (block, inline, flex, table, floats, running elements)
  → paint      fragments → display list (rects, glyph runs, images, links, clips, transforms)
  → pdf        display list → PDF (synthesised TrueType subsets, images, links, XMP, PDF/A-3)
```

Units: everything after CSS parsing is in points (1/72 in), float64,
origin top-left. The pdf package flips to PDF space.

## Package contracts

- `css.Resolver`: `Style(node)`, `Pseudo(node, "before"|"after")`,
  `Page()`, `FontFaces()`. `css.Style` is the computed style: typed
  fields, lengths already in points, percentages kept as percentages.
- `text.Fonts`: `Match(families, weight, style) *Face`, per-rune
  fallback, `Shape(run) []Glyph` (advances in points at the run's size,
  cluster → rune index), `Breaks(text) []Break` (UAX#14 opportunities).
- `layout.Document`: `Layout(dom, resolver, fonts, page) → []Page`
  where a Page holds positioned fragments.
- `paint.List`: ordered drawing ops; one list per page.
- `pdf.Document`: `AddPage(w, h) *Page`, page ops in top-left points
  (`FillRect`, `Path`/`DrawPath`, `Glyphs`, `Image`, `Link`, clips and
  transforms), `AddImage`, `Write(io.Writer)`. Fonts are embedded as
  TrueType subsets synthesised from `text.Face` outlines at the variation
  instance; PDF/A-3 (B, U, or A with a minimal structure tree) adds the
  sRGB output intent, merged XMP (Factur-X extension schema kept) and
  associated files.
- `svg.Image`: parsed SVG painted as vector paths into a page; `Rasterize`
  is the fallback.

## Paged-media extensions we reproduce

- `position: running(name)` + `@page { @bottom-center { content: element(name) } }`
- `@prince-overlay { content: element(watermark) }`
- `counter(page)`, `counter(pages)` in `content`, resolved after pagination
- `float: top | bottom` page floats, `-prince-float-defer-page`
- Default `orphans`/`widows` of 2, table header repetition on page breaks

## Reference behaviours measured

Each of these was measured with a small HTML probe rendered by the
production renderer image and is mirrored in the code noted.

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
- The reference drops a `ul`'s top margin when its only `li` is empty (not
  mirrored; seen once, in a note generated from Markdown).
- **A float after content on a line ends the line.** The float is placed
  below the line and the inline content that follows starts a new line
  beside it, even when both would have fit; a float before any content
  sits at the line's top with the text beside it (`layoutInline`,
  `itemFloat`). This is where the footer logo (`float: left;
  margin-top: -7mm` after the "Powered by" text) gets its position.
- **Floats do not extend a running element's auto height.** They overflow
  the page margin box instead (`layoutBlockContainer`, the
  `PositionRunning` exception); other formatting-context roots grow to
  contain their floats.
- **Percentage column widths inflate an auto table's max-content** the
  way browsers do (`percentMax`), so `td:last-child { width: 1% }` makes
  the totals table fill its half of the page with the label column taking
  the slack. Inside a shrink-to-fit container (inline-block, float) the
  table keeps its plain content width.
- **The margin at the top of the first page is truncated**, like one at
  a page break: the collapsed top margin of the document's first box is
  dropped, whether it comes from `body`, a heading or nested blocks, until
  a border or padding stops the collapse (`margins.truncate`).
- **`font-style: italic` without an italic face is synthesised** by
  shearing the upright face with a text matrix of `1 0 0.2 1`
  (`paint.syntheticSlant`).
- **Media queries are evaluated for the page** (`css.MediaFor`): type
  `print` or `all`; `width`/`height` features (including the range
  syntax) measure the page box in CSS px; `orientation` follows;
  `prefers-color-scheme: light` is true and `dark` false; resolution
  features are true; hover and pointer features and anything unknown are
  false. Sheets are parsed for A4 first and again when `@page` sets
  another size.
- **Each inline element child of a flex container is a flex item**; only
  runs of text share an anonymous item and whitespace between items is
  dropped (`blockifyFlexItems`). `<span>` pairs under
  `justify-content: space-between` spread as expected.
- **Replaced elements with percentage widths** contribute zero to
  min-content and their natural width (under a fixed `max-width`) to
  max-content (`intrinsic`): a `width: 100%; max-width: 300px` logo sizes
  its auto table column, a `max-width: 100%` logo does not widen its flex
  column.
- **Only the first `<thead>` and `<tfoot>` are header and footer**; later
  ones stay in place as row groups (CSS 2.1 §17.2.1), which is where a
  second `<thead>` holding the totals goes.
- Generated content with `display: table` (the classic clearfix) is an
  empty block that honours `clear`; `width: max-content | min-content |
  fit-content` and `height: fit-content` size on the intrinsic widths.

## Paged-media features beyond gobl.html

Rendering the reference renderer's own sample documents (a thesis, a
textbook, a newsletter, a W3C specification, catalogues and invoices)
against its output added these, each checked against the sample's
reference PDF:

- **Page selectors and named pages** (`css.PageFor`, `layout.pageSeq`):
  `@page :first`, `:left`, `:right`, `:blank`, `@page name` and
  `name:first`, the `page` property (inherited) and `prince-page-group:
  start`, which makes a group's first page match `:first`. Pages are
  materialised in order as layout reaches them, each with its own size,
  margins and margin boxes, so the flow strip is cut at per-page content
  heights; the flow keeps the first page's content width (left and right
  pages mirror their margins). `break-before: left | right` inserts a
  blank page when needed. A forced break on a page that holds no content
  yet (only ancestors' top edges) takes effect in place, and margins
  before a forced break are truncated while those after it are kept
  (CSS Fragmentation §5.2).
- **Running strings**: `string-set` with `content()`, strings, counters
  and `attr()`; `string(name, start | first | last | first-except)` in
  margin boxes, resolved per page like page counters. `<title>` assigns
  from page one.
- **Page counter resets** (`counter-reset: page n` restarts numbering on
  the element's page) and **cross-references**: `target-counter(attr(href),
  page)` lays the document out a second time with the page numbers filled
  in; other counters read a snapshot taken at the target element.
  `leader()` draws nothing.
- **Page floats**: `float: bottom` sits at the bottom of the current page
  (the next one when it does not fit) and the page keeps that space;
  `float: top` starts the page it is on or the next one.
- **Absolute and fixed positioning**: the containing block is the nearest
  positioned ancestor, else the first page area; `left`/`right` pin the
  width when both are set, otherwise shrink-to-fit; fixed boxes repeat on
  every page. Stray table cells of a positioned row get an anonymous
  full-width table.
- **Background images** on boxes and on `@page` (`background-image`,
  `-repeat`, `-position`, `-size`, the shorthand; an SVG without
  dimensions fills the box). A shorthand made only of vendor gradients is
  ignored, keeping the earlier colour.
- **Multi-column layout** (`layoutMulticol`): `columns`, `column-count`,
  `column-width`, `column-gap`, `column-span: all` (a block whose content
  is nothing but spanning boxes spans too) and `column-fill`. A segment's
  content is laid out in a column-wide strip that an inner pager cuts at
  the column heights (what is left of the current page, then whole
  pages); every fragment is then moved to its column, and content that
  fits the first page's columns is balanced. Column rules, column floats
  and `break-inside: avoid-column` are not implemented.
- Margin box shorthands `@top`, `@bottom`, `@left`, `@right`.

Not implemented from those samples: footnotes (`float: footnote`,
`@footnotes`), hyphenation, `float: outside | inside` and
`margin-outside`, named flows (`flow-into`/`flow()`), CSS grid, MathML,
`transform` on HTML boxes, the fonts the reference ships with, crop marks
and bleed.

## Scripting

`Options.Scripting` (CLI `-scripting`, or `javascript: true` in a job
file) runs the document's `<script>` elements on goja, a JavaScript engine
in Go, the way the reference does (`internal/script`): the scripts
execute once against a small DOM (`document`, `getElementById`,
`querySelector(All)`, `getElementsByTagName`, `cloneNode`, `insertBefore`,
`appendChild`, `removeChild`, attributes, `style.x`, `dataset`,
`textContent`, `innerHTML`) and the functions they pass to
`Prince.registerPostLayoutFunc` run after each layout, with
`element.getPrinceBoxes()` reporting the page number and page-relative
rectangle of each fragment of the element. The document is laid out
again after every round that changed the DOM or registered more
functions, at most ten rounds. gobl.html's multipage template uses this
to insert "Carried forward" / "Brought forward" blocks: clones of
templates placed with `-prince-float-defer-page: n`, which deferred page
floats honour (the block goes to the top or bottom of page n and the
flow keeps clear of it). Page floats are pinned to their page and painted
unclipped, so a footer may hang into the bottom margin as the reference
lets it.

## Fonts

Precedence when matching a family: the document's `@font-face` rules,
then the caller's fonts (`Options.FontDirs`: directories scanned for
TrueType, OpenType, WOFF and WOFF2 files registered under the family,
weight and style their own tables declare; `Options.Fonts`: files given
in memory; CLI `-fonts dir`, repeatable, and `MERINO_FONTS` with
colon-separated directories), then the bundled Liberation and Noto Sans
Arabic faces, then system fonts when enabled. A family nobody provides
falls back to the generic family's bundled face, so a document that
names fonts only the reference ships with still renders, in Liberation.

## Resources

`Options.Fetch` serves http(s) URLs and `Options.Base` resolves relative
references: a directory (the CLI passes the input file's directory or the
job directory) or an http(s) URL. Without a Base, local files are refused,
so a document rendered by a service can only reach `data:` and http(s)
URLs. `<link rel=stylesheet>`, `@import` (top level, nested to depth 8,
media evaluated), `@font-face` sources and images all go through the same
memoised loader.

## Evaluation

The harness lives in `~/workspace/invopop/pdf-eval` (local only). Run

```
GOTOOLCHAIN=go1.26.2 bin/pdfeval run -candidate cmd:merino=$HOME/workspace/invopop/merino/bin/merino -corpus corpus/examples
```

and open the report. The difference between two versions of the production
renderer is the bar: p95 drift ≤ 3 pt,
≤ 10% of words moved more than 2 pt, ink difference ≤ 25%.
