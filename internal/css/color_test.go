package css

import "testing"

// FuzzParseColor feeds the colour parser arbitrary text; it must never
// panic, whatever the form.
func FuzzParseColor(f *testing.F) {
	for _, s := range []string{
		"#fff", "#80808080", "rgb(1, 2, 3)", "rgb(1 2 3 / 50%)", "rgba(10%,20%,30%,.5)",
		"hsl(120deg 50% 50%)", "hsla(120, 50%, 50%, 0.5)", "currentColor", "transparent",
		"rebeccapurple", "rgb(", "hsl(1e9, -5%, 300%)", "#ggg",
	} {
		f.Add(s)
	}
	f.Fuzz(func(_ *testing.T, s string) {
		ParseColor(s, Color{})
	})
}
