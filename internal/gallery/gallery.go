// Package gallery renders the documents under testdata/examples: the
// gobl.html examples and the Gotenberg documents into one preview image
// each, and the web-platform-tests reference tests into a list of
// results. Pages are rasterised with poppler's pdftoppm.
package gallery

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/invopop/amate"
)

// Options say where the examples are and where the PDFs go.
type Options struct {
	Root    string    // testdata/examples
	Out     string    // directory for the rendered PDFs
	Workers int       // concurrent renders; zero uses the CPU count
	Log     io.Writer // progress and the summary
}

const (
	sheetDPI   = 50 // preview resolution: an A4 page is 413 × 585 px
	sheetPages = 8  // pages shown in a preview
	sheetGap   = 8
	renderTime = time.Minute
)

var errNoRasteriser = errors.New("pdftoppm (poppler-utils) is needed to rasterise the PDFs")

// Run renders every set and writes the previews and results next to
// the documents.
func Run(ctx context.Context, o Options) error {
	if _, err := exec.LookPath("pdftoppm"); err != nil {
		return errNoRasteriser
	}
	if o.Workers <= 0 {
		o.Workers = runtime.NumCPU()
	}
	if o.Log == nil {
		o.Log = io.Discard
	}
	for _, set := range []string{"gobl", "gotenberg"} {
		if err := runGallery(ctx, o, set); err != nil {
			return err
		}
	}
	return runWPT(ctx, o)
}

// galleryDoc is one document of a preview set.
type galleryDoc struct {
	name string // preview and PDF file name, without extension
	path string // the HTML file
}

// galleryDocs lists a set: the HTML files of the directory, or, for a
// set of directories, each directory's index.html.
func galleryDocs(dir string) ([]galleryDoc, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var docs []galleryDoc
	for _, e := range entries {
		p := filepath.Join(dir, e.Name())
		switch {
		case e.IsDir():
			if _, err := os.Stat(filepath.Join(p, "index.html")); err == nil {
				docs = append(docs, galleryDoc{name: e.Name(), path: filepath.Join(p, "index.html")})
			}
		case strings.HasSuffix(e.Name(), ".html"):
			docs = append(docs, galleryDoc{name: strings.TrimSuffix(e.Name(), ".html"), path: p})
		}
	}
	return docs, nil
}

// runGallery renders a preview set: each document's PDF goes to Out,
// a sheet of its first pages to <name>.png beside it, and one line per
// document to results.tsv.
func runGallery(ctx context.Context, o Options, set string) error {
	dir := filepath.Join(o.Root, set)
	docs, err := galleryDocs(dir)
	if err != nil {
		return err
	}
	out := filepath.Join(o.Out, set)
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	lines := make([]string, len(docs))
	parallel(o.Workers, len(docs), func(i int) {
		d := docs[i]
		pages, err := galleryOne(ctx, d, filepath.Join(out, d.name+".pdf"), filepath.Join(dir, d.name+".png"))
		if err != nil {
			lines[i] = fmt.Sprintf("%s\t-\terror: %s", d.name, oneLine(err))
			return
		}
		lines[i] = fmt.Sprintf("%s\t%d\tok", d.name, pages)
	})
	failed := 0
	for _, l := range lines {
		if !strings.HasSuffix(l, "\tok") {
			failed++
		}
	}
	_, _ = fmt.Fprintf(o.Log, "%s: %d documents, %d failed\n", set, len(docs), failed)
	return writeTSV(filepath.Join(dir, "results.tsv"), "document\tpages\tresult", lines)
}

func galleryOne(ctx context.Context, d galleryDoc, pdfPath, pngPath string) (int, error) {
	pdf, err := renderFile(ctx, d.path, filepath.Dir(d.path), nil)
	if err != nil {
		return 0, err
	}
	if err := os.WriteFile(pdfPath, pdf, 0o644); err != nil {
		return 0, err
	}
	pages, err := rasterise(ctx, pdf, sheetDPI)
	if err != nil {
		return 0, err
	}
	shown := pages
	if len(shown) > sheetPages {
		shown = shown[:sheetPages]
	}
	return len(pages), writePNG(pngPath, sheet(shown))
}

// renderFile renders an HTML file the way pdf.go does, scripts
// included, with references resolved against base.
func renderFile(ctx context.Context, path, base string, fetch amate.Fetcher) ([]byte, error) {
	src, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if ext := filepath.Ext(path); ext == ".xht" || ext == ".xhtml" {
		src = xhtmlToHTML(src)
	}
	ctx, cancel := context.WithTimeout(ctx, renderTime)
	defer cancel()
	o := amate.Options{Base: base, Fetch: fetch, Scripting: true}
	if strings.Contains(filepath.Base(path), "-print") {
		// Print reftests run on 5in by 3in pages with half-inch margins
		// (web-platform-tests, print reftests).
		o.UserAgentCSS = "@page { size: 5in 3in; margin: 0.5in }"
	}
	return amate.Render(ctx, src, o)
}

var (
	cdataMark   = regexp.MustCompile(`<!\[CDATA\[|\]\]>`)
	selfClosing = regexp.MustCompile(`<([a-zA-Z][\w:-]*)(\s[^<>]*?)?\s*/>`)
	voidTags    = map[string]bool{"area": true, "base": true, "br": true, "col": true, "embed": true, "hr": true,
		"img": true, "input": true, "link": true, "meta": true, "source": true, "track": true, "wbr": true}
)

// xhtmlToHTML makes an XHTML document read by an HTML parser as an XML
// parser reads it: CDATA sections lose their markers (a stylesheet
// wrapped in one would otherwise start with "<![CDATA["), and a
// self-closed element that is not void gets its end tag (HTML reads
// <div/> as an open div).
func xhtmlToHTML(src []byte) []byte {
	src = cdataMark.ReplaceAll(src, nil)
	return selfClosing.ReplaceAllFunc(src, func(m []byte) []byte {
		sub := selfClosing.FindSubmatch(m)
		name := string(sub[1])
		if voidTags[strings.ToLower(name)] {
			return m
		}
		return []byte("<" + name + strings.TrimRight(string(sub[2]), " \t\r\n") + "></" + name + ">")
	})
}

// rasterise draws every page of a PDF at dpi.
func rasterise(ctx context.Context, pdf []byte, dpi int) ([]image.Image, error) {
	dir, err := os.MkdirTemp("", "amate-gallery")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	in := filepath.Join(dir, "in.pdf")
	if err := os.WriteFile(in, pdf, 0o600); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, "pdftoppm", "-r", strconv.Itoa(dpi), "-png", in, filepath.Join(dir, "p"))
	if msg, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("pdftoppm: %w: %s", err, bytes.TrimSpace(msg))
	}
	// pdftoppm pads page numbers to the same width within a document,
	// so the names sort in page order.
	files, err := filepath.Glob(filepath.Join(dir, "p-*.png"))
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	pages := make([]image.Image, 0, len(files))
	for _, f := range files {
		img, err := readPNG(f)
		if err != nil {
			return nil, err
		}
		pages = append(pages, img)
	}
	return pages, nil
}

// sheet lays pages side by side on a grey ground.
func sheet(pages []image.Image) image.Image {
	w, h := sheetGap, 0
	for _, p := range pages {
		w += p.Bounds().Dx() + sheetGap
		h = max(h, p.Bounds().Dy())
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h+2*sheetGap))
	draw.Draw(img, img.Bounds(), image.NewUniform(color.RGBA{0xdd, 0xdd, 0xdd, 0xff}), image.Point{}, draw.Src)
	x := sheetGap
	for _, p := range pages {
		b := p.Bounds()
		draw.Draw(img, image.Rect(x, sheetGap, x+b.Dx(), sheetGap+b.Dy()), p, b.Min, draw.Src)
		x += b.Dx() + sheetGap
	}
	return img
}

func readPNG(path string) (image.Image, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return png.Decode(f)
}

func writePNG(path string, img image.Image) error {
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestCompression}
	if err := enc.Encode(&buf, img); err != nil {
		return err
	}
	return os.WriteFile(path, buf.Bytes(), 0o644)
}

func writeTSV(path, header string, lines []string) error {
	sort.Strings(lines)
	return os.WriteFile(path, []byte(header+"\n"+strings.Join(lines, "\n")+"\n"), 0o644)
}

// parallel calls fn for 0…n-1 on workers goroutines.
func parallel(workers, n int, fn func(i int)) {
	jobs := make(chan int)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				fn(i)
			}
		}()
	}
	for i := 0; i < n; i++ {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
}

// oneLine keeps the first line of an error, for a TSV cell.
func oneLine(err error) string {
	s := err.Error()
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		s = s[:i]
	}
	return strings.ReplaceAll(s, "\t", " ")
}
