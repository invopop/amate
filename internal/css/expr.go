package css

import (
	"fmt"
	"math"
	"strings"
)

// Expr is a calc() expression kept until layout: one that mixes
// percentages and lengths, calc(100% - 2rem) or min(100%, 25rem), needs
// the percentage's reference length, which only the layout knows. An
// expression with no percentage, or with nothing but percentages, is
// folded into a plain value when the style is computed and never
// becomes an Expr.
//
// A sum node is Pct% + Len pt plus its scaled sub-expressions (a calc()
// around a min()); a function node applies Fn to Args.
type Expr struct {
	Pct, Len float64
	Terms    []Term
	Fn       string // "" for a sum, else "min", "max" or "clamp"
	Args     []*Expr
}

// Term is a scaled sub-expression of a sum.
type Term struct {
	Coef float64
	X    *Expr
}

// Eval resolves the expression against the percentage reference.
func (e *Expr) Eval(ref float64) float64 {
	switch e.Fn {
	case "min":
		v := e.Args[0].Eval(ref)
		for _, a := range e.Args[1:] {
			v = math.Min(v, a.Eval(ref))
		}
		return v
	case "max":
		v := e.Args[0].Eval(ref)
		for _, a := range e.Args[1:] {
			v = math.Max(v, a.Eval(ref))
		}
		return v
	case "clamp": // the minimum wins over the maximum
		lo, v, hi := e.Args[0].Eval(ref), e.Args[1].Eval(ref), e.Args[2].Eval(ref)
		return math.Max(lo, math.Min(v, hi))
	}
	v := e.Pct/100*ref + e.Len
	for _, t := range e.Terms {
		v += t.Coef * t.X.Eval(ref)
	}
	return v
}

// hasPct reports a percentage anywhere in the expression.
func (e *Expr) hasPct() bool {
	if e.Pct != 0 {
		return true
	}
	for _, t := range e.Terms {
		if t.X.hasPct() {
			return true
		}
	}
	for _, a := range e.Args {
		if a.hasPct() {
			return true
		}
	}
	return false
}

// hasLen reports a length anywhere in the expression.
func (e *Expr) hasLen() bool {
	if e.Len != 0 {
		return true
	}
	for _, t := range e.Terms {
		if t.X.hasLen() {
			return true
		}
	}
	for _, a := range e.Args {
		if a.hasLen() {
			return true
		}
	}
	return false
}

func (e *Expr) String() string {
	if e.Fn != "" {
		parts := make([]string, len(e.Args))
		for i, a := range e.Args {
			parts[i] = a.body()
		}
		return e.Fn + "(" + strings.Join(parts, ", ") + ")"
	}
	return "calc(" + e.body() + ")"
}

// body writes a sum without the calc() around it.
func (e *Expr) body() string {
	if e.Fn != "" {
		return e.String()
	}
	var parts []string
	if e.Pct != 0 {
		parts = append(parts, fmt.Sprintf("%.4g%%", e.Pct))
	}
	if e.Len != 0 {
		parts = append(parts, fmt.Sprintf("%.4gpt", e.Len))
	}
	for _, t := range e.Terms {
		s := t.X.String()
		if t.Coef != 1 {
			s = fmt.Sprintf("%.4g*%s", t.Coef, s)
		}
		parts = append(parts, s)
	}
	if len(parts) == 0 {
		return "0"
	}
	return strings.ReplaceAll(strings.Join(parts, " + "), "+ -", "- ")
}

// fold turns a parsed expression into a value: a length when nothing
// depends on the reference, a percentage when everything does (min,
// max and clamp scale with their operands), else the expression itself.
func fold(e *Expr) (Value, bool) {
	switch {
	case !e.hasPct():
		v := e.Eval(0)
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return Value{}, false
		}
		return Pt(v), true
	case !e.hasLen():
		v := e.Eval(100)
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return Value{}, false
		}
		return Pct(v), true
	}
	return Value{K: Calc, X: e}, true
}

// operand is one parsed piece of a calc() expression: a unitless number
// or an expression.
type operand struct {
	num float64
	x   *Expr // nil for a number
}

// calcFunc parses calc(), min(), max() or clamp() into a value. pct
// allows percentages. Numbers are only accepted as the zero length.
func (c *ctx) calcFunc(name string, args []Token, pct bool) (Value, bool) {
	var e *Expr
	if name == "calc" {
		o, ok := c.calcSum(args, pct)
		if !ok {
			return Value{}, false
		}
		if o.x == nil {
			if o.num == 0 {
				return Pt(0), true
			}
			return Value{}, false
		}
		e = o.x
	} else {
		groups := splitArgs(args)
		if len(groups) == 0 || (name == "clamp" && len(groups) != 3) {
			return Value{}, false
		}
		e = &Expr{Fn: name}
		for _, g := range groups {
			o, ok := c.calcSum(g, pct)
			if !ok || o.x == nil {
				return Value{}, false
			}
			e.Args = append(e.Args, o.x)
		}
	}
	return fold(e)
}

// calcSum parses products joined by + and -.
func (c *ctx) calcSum(args []Token, pct bool) (operand, bool) {
	var total operand
	first := true
	i := 0
	for i < len(args) {
		sign := 1.0
		if isDelim(args[i], "+") || isDelim(args[i], "-") {
			if isDelim(args[i], "-") {
				sign = -1
			}
			i++
		} else if !first {
			return operand{}, false // two operands without an operator
		}
		if i >= len(args) {
			return operand{}, false // a trailing operator
		}
		o, next, ok := c.calcProduct(args, i, pct)
		if !ok {
			return operand{}, false
		}
		i = next
		if sign < 0 {
			o = scaleOperand(o, -1)
		}
		if first {
			total, first = o, false
			continue
		}
		total, ok = addOperands(total, o)
		if !ok {
			return operand{}, false
		}
	}
	return total, !first
}

// calcProduct parses factors joined by * and /, starting at args[i].
func (c *ctx) calcProduct(args []Token, i int, pct bool) (operand, int, bool) {
	o, ok := c.calcFactor(args, i, pct)
	if !ok {
		return operand{}, i, false
	}
	i++
	for i < len(args) && (isDelim(args[i], "*") || args[i].Type == TokSlash) {
		div := args[i].Type == TokSlash
		if i+1 >= len(args) {
			return operand{}, i, false
		}
		r, ok := c.calcFactor(args, i+1, pct)
		if !ok {
			return operand{}, i, false
		}
		i += 2
		switch {
		case div && (r.x != nil || r.num == 0):
			return operand{}, i, false // only division by a non-zero number
		case div:
			o = scaleOperand(o, 1/r.num)
		case o.x != nil && r.x != nil:
			return operand{}, i, false // a length times a length
		case r.x != nil:
			o = scaleOperand(r, o.num)
		default:
			o = scaleOperand(o, r.num)
		}
	}
	return o, i, true
}

// calcFactor parses one factor: a number, a length, a percentage, a
// parenthesised sum or a nested function.
func (c *ctx) calcFactor(args []Token, i int, pct bool) (operand, bool) {
	t := args[i]
	switch t.Type {
	case TokNumber:
		return operand{num: t.Num}, true
	case TokDimension, TokPercentage:
		v, ok := c.length(t, pct)
		if !ok {
			return operand{}, false
		}
		return valueOperand(v)
	case TokFunction:
		name := strings.ToLower(t.Text)
		if name == "" {
			return c.calcSum(t.Args, pct)
		}
		if v, ok := c.length(t, pct); ok {
			return valueOperand(v)
		}
	}
	return operand{}, false
}

// valueOperand turns a computed value into an operand.
func valueOperand(v Value) (operand, bool) {
	switch v.K {
	case Length:
		return operand{x: &Expr{Len: v.V}}, true
	case Percent:
		return operand{x: &Expr{Pct: v.V}}, true
	case Calc:
		return operand{x: v.X}, true
	}
	return operand{}, false
}

func scaleOperand(o operand, k float64) operand {
	if o.x == nil {
		return operand{num: o.num * k}
	}
	if o.x.Fn != "" {
		return operand{x: &Expr{Terms: []Term{{k, o.x}}}}
	}
	out := &Expr{Pct: o.x.Pct * k, Len: o.x.Len * k}
	for _, t := range o.x.Terms {
		out.Terms = append(out.Terms, Term{t.Coef * k, t.X})
	}
	return operand{x: out}
}

func addOperands(a, b operand) (operand, bool) {
	if a.x == nil && b.x == nil {
		return operand{num: a.num + b.num}, true
	}
	if a.x == nil || b.x == nil {
		return operand{}, false // a number plus a length
	}
	out := &Expr{}
	for _, x := range []*Expr{a.x, b.x} {
		if x.Fn != "" {
			out.Terms = append(out.Terms, Term{1, x})
			continue
		}
		out.Pct += x.Pct
		out.Len += x.Len
		out.Terms = append(out.Terms, x.Terms...)
	}
	return operand{x: out}, true
}

func isDelim(t Token, s string) bool { return t.Type == TokDelim && t.Text == s }
