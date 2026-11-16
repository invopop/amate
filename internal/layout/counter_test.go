package layout

import (
	"strings"
	"testing"
)

// TestCounterScopes pins CSS counter scoping: a reset on an element
// creates an instance its following siblings share, a reset inside a
// section nests a new instance for counters(), and a counter reset by a
// later sibling replaces the earlier sibling's instance.
func TestCounterScopes(t *testing.T) {
	r := layoutHTML(t, `<style>
body { margin: 0; font-family: "Liberation Sans"; font-size: 10pt; line-height: 12pt }
section:first-of-type { counter-reset: section }
section { counter-increment: section }
section.nonum { counter-reset: none; counter-increment: none }
h2:before { content: counters(section, ".") " " }
p:before { content: counter(section) "/" }
</style>
<section class="nonum"><h2 id="a">Abstract</h2></section>
<section><h2 id="b">One</h2></section>
<section><h2 id="c">Two</h2>
  <section><h2 id="d">Two-one</h2></section>
  <section><h2 id="e">Two-two</h2></section>
  <p id="f">text</p>
</section>
<section><h2 id="g">Three</h2></section>`)
	for id, want := range map[string]string{
		"a": "0 Abstract", "b": "1 One", "c": "2 Two", "d": "2.1 Two-one", "e": "2.2 Two-two", "f": "2/text", "g": "3 Three",
	} {
		if got := wordsOf(byID(t, r, id)); got != want {
			t.Errorf("#%s: %q, want %q", id, got, want)
		}
	}
}

// wordsOf joins the text fragments under a fragment.
func wordsOf(f *Fragment) string {
	var parts []string
	var walk func(f *Fragment)
	walk = func(f *Fragment) {
		if f.Text != nil {
			parts = append(parts, string(f.Text.Runes))
		}
		for _, c := range f.Children {
			walk(c)
		}
	}
	walk(f)
	return strings.Join(parts, "")
}
