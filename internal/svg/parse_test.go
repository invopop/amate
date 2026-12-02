package svg

import (
	"os"
	"testing"
)

// FuzzParse feeds the vector parser arbitrary documents, seeded with the
// logo fixture and a few small images; it must return an image or an
// error, never panic.
func FuzzParse(f *testing.F) {
	if logo, err := os.ReadFile("testdata/gobl-logo.svg"); err == nil {
		f.Add(logo)
	}
	for _, s := range []string{
		`<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"><rect width="10" height="10"/></svg>`,
		`<svg viewBox="0 0 100 50"><path d="M0 0 L100 50 Q50 0 0 50 C1 2 3 4 5 6 A5 5 0 1 1 10 10 z" fill="url(#g)"/><defs><linearGradient id="g"><stop offset="0" stop-color="red"/></linearGradient></defs></svg>`,
		`<svg><g transform="rotate(45) scale(2,3) translate(1)"><circle cx="5" cy="5" r="4" stroke="#000" stroke-width="2" stroke-dasharray="1 2"/><ellipse rx="1" ry="2"/><polyline points="0,0 1,1 2,0"/></g></svg>`,
		`<svg><text x="1" y="2" font-size="12">hi</text><use href="#x"/><image width="1" height="1" href="data:image/png;base64,AA=="/><clipPath id="c"><rect/></clipPath></svg>`,
		`<svg width="0" height="0" viewBox="0 0 0 0"><rect width="-1" height="1e400"/></svg>`,
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		img, err := Parse(data)
		if err == nil && img == nil {
			t.Fatal("no image and no error")
		}
		Size(data)
	})
}
