package text

import (
	"strings"
	"testing"
)

// TestShapeKerning pins the kerning that go-text v0.3.5 silently dropped
// (a set-digest bug skipped GPOS pairs): the bundled Liberation Sans
// kerns AV and To.
func TestShapeKerning(t *testing.T) {
	f := NewFonts(Options{})
	width := func(s string) float64 {
		total := 0.0
		for _, r := range f.Shape(Item{Text: []rune(s), Families: []string{"Liberation Sans"}, Weight: 400, Size: 10}) {
			total += r.Advance
		}
		return total
	}
	for _, pair := range []string{"AV", "To"} {
		sum := width(pair[:1]) + width(pair[1:])
		if got := width(pair); got >= sum-0.2 {
			t.Errorf("%s shapes to %.3f pt, want kerned below %.3f", pair, got, sum)
		}
	}
}

func TestBidiRuns(t *testing.T) {
	cases := []struct {
		s    string
		rtl  bool
		want string
	}{
		{"الرقم الضريبي: (SA) 311588107200003", true, "R[الرقم الضريبي: (] L[SA) 311588107200003]"},
		{"ر.س825.00", true, "R[ر.س] L[825.00]"},
		{"Candlelight: أفضل الأعمال العربية", true, "L[Candlelight] R[: أفضل الأعمال العربية]"},
		{"Total 825.00", false, "L[Total 825.00]"},
		{"مرحبا world", false, "R[مرحبا ] L[world]"},
	}
	for _, c := range cases {
		var parts []string
		for _, r := range bidiRuns([]rune(c.s), c.rtl, false) {
			dir := "L"
			if r.rtl {
				dir = "R"
			}
			parts = append(parts, dir+"["+string([]rune(c.s)[r.start:r.end])+"]")
		}
		if got := strings.Join(parts, " "); got != c.want {
			t.Errorf("%q rtl=%v:\n got %s\nwant %s", c.s, c.rtl, got, c.want)
		}
	}
}
