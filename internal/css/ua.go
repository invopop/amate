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
h1 { bookmark-level: 1; } h2 { bookmark-level: 2; } h3 { bookmark-level: 3; }
h4 { bookmark-level: 4; } h5 { bookmark-level: 5; } h6 { bookmark-level: 6; }
h1 { font-size: 24pt; margin: 16pt 0; }
h2 { font-size: 18pt; margin: 15pt 0; }
h3 { font-size: 14pt; margin: 14pt 0; }
h4 { font-size: 12pt; margin: 16pt 0; }
h5 { font-size: 10pt; margin: 16.5pt 0; }
h6 { font-size: 8pt; margin: 21pt 0; }
address { font-style: italic; }
q::before { content: open-quote; } q::after { content: close-quote; }
blockquote { margin: 1.12em 22.5pt; }
p { margin-top: 1.12em; margin-bottom: 1.12em; }
pre { margin-top: 1.12em; margin-bottom: 1.12em; font-family: monospace; white-space: pre; }
hr { border: 1pt inset black; }
img, svg, embed, object, video { display: inline-block; }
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
form, fieldset { display: block; }
input, select, textarea { background: white; }
input:disabled, select:disabled, textarea:disabled { color: #6D6D6D; background: #F0F0F0; }
input { display: inline-block; white-space: pre; overflow: hidden; padding: 0 1pt; border: 1px solid gray; }
textarea { display: inline-block; border: 1px solid gray; white-space: pre-wrap; overflow: hidden; padding: 0 1pt; }
select { display: inline-block; border: 1px solid gray; padding: 0; overflow: hidden; }
button, input[type="button" i], input[type="reset" i], input[type="submit" i] { display: inline-block; padding: 0.2em 0.5em; min-height: 1.2em; color: black; background: #D8D8D8; border: 1px outset gray; white-space: pre; overflow: visible; }
input[type="checkbox" i], input[type="radio" i] { content: " "; display: inline-block; text-align: center; min-width: 1em; height: 1em; padding: 0; border: 1px solid gray; overflow: visible; white-space: normal; }
input[type="checkbox" i][checked] { content: "\2713"; }
input[type="radio" i] { border-radius: 0.5em; position: relative; }
input[type="radio" i][checked]::before { content: " "; border-radius: 0.5em; background: black; position: absolute; top: 0.2em; right: 0.2em; bottom: 0.2em; left: 0.2em; }
input[type="image" i] { content: attr(src, url); display: inline-block; background: none; padding: 0; border: none; }
input[type="hidden" i] { display: none; }
[dir="rtl"] { direction: rtl; }
[dir="ltr"] { direction: ltr; }
bdi, [dir] { unicode-bidi: isolate; }
`
