package merino_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/invopop/merino"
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
			out, err := merino.Render(context.Background(), src, merino.Options{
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
	plain, err := merino.Render(context.Background(), src, merino.Options{Fetch: offline, CacheDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	scripted, err := merino.Render(context.Background(), src, merino.Options{Fetch: offline, CacheDir: t.TempDir(), Scripting: true})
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
	_, err := merino.Render(ctx, []byte("<p>hello</p>"), merino.Options{Fetch: offline, CacheDir: t.TempDir()})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

func TestRenderMalformed(t *testing.T) {
	// Garbage input must still produce a document, not a panic.
	src := bytes.Repeat([]byte("<<>>\x00\xff<td><tr>}{"), 200)
	out, err := merino.Render(context.Background(), src, merino.Options{Fetch: offline, CacheDir: t.TempDir()})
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
	out, err := merino.Render(context.Background(), []byte(`<style>div{width:100pt;height:100pt;background:url(`+png+`) no-repeat 10pt bottom}</style><div></div>`),
		merino.Options{Fetch: offline, CacheDir: t.TempDir()})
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
		_, err := merino.Render(ctx, []byte(sb.String()), merino.Options{Fetch: offline, CacheDir: t.TempDir()})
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
			if _, err := merino.Render(context.Background(), []byte(c.src), merino.Options{Fetch: offline, CacheDir: t.TempDir(), Debug: &dump}); err != nil {
				t.Fatal(err)
			}
			if s := dump.String(); !strings.Contains(s, "text Crème ") || !strings.Contains(s, "text brûlée ") {
				t.Errorf("the accents were not decoded; the fragment dump has no %q", "Crème brûlée")
			}
		})
	}
}
