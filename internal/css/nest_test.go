package css

import (
	"strings"
	"testing"
)

// TestNestedRules checks CSS nesting: a nested rule's selectors are
// relative to the parent's, `&` stands for the parent, and the parent's
// own declarations keep their place.
func TestNestedRules(t *testing.T) {
	sh, err := Parse([]byte(`.menu { display: grid; .group { color: red } > .left > * { color: blue } &.x { color: green } img, p { color: black } }`), nil)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range sh.Rules {
		var sels []string
		for _, s := range r.Selectors {
			sels = append(sels, s.Text)
		}
		got = append(got, strings.Join(sels, ", "))
	}
	want := []string{".menu", ".menu .group", ".menu > .left > *", ".menu.x", ".menu img, .menu p"}
	norm := func(s []string) string { return strings.ReplaceAll(strings.Join(s, " | "), " ", "") }
	if norm(got) != norm(want) {
		t.Errorf("rules %q, want %q", got, want)
	}
	st := styleOfTag(t, ".menu { color: red; .x { color: blue } }", `<div class="menu"><p class="x">a</p></div>`, "p")
	if st.Color != (Color{0, 0, 1, 1}) {
		t.Errorf("nested rule not applied: %v", st.Color)
	}
}

// TestNestedOrderAndConditionals checks that declarations after a nested
// rule come after it in the cascade, and that a conditional rule nested
// in a style rule keeps the parent selector.
func TestNestedOrderAndConditionals(t *testing.T) {
	st := styleOfTag(t, ".x { color: red; & { color: blue } color: lime }", `<p class="x">a</p>`, "p")
	if st.Color != (Color{0, 1, 0, 1}) {
		t.Errorf("later declaration lost to the nested rule: %v", st.Color)
	}
	st = styleOfTag(t, ".foo { color: red; @media print { color: blue; .in { color: lime } } }", `<div class="foo"><p class="in">a</p></div>`, "p")
	if st.Color != (Color{0, 1, 0, 1}) {
		t.Errorf("nested @media rule lost its parent selector: %v", st.Color)
	}
	st = styleOfTag(t, ".foo { color: red; @media print { color: blue } }", `<p class="foo">a</p>`, "p")
	if st.Color != (Color{0, 0, 1, 1}) {
		t.Errorf("nested @media declarations lost their selector: %v", st.Color)
	}
}
