package css

import "strings"

// flattenNesting rewrites a stylesheet that uses CSS Nesting into one
// without it: a rule nested in a style rule becomes a rule of its own
// whose selectors are the parent's combined with the nested ones (`&`
// standing for the parent, a relative selector appended as a
// descendant), placed after the parent's own declarations. Rules nested
// in @media and the like are handled inside them; other at-rules are
// kept as they are. The tokenizer cannot parse nested rules that start
// with `#`, a combinator or `&`, so this runs first.
func flattenNesting(src string) string {
	if !strings.Contains(src, "{") {
		return src
	}
	var out strings.Builder
	flattenRules(src, nil, &out)
	return out.String()
}

// flattenRules emits the rules of a rule list with the given parent
// selectors (nil at the top level).
func flattenRules(src string, parents []string, out *strings.Builder) {
	i := 0
	for i < len(src) {
		// Prelude up to '{' or ';' (a statement at-rule such as @import).
		j := scanTo(src, i, "{;")
		if j >= len(src) {
			out.WriteString(src[i:])
			return
		}
		if src[j] == ';' {
			out.WriteString(src[i : j+1])
			i = j + 1
			continue
		}
		prelude := stripComments(src[i:j])
		end := matchBrace(src, j)
		body := src[j+1 : end]
		i = end + 1
		trimmed := strings.TrimSpace(prelude)
		if strings.HasPrefix(trimmed, "@") {
			name := strings.ToLower(strings.TrimLeft(strings.FieldsFunc(trimmed, func(r rune) bool { return r == ' ' || r == '\t' || r == '\n' || r == '(' })[0], "@"))
			switch name {
			case "media", "supports", "layer", "container", "scope":
				out.WriteString(prelude)
				out.WriteString("{")
				if parents == nil {
					flattenRules(body, parents, out)
				} else {
					// Nested in a style rule: its body is declarations and
					// rules for the parent selectors.
					flattenRules(strings.Join(parents, ", ")+"{"+body+"}", nil, out)
				}
				out.WriteString("}")
			default:
				out.WriteString(prelude)
				out.WriteString("{")
				out.WriteString(body)
				out.WriteString("}")
			}
			continue
		}
		if trimmed == "" {
			continue
		}
		var selectors []string
		if parents == nil {
			for _, s := range splitSelectorList(trimmed) {
				if s = strings.TrimSpace(s); s != "" {
					selectors = append(selectors, s)
				}
			}
		} else {
			selectors = combineNested(parents, trimmed)
		}
		if len(selectors) == 0 {
			continue
		}
		// Declarations and nested rules keep their order: declarations
		// after a nested rule form a rule of their own, which then
		// follows the nested one in the cascade (CSS Nesting §3.2).
		sel := strings.Join(selectors, ", ")
		for _, seg := range splitNested(body) {
			if seg.rule != "" {
				flattenRules(seg.rule, selectors, out)
			} else if strings.TrimSpace(seg.decls) != "" {
				out.WriteString(sel)
				out.WriteString("{")
				out.WriteString(seg.decls)
				out.WriteString("}\n")
			}
		}
	}
}

// nestSeg is a run of declarations or one nested rule ("prelude{body}")
// of a style rule's body.
type nestSeg struct {
	decls, rule string
}

// splitNested splits a style rule's body into its declarations and
// nested rules, in order.
func splitNested(body string) []nestSeg {
	var segs []nestSeg
	var d strings.Builder
	flush := func() {
		if d.Len() > 0 {
			segs = append(segs, nestSeg{decls: d.String()})
			d.Reset()
		}
	}
	i := 0
	for i < len(body) {
		j := scanTo(body, i, "{;")
		if j >= len(body) {
			d.WriteString(body[i:])
			break
		}
		if body[j] == ';' {
			d.WriteString(body[i : j+1])
			i = j + 1
			continue
		}
		// A nested rule: its prelude is what follows the last declaration.
		end := matchBrace(body, j)
		flush()
		segs = append(segs, nestSeg{rule: body[i:j] + "{" + body[j+1:end] + "}"})
		i = end + 1
	}
	flush()
	return segs
}

// combineNested joins nested selectors with their parents' (CSS Nesting
// §2): `&` is replaced by each parent selector; a selector without `&`
// is appended to each parent as a descendant (a leading combinator
// keeps its meaning).
func combineNested(parents []string, nested string) []string {
	var out []string
	for _, n := range splitSelectorList(nested) {
		n = strings.TrimSpace(n)
		if n == "" {
			continue
		}
		for _, p := range parents {
			if strings.Contains(n, "&") {
				out = append(out, strings.ReplaceAll(n, "&", p))
			} else {
				out = append(out, p+" "+n)
			}
		}
	}
	return out
}

// stripComments removes /* … */ comments.
func stripComments(s string) string {
	for {
		i := strings.Index(s, "/*")
		if i < 0 {
			return s
		}
		e := strings.Index(s[i+2:], "*/")
		if e < 0 {
			return s[:i]
		}
		s = s[:i] + " " + s[i+e+4:]
	}
}

// scanTo returns the index of the first of the stop characters at or
// after i, skipping strings, comments and parentheses.
func scanTo(src string, i int, stops string) int {
	depth := 0
	for i < len(src) {
		c := src[i]
		switch {
		case c == '"' || c == '\'':
			i = skipString(src, i)
			continue
		case c == '/' && i+1 < len(src) && src[i+1] == '*':
			if e := strings.Index(src[i+2:], "*/"); e >= 0 {
				i += e + 4
			} else {
				return len(src)
			}
			continue
		case c == '(' || c == '[':
			depth++
		case c == ')' || c == ']':
			if depth > 0 {
				depth--
			}
		case depth == 0 && strings.IndexByte(stops, c) >= 0:
			return i
		}
		i++
	}
	return len(src)
}

// matchBrace returns the index of the '}' closing the '{' at i, or the
// end of the text.
func matchBrace(src string, i int) int {
	depth := 0
	for i < len(src) {
		c := src[i]
		switch {
		case c == '"' || c == '\'':
			i = skipString(src, i)
			continue
		case c == '/' && i+1 < len(src) && src[i+1] == '*':
			if e := strings.Index(src[i+2:], "*/"); e >= 0 {
				i += e + 4
			} else {
				return len(src)
			}
			continue
		case c == '{':
			depth++
		case c == '}':
			depth--
			if depth == 0 {
				return i
			}
		}
		i++
	}
	return len(src)
}

// skipString returns the index after the string literal starting at i.
func skipString(src string, i int) int {
	q := src[i]
	for i++; i < len(src); i++ {
		if src[i] == '\\' {
			i++
			continue
		}
		if src[i] == q || src[i] == '\n' {
			return i + 1
		}
	}
	return len(src)
}
