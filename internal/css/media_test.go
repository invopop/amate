package css

import "testing"

// TestMediaFor pins the media query evaluation measured against the
// reference renderer on its default Letter page (816 × 1056 CSS px);
// the thresholds sit on either side of the page width.
func TestMediaFor(t *testing.T) {
	cases := []struct {
		q    string
		want bool
	}{
		{"(min-width: 500px)", true},
		{"(max-width: 500px)", false},
		{"(min-width: 820px)", false},
		{"(max-width: 820px)", true},
		{"(prefers-color-scheme: dark)", false},
		{"(prefers-color-scheme: light)", true},
		{"print and (min-width: 500px)", true},
		{"only screen and (max-width: 767px)", false},
		{"(max-width: 100px) or (min-width: 500px)", true},
		{"(max-width: 100px) or (min-width: 900px)", false},
		{"screen or print", false},      // types cannot be joined by "or"
		{"not print or (color)", false}, // nor a negated query
		{"not (max-width: 100px) or (min-width: 900px)", false},
		{"(orientation: portrait)", true},
		{"(min-width: 600px) and (max-width: 900px)", true},
		{"(width >= 500px)", true},
		{"(500px <= width <= 900px)", true},
		{"screen", false},
		{"not print", false},
		{"(min-resolution: 2dppx)", true},
		{"(hover: hover)", false},
		{"print", true},
		{"all", true},
		{"", true},
		{"screen, print", true},
		{"(max-width: 21cm)", false},
		{"(max-width: 21.6cm)", true},
		{"(min-width: 52em)", false},
		{"(min-width: 50em)", true},
	}
	for _, c := range cases {
		if got := PrintMedia(c.q); got != c.want {
			t.Errorf("%q: got %v, want %v", c.q, got, c.want)
		}
	}
	a4 := MediaFor(793.7, 1122.5)
	if a4("(min-width: 800px)") || !a4("(max-width: 800px)") {
		t.Error("MediaFor should measure the given page, not the default")
	}
}

func TestParseImport(t *testing.T) {
	for _, c := range []struct{ in, url, media string }{
		{`url("a.css")`, "a.css", ""},
		{`url(a.css) screen`, "a.css", "screen"},
		{`"b.css" print and (min-width: 1px)`, "b.css", "print and (min-width: 1px)"},
		{`url('c.css') supports(display: grid) (max-width: 1px)`, "c.css", "(max-width: 1px)"},
	} {
		u, m := parseImport(c.in)
		if u != c.url || m != c.media {
			t.Errorf("%q: got (%q, %q), want (%q, %q)", c.in, u, m, c.url, c.media)
		}
	}
	sh, err := Parse([]byte(`@import url("a.css"); @import "s.css" screen; @media print { @import url(nested.css); } p { color: red }`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(sh.Imports) != 1 || sh.Imports[0] != "a.css" {
		t.Errorf("imports: %v, want only a.css (screen rejected, nested ignored)", sh.Imports)
	}
}
