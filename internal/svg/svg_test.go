package svg

import (
	"os"
	"testing"
)

// FuzzRasterize feeds the raster fallback arbitrary documents; it
// recovers the rasteriser's own panics into errors, so the target
// checks that nothing escapes.
func FuzzRasterize(f *testing.F) {
	if logo, err := os.ReadFile("testdata/gobl-logo.svg"); err == nil {
		f.Add(logo)
	}
	f.Add([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="10" height="10"><filter id="f"><feGaussianBlur stdDeviation="2"/></filter><rect width="10" height="10" filter="url(#f)"/></svg>`))
	f.Add([]byte(`<svg viewBox="0 0 1 1"><mask id="m"><rect/></mask><g mask="url(#m)" opacity="0.5"><path d="M0 0 1 1"/></g></svg>`))
	f.Fuzz(func(_ *testing.T, data []byte) {
		_, _ = Rasterize(data, 32, 32)
	})
}
