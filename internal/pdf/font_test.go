package pdf

import (
	"regexp"
	"strings"
	"testing"
)

// TestNotdefKeepsText checks that characters no font covers, drawn with
// glyph 0, each get a code of their own whose ToUnicode entry is the
// character, so the text survives extraction, while a real glyph keeps
// one code.
func TestNotdefKeepsText(t *testing.T) {
	face := bundledFace(t, "Liberation Sans", 400)
	a, _ := face.GoFace().NominalGlyph('a')
	out := writeDoc(t, Options{CreationDate: testDate}, func(d *Document) {
		p := d.AddPage(200, 100)
		p.Glyphs(face, 10, Color{A: 1}, []PlacedGlyph{
			{GID: 0, X: 10, Y: 50, Text: "🎉"}, {GID: uint32(a), X: 20, Y: 50, Text: "a"},
			{GID: 0, X: 30, Y: 50, Text: "☕"}, {GID: 0, X: 40, Y: 50, Text: "🎉"}, {GID: uint32(a), X: 50, Y: 50, Text: "a"},
		}, 0)
	})
	tj := regexp.MustCompile(`(?s)BT(.*?)ET`).FindStringSubmatch(out)
	if tj == nil {
		t.Fatal("no text object")
	}
	codes := strings.Join(regexp.MustCompile(`<([0-9A-F]+)>`).FindAllString(tj[1], -1), "")
	if strings.ReplaceAll(strings.ReplaceAll(codes, "<", ""), ">", "") != "00010002000300010002" {
		t.Errorf("codes not assigned per character: %s", codes)
	}
	for _, want := range []string{"<0001> <D83CDF89>", "<0002> <0061>", "<0003> <2615>"} {
		if !strings.Contains(out, want) {
			t.Errorf("ToUnicode lacks %s", want)
		}
	}
}
