// Package merino renders HTML to PDF: a paged CSS engine written in Go for
// the documents gobl.html produces.
package merino

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"image"
	_ "image/gif"  // decoders for <img> sources
	_ "image/jpeg" // decoders for <img> sources
	_ "image/png"  // decoders for <img> sources
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/net/html"

	"github.com/invopop/merino/internal/css"
	"github.com/invopop/merino/internal/layout"
	"github.com/invopop/merino/internal/paint"
	"github.com/invopop/merino/internal/pdf"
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

// Fetcher retrieves an http(s) resource: a font, a stylesheet or an image.
type Fetcher func(ctx context.Context, url string) ([]byte, error)

// Options configure a render.
type Options struct {
	// Fetch retrieves http(s) resources (fonts, stylesheets, images). Nil
	// uses an HTTP client with a 20 s timeout per request.
	Fetch Fetcher
	// CacheDir caches fetched fonts across runs. Empty uses the user cache.
	CacheDir string
	// SystemFonts allows falling back to fonts installed on the machine.
	SystemFonts bool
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
	fetch := func(u string) ([]byte, error) { return o.Fetch(ctx, u) }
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

	sheets, title, lang := collectSheets(doc, fetch)
	res := css.NewResolver(doc, sheets...)

	// Fonts.
	fonts := text.NewFonts(text.Options{CacheDir: o.CacheDir, Fetch: fetch, SystemFonts: o.SystemFonts})
	for _, ff := range res.FontFaces() {
		if err := fonts.AddFontFace(ff, ""); err != nil {
			dbg("font: %v\n", err)
		}
	}

	// Images.
	cache := map[string]*layout.Image{}
	images := func(srcURL string) *layout.Image {
		if img, ok := cache[srcURL]; ok {
			return img
		}
		img := loadImage(srcURL, fetch)
		cache[srcURL] = img
		return img
	}

	lay := layout.Layout(doc, res, fonts, images, lang)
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
	paint.New(pdoc).Render(lay)
	var buf bytes.Buffer
	if err := pdoc.Write(&buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// collectSheets gathers the document's stylesheets in order (<style>
// blocks and <link rel=stylesheet>, print media only) along with its
// title and language.
func collectSheets(doc *html.Node, fetch func(string) ([]byte, error)) (sheets []*css.Stylesheet, title, lang string) {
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
				if media := attr(n, "media"); media != "" && !css.PrintMedia(media) {
					break
				}
				var sb strings.Builder
				for c := n.FirstChild; c != nil; c = c.NextSibling {
					sb.WriteString(c.Data)
				}
				if sh, err := css.Parse([]byte(sb.String()), nil); err == nil {
					sheets = append(sheets, sh)
				}
			case "link":
				if !strings.Contains(strings.ToLower(attr(n, "rel")), "stylesheet") {
					break
				}
				if media := attr(n, "media"); media != "" && !css.PrintMedia(media) {
					break
				}
				if data, err := fetch(attr(n, "href")); err == nil {
					if sh, err := css.Parse(data, nil); err == nil {
						sheets = append(sheets, sh)
					}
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

// loadImage decodes a data: URL or fetched image into a layout image.
func loadImage(src string, fetch func(string) ([]byte, error)) *layout.Image {
	var data []byte
	mime := ""
	switch {
	case strings.HasPrefix(src, "data:"):
		i := strings.IndexByte(src, ',')
		if i < 0 {
			return nil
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
					return nil
				}
			}
			data = b
		} else {
			data = []byte(payload)
		}
	case strings.HasPrefix(src, "http://"), strings.HasPrefix(src, "https://"):
		b, err := fetch(src)
		if err != nil {
			return nil
		}
		data = b
	default:
		b, err := os.ReadFile(src)
		if err != nil {
			return nil
		}
		data = b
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
