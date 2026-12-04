package amate_test

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/invopop/amate"
	"github.com/invopop/amate/internal/text"
)

// offline refuses every fetch, so the renders below use the bundled fonts
// only and never touch the network.
func offline(_ context.Context, url string) ([]byte, error) {
	return nil, errors.New("offline: " + url)
}

var pageObjects = regexp.MustCompile(`/Type\s*/Page\b`)

func TestRender(t *testing.T) {
	cases := []struct {
		file     string
		minPages int
	}{
		{"testdata/arca.html", 1},
		{"testdata/pt-multipage.html", 2},
	}
	for _, c := range cases {
		t.Run(c.file, func(t *testing.T) {
			src, err := os.ReadFile(c.file)
			if err != nil {
				t.Fatal(err)
			}
			out, err := amate.Render(context.Background(), src, amate.Options{
				Fetch:      offline,
				CacheDir:   t.TempDir(),
				PDFProfile: "PDF/A-3b",
			})
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.HasPrefix(out, []byte("%PDF-1.")) {
				t.Fatalf("output does not start with a PDF header: %q", out[:min(len(out), 16)])
			}
			if n := len(pageObjects.FindAll(out, -1)); n < c.minPages {
				t.Errorf("%d page objects, want at least %d", n, c.minPages)
			}
		})
	}
}

// TestRenderScripting runs the Portuguese multipage invoice with its
// script: the carried-forward footers and brought-forward headers the
// script inserts add a page.
func TestRenderScripting(t *testing.T) {
	src, err := os.ReadFile("testdata/pt-multipage.html")
	if err != nil {
		t.Fatal(err)
	}
	plain, err := amate.Render(context.Background(), src, amate.Options{Fetch: offline, CacheDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	scripted, err := amate.Render(context.Background(), src, amate.Options{Fetch: offline, CacheDir: t.TempDir(), Scripting: true})
	if err != nil {
		t.Fatal(err)
	}
	np, ns := len(pageObjects.FindAll(plain, -1)), len(pageObjects.FindAll(scripted, -1))
	if np != 2 || ns != 3 {
		t.Errorf("pages without/with scripting: %d/%d, want 2/3", np, ns)
	}
}

func TestRenderCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := amate.Render(ctx, []byte("<p>hello</p>"), amate.Options{Fetch: offline, CacheDir: t.TempDir()})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

func TestRenderMalformed(t *testing.T) {
	// Garbage input must still produce a document, not a panic.
	src := bytes.Repeat([]byte("<<>>\x00\xff<td><tr>}{"), 200)
	out, err := amate.Render(context.Background(), src, amate.Options{Fetch: offline, CacheDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if len(pageObjects.FindAll(out, -1)) == 0 {
		t.Fatal("no pages")
	}
}

// TestRenderBackgroundImage checks that a background image paints on a
// box without a background colour: the catalogue sample's page shapes
// are `background: url(…) no-repeat` on transparent boxes.
func TestRenderBackgroundImage(t *testing.T) {
	png := "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="
	out, err := amate.Render(context.Background(), []byte(`<style>div{width:100pt;height:100pt;background:url(`+png+`) no-repeat 10pt bottom}</style><div></div>`),
		amate.Options{Fetch: offline, CacheDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(out, []byte("/Subtype /Image")) && !bytes.Contains(out, []byte("/Subtype/Image")) {
		t.Error("no image object in the output: the background image was not painted")
	}
}

// TestRenderCancelledMidway checks that a context ending during layout
// stops it: a 5,000-row table with a deadline far shorter than its layout
// comes back with the context's error, and sooner than a complete render
// of a tenth of the table takes, whatever the machine's speed (the race
// detector slows everything several times over).
func TestRenderCancelledMidway(t *testing.T) {
	render := func(rows int, timeout time.Duration) (time.Duration, error) {
		var sb strings.Builder
		sb.WriteString("<table>")
		for i := 0; i < rows; i++ {
			sb.WriteString("<tr><td>row</td><td>with some text in it</td></tr>")
		}
		sb.WriteString("</table>")
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		start := time.Now()
		_, err := amate.Render(ctx, []byte(sb.String()), amate.Options{Fetch: offline, CacheDir: t.TempDir()})
		return time.Since(start), err
	}
	small, err := render(500, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	took, err := render(5000, 50*time.Millisecond)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want context.DeadlineExceeded", err)
	}
	if bound := 4*small + 500*time.Millisecond; took > bound {
		t.Errorf("the cancelled render of 5,000 rows took %s and a full render of 500 rows %s: the deadline did not stop the layout early", took, small)
	}
}

// TestRenderCharset checks that a document is decoded by its own charset
// before parsing: a latin-1 body with a meta charset keeps its accents
// (the menu sample), and valid UTF-8 without one is read as UTF-8.
func TestRenderCharset(t *testing.T) {
	for _, c := range []struct{ name, src string }{
		{"latin-1", "<meta http-equiv=\"Content-Type\" content=\"text/html; charset=iso-8859-1\"><p>Cr\xe8me br\xfbl\xe9e</p>"},
		{"utf-8", "<p>Crème brûlée</p>"},
	} {
		t.Run(c.name, func(t *testing.T) {
			var dump bytes.Buffer
			if _, err := amate.Render(context.Background(), []byte(c.src), amate.Options{Fetch: offline, CacheDir: t.TempDir(), Debug: &dump}); err != nil {
				t.Fatal(err)
			}
			if s := dump.String(); !strings.Contains(s, "text Crème ") || !strings.Contains(s, "text brûlée ") {
				t.Errorf("the accents were not decoded; the fragment dump has no %q", "Crème brûlée")
			}
		})
	}
}

// TestRenderTagged checks the structure tree of a PDF/A-3a document: the
// HTML elements become the standard structure types, list items carry
// their label and body, cells their span and scope, figures their
// alternate text and links their annotation, while decoration and the
// page margin boxes are artifacts.
func TestRenderTagged(t *testing.T) {
	png := "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="
	src := `<!doctype html><html lang="en"><head><style>@page { @bottom-center { content: counter(page) } } h1 { border-bottom: 1px solid } u { text-decoration: underline }</style></head>
<body><h1>Title</h1><p>See <a href="https://example.com">the site</a> and <u>this</u>.</p>
<img src="` + png + `" alt="Logo" width="10" height="10">
<ul><li>One</li></ul><div>Loose text</div>
<table><thead><tr><th colspan="2">Head</th></tr></thead><tbody><tr><td>A</td><td>B</td></tr></tbody></table></body></html>`
	out, err := amate.Render(context.Background(), []byte(src), amate.Options{Fetch: offline, CacheDir: t.TempDir(), PDFProfile: "PDF/A-3a"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"/MarkInfo << /Marked true >>", "/Type /StructTreeRoot", "/S /Document",
		"/S /H1", "/S /P", "/S /Link", "/Type /OBJR", "/StructParent ",
		"/S /Figure", "/Alt (Logo)",
		"/S /L ", "/S /LI", "/S /Lbl", "/S /LBody",
		"/S /Table", "/S /THead", "/S /TR", "/S /TH", "/ColSpan 2", "/Scope /Column", "/S /TBody", "/S /TD",
	} {
		if !bytes.Contains(out, []byte(want)) {
			t.Errorf("output lacks %s", want)
		}
	}
	// A div's loose text gets a paragraph; nothing is left under the
	// document element directly but elements.
	doc := regexp.MustCompile(`/S /Document /P \d+ 0 R /K \[([^\]]*)\]`).FindSubmatch(out)
	if doc == nil {
		t.Fatal("no document element with kids")
	}
	if bad := regexp.MustCompile(`(^| )(\d+)( |$)`).ReplaceAllFunc(regexp.MustCompile(`\d+ 0 R`).ReplaceAll(doc[1], nil), nil); len(bytes.TrimSpace(bad)) > 0 || !bytes.Contains(doc[1], []byte(" 0 R")) {
		t.Errorf("content directly under the document element: %s", doc[1])
	}
	if !regexp.MustCompile(`/S /Div /P \d+ 0 R /K \d+ 0 R`).Match(out) {
		t.Error("the div does not hold one paragraph")
	}
}

// TestRenderEffects checks that a gradient background becomes a shading
// and a blurred shadow a soft-masked image.
func TestRenderEffects(t *testing.T) {
	src := `<style>div { width: 100pt; height: 40pt; margin: 20pt }
.g { background: linear-gradient(to right, red, blue) }
.s { background: #eee; box-shadow: 2pt 2pt 6pt rgba(0,0,0,.5) }
.i { background: #eee; box-shadow: inset 0 0 4pt red, inset 0 0 0 2pt blue }</style><div class="g"></div><div class="s"></div><div class="i"></div>`
	out, err := amate.Render(context.Background(), []byte(src), amate.Options{Fetch: offline, CacheDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	// Content streams are compressed; the shading and the mask show in
	// the page's resources and the image dictionary.
	for _, want := range []string{"/ShadingType 2", "/Shading << /Sh", "/SMask "} {
		if !bytes.Contains(out, []byte(want)) {
			t.Errorf("output lacks %q", want)
		}
	}
	// Two soft-masked images: the outer blurred shadow and the inset
	// one; the sharp inset ring is a fill inside an even-odd clip.
	if n := bytes.Count(out, []byte("/SMask ")); n != 2 {
		t.Errorf("%d soft masks, want 2", n)
	}
	if !strings.Contains(contentOf(out), "W* n") {
		t.Error("no even-odd clip for the sharp inset shadow")
	}
}

// TestRenderResourcePolicy checks what a document may read: local files
// only under Base, no profile it does not know, and percent-encoded data
// URLs decoded.
func TestRenderResourcePolicy(t *testing.T) {
	dir := t.TempDir()
	png, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir+"/in.png", png, 0o644); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	if err := os.WriteFile(outside+"/out.png", png, 0o644); err != nil {
		t.Fatal(err)
	}
	render := func(src string) []byte {
		out, err := amate.Render(context.Background(), []byte(src), amate.Options{Fetch: offline, CacheDir: t.TempDir(), Base: dir})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if out := render(`<img src="in.png" width="10" height="10">`); !bytes.Contains(out, []byte("/Subtype /Image")) {
		t.Error("an image under Base was not embedded")
	}
	for _, src := range []string{`<img src="../` + filepath.Base(outside) + `/out.png">`, `<img src="` + outside + `/out.png">`, `<img src="file://` + outside + `/out.png">`} {
		if out := render(src); bytes.Contains(out, []byte("/Subtype /Image")) {
			t.Errorf("an image outside Base was embedded for %s", src)
		}
	}
	if out := render(`<img src="data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' width='10' height='10'%3E%3Crect width='10' height='10'/%3E%3C/svg%3E">`); !strings.Contains(contentOf(out), " re\nf\n") {
		t.Error("a percent-encoded SVG data URL was not drawn")
	}
	if _, err := amate.Render(context.Background(), []byte(`<p>x</p>`), amate.Options{Fetch: offline, CacheDir: t.TempDir(), PDFProfile: "PDF/A-1b"}); err == nil {
		t.Error("an unsupported profile was accepted")
	}
	// Fonts follow the same policy: a face outside Base is not loaded
	// and the text falls back to the bundled family.
	ttf, err := text.BundledFont("LiberationMono-Regular.ttf")
	if err != nil {
		t.Fatal(err)
	}
	mono := filepath.Join(t.TempDir(), "mono.ttf") // outside Base
	if err := os.WriteFile(mono, ttf, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, src := range []string{"file://" + mono, mono} {
		out := render(`<style>@font-face { font-family: Blocked; src: url(` + src + `) } p { font-family: Blocked }</style><p>mono</p>`)
		if bytes.Contains(out, []byte("LiberationMono")) {
			t.Errorf("a font outside Base was embedded for %s", src)
		}
	}
	if err := os.WriteFile(dir+"/in.ttf", ttf, 0o644); err != nil {
		t.Fatal(err)
	}
	if out := render(`<style>@font-face { font-family: Allowed; src: url(in.ttf) } p { font-family: Allowed }</style><p>mono</p>`); !bytes.Contains(out, []byte("LiberationMono")) {
		t.Error("a font under Base was not embedded")
	}
}

// contentOf inflates the output's streams and joins them, for checks
// on drawing operators.
func contentOf(out []byte) string {
	var sb strings.Builder
	for _, m := range regexp.MustCompile(`(?s)stream\n(.*?)\nendstream`).FindAllSubmatch(out, -1) {
		r, err := zlib.NewReader(bytes.NewReader(m[1]))
		if err != nil {
			sb.Write(m[1])
			continue
		}
		b, _ := io.ReadAll(r)
		sb.Write(b)
	}
	return sb.String()
}

// TestRenderImageFormats checks that WebP and BMP images are decoded
// and embedded like PNGs.
func TestRenderImageFormats(t *testing.T) {
	webp := "data:image/webp;base64,UklGRjwAAABXRUJQVlA4IDAAAADQAQCdASoCAAIAAgA0JaACdLoB+AADsAD+8MQL/yC5YXXI1/8gP+QH/ID/+PIAAAA="
	bmp := "data:image/bmp;base64,Qk2aAAAAAAAAAIoAAAB8AAAAAgAAAAIAAAABABgAAAAAABAAAAAAAAAAAAAAAAAAAAAAAAAAAAD/AAD/AAD/AAAAAAAA/0JHUnOPwvUoUbgeFR6F6wEzMzMTZmZmJmZmZgaZmZkJPQrXAyhcjzIAAAAAAAAAAAAAAAAEAAAAAAAAAAAAAAAAAAAA/wAA/wAAAAD/AAD/AAAAAA=="
	out, err := amate.Render(context.Background(), []byte(`<img src="`+webp+`" width="20" height="20"><img src="`+bmp+`" width="20" height="20">`),
		amate.Options{Fetch: offline, CacheDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if n := bytes.Count(out, []byte("/Subtype /Image")); n != 2 {
		t.Errorf("%d images embedded, want 2 (WebP and BMP)", n)
	}
}

// TestRenderHeadMetadata checks that the head's author, keywords and
// generator reach the PDF, as the reference writes them, and that the
// options win when set.
func TestRenderHeadMetadata(t *testing.T) {
	src := []byte(`<html><head><title>Invoice INV-7</title><meta name="author" content="Acme S.L."><meta name="keywords" content="invoice, acme"><meta name="generator" content="gobl.html"></head><body>x</body></html>`)
	out, err := amate.Render(context.Background(), src, amate.Options{Fetch: offline, CacheDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"/Title (Invoice INV-7)", "/Author (Acme S.L.)", "/Keywords (invoice, acme)", "/Creator (gobl.html)"} {
		if !bytes.Contains(out, []byte(want)) {
			t.Errorf("output lacks %s", want)
		}
	}
	out, err = amate.Render(context.Background(), src, amate.Options{Fetch: offline, CacheDir: t.TempDir(), Creator: "invopop.com", Title: "Other"})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(out, []byte("/Creator (invopop.com)")) || !bytes.Contains(out, []byte("/Title (Other)")) {
		t.Error("the options did not override the head")
	}
}

// TestRenderLinksAndBookmarks checks that headings make the outline,
// ids are destinations and anchor links reach them, as the reference
// writes by default; bookmark-level and bookmark-label steer it.
func TestRenderLinksAndBookmarks(t *testing.T) {
	src := `<style>h3 { bookmark-level: none } .lbl { bookmark-level: 2; bookmark-label: "Custom" } @page { size: 200pt 200pt }</style>
<h1 id="top">Heading <em>one</em></h1><p>See <a href="#second">section two</a> and <a href="#nowhere">nothing</a>.</p>
<h2 id="second" style="margin-top: 300pt">Heading two</h2><h3>Not listed</h3><div class="lbl">Text</div>`
	out, err := amate.Render(context.Background(), []byte(src), amate.Options{Fetch: offline, CacheDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"/Type /Outlines", "/Title (Heading one)", "/Title (Heading two)", "/Title (Custom)", "/Count 3"} {
		if !bytes.Contains(out, []byte(want)) {
			t.Errorf("output lacks %s", want)
		}
	}
	if bytes.Contains(out, []byte("/Title (Not listed)")) {
		t.Error("bookmark-level: none still made a bookmark")
	}
	// Two link annotations: one with a destination on the second page,
	// one without.
	links := regexp.MustCompile(`/Subtype /Link [^>]*`).FindAll(out, -1)
	if len(links) != 2 {
		t.Fatalf("%d links, want 2", len(links))
	}
	if !bytes.Contains(links[0], []byte("/Dest [")) || bytes.Contains(links[1], []byte("/Dest [")) {
		t.Errorf("destinations: %s | %s", links[0], links[1])
	}
	if !regexp.MustCompile(`/Type /Page /Parent \d+ 0 R /MediaBox \[0 0 200 200\]`).Match(out) || bytes.Count(out, []byte("/Type /Page ")) < 2 {
		t.Error("expected two small pages")
	}
}

// TestRenderSignatureFields checks a pdf-signature input that pdf-form enables becomes an empty signature field the size the stylesheet gives it.
func TestRenderSignatureFields(t *testing.T) {
	src := `<style>@page { size: 200pt 200pt; margin: 0 } body { margin: 0 } input { width: 100pt; height: 50pt; border: none; padding: 0; pdf-form: enable } .off { pdf-form: auto }</style>
<input type="pdf-signature"><br><input type="pdf-signature"><br><input class="off" type="pdf-signature">`
	out, err := amate.Render(context.Background(), []byte(src), amate.Options{Fetch: offline, CacheDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	fields := regexp.MustCompile(`/Subtype /Widget /FT /Sig /T \((\w+)\) [^>]*/Rect \[([\d. ]+)\]`).FindAllSubmatch(out, -1)
	if len(fields) != 2 {
		t.Fatalf("%d signature fields, want 2", len(fields))
	}
	if string(fields[0][1]) != "Signature1" || string(fields[1][1]) != "Signature2" {
		t.Errorf("names %s and %s, want Signature1 and Signature2", fields[0][1], fields[1][1])
	}
	if string(fields[0][2]) != "0 150 100 200" {
		t.Errorf("first field at [%s], want [0 150 100 200]", fields[0][2])
	}
	if !regexp.MustCompile(`/AcroForm << /Fields \[\d+ 0 R \d+ 0 R\] >>`).Match(out) {
		t.Error("catalog lacks the form with both fields")
	}
}

// TestRenderSignatureFieldsLayered checks a signature field follows its input under a transform, and is kept under opacity.
func TestRenderSignatureFieldsLayered(t *testing.T) {
	src := `<style>@page { size: 200pt 200pt; margin: 0 } body { margin: 0 } input { width: 100pt; height: 50pt; border: none; padding: 0; pdf-form: enable }</style>
<div style="transform: translate(20pt, 30pt)"><input type="pdf-signature"></div><div style="opacity: .5"><input type="pdf-signature"></div>`
	out, err := amate.Render(context.Background(), []byte(src), amate.Options{Fetch: offline, CacheDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	fields := regexp.MustCompile(`/Subtype /Widget /FT /Sig [^>]*/Rect \[([\d. ]+)\]`).FindAllSubmatch(out, -1)
	if len(fields) != 2 {
		t.Fatalf("%d signature fields, want 2", len(fields))
	}
	if string(fields[0][1]) != "20 120 120 170" {
		t.Errorf("moved field at [%s], want [20 120 120 170]", fields[0][1])
	}
}

// TestRenderAnnotationsWithMarks checks fields and links move with the page content into the room printer's marks add.
func TestRenderAnnotationsWithMarks(t *testing.T) {
	src := `<style>@page { size: 200pt 200pt; margin: 0; marks: crop } body { margin: 0 } input, a { display: block; width: 100pt; height: 50pt; border: none; padding: 0; pdf-form: enable }</style>
<input type="pdf-signature"><input value="x"><a href="https://example.com"></a>`
	out, err := amate.Render(context.Background(), []byte(src), amate.Options{Fetch: offline, CacheDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`/FT /Sig [^>]*/Rect \[54 213 154 263\]`, `/FT /Tx [^>]*/Rect \[54 163 154 213\]`, `/Subtype /Link [^>]*/Rect \[54 113 154 163\]`} {
		if !regexp.MustCompile(want).Match(out) {
			t.Errorf("no annotation matching %s", want)
		}
	}
}

// TestRenderTextFields checks a text input that pdf-form enables becomes a text field with its value, length, alignment, font and underline, drawn in its appearance only, and that a PDF/A document keeps it drawn on the page.
func TestRenderTextFields(t *testing.T) {
	src := `<style>@page { size: 200pt 200pt; margin: 0 } body { margin: 0; font-family: serif; font-size: 10pt }
input { pdf-form: enable; width: 60pt; border: none; border-bottom: 1pt solid black; text-align: center }</style>
<input value="04" maxlength="2"> <input name="city" value="Madrid" style="pdf-form: auto">`
	out, err := amate.Render(context.Background(), []byte(src), amate.Options{Fetch: offline, CacheDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	fields := regexp.MustCompile(`/FT /Tx [^\n]*`).FindAll(out, -1)
	if len(fields) != 1 {
		t.Fatalf("%d text fields, want 1", len(fields))
	}
	for _, want := range []string{"/T (Text1)", "/V (04)", "/DA (/TiRo 10 Tf 0 0 0 rg)", "/Q 1", "/MaxLen 2", "/S /U"} {
		if !bytes.Contains(fields[0], []byte(want)) {
			t.Errorf("field lacks %s: %s", want, fields[0])
		}
	}
	if !regexp.MustCompile(`/DR << /Font << /TiRo \d+ 0 R >> >>`).Match(out) {
		t.Error("form lacks the font the default appearance names")
	}
	tagged, err := amate.Render(context.Background(), []byte(src), amate.Options{Fetch: offline, CacheDir: t.TempDir(), PDFProfile: "PDF/A-3a"})
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(tagged, []byte("/FT /Tx")) {
		t.Error("a tagged document made a text field")
	}
	archived, err := amate.Render(context.Background(), []byte(src), amate.Options{Fetch: offline, CacheDir: t.TempDir(), PDFProfile: "PDF/A-3b"})
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(archived, []byte("/FT /Tx")) {
		t.Error("a PDF/A document made a text field with an unembedded font")
	}
}

// TestRenderTextFieldBorders checks a field only names a border a viewer can redraw as drawn: four sides alike, or a solid bottom alone.
func TestRenderTextFieldBorders(t *testing.T) {
	src := `<style>@page { size: 200pt 200pt; margin: 0 } body { margin: 0; font-size: 10pt } input { pdf-form: enable; width: 60pt; border: none }</style>
<input style="border: 1pt solid black"><br><input style="border: 2pt dashed black"><br><input style="border: 1pt dotted black"><br>
<input style="border-bottom: 1pt dotted black"><br><input style="border: 1pt solid black; border-bottom: 3pt solid red"><br><input style="border: 1pt double black">`
	out, err := amate.Render(context.Background(), []byte(src), amate.Options{Fetch: offline, CacheDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	fields := regexp.MustCompile(`/FT /Tx [^\n]*`).FindAll(out, -1)
	if len(fields) != 6 {
		t.Fatalf("%d text fields, want 6", len(fields))
	}
	for i, want := range []string{"/W 1 /S /S >>", "/W 2 /S /D /D [6 6] >>", "/W 1 /S /D /D [1 1] >>", "", "", ""} {
		if want == "" && bytes.Contains(fields[i], []byte("/BS")) {
			t.Errorf("field %d names a border it cannot redraw: %s", i, fields[i])
		}
		if !bytes.Contains(fields[i], []byte(want)) {
			t.Errorf("field %d lacks %s: %s", i, want, fields[i])
		}
	}
}

// TestRenderTextFieldsLayered checks an input under a transform or opacity stays drawn on the page, and that start and end alignment follow the direction.
func TestRenderTextFieldsLayered(t *testing.T) {
	src := `<style>@page { size: 200pt 200pt; margin: 0 } body { margin: 0; font-size: 10pt } input { pdf-form: enable; width: 60pt; border: none }</style>
<div style="transform: rotate(10deg)"><input value="a"></div><div style="opacity: .5"><input value="b"></div>
<input value="c" dir="rtl" style="text-align: start"><input value="d" dir="rtl" style="text-align: end">`
	out, err := amate.Render(context.Background(), []byte(src), amate.Options{Fetch: offline, CacheDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	fields := regexp.MustCompile(`/FT /Tx [^\n]*`).FindAll(out, -1)
	if len(fields) != 2 {
		t.Fatalf("%d text fields, want 2", len(fields))
	}
	for i, want := range []string{"/V (c)", "/V (d)"} {
		if !bytes.Contains(fields[i], []byte(want)) {
			t.Errorf("field %d lacks %s: %s", i, want, fields[i])
		}
	}
	if !bytes.Contains(fields[0], []byte("/Q 2")) || !bytes.Contains(fields[1], []byte("/Q 0")) {
		t.Errorf("rtl start and end align right and left: %s / %s", fields[0], fields[1])
	}
}

// TestRenderInlineSVG checks that an svg element in the document is
// drawn as vector graphics, inline and as a block, sized by its
// attributes.
func TestRenderInlineSVG(t *testing.T) {
	src := `<p>Before <svg width="24" height="24" viewBox="0 0 10 10"><circle cx="5" cy="5" r="4" fill="#ff0000"/></svg> after.</p>
<div><svg xmlns="http://www.w3.org/2000/svg" width="120" height="40"><rect width="120" height="40" fill="#0000ff"/><text x="10" y="26" fill="#fff" font-size="16">Logo</text></svg></div>`
	out, err := amate.Render(context.Background(), []byte(src), amate.Options{Fetch: offline, CacheDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	content := contentOf(out)
	if !strings.Contains(content, "1 0 0 rg") || !regexp.MustCompile(`(?m) c$`).MatchString(content) {
		t.Error("the inline circle was not drawn as a red curve")
	}
	if !strings.Contains(content, "0 0 1 rg") || !regexp.MustCompile(`(?m)^\d[\d.]* \d[\d.]* 90 30 re$`).MatchString(content) {
		t.Errorf("the block svg's 120x40 px rectangle (90x30 pt) was not drawn")
	}
	if bytes.Contains(out, []byte("/Subtype /Image")) {
		t.Error("an inline svg must not be rasterised")
	}
}

// TestRenderRecovers checks that a panic met while rendering (here in
// the caller's Fetch) comes back as an error carrying the stack, not
// as a crash of the process.
func TestRenderRecovers(t *testing.T) {
	boom := func(context.Context, string) ([]byte, error) { panic("boom") }
	_, err := amate.Render(context.Background(), []byte(`<link rel="stylesheet" href="https://example.com/a.css"><p>x</p>`), amate.Options{Fetch: boom, CacheDir: t.TempDir()})
	if err == nil || !strings.Contains(err.Error(), "internal error: panic: boom") || !strings.Contains(err.Error(), "amate_test.go") {
		t.Fatalf("got %v", err)
	}
}

// volatile matches what legitimately differs between two renders of
// the same document: the dates and the file identifier made from them.
var volatile = regexp.MustCompile(`\(D:\d{14}[^)]*\)|/ID \[<[0-9a-f]+> <[0-9a-f]+>\]|\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}[^<"]*`)

// TestRenderConcurrent renders the fixtures on many goroutines at once,
// with scripting and the hybrid profile, as a service does, and checks
// that every result equals a render of the same document on its own.
func TestRenderConcurrent(t *testing.T) {
	files, err := filepath.Glob("testdata/*.html")
	if err != nil || len(files) == 0 {
		t.Fatal("no fixtures", err)
	}
	opts := amate.Options{Fetch: offline, CacheDir: t.TempDir(), Scripting: true, PDFProfile: "PDF/A-3b"}
	type doc struct {
		name      string
		src, want []byte
	}
	var docs []doc
	for _, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		out, err := amate.Render(context.Background(), src, opts)
		if err != nil {
			t.Fatal(f, err)
		}
		docs = append(docs, doc{f, src, volatile.ReplaceAll(out, nil)})
	}
	const rounds = 4
	var wg sync.WaitGroup
	errs := make(chan error, rounds*len(docs))
	for range rounds {
		for _, d := range docs {
			wg.Add(1)
			go func() {
				defer wg.Done()
				out, err := amate.Render(context.Background(), d.src, opts)
				if err != nil {
					errs <- fmt.Errorf("%s: %w", d.name, err)
				} else if !bytes.Equal(volatile.ReplaceAll(out, nil), d.want) {
					errs <- fmt.Errorf("%s: a concurrent render differs from the serial one", d.name)
				}
			}()
		}
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

// FuzzRender feeds Render arbitrary documents, offline and without
// scripting, to shake panics and hangs out of the parsers, the layout
// and the writer; the fixtures and a few snippets seed it. A recovered
// panic (an "internal error") counts as a failure, so the fuzzer sees
// what Render would otherwise contain. Run it with
// go test -fuzz=FuzzRender -fuzztime=10m .
func FuzzRender(f *testing.F) {
	files, _ := filepath.Glob("testdata/*.html")
	for _, name := range files {
		if src, err := os.ReadFile(name); err == nil {
			f.Add(src)
		}
	}
	for _, s := range []string{
		`<p>Crème brûlée</p>`,
		`<table border=1><caption>c</caption><thead><tr><th colspan=2>h</thead><tr><td rowspan=3>a<td>b<tr><td>c<tfoot><tr><td>f</table>`,
		`<style>@page { size: A5; margin: 1cm; @top-center { content: "x" counter(page) } } p::after { content: counter(pages) } h1 { string-set: t content() }</style><h1 id=t>t</h1><p>x</p>`,
		`<div style="display:flex;gap:1em;flex-wrap:wrap"><span style="flex:1">a</span><b style="order:-1">b</b></div><div style="display:grid;grid-template-columns:1fr 2fr;grid-auto-flow:dense">1<i style="grid-column:span 2">2</i></div>`,
		`<img src="data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' width='10' height='10'%3E%3Ccircle r='5'/%3E%3C/svg%3E"><svg width="20" height="10"><rect width="20" height="10"/></svg>`,
		`<ol start=3 reversed><li>a<ul><li>b</ul></ol><h2 id=a>t</h2><a href="#a">x</a><p style="columns:2;column-rule:1px solid">y y y y y y y y y</p><aside style="float:left;width:50%">f</aside>`,
		`<p style="font-feature-settings:'smcp';font-variant:small-caps;hyphens:auto;text-align:justify;direction:rtl" lang=ar>مرحبا hello</p><p>x<sup>2</sup><span class=fn style="float:footnote">note</span></p>`,
		`<style>p{background:linear-gradient(red,blue);box-shadow:0 0 5px #000 inset;border-radius:50%;transform:rotate(3deg)}</style><p>x</p><input type=checkbox checked><select><option>o</select><textarea>t</textarea>`,
		`<meta charset=iso-8859-1><base href="x/"><link rel=stylesheet href="s.css"><p style="width:min(100%,10em);margin:calc(1em + 2px)">\xE9</p><!-- c --><![CDATA[x]]><?pi?>`,
		`<table style="width:100%"><colgroup><col width=50%><col></colgroup><tr><td style="break-inside:avoid">` + strings.Repeat("<p>r</p>", 40) + `</table>`,
	} {
		f.Add([]byte(s))
	}
	cache := f.TempDir()
	f.Fuzz(func(t *testing.T, src []byte) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		out, err := amate.Render(ctx, src, amate.Options{Fetch: offline, CacheDir: cache})
		if err != nil {
			if strings.Contains(err.Error(), "internal error") {
				t.Fatal(err)
			}
			return
		}
		if !bytes.HasPrefix(out, []byte("%PDF-")) {
			t.Fatalf("no PDF header: %q", out[:min(len(out), 8)])
		}
	})
}
