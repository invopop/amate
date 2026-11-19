# Examples

Documents merino renders, with what it makes of them. `mage examples`
renders them all again: it writes the PDFs to `bin/examples` and updates
the previews and results here. It needs poppler's `pdftoppm` to
rasterise the pages and network access for the web fonts and logos the
gobl.html documents load. Documents are rendered as pdf.go renders them,
with scripts run, but without system fonts, so the previews do not
depend on the fonts of the machine that made them.

## gobl

The 129 gobl.html examples (gobl.html v0.139.0, Apache 2.0): every
country template, credit notes, receipts and orders, and variants for
locales, the Letter and DIN 5008 layouts, watermarks, labels, voided
documents, sandbox banners and number and date formats. The HTML is
gobl.html's output, unchanged, including the multipage template's script
and the vendor-prefixed CSS it carries.

Each `<name>.png` shows the document's pages (up to eight) at 50 dpi;
`results.tsv` lists the page count of every document, or the error.

## gotenberg

The web documents of Gotenberg 9.0.0's release QA corpus
(`test/corpus/testdata/web`, MIT, see `LICENSE`): an invoice, a
multilingual page, an A5 handbook with print CSS, a 30-column table, a
long landing page, a page whose script changes it after a second, a page
whose script throws, and a page of Markdown release notes. The
Markdown page is the template expanded the way Gotenberg's Chromium
route expands it (gomarkdown, then bluemonday's UGC policy); the
invoice's Chromium header and footer templates are left out. Previews
and results as for gobl.

## wpt

Five folders of the [web-platform-tests](https://github.com/web-platform-tests/wpt)
(BSD 3-Clause, see `LICENSE.md`), at commit c80d0ca, in the WPT tree
layout: `css/css-page` (paged media), `css/css-break` (fragmentation),
`css/css-gcpm` (generated content for paged media), `css/css-content`
and `css/css-multicol`, plus the shared files they reference
(`css/reference`, `css/support`, `fonts`, `images`, `common`). Tests
that need the testharness.js API are left out, since they check script
APIs rather than rendering, as is one test whose comment names a
commercial renderer.

Every test is rendered as if served from `http://web-platform.test/`,
each URL mapping to a file here. `results.tsv` has one line per test:

- **reftest**: the test and its references are rasterised at 96 dpi (one
  pixel per CSS pixel, the scale reftests are written for) and
  compared page by page, within the tolerance of the test's
  `<meta name=fuzzy>`. `pass`, or `fail` with how they differ.
- **crashtest**: `pass` when merino returns, even with an error (the
  error is noted); `error` only for an internal error.
- **visual**: a test without a reference, to be checked by eye;
  `rendered` with its page count.

`error` on a reftest or visual test means merino refused the document.
