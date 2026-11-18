package text

import (
	"os"
	"path/filepath"
	"strings"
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
	fb := f.Fallback('ع', []string{"sans-serif"}, 400, css.FontNormal)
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
	data, err := BundledFont("LiberationMono-Bold.ttf")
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

// FuzzAddFontFile feeds the font loader arbitrary files: TrueType,
// OpenType, WOFF and WOFF2 are parsed by the typesetting and font
// libraries, which must return errors on bad data, not panic. The
// bundled mono face seeds it, with whatever the font cache holds.
func FuzzAddFontFile(f *testing.F) {
	if ttf, err := BundledFont("LiberationMono-Regular.ttf"); err == nil {
		f.Add(ttf)
	}
	if dir, err := os.UserCacheDir(); err == nil {
		files, _ := filepath.Glob(filepath.Join(dir, "merino", "fonts", "*"))
		for i, name := range files {
			if i == 4 {
				break
			}
			if data, err := os.ReadFile(name); err == nil && len(data) < 1<<20 {
				f.Add(data)
			}
		}
	}
	f.Fuzz(func(_ *testing.T, data []byte) {
		fs := NewFonts(Options{})
		_ = fs.AddFontFile(data)
	})
}

// TestCheckTables checks that a font whose directory claims a table
// beyond the file is refused before the loader allocates it: one
// flipped byte in a table length, as fuzzing found, asked for 4 GB.
func TestCheckTables(t *testing.T) {
	ttf, err := BundledFont("LiberationMono-Regular.ttf")
	if err != nil {
		t.Fatal(err)
	}
	bad := append([]byte(nil), ttf...)
	bad[40] ^= 0xff // the high byte of the second table's length
	if err := NewFonts(Options{}).AddFontFile(bad); err == nil || !strings.Contains(err.Error(), "out of the file") {
		t.Errorf("a table beyond the file was accepted: %v", err)
	}
	if err := NewFonts(Options{}).AddFontFile(ttf); err != nil {
		t.Errorf("the sound font was refused: %v", err)
	}
	// WOFF files decode to what they claim, so the claim is bounded:
	// a header total of 4 GB, and a WOFF2 table of 2 GB (base 128).
	woff := make([]byte, 48)
	copy(woff, "wOFF\x00\x01\x00\x00")
	woff[12], woff[13] = 0, 0
	copy(woff[16:], "\xff\xff\xff\xff")
	woff2 := make([]byte, 48)
	copy(woff2, "wOF2\x00\x01\x00\x00")
	woff2[13] = 1                                                                 // one table
	woff2 = append(woff2, 0x3f, 'c', 'm', 'a', 'p', 0x88, 0x80, 0x80, 0x80, 0x00) // 2^31 bytes
	for _, c := range []struct {
		name string
		data []byte
	}{{"short", []byte("wOF2")}, {"woff total", woff}, {"woff2 table", woff2}} {
		if err := NewFonts(Options{}).AddFontFile(c.data); err == nil || strings.Contains(err.Error(), "unknown") {
			t.Errorf("%s: %v", c.name, err)
		} else if c.name != "short" && !strings.Contains(err.Error(), "more than") {
			t.Errorf("%s should be refused for its size, got %v", c.name, err)
		}
	}
}
