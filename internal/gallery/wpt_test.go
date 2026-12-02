package gallery

import (
	"context"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestParseFuzzy(t *testing.T) {
	cases := []struct {
		in           string
		diff, pixels int
	}{
		{"maxDifference=0-2;totalPixels=0-300", 2, 300},
		{"0-2;0-300", 2, 300},
		{"2;300", 2, 300},
		{"ref.html:maxDifference=1;totalPixels=5-10", 1, 10},
		{"nonsense", 0, 0},
		{"", 0, 0},
	}
	for _, c := range cases {
		d, p := parseFuzzy(c.in)
		if d != c.diff || p != c.pixels {
			t.Errorf("parseFuzzy(%q) = %d, %d; want %d, %d", c.in, d, p, c.diff, c.pixels)
		}
	}
}

func TestResolveTestRef(t *testing.T) {
	cases := []struct{ test, href, want string }{
		{"css/css-page/a.html", "a-ref.html", "css/css-page/a-ref.html"},
		{"css/css-page/sub/a.html", "../../reference/x.html", "css/reference/x.html"},
		{"css/css-page/a.html", "/css/reference/x.html?y#z", "css/reference/x.html"},
		{"css/a.html", "../../../etc/passwd", "etc/passwd"},
		{"css/a.html", "about:blank", "about:blank"},
	}
	for _, c := range cases {
		if got := resolveTestRef(c.test, c.href); got != c.want {
			t.Errorf("resolveTestRef(%q, %q) = %q; want %q", c.test, c.href, got, c.want)
		}
	}
}

func TestParseTest(t *testing.T) {
	src := `<!doctype html><link rel="match" href="a-ref.html"><link rel=mismatch href="/css/reference/b.html">
<meta name="fuzzy" content="0-3;0-40"><p>x`
	got := parseTest("css/css-page/a.html", []byte(src))
	want := &wptTest{path: "css/css-page/a.html", kind: kindReftest,
		matches: []string{"css/css-page/a-ref.html"}, mismatches: []string{"css/reference/b.html"},
		maxDiff: 3, maxPixels: 40}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("parseTest = %+v; want %+v", got, want)
	}
	if k := parseTest("css/css-break/x-crash.html", []byte("<p>x")).kind; k != kindCrash {
		t.Errorf("crash test kind %q", k)
	}
	if k := parseTest("css/css-multicol/crashtests/x.html", []byte("<p>x")).kind; k != kindCrash {
		t.Errorf("crashtests folder kind %q", k)
	}
	if k := parseTest("css/css-break/x.html", []byte("<p>x")).kind; k != kindVisual {
		t.Errorf("visual test kind %q", k)
	}
}

func TestWPTTests(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"css/css-page/a.html":           `<link rel="match" href="a-ref.html">`,
		"css/css-page/a-ref.html":       `<p>`,
		"css/css-page/b.html":           `<link rel="match" href="c.html">`,
		"css/css-page/c.html":           `<p>`, // a reference by use, not by name
		"css/css-page/d-manual.html":    `<p>`,
		"css/css-page/support/e.html":   `<p>`,
		"css/css-page/f-crash.html":     `<p>`,
		"css/css-page/notes.txt":        ``,
		"css/reference/ref-filled.html": `<p>`,
	}
	for name, body := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	tests, err := wptTests(root)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, x := range tests {
		got = append(got, x.path+" "+x.kind)
	}
	want := []string{"css/css-page/a.html reftest", "css/css-page/b.html reftest", "css/css-page/f-crash.html crashtest"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("tests = %q; want %q", got, want)
	}
}

func TestWPTFetch(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "fonts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "fonts", "ahem.css"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	fetch := wptFetch(root)
	ctx := context.Background()
	if b, err := fetch(ctx, "http://web-platform.test/fonts/ahem.css"); err != nil || string(b) != "x" {
		t.Errorf("fetch = %q, %v", b, err)
	}
	if _, err := fetch(ctx, "http://www1.web-platform.test/fonts/ahem.css"); err != nil {
		t.Errorf("subdomain: %v", err)
	}
	if _, err := fetch(ctx, "https://example.com/fonts/ahem.css"); err == nil {
		t.Error("another host was fetched")
	}
	if _, err := fetch(ctx, "http://web-platform.test/../../etc/passwd"); err == nil {
		t.Error("a path outside the root was read")
	}
}

func TestComparePages(t *testing.T) {
	page := func(c color.Color) image.Image {
		img := image.NewRGBA(image.Rect(0, 0, 4, 4))
		for y := 0; y < 4; y++ {
			for x := 0; x < 4; x++ {
				img.Set(x, y, c)
			}
		}
		return img
	}
	white, grey := page(color.White), page(color.RGBA{250, 250, 250, 255})
	if d := comparePages([]image.Image{white}, []image.Image{white}, 0, 0); d != "" {
		t.Errorf("same pages differ: %s", d)
	}
	if d := comparePages([]image.Image{white}, []image.Image{grey}, 0, 0); d == "" {
		t.Error("different pages match")
	}
	if d := comparePages([]image.Image{white}, []image.Image{grey}, 5, 16); d != "" {
		t.Errorf("fuzzy tolerance not applied: %s", d)
	}
	if d := comparePages([]image.Image{white}, []image.Image{white, white}, 0, 0); d == "" {
		t.Error("page counts not compared")
	}
}
