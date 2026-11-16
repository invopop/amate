// Package svg reads SVG images: their intrinsic size, a parsed form that
// paints as vector paths into a PDF page (Parse, Image.Paint), and a
// bitmap fallback (Rasterize).
package svg

import (
	"bytes"
	"fmt"
	"image"
	"regexp"
	"strconv"
	"strings"

	"github.com/srwiley/oksvg"
	"github.com/srwiley/rasterx"
)

// Rasterize renders the SVG into a w×h RGBA image.
func Rasterize(data []byte, w, h int) (img image.Image, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("svg: %v", r)
		}
	}()
	icon, err := oksvg.ReadIconStream(bytes.NewReader(data), oksvg.WarnErrorMode)
	if err != nil {
		return nil, err
	}
	icon.SetTarget(0, 0, float64(w), float64(h))
	rgba := image.NewRGBA(image.Rect(0, 0, w, h))
	scanner := rasterx.NewScannerGV(w, h, rgba, rgba.Bounds())
	raster := rasterx.NewDasher(w, h, scanner)
	icon.Draw(raster, 1.0)
	return rgba, nil
}

var (
	svgTag = regexp.MustCompile(`(?is)<svg\b[^>]*>`)
	attrRe = regexp.MustCompile(`(?i)\b(width|height|viewBox)\s*=\s*["']([^"']*)["']`)
	unitRe = regexp.MustCompile(`^\s*([0-9.]+)\s*([a-z%]*)\s*$`)
)

// Size returns the intrinsic size in points: width/height attributes
// (CSS px when unitless), falling back to the viewBox.
func Size(data []byte) (w, h float64, ok bool) {
	tag := svgTag.Find(data)
	if tag == nil {
		return 0, 0, false
	}
	var vb []float64
	for _, m := range attrRe.FindAllSubmatch(tag, -1) {
		name := strings.ToLower(string(m[1]))
		val := string(m[2])
		switch name {
		case "width":
			w = length(val)
		case "height":
			h = length(val)
		case "viewbox":
			for _, f := range strings.FieldsFunc(val, func(r rune) bool { return r == ' ' || r == ',' }) {
				v, err := strconv.ParseFloat(f, 64)
				if err == nil {
					vb = append(vb, v)
				}
			}
		}
	}
	if len(vb) == 4 && vb[2] > 0 && vb[3] > 0 {
		switch {
		case w > 0 && h == 0:
			h = w * vb[3] / vb[2]
		case h > 0 && w == 0:
			w = h * vb[2] / vb[3]
		case w == 0 && h == 0:
			w, h = vb[2]*0.75, vb[3]*0.75
		}
	}
	return w, h, w > 0 && h > 0
}

func length(s string) float64 {
	m := unitRe.FindStringSubmatch(s)
	if m == nil {
		return 0
	}
	v, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		return 0
	}
	switch strings.ToLower(m[2]) {
	case "", "px":
		return v * 0.75
	case "pt":
		return v
	case "mm":
		return v * 72 / 25.4
	case "cm":
		return v * 72 / 2.54
	case "in":
		return v * 72
	case "pc":
		return v * 12
	case "%":
		return 0
	}
	return v * 0.75
}
