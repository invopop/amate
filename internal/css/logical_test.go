package css

import "testing"

func TestLogicalProperties(t *testing.T) {
	cases := []struct {
		name, css string
		check     func(st *Style) bool
	}{
		{"inline-size", "inline-size: 50px; block-size: 20px", func(st *Style) bool {
			return st.Width == Pt(37.5) && st.Height == Pt(15)
		}},
		{"min/max", "min-inline-size: 10pt; max-block-size: 30pt", func(st *Style) bool {
			return st.MinWidth == Pt(10) && st.MaxHeight == Pt(30)
		}},
		{"margin-block two values", "margin-block: 1pt 2pt; margin-inline: 3pt", func(st *Style) bool {
			return st.Margin == [4]Value{Pt(1), Pt(3), Pt(2), Pt(3)}
		}},
		{"padding edges", "padding-inline-start: 4pt; padding-block-end: 5pt", func(st *Style) bool {
			return st.Padding[Left] == Pt(4) && st.Padding[Bottom] == Pt(5)
		}},
		{"border-block", "border-block: 2pt solid red", func(st *Style) bool {
			return st.Border[Top].Width == 2 && st.Border[Bottom].Width == 2 && st.Border[Left].Width == 0
		}},
		{"border-inline-end-width", "border-inline-end: solid; border-inline-end-width: 3pt", func(st *Style) bool {
			return st.Border[Right].Width == 3
		}},
		{"inset", "position: absolute; inset: 1pt 2pt", func(st *Style) bool {
			return st.Top == Pt(1) && st.Right == Pt(2) && st.Bottom == Pt(1) && st.Left == Pt(2)
		}},
		{"inset-inline-start", "position: absolute; inset-inline-start: 7pt", func(st *Style) bool {
			return st.Left == Pt(7)
		}},
		{"radius", "border-start-end-radius: 6pt", func(st *Style) bool {
			return st.Radius[1] == 6
		}},
	}
	for _, c := range cases {
		st := styleOfTag(t, "", `<div style="`+c.css+`">x</div>`, "div")
		if !c.check(st) {
			t.Errorf("%s: %q not applied: width %v height %v margin %v padding %v border %v radius %v", c.name, c.css,
				st.Width, st.Height, st.Margin, st.Padding, st.Border, st.Radius)
		}
	}
}

func TestLogicalWritingModes(t *testing.T) {
	st := styleOfTag(t, "", `<div style="writing-mode: vertical-rl"><p style="inline-size: 10pt; margin-block-start: 3pt; margin-inline-end: 4pt">x</p></div>`, "p")
	if st.Height != Pt(10) || st.Margin[Right] != Pt(3) || st.Margin[Bottom] != Pt(4) {
		t.Errorf("vertical-rl: height %v margin %v", st.Height, st.Margin)
	}
	st = styleOfTag(t, "", `<div dir="rtl" style="direction: rtl"><p style="margin-inline-start: 5pt">x</p></div>`, "p")
	if st.Margin[Right] != Pt(5) {
		t.Errorf("rtl: margin %v", st.Margin)
	}
}
