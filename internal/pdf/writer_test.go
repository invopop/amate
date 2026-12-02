package pdf

import (
	"bytes"
	"image"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// TestStreamedObjects checks a document written while it is drawn: the
// page body goes out when EndBody is called, images when they are added,
// the rest with Finish, and the cross-reference table points at every
// object wherever it landed.
func TestStreamedObjects(t *testing.T) {
	face := bundledFace(t, "Liberation Sans", 400)
	gid, _ := face.GoFace().NominalGlyph('a')
	var buf bytes.Buffer
	d := New(Options{CreationDate: testDate, Compress: false})
	d.StreamTo(&buf)
	p := d.AddPage(595, 842)
	p.Glyphs(face, 10, Color{A: 1}, []PlacedGlyph{{GID: uint32(gid), X: 50, Y: 100, Text: "a"}}, 0)
	p.EndBody()
	afterBody := buf.Len()
	if afterBody == 0 || !strings.Contains(buf.String(), "TJ") {
		t.Fatalf("the body was not written out at EndBody (%d bytes)", afterBody)
	}
	im := d.AddGoImage(image.NewRGBA(image.Rect(0, 0, 2, 2)))
	if buf.Len() == afterBody || im.obj == 0 || im.rgb != nil {
		t.Error("the image was not written out when added")
	}
	p.FillRect(10, 10, 20, 20, Color{R: 1, A: 1})
	if err := d.Finish(); err != nil {
		t.Fatal(err)
	}
	out := buf.String()

	// Two content streams: the body and what followed it.
	if !regexp.MustCompile(`/Contents \[\d+ 0 R \d+ 0 R\]`).MatchString(out) {
		t.Error("the page does not list the body and the extras streams")
	}
	// The glyph code is the subset's first glyph.
	if !strings.Contains(out, "<0001>") {
		t.Error("the glyph was not given code 1")
	}

	// Every xref entry points at its object.
	i := strings.LastIndex(out, "xref\n0 ")
	if i < 0 {
		t.Fatal("no xref")
	}
	lines := strings.Split(out[i:], "\n")
	n, _ := strconv.Atoi(strings.TrimPrefix(lines[1], "0 "))
	for k := 1; k < n; k++ {
		off, err := strconv.Atoi(strings.Fields(lines[2+k])[0])
		if err != nil {
			t.Fatalf("xref line %d: %q", k, lines[2+k])
		}
		if want := strconv.Itoa(k) + " 0 obj\n"; !strings.HasPrefix(out[off:], want) {
			t.Errorf("object %d: offset %d holds %q", k, off, out[off:min(off+12, len(out))])
		}
	}
	// startxref names the table.
	j := strings.LastIndex(out, "startxref\n")
	sx, _ := strconv.Atoi(strings.TrimSpace(strings.TrimSuffix(out[j+len("startxref\n"):], "%%EOF\n")))
	if sx != i {
		t.Errorf("startxref %d, table at %d", sx, i)
	}
}

// TestWriteMatchesStreaming checks that writing a document at the end and
// streaming it while drawing produce the same file.
func TestWriteMatchesStreaming(t *testing.T) {
	draw := func(d *Document) {
		p := d.AddPage(200, 100)
		p.FillRect(0, 0, 10, 10, Color{G: 1, A: 1})
		d.AddGoImage(image.NewRGBA(image.Rect(0, 0, 3, 3)))
	}
	a := New(Options{CreationDate: testDate})
	draw(a)
	var wa bytes.Buffer
	if err := a.Write(&wa); err != nil {
		t.Fatal(err)
	}
	b := New(Options{CreationDate: testDate})
	var wb bytes.Buffer
	b.StreamTo(&wb)
	draw(b)
	if err := b.Finish(); err != nil {
		t.Fatal(err)
	}
	if wa.Len() != wb.Len() || wa.Len() == 0 {
		t.Errorf("written %d bytes, streamed %d", wa.Len(), wb.Len())
	}
	if New(Options{}).Finish() == nil {
		t.Error("Finish before StreamTo should fail")
	}
}

// TestStreamOrder checks that a streamed document writes its objects in
// the order they were set, whatever order the compressions on other
// goroutines finish in, so a document renders to the same bytes every
// time: here page bodies of falling size, each followed by a link
// annotation set in between.
func TestStreamOrder(t *testing.T) {
	var buf bytes.Buffer
	d := New(Options{CreationDate: testDate, Compress: true})
	d.StreamTo(&buf)
	var want []int
	for i := range 6 {
		p := d.AddPage(200, 100)
		for j := range 3000 * (6 - i) {
			p.FillRect(float64(j%200), float64(j%100), 1, 1, Color{})
		}
		p.EndBody()
		p.Link(10, 10, 20, 10, "https://example.com")
		want = append(want, p.bodyObj, p.annots[len(p.annots)-1])
	}
	if err := d.Finish(); err != nil {
		t.Fatal(err)
	}
	var got []int
	for _, m := range regexp.MustCompile(`(?m)^(\d+) 0 obj`).FindAllStringSubmatch(buf.String(), -1) {
		n, _ := strconv.Atoi(m[1])
		got = append(got, n)
	}
	if len(got) < len(want) || !slices.Equal(got[:len(want)], want) {
		t.Errorf("objects written in order %v, want %v first", got, want)
	}
}
