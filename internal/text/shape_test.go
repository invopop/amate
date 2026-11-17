package text

import (
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/invopop/merino/internal/css"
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

// TestShapeMemo checks that a text shaped twice comes back from the
// memo unchanged, that the memo forgets after two generations, and that
// a very long text is shaped afresh.
func TestShapeMemo(t *testing.T) {
	f := NewFonts(Options{})
	it := Item{Text: []rune("Total 19,0%"), Families: []string{"Liberation Sans"}, Weight: 400, Size: 10}
	a := f.Shape(it)
	b := f.Shape(it)
	if len(a) == 0 || len(f.shaped) != 1 || &a[0] != &b[0] {
		t.Errorf("text not memoised: %d runs, %d entries", len(a), len(f.shaped))
	}
	long := Item{Text: []rune(strings.Repeat("word ", 50)), Families: []string{"Liberation Sans"}, Weight: 400, Size: 10}
	if f.Shape(long); len(f.shaped) != 1 {
		t.Errorf("very long text memoised: %d entries", len(f.shaped))
	}
	// A different size is a different request.
	it.Size = 12
	b12 := f.Shape(it)
	if len(f.shaped) != 2 {
		t.Errorf("size not part of the key: %d entries", len(f.shaped))
	}
	// Filling more than two generations drops what was not asked for
	// again; a request repeated along the way survives.
	for i := 0; i < 2*shapedGeneration+10; i++ {
		f.Shape(Item{Text: []rune(fmt.Sprintf("n%d", i)), Families: []string{"Liberation Sans"}, Weight: 400, Size: 10})
		if i%(shapedGeneration/2) == 0 {
			f.Shape(it) // kept current
		}
	}
	if c := f.Shape(it); &c[0] != &b12[0] {
		t.Error("a request repeated in time was shaped again")
	}
	it.Size = 10
	if c := f.Shape(it); &c[0] == &a[0] {
		t.Error("a request not repeated survived two generations")
	}
}

// TestShapeConcurrent shapes from several goroutines at once and checks
// they all get the same glyphs (the race detector covers the rest).
func TestShapeConcurrent(t *testing.T) {
	f := NewFonts(Options{})
	texts := []string{"Total 19,0%", "Qty", "Description of the item", "EUR 1.234,56", "AVAWA fi fl"}
	want := make([][]Run, len(texts))
	for i, s := range texts {
		want[i] = f.Shape(Item{Text: []rune(s), Families: []string{"Liberation Sans"}, Weight: 400, Size: 10})
	}
	f.shaped, f.shapedOld = nil, nil // force real shaping
	var wg sync.WaitGroup
	errs := make(chan string, 64)
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for n := 0; n < 50; n++ {
				i := (g + n) % len(texts)
				got := f.shape(Item{Text: []rune(texts[i]), Families: []string{"Liberation Sans"}, Weight: 400, Size: 10})
				if len(got) != len(want[i]) {
					errs <- fmt.Sprintf("%q: %d runs, want %d", texts[i], len(got), len(want[i]))
					return
				}
				for r := range got {
					if len(got[r].Glyphs) != len(want[i][r].Glyphs) || got[r].Advance != want[i][r].Advance {
						errs <- fmt.Sprintf("%q: run %d differs", texts[i], r)
						return
					}
				}
			}
		}(g)
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Error(e)
	}
}

// TestShapeFeatures checks that feature settings reach the shaper:
// kerning off widens a kerned pair.
func TestShapeFeatures(t *testing.T) {
	f := NewFonts(Options{})
	width := func(feats []css.FontFeature) float64 {
		total := 0.0
		for _, r := range f.Shape(Item{Text: []rune("AV"), Families: []string{"Liberation Sans"}, Weight: 400, Size: 10, Features: feats}) {
			total += r.Advance
		}
		return total
	}
	kerned := width(nil)
	if plain := width([]css.FontFeature{{Tag: "kern", Value: 0}}); plain <= kerned+0.2 {
		t.Errorf("kerning off gives %.3f pt, kerned %.3f", plain, kerned)
	}
}
