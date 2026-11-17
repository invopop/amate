package css

import "testing"

// TestPageSelectorList checks that an @page rule with several selectors
// yields one page rule per selector sharing the declarations, and that
// recto and verso read as right and left.
func TestPageSelectorList(t *testing.T) {
	sh, err := Parse([]byte(`@page chapter1, chapter2:left, :recto { margin: 10pt; @top-left { content: "x" } }`), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := [][2]string{{"chapter1", ""}, {"chapter2", "left"}, {"", "right"}}
	if len(sh.Pages) != len(want) {
		t.Fatalf("%d page rules, want %d", len(sh.Pages), len(want))
	}
	for i, w := range want {
		pg := sh.Pages[i]
		if pg.Name != w[0] || pg.Pseudo != w[1] || len(pg.Decls) != 1 || len(pg.MarginBoxes["top-left"]) != 1 {
			t.Errorf("rule %d: %q:%q with %d decls and %d top-left decls, want %q:%q, 1 and 1", i, pg.Name, pg.Pseudo, len(pg.Decls), len(pg.MarginBoxes["top-left"]), w[0], w[1])
		}
	}
}
