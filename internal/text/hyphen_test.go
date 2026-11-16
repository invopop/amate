package text

import (
	"reflect"
	"testing"
)

// TestHyphenationPoints checks Liang's algorithm over the bundled English
// patterns against breaks the reference renderer took: two letters are
// enough on either side.
func TestHyphenationPoints(t *testing.T) {
	h := HyphenatorFor("en-US")
	if h == nil {
		t.Fatal("no English hyphenator")
	}
	for word, want := range map[string][]int{
		"receptors":     {2, 5},
		"performed":     {3},
		"possible":      {3, 5},
		"lately":        {4},
		"seated":        {4},
		"information":   {2, 5, 7},
		"unable":        {2},
		"able":          nil,
		"table":         nil,
		"cable":         {2},
		"Somatosensory": {2, 9, 11},
	} {
		got := h.Points([]rune(word))
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %v, want %v", word, got, want)
		}
	}
	if HyphenatorFor("xx") != nil {
		t.Error("unknown language should have no hyphenator")
	}
	if HyphenatorFor("") == nil || HyphenatorFor("pt-BR") == nil {
		t.Error("empty tag means English; pt-BR uses the Portuguese patterns")
	}
}
