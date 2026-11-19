package gallery

import (
	"image"
	"image/color"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestGalleryDocs(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"a.html", "b.png", "results.tsv", "set/index.html", "set/style.css", "empty/x.css"} {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	docs, err := galleryDocs(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := []galleryDoc{
		{name: "a", path: filepath.Join(dir, "a.html")},
		{name: "set", path: filepath.Join(dir, "set", "index.html")},
	}
	if !reflect.DeepEqual(docs, want) {
		t.Errorf("docs = %+v; want %+v", docs, want)
	}
}

func TestSheet(t *testing.T) {
	a := image.NewRGBA(image.Rect(0, 0, 10, 20))
	b := image.NewRGBA(image.Rect(0, 0, 30, 15))
	for y := 0; y < 20; y++ {
		for x := 0; x < 10; x++ {
			a.Set(x, y, color.Black)
		}
	}
	s := sheet([]image.Image{a, b})
	if got, want := s.Bounds().Size(), image.Pt(3*sheetGap+40, 2*sheetGap+20); got != want {
		t.Errorf("sheet size %v; want %v", got, want)
	}
	if r, _, _, _ := s.At(sheetGap, sheetGap).RGBA(); r != 0 {
		t.Error("first page not drawn at the gap")
	}
	if r, _, _, _ := s.At(0, 0).RGBA(); r>>8 != 0xdd {
		t.Error("ground is not grey")
	}
}

func TestParallel(t *testing.T) {
	seen := make([]int, 50)
	parallel(4, len(seen), func(i int) { seen[i]++ })
	for i, n := range seen {
		if n != 1 {
			t.Fatalf("job %d ran %d times", i, n)
		}
	}
}

func TestXHTMLToHTML(t *testing.T) {
	in := `<style><![CDATA[ div { color: green } ]]></style><div class="a"/><br/><p />`
	want := `<style> div { color: green } </style><div class="a"></div><br/><p></p>`
	if got := string(xhtmlToHTML([]byte(in))); got != want {
		t.Errorf("xhtmlToHTML = %q; want %q", got, want)
	}
}
