package css

import "testing"

// TestMediaFor pins the media query evaluation measured against the
// reference renderer on an A4 page (793.7 × 1122.5 CSS px).
func TestMediaFor(t *testing.T) {
	cases := []struct {
		q    string
		want bool
	}{
		{"(min-width: 500px)", true},
		{"(max-width: 500px)", false},
		{"(min-width: 800px)", false},
		{"(max-width: 800px)", true},
		{"(prefers-color-scheme: dark)", false},
		{"(prefers-color-scheme: light)", true},
		{"print and (min-width: 500px)", true},
		{"only screen and (max-width: 767px)", false},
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
		{"(max-width: 20cm)", false},
		{"(max-width: 21.1cm)", true},
		{"(min-width: 50em)", false},
		{"(min-width: 49em)", true},
	}
	for _, c := range cases {
		if got := PrintMedia(c.q); got != c.want {
			t.Errorf("%q: got %v, want %v", c.q, got, c.want)
		}
	}
	letter := MediaFor(816, 1056)
	if !letter("(min-width: 800px)") || letter("(max-width: 800px)") {
		t.Error("MediaFor should measure the given page, not A4")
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
