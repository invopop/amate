package merino

import (
	"bytes"
	"testing"

	"golang.org/x/text/encoding/unicode"
)

// TestDecodeHTML checks the encoding sniffing: byte-order marks, meta
// charsets in both forms with the standard's aliases, unknown labels
// left to the UTF-8 check, and the windows-1252 fallback.
func TestDecodeHTML(t *testing.T) {
	utf16, err := unicode.UTF16(unicode.LittleEndian, unicode.ExpectBOM).NewEncoder().Bytes([]byte("<p>é</p>"))
	if err != nil {
		t.Fatal(err)
	}
	late := string(bytes.Repeat([]byte(" "), 2000)) + "<p>é</p>"
	for _, c := range []struct{ name, src, want string }{
		{"utf-8 bom", "\xEF\xBB\xBF<p>é</p>", "<p>é</p>"},
		{"utf-16le bom", string(utf16), "<p>é</p>"},
		{"meta charset", `<meta charset=" ISO-8859-15 "><p>` + "\xA4" + `</p>`, `<meta charset=" ISO-8859-15 "><p>€</p>`},
		{"http-equiv", `<meta http-equiv="Content-Type" content="text/html; charset=windows-1251"><p>` + "\xC0" + `</p>`, `<meta http-equiv="Content-Type" content="text/html; charset=windows-1251"><p>А</p>`},
		{"http-equiv quoted", `<meta content="text/html;charset='koi8-r'" http-equiv=content-type><p>` + "\xC1" + `</p>`, `<meta content="text/html;charset='koi8-r'" http-equiv=content-type><p>а</p>`},
		{"content without pragma", `<meta content="text/html; charset=windows-1251"><p>é</p>`, `<meta content="text/html; charset=windows-1251"><p>é</p>`},
		{"latin1 is windows-1252", `<meta charset=latin1><p>` + "\x80" + `</p>`, `<meta charset=latin1><p>€</p>`},
		{"meta utf-16 is utf-8", `<meta charset=utf-16><p>é</p>`, `<meta charset=utf-16><p>é</p>`},
		{"unknown label, valid utf-8", `<meta charset=shift_jis><p>é</p>`, `<meta charset=shift_jis><p>é</p>`},
		{"unknown label, invalid utf-8", `<meta charset=shift_jis><p>` + "\xE9" + `</p>`, `<meta charset=shift_jis><p>é</p>`},
		{"no meta, valid utf-8 after the first kilobyte", late, late},
		{"no meta, invalid utf-8", "<p>\xE9</p>", "<p>é</p>"},
		{"meta after the first kilobyte is ignored", string(bytes.Repeat([]byte(" "), 1024)) + `<meta charset=iso-8859-5><p>é</p>`, string(bytes.Repeat([]byte(" "), 1024)) + `<meta charset=iso-8859-5><p>é</p>`},
	} {
		if got := string(decodeHTML([]byte(c.src))); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

// FuzzDecodeHTML feeds the encoding sniffer arbitrary bytes.
func FuzzDecodeHTML(f *testing.F) {
	for _, s := range []string{"\xEF\xBB\xBF<p>", "\xFF\xFEx\x00", `<meta charset="iso-8859-15">\xA4`, `<meta http-equiv=content-type content="text/html; charset='koi8-r'">`, "<p>\xE9</p>", "<meta charset="} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(_ *testing.T, data []byte) {
		decodeHTML(data)
	})
}
