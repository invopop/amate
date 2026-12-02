// Package amate renders HTML to PDF: a paged CSS engine written in Go for
// the documents gobl.html produces.
package amate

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
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	_ "golang.org/x/image/bmp"  // decoders for <img> sources
	_ "golang.org/x/image/tiff" // decoders for <img> sources
	_ "golang.org/x/image/webp" // decoders for <img> sources

	"golang.org/x/net/html"

	"github.com/invopop/amate/internal/css"
	"github.com/invopop/amate/internal/guard"
	"github.com/invopop/amate/internal/layout"
	"github.com/invopop/amate/internal/paint"
	"github.com/invopop/amate/internal/pdf"
	"github.com/invopop/amate/internal/svg"
	"github.com/invopop/amate/internal/text"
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
	// uses an HTTP client with a 20 s timeout per request that refuses
	// loopback, private and link-local addresses, so a document cannot
	// reach services beside the renderer; supply a Fetch to allow them.
	Fetch Fetcher
	// Base resolves relative references in the document (stylesheets,
	// fonts, images): a local directory, or an http(s) URL to fetch them
	// from. Empty refuses local files, so a document can only reach data:
	// and http(s) URLs; a directory confines local references to it.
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
	// Scripting runs the document's <script> elements: once before
	// layout, then the post-layout functions they register after each
	// layout, which can ask where elements landed and change the document
	// (the hooks gobl.html's multipage template uses; see internal/script).
	Scripting bool
	// Title overrides the <title>.
	Title   string
	Creator string
	// PDFProfile is "PDF/A-3a" (or 3b/3u) for hybrid documents; empty for plain PDF.
	PDFProfile  string
	XMP         []byte
	Attachments []Attachment
	// UserAgentCSS is a stylesheet added to the user agent's: defaults
	// the document's own style sheets override (a page size and margins,
	// say).
	UserAgentCSS string
	// Debug receives a dump of the fragment tree when set.
	Debug io.Writer
}

// Render converts an HTML document to PDF bytes. ctx bounds the resource
// fetches and ends the layout early (it is checked once per page and per
// table row).
func Render(ctx context.Context, src []byte, o Options) (out []byte, err error) {
	// A bug met while rendering fails the document, not the process: a
	// panic anywhere in the render, on the worker goroutines included
	// (internal/guard), comes back as an error with its stack.
	defer func() {
		if r := recover(); r != nil {
			out, err = nil, fmt.Errorf("internal error: %w", guard.From(r))
		}
	}()
	// The document's own encoding (a BOM or a meta charset, else UTF-8
	// when valid and windows-1252 otherwise, as HTML says) is decoded
	// first. Without scripting, noscript content is parsed as elements
	// and shown, as the reference shows it.
	doc, err := html.ParseWithOptions(bytes.NewReader(decodeHTML(src)), html.ParseOptionEnableScripting(o.Scripting))
	if err != nil {
		return nil, fmt.Errorf("parse html: %w", err)
	}
	if o.Fetch == nil {
		o.Fetch = defaultFetch
	}
	load := o.loader(ctx)
	if o.CacheDir == "" {
		if dir, err := os.UserCacheDir(); err == nil {
			o.CacheDir = filepath.Join(dir, "amate")
		}
	}
	dbg := func(format string, args ...any) {
		if o.Debug != nil {
			_, _ = fmt.Fprintf(o.Debug, format, args...)
		}
	}

	// Media queries measure the page, which the stylesheets themselves
	// set: evaluate them for A4 first and again when @page says otherwise.
	sheets, head := collectSheets(doc, load, css.PrintMedia, o.Base)
	lang := head.Lang
	newResolver := func() *css.Resolver {
		res := css.NewResolver(doc, sheets...)
		if !o.Scripting {
			res.NoScript()
		}
		if o.UserAgentCSS != "" {
			if sh, err := css.Parse([]byte(o.UserAgentCSS), nil); err == nil {
				res.AddUserAgentSheet(sh)
			}
		}
		return res
	}
	res := newResolver()
	if ps := res.Page(); ps != nil && (math.Abs(ps.Width-a4WidthPt) > 1 || math.Abs(ps.Height-a4HeightPt) > 1) {
		sheets, _ = collectSheets(doc, load, css.MediaFor(ps.Width*96/72, ps.Height*96/72), o.Base)
		res = newResolver()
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

	// The document's head fills in what the options leave open, as the
	// reference does: the title, the generator as the creating
	// application, the author and the keywords.
	if o.Title == "" {
		o.Title = head.Title
	}
	if o.Creator == "" {
		o.Creator = head.Generator
	}
	if o.Creator == "" {
		o.Creator = "amate"
	}
	popts, err := pdfOptions(o, lang)
	popts.Author, popts.Keywords = head.Author, head.Keywords
	if err != nil {
		return nil, err
	}
	pdoc := pdf.New(popts)
	var buf bytes.Buffer
	pdoc.StreamTo(&buf)
	painter := paint.New(pdoc)
	painter.SetFonts(fonts)

	var lay *layout.Result
	if o.Scripting {
		// Scripts see the whole layout and may ask for another one.
		lay, err = layout.Layout(ctx, doc, res, fonts, images, lang)
		if err != nil {
			return nil, err
		}
		if lay, err = runScripts(ctx, doc, sheets, fonts, images, lang, load, o.Debug, lay); err != nil {
			return nil, err
		}
	} else {
		// Pages whose body is final are painted while the layout goes
		// on and their fragments dropped, so a long document does not
		// hold its whole fragment tree (layout.Streaming).
		lay, err = layout.Streaming(ctx, doc, res, fonts, images, lang, func(p *layout.Page, pinned []*layout.Fragment) {
			painter.Body(p, pinned)
		})
		if err != nil {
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

	painter.Render(lay)
	if err := pdoc.Finish(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// docHead is what the document's head says about it.
type docHead struct {
	Title, Lang, Author, Keywords, Generator string
}

// collectSheets gathers the document's stylesheets in cascade order:
// <style> contents and <link rel=stylesheet> targets whose media applies,
// each preceded by its @import targets (loaded through load, nested up to
// a fixed depth, never twice). References inside a linked or imported
// sheet (its imports and @font-face sources) resolve against that
// sheet's own location, as a remote font stylesheet needs. It also picks
// up the head's title, language, author, keywords and generator.
func collectSheets(doc *html.Node, load func(string) ([]byte, error), media css.Media, docBase string) (sheets []*css.Stylesheet, head docHead) {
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
				head.Lang = attr(n, "lang")
			case "title":
				if n.FirstChild != nil && head.Title == "" {
					head.Title = strings.TrimSpace(n.FirstChild.Data)
				}
			case "meta":
				content := strings.TrimSpace(attr(n, "content"))
				switch strings.ToLower(attr(n, "name")) {
				case "author":
					head.Author = content
				case "keywords":
					head.Keywords = content
				case "generator":
					head.Generator = content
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
	return sheets, head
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
	base, err := filepath.Abs(o.Base)
	if err != nil {
		return nil, err
	}
	p := localPath(strings.TrimPrefix(ref, "file://"))
	if !filepath.IsAbs(p) {
		p = filepath.Join(base, p)
	}
	// Only files under Base: a document must not read the machine.
	if rel, err := filepath.Rel(base, filepath.Clean(p)); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return nil, fmt.Errorf("%s: outside Options.Base", ref)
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
	if len(meta) >= 7 && strings.EqualFold(meta[len(meta)-7:], ";base64") {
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

var httpClient = &http.Client{Timeout: 20 * time.Second, Transport: publicTransport()}

// publicTransport dials public addresses only: a document may fetch
// its fonts and images from the internet, not from the renderer's host,
// its network or the cloud metadata service. The check runs on every
// connection, after name resolution, so redirects and rebinding names
// are covered too.
func publicTransport() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	d := &net.Dialer{Timeout: 10 * time.Second}
	d.Control = func(_, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return err
		}
		ip := net.ParseIP(host)
		if ip == nil || ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() ||
			ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
			return fmt.Errorf("amate: %s is not a public address", host)
		}
		return nil
	}
	t.DialContext = d.DialContext
	return t
}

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
	req.Header.Set("User-Agent", "amate/"+Version+" (+https://invopop.com) Firefox/999.0")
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
	if err != nil && bytes.Contains(data, []byte("<svg")) {
		// An SVG whose root comes after a long comment or doctype.
		img.SVG = true
		img.W, img.H, _ = svg.Size(data)
		return img
	}
	if err != nil {
		return nil
	}
	img.W, img.H = float64(cfg.Width)*0.75, float64(cfg.Height)*0.75
	return img
}

// pdfOptions turns the render options into the PDF writer's. A profile
// it does not know is an error rather than a plain PDF, since the
// caller asked for conformance.
func pdfOptions(o Options, lang string) (pdf.Options, error) {
	popts := pdf.Options{Title: o.Title, Creator: o.Creator, Producer: "amate " + Version, Lang: lang, Compress: true}
	switch strings.ToUpper(strings.TrimPrefix(strings.TrimSpace(o.PDFProfile), "PDF/A-")) {
	case "":
	case "3A":
		popts.PDFA = "3A"
	case "3B":
		popts.PDFA = "3B"
	case "3U":
		popts.PDFA = "3U"
	default:
		return popts, fmt.Errorf("unsupported PDF profile %q (PDF/A-3a, 3b or 3u)", o.PDFProfile)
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
	return popts, nil
}
