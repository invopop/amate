# merino

A paged HTML+CSS renderer in Go that produces the PDFs [pdf.go](https://github.com/invopop/pdf.go)
sends to customers. It is a Go library and a small CLI, with no external
processes or C dependencies, and is scoped to what
[gobl.html](https://github.com/invopop/gobl.html) templates use: flexbox,
tables, floats, inline text with web fonts, SVG images, `@page` with
running footers and page counters, PDF/A-3 with embedded files, plus the
paged-media features longer documents need (named pages, running
strings, cross-references, columns).

## Status

Evaluated against the current production renders of the same HTML with a
local harness that compares text, word positions, pagination, fonts and
rasterised ink:

| corpus | passing |
|---|---|
| gobl.html examples (129) | 129 |
| production invoices (401) | 400 |

Median word drift against the reference is 0.06 pt and median ink
difference 1.5%. A 10,000-row table renders in 2.8 s, the reference's time,
and pages stream out of the layout as they become final, so memory
stays bounded on long documents (see DESIGN.md, Streaming). The harness and the reference corpus hold customer
documents, so they live outside this repository.

Ten public invoice, receipt and article templates that gobl.html never
produced (Sparksuite, Anvil, Bootstrap 3 and 5, receipt-templates, Tufte CSS,
github-markdown-css) render legibly too, and the reference renderer's own
sample documents drove the paged-media features: `:first`/`:left`/`:right`
and named pages, running strings (`string-set`), cross-references
(`target-counter`), page floats (page-wide ones inside columns too), page padding and borders, absolute and relative positioning, background images
form controls drawn as the reference draws them, and multi-column layout, footnotes (`float: footnote`, `@footnotes`,
column footnotes), hyphenation (bundled patterns for seven languages),
page-side layout (`float: outside`, `margin-outside`), top floats that
push content down, synthesised small caps, CSS counter scoping, SVG text
and justification that shrinks spaces as the reference does, static
named flows, transforms on boxes, printer's marks, leaders, column
rules, CSS grid and CSS nesting. Continuous named flows, `box-shadow`,
gradients, emoji and MathML are the gaps that remain; `DESIGN.md` lists
them.

Not done yet: full PDF/A-3a semantic tagging (the structure tree is one
paragraph per line), and the pdf.go integration. See
`DESIGN.md` for the architecture and for every reference behaviour that was
measured and mirrored.

## Usage

```go
import "github.com/invopop/merino"

out, err := merino.Render(ctx, htmlBytes, merino.Options{
	PDFProfile:  "PDF/A-3a",
	XMP:         xmp,
	Attachments: []merino.Attachment{{Filename: "invoice.json", Relationship: "Data", Data: envelope}},
})
```

`Options.Fetch` receives every http(s) URL the document references (fonts,
stylesheets, images); the default client declares a Firefox-like user agent
so that Google Fonts serves the same woff2 subsets the production renderer
gets. Fetched fonts are cached under `Options.CacheDir`.

`Options.Base` resolves relative references (stylesheets, `@import`, fonts,
images) against a local directory or an http(s) URL; the CLI sets it to the
input's directory. Without it a document can only reach `data:` and http(s)
URLs, which is the right default for a service.

`Options.Scripting` runs the document's JavaScript (post-layout hooks such
as gobl.html's multipage "carried forward" blocks); `Options.FontDirs` and
`Options.Fonts` register your own font files by the family names they
declare, ahead of the bundled Liberation and Noto fonts.

CLI:

```
mage build
bin/merino [-debug] [-scripting] [-fonts dir]... [-no-system-fonts] [-cpuprofile out.prof] <in.html> <out.pdf>
```

`-debug` dumps the fragment tree. `-scripting` runs the document's scripts
(a job directory's `javascript` field does the same). `-fonts` adds a
directory of font files (`MERINO_FONTS=dir:dir` too). `MERINO_FLEXDBG=1` and
`MERINO_TABLEDBG=1` print flex and table sizing decisions.

## WebAssembly

`mage wasm` builds merino for browsers and Node into `bin/wasm`, with Go's
`wasm_exec.js` loader and a demo page (serve the directory over HTTP and
open `index.html`). The module registers a global function:

```js
const pdf = await merinoRender(html, { base: location.href, scripting: true })
// pdf is a Uint8Array
```

| module | raw | brotli |
|---|---|---|
| `merino.wasm` | 44 MB | 7.5 MB |
| `merino-noscript.wasm` (built with `-tags noscript`, no JavaScript engine) | 26 MB | 5.4 MB |

Stylesheets, fonts and images are downloaded with the browser's `fetch`,
so they must allow CORS. Node hosts must pass `options.fetch`, an async
function `(url) => Uint8Array`, because Go turns its fetch transport off
under Node; any host can pass one to add a proxy, credentials or a
cache. There is no font cache between calls and no system fonts. The
Portuguese multipage invoice renders the same as the native build, its
script included, with words within 0.01 pt (floating point differs
slightly between x86 and WebAssembly).

## Fonts

`internal/text/fonts` bundles Liberation Sans/Serif/Mono 2.x and Noto Sans
Arabic (both SIL Open Font License, licence texts alongside), which are the
families the production renderer image falls back to. Document fonts come
from `@font-face` rules; system fonts are an opt-in last resort.

## Development

```
mage build   # bin/merino
mage test    # go test -race ./...
mage lint    # golangci-lint run
mage check   # lint, then test
```

Needs [mage](https://magefile.org) (`go install github.com/magefile/mage@latest`),
Go 1.26 and `github.com/go-text/typesetting` at a post-0.3.5 commit (0.3.5
drops kerning pairs).
