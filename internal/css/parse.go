package css

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/andybalholm/cascadia"
	"github.com/tdewolff/parse/v2"
	tcss "github.com/tdewolff/parse/v2/css"
)

// TokenType classifies component values.
type TokenType uint8

// Token types produced by the tokenizer.
const (
	TokIdent TokenType = iota
	TokNumber
	TokDimension
	TokPercentage
	TokString
	TokHash
	TokFunction // Text is the function name, Args the nested values
	TokURL      // Text is the URL
	TokComma
	TokSlash
	TokDelim
	TokOther
)

// Token is one component value of a declaration.
type Token struct {
	Type TokenType
	Text string
	Num  float64
	Unit string
	Args []Token
}

// Is reports an identifier token with the given (case-insensitive) value.
func (t Token) Is(ident string) bool {
	return t.Type == TokIdent && strings.EqualFold(t.Text, ident)
}

func (t Token) String() string {
	switch t.Type {
	case TokFunction:
		var sb strings.Builder
		sb.WriteString(t.Text)
		sb.WriteByte('(')
		for i, a := range t.Args {
			if i > 0 && a.Type != TokComma && t.Args[i-1].Type != TokComma {
				sb.WriteByte(' ')
			}
			sb.WriteString(a.String())
		}
		sb.WriteByte(')')
		return sb.String()
	case TokString:
		return strconv.Quote(t.Text)
	case TokURL:
		return "url(" + t.Text + ")"
	case TokComma:
		return ","
	case TokSlash:
		return "/"
	}
	return t.Text
}

// Declaration is one property: value pair.
type Declaration struct {
	Name      string
	Value     []Token
	Important bool
}

// Selector is one parsed complex selector with its specificity and an
// optional pseudo-element (before/after/marker).
type Selector struct {
	Sel    cascadia.Sel
	Spec   cascadia.Specificity
	Pseudo string
	Text   string
}

// Rule is a style rule.
type Rule struct {
	Selectors []Selector
	Decls     []Declaration
}

// PageRule is an @page rule with its margin boxes and overlay.
type PageRule struct {
	Name        string // named page (`@page body`), "" for all
	Pseudo      string // "", first, left, right, blank
	Decls       []Declaration
	MarginBoxes map[string][]Declaration
	Overlay     []Declaration // @overlay
}

// FontSrc is one entry of an @font-face src list.
type FontSrc struct {
	URL    string
	Format string
	Local  string
}

// RuneRange is a unicode-range entry.
type RuneRange struct{ Lo, Hi rune }

// FontFace is an @font-face rule.
type FontFace struct {
	Family       string
	Weight       [2]int // range; both equal for a single weight
	Style        FontStyle
	Src          []FontSrc
	UnicodeRange []RuneRange
}

// Stylesheet is a parsed sheet with media queries already evaluated.
type Stylesheet struct {
	Rules     []Rule
	Pages     []PageRule
	FontFaces []FontFace
	// Imports lists the @import targets whose media applies, in order;
	// their rules precede this sheet's in the cascade.
	Imports []string
	// Quirks lists the `@quirks` names the sheet asks for.
	Quirks []string
}

// Media decides whether an @media prelude applies. Nil means PrintMedia.
type Media func(query string) bool

// parseImport splits an @import prelude into its URL and media query.
func parseImport(prelude string) (url, media string) {
	p := strings.TrimSpace(prelude)
	switch {
	case strings.HasPrefix(strings.ToLower(p), "url("):
		end := strings.IndexByte(p, ')')
		if end < 0 {
			return "", ""
		}
		url = strings.Trim(strings.TrimSpace(p[4:end]), `"'`)
		media = strings.TrimSpace(p[end+1:])
	case len(p) > 1 && (p[0] == '"' || p[0] == '\''):
		end := strings.IndexByte(p[1:], p[0])
		if end < 0 {
			return "", ""
		}
		url = p[1 : 1+end]
		media = strings.TrimSpace(p[2+end:])
	}
	// supports() and layer() conditions are not evaluated: drop them.
	for _, cond := range []string{"supports(", "layer(", "layer"} {
		if strings.HasPrefix(strings.ToLower(media), cond) {
			if i := strings.IndexByte(media, ')'); i >= 0 && strings.HasSuffix(cond, "(") {
				media = strings.TrimSpace(media[i+1:])
			} else {
				media = strings.TrimSpace(strings.TrimPrefix(media, cond))
			}
		}
	}
	return url, media
}

// Parse parses a stylesheet. Rules in rejected @media blocks are dropped.
func Parse(src []byte, media Media) (*Stylesheet, error) {
	if media == nil {
		media = PrintMedia
	}
	sh := &Stylesheet{}
	// Nested rules are flattened first: the tokenizer cannot parse them.
	src = []byte(flattenNesting(string(src)))
	p := tcss.NewParser(parse.NewInputBytes(src), false)
	var st parser
	st.sheet = sh
	st.media = media
	if err := st.run(p); err != nil {
		return sh, err
	}
	return sh, nil
}

// ParseInline parses the value of a style attribute.
func ParseInline(src string) []Declaration {
	p := tcss.NewParser(parse.NewInputString(src), true)
	var out []Declaration
	for {
		gt, _, data := p.Next()
		switch gt {
		case tcss.ErrorGrammar:
			return out
		case tcss.DeclarationGrammar, tcss.CustomPropertyGrammar:
			out = append(out, makeDecl(string(data), p.Values()))
		}
	}
}

type frame struct {
	kind   string // media, page, font-face, overlay, marginbox, rule, other
	accept bool
	rule   *Rule
	page   *PageRule
	box    string
	face   *FontFace
	raw    []tcss.Token // tokens of a block the parser does not understand
}

// declsFromRaw splits the raw tokens of an unknown at-rule block (margin
// boxes, @overlay) into declarations on semicolons.
func declsFromRaw(raw []tcss.Token) []Declaration {
	var out []Declaration
	flush := func(chunk []tcss.Token) {
		name := ""
		i := 0
		for ; i < len(chunk); i++ {
			if chunk[i].TokenType == tcss.WhitespaceToken {
				continue
			}
			if chunk[i].TokenType == tcss.IdentToken || chunk[i].TokenType == tcss.CustomPropertyNameToken {
				name = string(chunk[i].Data)
				i++
			}
			break
		}
		if name == "" {
			return
		}
		for i < len(chunk) && (chunk[i].TokenType == tcss.WhitespaceToken || chunk[i].TokenType == tcss.ColonToken) {
			i++
		}
		out = append(out, makeDecl(name, chunk[i:]))
	}
	start := 0
	for i, t := range raw {
		if t.TokenType == tcss.SemicolonToken {
			flush(raw[start:i])
			start = i + 1
		}
	}
	if start < len(raw) {
		flush(raw[start:])
	}
	return out
}

type parser struct {
	sheet *Stylesheet
	media Media
	stack []frame
}

func (st *parser) accepting() bool {
	for _, f := range st.stack {
		if !f.accept {
			return false
		}
	}
	return true
}

func (st *parser) top() *frame {
	if len(st.stack) == 0 {
		return nil
	}
	return &st.stack[len(st.stack)-1]
}

func (st *parser) enclosingPage() *PageRule {
	for i := len(st.stack) - 1; i >= 0; i-- {
		if st.stack[i].page != nil {
			return st.stack[i].page
		}
	}
	return nil
}

func (st *parser) run(p *tcss.Parser) error {
	for {
		gt, tt, data := p.Next()
		switch gt {
		case tcss.ErrorGrammar:
			if err := p.Err(); err != nil && err.Error() != "EOF" && !strings.Contains(err.Error(), "EOF") {
				return err
			}
			return nil
		case tcss.CommentGrammar:
		case tcss.AtRuleGrammar, tcss.BeginAtRuleGrammar:
			name := stripVendor(strings.ToLower(strings.TrimPrefix(string(data), "@")))
			prelude := strings.TrimSpace(joinRaw(p.Values()))
			f := frame{kind: "other", accept: true}
			switch name {
			case "media":
				f.kind = "media"
				f.accept = st.media(prelude)
			case "page":
				f.kind = "page"
				// The prelude is split into its selectors when the rule closes.
				f.page = &PageRule{Name: prelude, MarginBoxes: map[string][]Declaration{}}
			case "font-face":
				f.kind = "font-face"
				f.face = &FontFace{Weight: [2]int{400, 400}}
			case "overlay":
				f.kind = "overlay"
			case "top", "bottom", "left", "right", "footnotes",
				"top-left-corner", "top-left", "top-center", "top-right", "top-right-corner",
				"bottom-left-corner", "bottom-left", "bottom-center", "bottom-right", "bottom-right-corner",
				"left-top", "left-middle", "left-bottom", "right-top", "right-middle", "right-bottom":
				f.kind = "marginbox"
				f.box = name
			case "import":
				f.accept = false
				// Only top-level imports count (CSS requires them before
				// any other rule; one nested in a block is invalid).
				if len(st.stack) == 0 {
					if u, m := parseImport(prelude); u != "" && (m == "" || st.media(m)) {
						st.sheet.Imports = append(st.sheet.Imports, u)
					}
				}
			case "charset", "namespace":
				f.accept = false
			case "quirks":
				f.accept = false
				st.sheet.Quirks = append(st.sheet.Quirks, strings.Fields(strings.ToLower(prelude))...)
			}
			if gt == tcss.AtRuleGrammar {
				// Statement at-rule without a block (e.g. @import): nothing to keep.
				continue
			}
			st.stack = append(st.stack, f)
		case tcss.TokenGrammar:
			// Contents of a nested at-rule the parser does not know
			// (@bottom-center, @overlay): keep the tokens.
			if f := st.top(); f != nil && (f.kind == "marginbox" || f.kind == "overlay") {
				f.raw = append(f.raw, tcss.Token{TokenType: tt, Data: append([]byte(nil), data...)})
			}
		case tcss.EndAtRuleGrammar:
			if f := st.top(); f != nil {
				st.stack = st.stack[:len(st.stack)-1]
				if st.accepting() {
					switch f.kind {
					case "page":
						// A selector list (`@page a, b:left`) gives one rule per
						// selector; they share the declarations.
						for _, sel := range splitPagePrelude(f.page.Name) {
							r := *f.page
							r.Name, r.Pseudo = sel[0], sel[1]
							st.sheet.Pages = append(st.sheet.Pages, r)
						}
					case "font-face":
						if f.face.Family != "" && len(f.face.Src) > 0 {
							st.sheet.FontFaces = append(st.sheet.FontFaces, *f.face)
						}
					case "marginbox":
						if pg := st.enclosingPage(); pg != nil {
							pg.MarginBoxes[f.box] = append(pg.MarginBoxes[f.box], declsFromRaw(f.raw)...)
						}
					case "overlay":
						if pg := st.enclosingPage(); pg != nil {
							pg.Overlay = append(pg.Overlay, declsFromRaw(f.raw)...)
						}
					}
				}
			}
		case tcss.BeginRulesetGrammar:
			text := strings.TrimSpace(joinRaw(p.Values()))
			f := frame{kind: "rule", accept: true}
			if st.accepting() {
				f.rule = &Rule{Selectors: parseSelectors(text)}
				if len(f.rule.Selectors) == 0 {
					f.rule = nil
					f.accept = false
				}
			}
			st.stack = append(st.stack, f)
		case tcss.EndRulesetGrammar:
			if f := st.top(); f != nil {
				st.stack = st.stack[:len(st.stack)-1]
				if f.rule != nil && len(f.rule.Decls) > 0 && st.accepting() {
					st.sheet.Rules = append(st.sheet.Rules, *f.rule)
				}
			}
		case tcss.QualifiedRuleGrammar:
			// Only occurs for selectors inside blocks we do not parse; skip.
		case tcss.DeclarationGrammar, tcss.CustomPropertyGrammar:
			if !st.accepting() {
				continue
			}
			d := makeDecl(string(data), p.Values())
			f := st.top()
			if f == nil {
				continue
			}
			switch f.kind {
			case "rule":
				if f.rule != nil {
					f.rule.Decls = append(f.rule.Decls, d)
				}
			case "page":
				f.page.Decls = append(f.page.Decls, d)
			case "marginbox":
				if pg := st.enclosingPage(); pg != nil {
					pg.MarginBoxes[f.box] = append(pg.MarginBoxes[f.box], d)
				}
			case "overlay":
				if pg := st.enclosingPage(); pg != nil {
					pg.Overlay = append(pg.Overlay, d)
				}
			case "font-face":
				applyFontFaceDecl(f.face, d)
			}
		}
	}
}

func joinRaw(toks []tcss.Token) string {
	var sb strings.Builder
	for _, t := range toks {
		sb.Write(t.Data)
	}
	return sb.String()
}

// makeDecl converts raw tokens into a declaration, stripping !important.
func makeDecl(name string, raw []tcss.Token) Declaration {
	d := Declaration{Name: strings.ToLower(strings.TrimSpace(name))}
	toks := convertTokens(raw)
	// !important: delim '!' followed by ident 'important' at the end.
	n := len(toks)
	if n >= 2 && toks[n-2].Type == TokDelim && toks[n-2].Text == "!" && toks[n-1].Is("important") {
		d.Important = true
		toks = toks[:n-2]
	}
	d.Value = toks
	return d
}

// Tokenize parses component values from a string (used for custom
// property values).
func Tokenize(s string) []Token {
	l := tcss.NewLexer(parse.NewInputString(s))
	var raw []tcss.Token
	for {
		tt, data := l.Next()
		if tt == tcss.ErrorToken {
			break
		}
		raw = append(raw, tcss.Token{TokenType: tt, Data: append([]byte(nil), data...)})
	}
	return convertTokens(raw)
}

// convertTokens drops white space and nests function arguments.
func convertTokens(raw []tcss.Token) []Token {
	out, _ := convertUntil(raw, 0, false)
	return out
}

func convertUntil(raw []tcss.Token, i int, inFunc bool) ([]Token, int) {
	var out []Token
	for i < len(raw) {
		t := raw[i]
		data := string(t.Data)
		switch t.TokenType {
		case tcss.WhitespaceToken, tcss.CommentToken, tcss.SemicolonToken:
			i++
			continue
		case tcss.RightParenthesisToken:
			if inFunc {
				return out, i + 1
			}
			i++
			continue
		case tcss.FunctionToken:
			name := strings.TrimSuffix(data, "(")
			args, next := convertUntil(raw, i+1, true)
			i = next
			if strings.EqualFold(name, "url") && len(args) == 1 && args[0].Type == TokString {
				out = append(out, Token{Type: TokURL, Text: args[0].Text})
				continue
			}
			out = append(out, Token{Type: TokFunction, Text: name, Args: args})
			continue
		case tcss.LeftParenthesisToken:
			args, next := convertUntil(raw, i+1, true)
			i = next
			out = append(out, Token{Type: TokFunction, Text: "", Args: args})
			continue
		case tcss.IdentToken:
			out = append(out, Token{Type: TokIdent, Text: data})
		case tcss.NumberToken:
			v, _, _ := parseNumber(data)
			out = append(out, Token{Type: TokNumber, Text: data, Num: v})
		case tcss.DimensionToken:
			v, unit, _ := parseNumber(data)
			out = append(out, Token{Type: TokDimension, Text: data, Num: v, Unit: strings.ToLower(unit)})
		case tcss.PercentageToken:
			v, _, _ := parseNumber(strings.TrimSuffix(data, "%"))
			out = append(out, Token{Type: TokPercentage, Text: data, Num: v})
		case tcss.StringToken:
			out = append(out, Token{Type: TokString, Text: unquote(data)})
		case tcss.HashToken:
			out = append(out, Token{Type: TokHash, Text: data})
		case tcss.URLToken:
			// "url(x)", or "url(" and "url(x" when the input ends early.
			inner := data
			if j := strings.IndexByte(inner, '('); j >= 0 {
				inner = inner[j+1:]
			}
			inner = strings.TrimSpace(strings.TrimSuffix(inner, ")"))
			out = append(out, Token{Type: TokURL, Text: unquote(inner)})
		case tcss.CommaToken:
			out = append(out, Token{Type: TokComma, Text: ","})
		case tcss.DelimToken:
			if data == "/" {
				out = append(out, Token{Type: TokSlash, Text: "/"})
			} else {
				out = append(out, Token{Type: TokDelim, Text: data})
			}
		case tcss.CustomPropertyValueToken:
			// Raw value of a custom property: tokenize lazily when used.
			out = append(out, Token{Type: TokOther, Text: strings.TrimSpace(data)})
		case tcss.UnicodeRangeToken:
			out = append(out, Token{Type: TokOther, Text: data})
		default:
			out = append(out, Token{Type: TokOther, Text: data})
		}
		i++
	}
	return out, i
}

func unquote(s string) string {
	if len(s) >= 2 && (s[0] == '"' || s[0] == '\'') && s[len(s)-1] == s[0] {
		s = s[1 : len(s)-1]
	}
	if !strings.ContainsRune(s, '\\') {
		return s
	}
	// CSS escapes: \HEX{1,6} optional space, or \c.
	var sb strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c != '\\' || i+1 >= len(s) {
			sb.WriteByte(c)
			continue
		}
		j := i + 1
		for j < len(s) && j < i+7 && isHex(s[j]) {
			j++
		}
		if j > i+1 {
			v, err := strconv.ParseUint(s[i+1:j], 16, 32)
			if err == nil {
				sb.WriteRune(rune(v))
			}
			if j < len(s) && s[j] == ' ' {
				j++
			}
			i = j - 1
			continue
		}
		sb.WriteByte(s[i+1])
		i++
	}
	return sb.String()
}

func isHex(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

// parseSelectors splits a selector list, peeling pseudo-elements off each
// complex selector so cascadia only sees what it can match.
func parseSelectors(text string) []Selector {
	var out []Selector
	for _, part := range splitSelectorList(text) {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		pseudo := ""
		lower := strings.ToLower(part)
		for _, pe := range []string{"::before", "::after", ":before", ":after", "::marker", "::footnote-call", "::footnote-marker"} {
			if strings.HasSuffix(lower, pe) {
				pseudo = strings.TrimLeft(pe, ":")
				part = strings.TrimSpace(part[:len(part)-len(pe)])
				if part == "" {
					part = "*"
				}
				break
			}
		}
		sel, err := cascadia.Parse(part)
		if err != nil {
			continue
		}
		out = append(out, Selector{Sel: sel, Spec: sel.Specificity(), Pseudo: pseudo, Text: part})
	}
	return out
}

// splitSelectorList splits on commas outside parentheses and brackets.
func splitSelectorList(s string) []string {
	var parts []string
	depth := 0
	start := 0
	inStr := byte(0)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inStr != 0 {
			if c == inStr {
				inStr = 0
			}
			continue
		}
		switch c {
		case '"', '\'':
			inStr = c
		case '(', '[':
			depth++
		case ')', ']':
			depth--
		case ',':
			if depth == 0 {
				parts = append(parts, s[start:i])
				start = i + 1
			}
		}
	}
	parts = append(parts, s[start:])
	return parts
}

func applyFontFaceDecl(f *FontFace, d Declaration) {
	switch d.Name {
	case "font-family":
		if len(d.Value) > 0 {
			f.Family = d.Value[0].Text
		}
	case "font-weight":
		var ws []int
		for _, t := range d.Value {
			switch {
			case t.Type == TokNumber:
				ws = append(ws, int(t.Num))
			case t.Is("bold"):
				ws = append(ws, 700)
			case t.Is("normal"):
				ws = append(ws, 400)
			}
		}
		if len(ws) == 1 {
			f.Weight = [2]int{ws[0], ws[0]}
		} else if len(ws) >= 2 {
			f.Weight = [2]int{ws[0], ws[1]}
		}
	case "font-style":
		if len(d.Value) > 0 {
			switch {
			case d.Value[0].Is("italic"):
				f.Style = FontItalic
			case d.Value[0].Is("oblique"):
				f.Style = FontOblique
			}
		}
	case "src":
		var cur *FontSrc
		for _, t := range d.Value {
			switch {
			case t.Type == TokComma:
				cur = nil
			case t.Type == TokURL:
				f.Src = append(f.Src, FontSrc{URL: t.Text})
				cur = &f.Src[len(f.Src)-1]
			case t.Type == TokFunction && strings.EqualFold(t.Text, "local"):
				name := ""
				for _, a := range t.Args {
					name += a.Text
				}
				f.Src = append(f.Src, FontSrc{Local: name})
				cur = &f.Src[len(f.Src)-1]
			case t.Type == TokFunction && strings.EqualFold(t.Text, "format") && cur != nil:
				if len(t.Args) > 0 {
					cur.Format = strings.ToLower(t.Args[0].Text)
				}
			}
		}
	case "unicode-range":
		for _, t := range d.Value {
			if t.Type == TokOther || t.Type == TokIdent || t.Type == TokDimension || t.Type == TokNumber {
				if r, ok := parseUnicodeRange(t.Text); ok {
					f.UnicodeRange = append(f.UnicodeRange, r)
				}
			}
		}
	}
}

func parseUnicodeRange(s string) (RuneRange, bool) {
	s = strings.ToUpper(strings.TrimSpace(s))
	if !strings.HasPrefix(s, "U+") {
		return RuneRange{}, false
	}
	s = s[2:]
	if i := strings.IndexByte(s, '-'); i >= 0 {
		lo, err1 := strconv.ParseUint(s[:i], 16, 32)
		hi, err2 := strconv.ParseUint(s[i+1:], 16, 32)
		if err1 != nil || err2 != nil {
			return RuneRange{}, false
		}
		return RuneRange{rune(lo), rune(hi)}, true
	}
	if strings.ContainsRune(s, '?') {
		lo, err1 := strconv.ParseUint(strings.ReplaceAll(s, "?", "0"), 16, 32)
		hi, err2 := strconv.ParseUint(strings.ReplaceAll(s, "?", "F"), 16, 32)
		if err1 != nil || err2 != nil {
			return RuneRange{}, false
		}
		return RuneRange{rune(lo), rune(hi)}, true
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return RuneRange{}, false
	}
	return RuneRange{rune(v), rune(v)}, true
}

// Covers reports whether a font face declares coverage for r (no ranges
// means everything).
func (f *FontFace) Covers(r rune) bool {
	if len(f.UnicodeRange) == 0 {
		return true
	}
	for _, rr := range f.UnicodeRange {
		if r >= rr.Lo && r <= rr.Hi {
			return true
		}
	}
	return false
}

func (f FontFace) String() string {
	return fmt.Sprintf("@font-face %q %d-%d style=%d src=%d", f.Family, f.Weight[0], f.Weight[1], f.Style, len(f.Src))
}

// splitPagePrelude splits an @page prelude into (name, pseudo-class)
// pairs, one per comma-separated selector; recto and verso read as
// right and left.
func splitPagePrelude(prelude string) [][2]string {
	var out [][2]string
	for _, sel := range strings.Split(prelude, ",") {
		name, pseudo := strings.TrimSpace(sel), ""
		if i := strings.IndexByte(name, ':'); i >= 0 {
			name, pseudo = strings.TrimSpace(name[:i]), strings.ToLower(strings.TrimSpace(name[i+1:]))
		}
		switch pseudo {
		case "recto":
			pseudo = "right"
		case "verso":
			pseudo = "left"
		}
		out = append(out, [2]string{name, pseudo})
	}
	return out
}
