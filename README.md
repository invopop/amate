# amate

amate renders HTML and CSS to PDF. It is a Go library and a command-line
tool with no external processes or C dependencies. It was written to
produce the invoices and receipts that
[gobl.html](https://github.com/invopop/gobl.html) templates describe, so
it implements the layout those templates use and the paged-media CSS that
longer documents need: `@page` with margins, named pages and margin
boxes, running headers and footers, page counters and cross-references,
links and PDF bookmarks,
footnotes, page floats and multi-column layout. Inputs that `pdf-form:
enable` applies to become fillable text and signature fields.

The name is that of amate, the bark paper made in Mexico since before the
Spanish conquest, on which the codices were painted.

Copyright [Invopop S.L.](https://invopop.com) 2026. Released publicly under the
[Apache License Version 2.0](LICENSE). For commercial licenses, please contact
the [dev team at invopop](mailto:dev@invopop.com). To accept contributions to
this library, we require transferring copyrights to Invopop S.L. Third-party
components and their licences are listed in [NOTICE](NOTICE).

## Status

Against the production renderer's output for the same HTML, measured by a
harness that compares text, word positions, pagination, fonts and
rasterised ink:

| corpus | passing |
|---|---|
| gobl.html examples | 129 of 129 |
| production invoices | 400 of 401 |

The remaining document differs only in how the text extractor splits an
Arabic amount. The median word drift is 0.06 pt. A 10,000-row table
renders in about 2 s, and long documents stream pages out of the layout and
into the file as they become final, so memory stays bounded. The harness and its corpus
hold customer documents and live outside this repository.

Beyond invoices, the production renderer's public sample gallery (a
thesis, a textbook, a newsletter, catalogues, forms, a dictionary, novels)
renders page for page in most cases. `DESIGN.md` lists what was measured
to get there and what is still missing: continuous named flows, MathML
and colour emoji (emoji are drawn in monochrome).

## Build

Needs Go 1.26 and [mage](https://magefile.org)
(`go install github.com/magefile/mage@latest`).

```
mage build   # bin/amate
mage test    # go test -race ./...
mage lint    # golangci-lint run
mage check   # lint, then test
mage wasm    # bin/wasm: the WebAssembly build and a demo page
mage examples  # render testdata/examples: previews and test results
```

`mage build` strips the symbol tables (`-ldflags="-s -w"`), a quarter of
the file; `go build ./cmd/amate` keeps them for `pprof`. A service that
never enables `Scripting` can leave the JavaScript engine out with
`-tags noscript`:

| build | size |
|---|---|
| `go build ./cmd/amate` | 32 MB |
| `mage build` | 23 MB |
| `go build -tags noscript -ldflags="-s -w" ./cmd/amate` | 15 MB |

The bundled fonts and hyphenation patterns are stored brotli-compressed
(2.3 MB) and decoded on first use.

The fuzz targets (`go test -list 'Fuzz.*' ./...`) run with their seed
corpora under `mage test`; `go test -fuzz=FuzzRender -fuzztime=10m .`
keeps looking.

## Library

```go
import "github.com/invopop/amate"

pdf, err := amate.Render(ctx, htmlBytes, amate.Options{
	PDFProfile:  "PDF/A-3b",
	Attachments: []amate.Attachment{{Filename: "invoice.json", Relationship: "Data", Data: envelope}},
})
```

`Render` takes the document bytes, decoded by their own charset (a
byte-order mark or meta charset: UTF-8, UTF-16 and the single-byte
encodings, not the legacy multi-byte ones), and returns the PDF. The context bounds resource fetches and ends the layout
early. The options that matter:

- `Fetch` serves the http(s) URLs the document references (fonts,
  stylesheets, images). The default client has a 20 s timeout per request
  and caches fonts under `CacheDir`.
- `Base` resolves relative references: a local directory or an http(s)
  URL. Without it a document can only reach `data:` and http(s) URLs,
  which is the right default for a service.
- `Scripting` runs the document's scripts and their post-layout hooks,
  which gobl.html's multipage template uses for its "carried forward"
  blocks.
- `FontDirs` and `Fonts` add your own font files ahead of the bundled
  Liberation, Noto Sans Arabic and Noto Emoji faces; `SystemFonts` allows the
  machine's fonts as a last resort, which the scripts the bundled faces
  lack need (Fonts below).
- `PDFProfile` (`PDF/A-3a`, `PDF/A-3b` or `PDF/A-3u`), `XMP`,
  `Attachments`, `Title` and `Creator` set the PDF's metadata and
  embedded files.
- `Debug` receives a dump of the laid-out fragment tree.

## Command line

```
bin/amate [-scripting] [-fonts dir]... [-no-system-fonts] [-debug] in.html out.pdf
```

Relative references resolve against the input file's directory. The
input can also be a job directory holding `data.html` and a `job.json`
with the PDF profile, XMP and attachments, the format the evaluation
harness uses. `-cpuprofile` and `-memprofile` write Go profiles.

## WebAssembly

`mage wasm` builds `bin/wasm/amate.wasm` (41 MB, 8 MB with brotli) and
`amate-noscript.wasm` without the JavaScript engine (23 MB, 5.7 MB),
with Go's `wasm_exec.js` loader and a demo page to serve over HTTP. The
module registers one global function:

```js
const pdf = await amateRender(html, { base: location.href, scripting: true })
// pdf is a Uint8Array
```

Remote resources are fetched with the browser's `fetch`, so they must
allow CORS. Node hosts pass `options.fetch`, an async function
`(url) => Uint8Array`, because Go has no fetch transport under Node.

## How it works

`DESIGN.md` describes the pipeline, the package contracts, streaming and
every behaviour of the production renderer that was measured with a
probe and mirrored. In short: `internal/css` parses and cascades the
stylesheets, `internal/text` matches fonts and shapes text,
`internal/layout` builds the box tree and lays the pages out,
`internal/paint` turns fragments into drawing operations and describes
their logical structure, `internal/pdf` writes the file as pages finish,
with TrueType subsets, PDF/A-3 metadata and the structure tree,
`internal/svg` draws SVG images and `internal/script` runs document
scripts.

## Fonts

`internal/text/fonts` bundles Liberation Sans, Serif and Mono, Noto
Sans Arabic and Noto Emoji (SIL Open Font License, licence texts
alongside) as one brotli-compressed tar, decoded on first use. Document
fonts come from `@font-face` rules, Google Fonts' woff2 subsets
included; a family nobody provides falls back to the bundled face of its
generic family.

Scripts beyond those (Thai, the Indic scripts, Khmer, Lao, Myanmar,
Chinese, Japanese, Korean) come from the machine's fonts when
`SystemFonts` is on, through the fallback chain the production image was
measured to use (`DESIGN.md`, Fonts); the pdf.go image keeps the font
packages the reference image has for that. go-text scans the usual
directories and any a fontconfig configuration names, so the tests that
need those fonts (`TestSystemChain`, `TestClusterTexts`,
`TestPostScriptName`; skipped otherwise) run against a copy of the
image's `/usr/share/fonts` with `FONTCONFIG_FILE` pointing at a
`fonts.conf` whose `<dir>` names it.
