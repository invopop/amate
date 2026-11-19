package pdf

import (
	"strings"
	"testing"
)

// TestGroup checks a transparency group: its drawing goes into a form
// XObject with the page's resources, drawn once with the opacity.
func TestGroup(t *testing.T) {
	red := Color{R: 1, A: 1}
	out := writeDoc(t, Options{CreationDate: testDate}, func(d *Document) {
		p := d.AddPage(100, 100)
		p.FillRect(0, 0, 10, 10, red)
		p.BeginGroup(0.4)
		p.FillRect(5, 5, 10, 10, Color{G: 1, A: 1})
		p.FillRect(8, 8, 10, 10, Color{B: 1, A: 0.5})
		p.EndGroup()
		p.FillRect(20, 20, 10, 10, red)
	})
	for _, want := range []string{
		"/Subtype /Form", "/Group << /S /Transparency >>", "/BBox [",
		"/ca 0.4 /CA 0.4", "/ca 0.5 /CA 0.5",
		"/XObject << /Fm",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %s", want)
		}
	}
	page := out[strings.Index(out, "1 0 0 rg"):]
	page = page[:strings.Index(page, "endstream")]
	if strings.Contains(page, "0 1 0 rg") || !strings.Contains(page, " Do") {
		t.Errorf("page content does not draw the group as a form:\n%s", page)
	}
}

// TestGroupTagged checks that a tagged document scales the alpha of
// the group's drawing instead, keeping its marked content on the page.
func TestGroupTagged(t *testing.T) {
	out := writeDoc(t, Options{CreationDate: testDate, PDFA: "3A"}, func(d *Document) {
		p := d.AddPage(100, 100)
		p.BeginGroup(0.4)
		p.FillRect(5, 5, 10, 10, Color{G: 1, A: 0.5})
		p.EndGroup()
		p.FillRect(5, 5, 10, 10, Color{G: 1, A: 1})
	})
	if strings.Contains(out, "/Subtype /Form") {
		t.Error("tagged document holds a form")
	}
	for _, want := range []string{"/ca 0.2 /CA 0.2", "/ca 1 /CA 1"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %s", want)
		}
	}
}
