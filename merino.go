// Package merino renders HTML to PDF: a paged CSS engine written in Go for
// the documents gobl.html produces.
package merino

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	_ "image/gif"  // decoders for <img> sources
	_ "image/jpeg" // decoders for <img> sources
	_ "image/png"  // decoders for <img> sources
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/html"

	"github.com/invopop/merino/internal/css"
	"github.com/invopop/merino/internal/layout"
	"github.com/invopop/merino/internal/paint"
	"github.com/invopop/merino/internal/pdf"
	"github.com/invopop/merino/internal/script"
	"github.com/invopop/merino/internal/svg"
	"github.com/invopop/merino/internal/text"
)

// Version of the renderer, reported as the PDF producer.
const Version = "0.1.0"

// Attachment is a file to embed in the PDF.
type Attachment struct {
	Filename     string
	Description  string
	Relationship string // Data, Source, Alternative, Supplement
	MIME         string
	Data         []byte
}

// FontFile is a font given in memory, registered under its own family
// name when Family is empty.
type FontFile struct {
	Family string
	Weight int // 100–900; 400 when zero
	Italic bool
	Data   []byte // TrueType, OpenType, WOFF or WOFF2
}

// Fetcher retrieves an http(s) resource: a font, a stylesheet or an image.
type Fetcher func(ctx context.Context, url string) ([]byte, error)

// Options configure a render.
type Options struct {
	// Fetch retrieves http(s) resources (fonts, stylesheets, images). Nil
	// uses an HTTP client with a 20 s timeout per request.
	Fetch Fetcher
	// Base resolves relative references in the document (stylesheets,
	// fonts, images): a local directory, or an http(s) URL to fetch them
	// from. Empty refuses local files, so a document can only reach data:
	// and http(s) URLs.
	Base string
	// CacheDir caches fetched fonts across runs. Empty uses the user cache.
	CacheDir string
	// SystemFonts allows falling back to fonts installed on the machine.
	SystemFonts bool
	// FontDirs are directories of font files (TrueType, OpenType, WOFF,
	// WOFF2) registered under the family, weight and style each file
	// declares; a document's @font-face rules take precedence, then these,
	// then the bundled Liberation and Noto fonts, then system fonts.
	FontDirs []string
	// Fonts are font files given in memory, with the same precedence.
	Fonts []FontFile
	// Scripting runs the document's <script> elements the way the reference
	// renderer does: once before layout, then the functions they register
	// with Prince.registerPostLayoutFunc after each layout, with
	// getPrinceBoxes() reporting the pages elements landed on.
	Scripting bool
	// Title overrides the <title>.
	Title   string
	Creator string
	// PDFProfile is "PDF/A-3a" (or 3b/3u) for hybrid documents; empty for plain PDF.
	PDFProfile  string
	XMP         []byte
	Attachments []Attachment
	// Debug receives a dump of the fragment tree when set.
	Debug io.Writer
}

// Render converts an HTML document to PDF bytes. ctx bounds the resource
// fetches and is checked again between layout and output; layout itself
// runs to completion.
func Render(ctx context.Context, src []byte, o Options) ([]byte, error) {
	doc, err := html.Parse(bytes.NewReader(src))
	if err != nil {
		return nil, fmt.Errorf("parse html: %w", err)
	}
	if o.Fetch == nil {
		o.Fetch = defaultFetch
	}
	load := o.loader(ctx)
	if o.CacheDir == "" {
		if dir, err := os.UserCacheDir(); err == nil {
			o.CacheDir = filepath.Join(dir, "merino")
		}
	}
	dbg := func(format string, args ...any) {
		if o.Debug != nil {
			_, _ = fmt.Fprintf(o.Debug, format, args...)
		}
	}

	// Media queries measure the page, which the stylesheets themselves
	// set: evaluate them for A4 first and again when @page says otherwise.
	sheets, title, lang := collectSheets(doc, load, css.PrintMedia, o.Base)
	res := css.NewResolver(doc, sheets...)
	if ps := res.Page(); ps != nil && (math.Abs(ps.Width-a4WidthPt) > 1 || math.Abs(ps.Height-a4HeightPt) > 1) {
		sheets, _, _ = collectSheets(doc, load, css.MediaFor(ps.Width*96/72, ps.Height*96/72), o.Base)
		res = css.NewResolver(doc, sheets...)
	}

	// Fonts: the document's faces, then the caller's, then the bundled ones
	// the matcher falls back to.
	fonts := text.NewFonts(text.Options{CacheDir: o.CacheDir, Fetch: load, SystemFonts: o.SystemFonts})
	for _, ff := range res.FontFaces() {
		if err := fonts.AddFontFace(ff, ""); err != nil {
			dbg("font: %v\n", err)
		}
	}
	for _, dir := range o.FontDirs {
		if n, err := fonts.AddFontDir(dir); err != nil {
			dbg("fonts %s: %v\n", dir, err)
		} else {
			dbg("fonts %s: %d faces\n", dir, n)
		}
	}
	for _, ff := range o.Fonts {
		var err error
		if ff.Family == "" {
			err = fonts.AddFontFile(ff.Data)
		} else {
			w, st := ff.Weight, css.FontNormal
			if w == 0 {
				w = 400
			}
			if ff.Italic {
				st = css.FontItalic
			}
			err = fonts.AddFontData(ff.Family, w, st, ff.Data)
		}
		if err != nil {
			dbg("font %q: %v\n", ff.Family, err)
		}
	}

	// Images.
	cache := map[string]*layout.Image{}
	images := func(srcURL string) *layout.Image {
		if img, ok := cache[srcURL]; ok {
			return img
		}
		img := loadImage(srcURL, load)
		cache[srcURL] = img
		return img
	}

	lay, err := layout.Layout(ctx, doc, res, fonts, images, lang)
	if err != nil {
		return nil, err
	}
	if o.Scripting {
		if lay, err = runScripts(ctx, doc, sheets, fonts, images, lang, load, o.Debug, lay); err != nil {
			return nil, err
		}
	}
	if o.Debug != nil {
		dbg("pages: %d\n", len(lay.Pages))
		dbg("%s", layout.DebugString(lay.Root, 0))
		if len(lay.Pages) > 0 {
			for _, mb := range lay.Pages[0].MarginBox {
				dbg("margin box page 1:\n%s", layout.DebugString(mb, 1))
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if o.Title == "" {
		o.Title = title
	}
	if o.Creator == "" {
		o.Creator = "merino"
	}
	popts := pdf.Options{Title: o.Title, Creator: o.Creator, Producer: "merino " + Version, Lang: lang, Compress: true}
	switch strings.ToUpper(strings.TrimPrefix(o.PDFProfile, "PDF/A-")) {
	case "3A":
		popts.PDFA = "3A"
	case "3B":
		popts.PDFA = "3B"
	case "3U":
		popts.PDFA = "3U"
	}
	popts.XMP = o.XMP
	for _, a := range o.Attachments {
		mime := a.MIME
		if mime == "" {
			mime = mimeFor(a.Filename)
		}
		popts.Attachments = append(popts.Attachments, pdf.Attachment{Name: a.Filename, Description: a.Description,
			MIME: mime, Relationship: a.Relationship, Data: a.Data})
	}
	pdoc := pdf.New(popts)
	painter := paint.New(pdoc)
	painter.SetFonts(fonts)
	painter.Render(lay)
	var buf bytes.Buffer
	if err := pdoc.Write(&buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// collectSheets gathers the document's stylesheets in order (<style>
// blocks and <link rel=stylesheet>, print media only) along with its
// title and language.
// collectSheets gathers the document's stylesheets in cascade order:
// <style> contents and <link rel=stylesheet> targets whose media applies,
// each preceded by its @import targets (loaded through load, nested up to
// a fixed depth, never twice). References inside a linked or imported
// sheet (its imports and @font-face sources) resolve against that
// sheet's own location, as a remote font stylesheet needs. It also picks
// up the title and language.
func collectSheets(doc *html.Node, load func(string) ([]byte, error), media css.Media, docBase string) (sheets []*css.Stylesheet, title, lang string) {
	seen := map[string]bool{}
	var add func(data []byte, base string, depth int)
	add = func(data []byte, base string, depth int) {
		sh, err := css.Parse(data, media)
		if err != nil {
			return
		}
		for _, imp := range sh.Imports {
			imp = resolveRef(base, imp)
			if depth >= 8 || seen[imp] {
				continue
			}
			seen[imp] = true
			if b, err := load(imp); err == nil {
				add(b, imp, depth+1)
			}
		}
		for i := range sh.FontFaces {
			for j := range sh.FontFaces[i].Src {
				sh.FontFaces[i].Src[j].URL = resolveRef(base, sh.FontFaces[i].Src[j].URL)
			}
		}
		// Background images are found relative to the sheet too.
		for i := range sh.Rules {
			for j := range sh.Rules[i].Decls {
				d := &sh.Rules[i].Decls[j]
				if d.Name != "background" && d.Name != "background-image" {
					continue
				}
				for k := range d.Value {
					if d.Value[k].Type == css.TokURL {
						d.Value[k].Text = resolveRef(base, d.Value[k].Text)
					}
				}
			}
		}
		sheets = append(sheets, sh)
	}
	sheetRef := func(href string) string {
		if isHTTP(docBase) {
			return resolveRef(docBase, href)
		}
		return href
	}
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			switch n.Data {
			case "html":
				lang = attr(n, "lang")
			case "title":
				if n.FirstChild != nil && title == "" {
					title = strings.TrimSpace(n.FirstChild.Data)
				}
			case "style":
				if m := attr(n, "media"); m != "" && !media(m) {
					break
				}
				var sb strings.Builder
				for c := n.FirstChild; c != nil; c = c.NextSibling {
					sb.WriteString(c.Data)
				}
				add([]byte(sb.String()), "", 0)
			case "link":
				if !strings.Contains(strings.ToLower(attr(n, "rel")), "stylesheet") {
					break
				}
				if m := attr(n, "media"); m != "" && !media(m) {
					break
				}
				ref := sheetRef(attr(n, "href"))
				if data, err := load(ref); err == nil {
					add(data, ref, 0)
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return sheets, title, lang
}

// A4 in points, the page the first media evaluation assumes.
const (
	a4WidthPt  = 595.276
	a4HeightPt = 841.89
)

// loader returns the function that fetches one document resource and
// memoises it for the render: data: URLs are decoded, http(s) URLs go
// through Fetch, and other references are resolved against Base.
func (o Options) loader(ctx context.Context) func(string) ([]byte, error) {
	var mu sync.Mutex
	memo := map[string][]byte{}
	return func(ref string) ([]byte, error) {
		ref = strings.TrimSpace(ref)
		mu.Lock()
		b, ok := memo[ref]
		mu.Unlock()
		if ok {
			return b, nil
		}
		b, err := o.load(ctx, ref)
		if err == nil {
			mu.Lock()
			memo[ref] = b
			mu.Unlock()
		}
		return b, err
	}
}

func (o Options) load(ctx context.Context, ref string) ([]byte, error) {
	switch {
	case ref == "":
		return nil, errors.New("empty reference")
	case strings.HasPrefix(ref, "data:"):
		if _, b, ok := dataURL(ref); ok {
			return b, nil
		}
		return nil, errors.New("malformed data: URL")
	case isHTTP(ref):
		return o.Fetch(ctx, ref)
	}
	if isHTTP(o.Base) {
		base, err := url.Parse(o.Base)
		if err != nil {
			return nil, err
		}
		u, err := base.Parse(ref)
		if err != nil {
			return nil, err
		}
		return o.Fetch(ctx, u.String())
	}
	if o.Base == "" {
		return nil, fmt.Errorf("%s: local files need Options.Base", ref)
	}
	p := localPath(strings.TrimPrefix(ref, "file://"))
	if !filepath.IsAbs(p) {
		p = filepath.Join(o.Base, p)
	}
	return os.ReadFile(p)
}

func isHTTP(s string) bool {
	return strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://")
}

// resolveRef resolves a reference found in a stylesheet against the
// sheet's own location: an http(s) sheet gives absolute URLs, a local
// sheet a path relative to the document base through its directory. A
// sheet with no location (a <style> block) leaves references as they
// are.
func resolveRef(base, ref string) string {
	if base == "" || ref == "" || strings.HasPrefix(ref, "data:") || isHTTP(ref) {
		return ref
	}
	if isHTTP(base) {
		if u, err := url.Parse(base); err == nil {
			if r, err := u.Parse(ref); err == nil {
				return r.String()
			}
		}
		return ref
	}
	if strings.HasPrefix(ref, "/") || filepath.IsAbs(ref) {
		return ref
	}
	return path.Join(path.Dir(base), ref)
}

// localPath turns a reference into a file path: no query or fragment,
// percent-escapes decoded.
func localPath(ref string) string {
	if i := strings.IndexAny(ref, "?#"); i >= 0 {
		ref = ref[:i]
	}
	if u, err := url.PathUnescape(ref); err == nil {
		ref = u
	}
	return ref
}

// dataURL decodes a data: URL into its MIME type and payload.
func dataURL(src string) (mime string, data []byte, ok bool) {
	i := strings.IndexByte(src, ',')
	if i < 0 || !strings.HasPrefix(src, "data:") {
		return "", nil, false
	}
	meta := src[5:i]
	payload := src[i+1:]
	if j := strings.IndexByte(meta, ';'); j >= 0 {
		mime = meta[:j]
	} else {
		mime = meta
	}
	if strings.HasSuffix(meta, ";base64") {
		b, err := base64.StdEncoding.DecodeString(payload)
		if err != nil {
			b, err = base64.RawStdEncoding.DecodeString(strings.TrimRight(payload, "="))
			if err != nil {
				return mime, nil, false
			}
		}
		return mime, b, true
	}
	if u, err := url.PathUnescape(payload); err == nil {
		payload = u
	}
	return mime, []byte(payload), true
}

func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

func mimeFor(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".json":
		return "application/json"
	case ".xml":
		return "text/xml"
	case ".pdf":
		return "application/pdf"
	case ".txt":
		return "text/plain"
	}
	return "application/octet-stream"
}

var httpClient = &http.Client{Timeout: 20 * time.Second}

// defaultFetch downloads a URL. The user agent declares a modern Firefox
// so Google Fonts serves the same woff2 subsets with unicode-range that
// it serves the production renderer, whose UA ends in "Firefox/999.0";
// with a plain UA it serves one static TrueType per weight whose coverage
// (and kerning) differs from the production references.
func defaultFetch(ctx context.Context, u string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "merino/"+Version+" (+https://invopop.com) Firefox/999.0")
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %s", u, resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 50<<20))
}

// loadImage fetches and decodes an image reference into a layout image.
func loadImage(src string, load func(string) ([]byte, error)) *layout.Image {
	mime := ""
	if strings.HasPrefix(src, "data:") {
		mime, _, _ = dataURL(src)
	}
	data, err := load(src)
	if err != nil || len(data) == 0 {
		return nil
	}
	img := &layout.Image{Data: data, MIME: mime}
	if strings.Contains(mime, "svg") || bytes.Contains(data[:min(len(data), 512)], []byte("<svg")) {
		img.SVG = true
		img.W, img.H, _ = svg.Size(data)
		return img
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	img.W, img.H = float64(cfg.Width)*0.75, float64(cfg.Height)*0.75
	return img
}

// runScripts executes the document's scripts and their post-layout
// functions, laying the document out again after each round that changed
// it or registered more work, and returns the final layout.
func runScripts(ctx context.Context, doc *html.Node, sheets []*css.Stylesheet, fonts *text.Fonts, images layout.ImageLoader, lang string, load func(string) ([]byte, error), debug io.Writer, lay *layout.Result) (*layout.Result, error) {
	var srcs []string
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == "script" {
			typ := strings.ToLower(attr(n, "type"))
			if typ == "" || strings.Contains(typ, "javascript") || typ == "module" {
				if src := attr(n, "src"); src != "" {
					if b, err := load(src); err == nil {
						srcs = append(srcs, string(b))
					}
				} else {
					var sb strings.Builder
					for c := n.FirstChild; c != nil; c = c.NextSibling {
						sb.WriteString(c.Data)
					}
					srcs = append(srcs, sb.String())
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	if len(srcs) == 0 {
		return lay, nil
	}
	eng := script.New(doc, debug)
	for _, src := range srcs {
		_ = eng.Run(src)
	}
	for round := 0; round < 10; round++ {
		fns := eng.TakePostLayout()
		if len(fns) == 0 {
			break
		}
		eng.SetBoxes(elementBoxes(lay))
		for _, fn := range fns {
			eng.Call(fn)
		}
		if !eng.Dirty() && len(eng.TakePostLayoutPeek()) == 0 {
			break
		}
		res := css.NewResolver(doc, sheets...)
		var err error
		if lay, err = layout.Layout(ctx, doc, res, fonts, images, lang); err != nil {
			return nil, err
		}
	}
	return lay, nil
}

// elementBoxes maps every element to the page-relative boxes of its
// fragments, as the scripting API reports them.
func elementBoxes(lay *layout.Result) map[*html.Node][]script.Box {
	out := map[*html.Node][]script.Box{}
	var walk func(f *layout.Fragment)
	walk = func(f *layout.Fragment) {
		if f.Box != nil && f.Box.Node != nil && f.Box.Node.Type == html.ElementNode && f.Text == nil && !f.IsLine {
			i := lay.PageIndexOf(f.Y)
			pg := lay.Pages[i]
			out[f.Box.Node] = append(out[f.Box.Node], script.Box{PageNum: i + 1,
				X: f.X + pg.Margins[css.Left], Y: f.Y - pg.OffsetY + pg.Margins[css.Top], W: f.W, H: f.H})
		}
		for _, c := range f.Children {
			walk(c)
		}
	}
	walk(lay.Root)
	return out
}
