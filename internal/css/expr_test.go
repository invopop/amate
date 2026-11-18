package css

import (
	"math"
	"testing"
)

// TestCalcExpr checks the arithmetic of calc(), min(), max() and
// clamp(): products and quotients by numbers, nesting, folding to a
// length or a percentage when the reference is not needed, and the
// expressions kept for layout when it is.
func TestCalcExpr(t *testing.T) {
	near := func(a, b float64) bool { return math.Abs(a-b) < 1e-9 }
	for _, c := range []struct {
		decl string
		want Value   // for folded values
		at   float64 // reference for a Calc
		res  float64 // and its resolution
		str  string
	}{
		{"calc(2 * 10px)", Pt(15), 0, 0, ""},
		{"calc(100% / 4)", Pct(25), 0, 0, ""},
		{"calc(0)", Pt(0), 0, 0, ""},
		{"min(10px, 20px, 5px)", Pt(3.75), 0, 0, ""},
		{"max(10%, 5%)", Pct(10), 0, 0, ""},
		{"calc(-(10px + 5px) + 30px)", Pt(11.25), 0, 0, ""},
		{"calc(100% - 2rem)", Value{K: Calc}, 400, 376, "calc(100% - 24pt)"},
		{"calc(50% + 10px)", Value{K: Calc}, 100, 57.5, "calc(50% + 7.5pt)"},
		{"calc(10px * 2 + 50%)", Value{K: Calc}, 100, 65, "calc(50% + 15pt)"},
		{"calc((100% - 10px) / 2)", Value{K: Calc}, 100, 46.25, "calc(50% - 3.75pt)"},
		{"min(100%, 25rem)", Value{K: Calc}, 200, 200, "min(100%, 300pt)"},
		{"clamp(10px, 50%, calc(100% - 20px))", Value{K: Calc}, 100, 50, "clamp(7.5pt, 50%, 100% - 15pt)"},
		{"calc(min(100%, 25rem) + 1px)", Value{K: Calc}, 100, 100.75, "calc(0.75pt + min(100%, 300pt))"},
		{"calc(2 * min(100%, 25rem))", Value{K: Calc}, 100, 200, "calc(2*min(100%, 300pt))"},
	} {
		st := styleOf(t, `p { margin-left: `+c.decl+` }`, `<p>x</p>`)
		got := st.Margin[Left]
		if got.K != c.want.K {
			t.Errorf("%s: got %v (%+v), want kind %v", c.decl, got, got, c.want)
			continue
		}
		if c.want.K != Calc {
			if !near(got.V, c.want.V) {
				t.Errorf("%s: got %v, want %v", c.decl, got, c.want)
			}
			continue
		}
		if r := got.Resolve(c.at, -1); !near(r, c.res) {
			t.Errorf("%s at %g: got %g, want %g", c.decl, c.at, r, c.res)
		}
		if got.String() != c.str {
			t.Errorf("%s: String() = %q, want %q", c.decl, got.String(), c.str)
		}
	}
	// A clamp() keeps its minimum above its maximum however the
	// reference moves.
	st := styleOf(t, `p { margin-left: clamp(10px, 50%, calc(100% - 20px)) }`, `<p>x</p>`)
	if r := st.Margin[Left].Resolve(10, -1); !near(r, 7.5) {
		t.Errorf("clamp at 10: got %g, want the 7.5pt minimum", r)
	}
	// Invalid expressions drop the declaration.
	for _, decl := range []string{"calc(1px * 2px)", "calc(10px / 0)", "calc(2 + 3)", "calc(10px 5px)", "calc(10px + 2)", "clamp(1px, 2px)", "calc(10px +)", "calc()"} {
		st := styleOf(t, `p { margin-left: 3px; margin-left: `+decl+` }`, `<p>x</p>`)
		if st.Margin[Left] != Pt(2.25) {
			t.Errorf("%s should be dropped, got %v", decl, st.Margin[Left])
		}
	}
	// Percentages are refused where the property takes none.
	st = styleOf(t, `p { border-width: 2px; border-top-width: calc(50% + 1px) }`, `<p>x</p>`)
	if st.Border[Top].Width != 1.5 {
		t.Errorf("border-top-width with a percentage: got %v, want the 2px kept", st.Border[Top].Width)
	}
}

// TestCalcInherited checks calc() against the properties whose
// reference is known when computing: font-size against the parent's,
// line-height against the element's own font size.
func TestCalcInherited(t *testing.T) {
	st := styleOfTag(t, `div { font-size: 20pt } p { font-size: calc(100% + 2px); line-height: calc(100% + 2pt) }`, `<div><p>x</p></div>`, "p")
	if st.FontSize != 21.5 {
		t.Errorf("font-size calc(100%% + 2px) under 20pt: got %v, want 21.5", st.FontSize)
	}
	if lh := st.LineHeightPt(0); lh != 23.5 {
		t.Errorf("line-height calc(100%% + 2pt) at 21.5pt: got %v, want 23.5", lh)
	}
}
