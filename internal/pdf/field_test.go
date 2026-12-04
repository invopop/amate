package pdf

import (
	"strings"
	"testing"
)

// TestFieldDrawingLeavesThePage checks the drawing between BeginField and EndField moves into the appearance, which places it in its own box, and the page no longer draws it.
func TestFieldDrawingLeavesThePage(t *testing.T) {
	d := New(Options{CreationDate: testDate})
	p := d.AddPage(200, 200)
	p.BeginField()
	p.FillRect(10, 20, 30, 1, Color{R: 1, A: 1})
	data := p.EndField()
	if !strings.Contains(string(data), "10 20 30 1 re f") || !strings.Contains(string(data), "1 0 0 rg") {
		t.Errorf("drawing not collected with its colour: %q", data)
	}
	if strings.Contains(p.buf.String(), " re f") {
		t.Errorf("page still draws the field: %q", p.buf.String())
	}
	p.TextField(10, 20, 30, 1, 10, 20, TextField{Value: "x"}, data)
	p.writeAppearances("<< >>")
	ap := string(d.objs[p.appearances[0].obj-1])
	if !strings.Contains(ap, "/BBox [0 0 30 1]") {
		t.Errorf("appearance not in its own box: %q", ap)
	}
}
