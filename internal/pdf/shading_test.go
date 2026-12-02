package pdf

import (
	"regexp"
	"strings"
	"testing"
)

func TestFillShading(t *testing.T) {
	red, blue, green := Color{R: 1, A: 1}, Color{B: 1, A: 1}, Color{G: 1, A: 1}
	out := writeDoc(t, Options{CreationDate: testDate}, func(d *Document) {
		p := d.AddPage(200, 100)
		p.FillShading(10, 10, 100, 50, [4]float64{}, Shading{X0: 10, Y0: 35, X1: 110, Y1: 35, Stops: []ShadingStop{{0, red}, {1, blue}}})
		p.FillShading(10, 60, 100, 30, [4]float64{5, 5, 5, 5}, Shading{Radial: true, X0: 60, Y0: 75, R: 40, ScaleY: 0.5,
			Stops: []ShadingStop{{0.2, red}, {0.5, green}, {0.5, blue}}})
	})
	for _, want := range []string{
		"/ShadingType 2 /ColorSpace /DeviceRGB /Coords [10 35 110 35] /Function << /FunctionType 2 /Domain [0 1] /C0 [1 0 0] /C1 [0 0 1] /N 1 >> /Extend [true true]",
		"/ShadingType 3 /ColorSpace /DeviceRGB /Coords [60 75 0 60 75 40]",
		"/FunctionType 3 /Domain [0 1] /Functions [",
		"/Shading << /Sh",
		" sh\n",
		"1 0 0 0.5 0 37.5 cm", // the ellipse: scaled about the centre
		"10 10 100 50 re W n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %s", want)
		}
	}
	// The stitching function pads the first stop back to 0, keeps the
	// hard stop's bounds increasing and ends at 1.
	fn := regexp.MustCompile(`/Bounds \[([^\]]*)\]`).FindStringSubmatch(out)
	if fn == nil {
		t.Fatal("no stitching function")
	}
	if fn[1] != "0.2 0.5 0.501" {
		t.Errorf("bounds %q", fn[1])
	}
	if !strings.Contains(out, "/C0 [1 0 0] /C1 [1 0 0]") {
		t.Error("no constant segment before the first stop")
	}
}

func TestClipOutsideRoundedRect(t *testing.T) {
	out := writeDoc(t, Options{CreationDate: testDate}, func(d *Document) {
		p := d.AddPage(200, 100)
		p.ClipOutsideRoundedRect(10, 10, 50, 20, [4]float64{}, 5)
		p.FillRect(0, 0, 200, 100, Color{A: 1})
	})
	if !strings.Contains(out, "5 5 60 30 re\n10 10 50 20 re\nW* n\n") {
		t.Error("the clip is not the page minus the rectangle, even-odd")
	}
}
