package merino_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"regexp"
	"testing"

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
