package text

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/invopop/merino/internal/css"
)

func TestSystemFallback(t *testing.T) {
	f := NewFonts(Options{SystemFonts: true})
	face := f.Match([]string{"sans-serif"}, 400, css.FontNormal)
	if face == nil {
		t.Skip("no system fonts")
	}
	t.Logf("sans-serif → %s %d (%d bytes)", face.Family, face.Weight, len(face.Data))
	if !face.HasGlyph('a') {
		t.Errorf("face has no 'a'")
	}
	fb := f.Fallback('ع', 400, css.FontNormal)
	if fb != nil {
		t.Logf("arabic fallback → %s", fb.Family)
	} else {
		t.Logf("no arabic fallback on this host")
	}
}

// TestAddFontDir registers the font files of a directory under the names
// they declare, so a document can ask for them by family.
func TestAddFontDir(t *testing.T) {
	dir := t.TempDir()
	data, err := bundledFS.ReadFile("fonts/LiberationMono-Bold.ttf")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "mono-bold.ttf"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("not a font"), 0o644); err != nil {
		t.Fatal(err)
	}
	f := NewFonts(Options{})
	n, err := f.AddFontDir(dir)
	if err != nil || n != 1 {
		t.Fatalf("AddFontDir: %d faces, %v; want 1 and no error", n, err)
	}
	lf := f.bestDeclared("Liberation Mono", 700, css.FontNormal, -1)
	if lf == nil || lf.decl.Weight[0] != 700 || lf.decl.Style != css.FontNormal {
		t.Fatalf("the file should be declared as Liberation Mono 700 normal, got %+v", lf)
	}
	if face := f.Match([]string{"Liberation Mono"}, 700, css.FontNormal); face == nil || face.Weight != 700 {
		t.Errorf("Match should find the registered face, got %+v", face)
	}
}

func TestDecodeDataURL(t *testing.T) {
	b, err := decodeDataURL("data:font/ttf,%00%01%00%00ab")
	if err != nil || string(b) != "\x00\x01\x00\x00ab" {
		t.Errorf("percent-encoded payload: %q %v", b, err)
	}
	b, err = decodeDataURL("data:font/ttf;BASE64,AAEAAA==")
	if err != nil || string(b) != "\x00\x01\x00\x00" {
		t.Errorf("base64 payload: %q %v", b, err)
	}
}
