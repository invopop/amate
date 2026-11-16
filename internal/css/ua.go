package css

// UserAgent is the default stylesheet. It mirrors the default stylesheet of the
// renderer whose output we reproduce rather than a browser's: no body
// margin, no cell padding, middle-aligned cells, point-based heading and
// list margins.
const UserAgent = `
html, body, div, p, article, aside, section, hgroup, header, footer, main, nav,
h1, h2, h3, h4, h5, h6, ul, ol, dl, dd, dt, pre, blockquote, figure, figcaption,
hr, form, fieldset, legend, details, summary, menu, address, center { display: block; }
head, script, style, title, meta, link, base, template, noscript, [hidden] { display: none; }
h1, h2, h3, h4, h5, h6 { font-weight: bold; break-inside: avoid; break-after: avoid; }
h1 { font-size: 24pt; margin: 16pt 0; }
h2 { font-size: 18pt; margin: 15pt 0; }
h3 { font-size: 14pt; margin: 14pt 0; }
h4 { font-size: 12pt; margin: 16pt 0; }
h5 { font-size: 10pt; margin: 16.5pt 0; }
h6 { font-size: 8pt; margin: 21pt 0; }
address { font-style: italic; }
blockquote { margin: 1.12em 22.5pt; }
p { margin-top: 1.12em; margin-bottom: 1.12em; }
pre { margin-top: 1.12em; margin-bottom: 1.12em; font-family: monospace; white-space: pre; }
hr { border: 1pt inset black; }
img, embed, object, video { display: inline-block; }
dt { font-weight: bold; break-after: avoid; }
dd { margin-left: 22.5pt; margin-bottom: 1em; }
ol { margin-top: 1.12em; margin-bottom: 1.12em; padding-left: 40pt; list-style-type: decimal; counter-reset: list-item; }
ul { margin-top: 1.12em; margin-bottom: 1.12em; padding-left: 40pt; list-style-type: disc; counter-reset: list-item; }
li { display: list-item; }
ol ul, ul ul, dl ul, ol ol, ul ol, dl ol { margin-top: 0; margin-bottom: 0; }
ul ul, ol ul { list-style-type: circle; }
ul ul ul, ol ul ul, ol ol ul, ul ol ul { list-style-type: square; }
table { display: table; box-sizing: border-box; border-spacing: 2px; border-collapse: separate; }
tr { display: table-row; }
thead { display: table-header-group; }
tfoot { display: table-footer-group; }
tbody { display: table-row-group; }
caption { display: table-caption; text-align: center; break-after: avoid; break-inside: avoid; }
col { display: table-column; }
colgroup { display: table-column-group; }
td, th { display: table-cell; vertical-align: middle; }
th { font-weight: bold; text-align: center; }
td[valign="top"], th[valign="top"] { vertical-align: top; }
td[valign="bottom"], th[valign="bottom"] { vertical-align: bottom; }
i, cite, dfn, em, var { font-style: italic; }
tt, code, kbd, samp { font-family: monospace; }
b, strong { font-weight: bold; }
ins, u { text-decoration: underline; }
del, s, strike { text-decoration: line-through; }
small { font-size: 0.83em; }
sub { vertical-align: sub; }
sup { vertical-align: super; }
sub, sup { font-size: 0.83em; }
::footnote-call { content: counter(footnote); font-size: 83%; vertical-align: super; line-height: none; }
::footnote-marker { content: counter(footnote) ". "; white-space: pre; }
br { display: inline; }
a[href] { text-decoration: underline; }
center { text-align: center; }
input, textarea, select, button { display: inline-block; }
[dir="rtl"] { direction: rtl; }
[dir="ltr"] { direction: ltr; }
bdi, [dir] { unicode-bidi: isolate; }
`
