package svg

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"

	"github.com/invopop/merino/internal/pdf"
	"github.com/invopop/merino/internal/text"
)

// Image is a parsed SVG document that can be painted as vector paths.
type Image struct {
	// W and H are the intrinsic size in points, as Size reports it
	// (0 when the document gives neither a size nor a viewBox).
	W, H float64

	viewBox [4]float64 // min-x, min-y, width, height in user units
	root    *node
	ids     map[string]*node
	skipped map[string]bool
	hasText bool
	// Shaper turns <text> into glyphs; without one text is skipped.
	Shaper TextShaper
}

// TextShaper shapes a string in a font for <text>: the caller supplies
// one backed by the document's fonts.
type TextShaper interface {
	Shape(s string, families []string, weight int, italic bool, size float64) []ShapedRun
}

// ShapedRun is a run of glyphs in one face, positioned from the run's
// start (X advances, Y is the baseline).
type ShapedRun struct {
	Face    *text.Face
	Glyphs  []pdf.PlacedGlyph
	Advance float64
}

// node is one element with its properties resolved: presentation
// attributes, overridden by <style> rules, overridden by the style
// attribute. Geometry attributes live in the same map.
type node struct {
	name     string
	props    map[string]string
	children []*node
	text     string // character data, for <style>
}

func (n *node) prop(name string) string { return n.props[name] }

// Parse reads an SVG document.
func Parse(data []byte) (*Image, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = false
	dec.Entity = xml.HTMLEntity
	dec.CharsetReader = func(_ string, in io.Reader) (io.Reader, error) { return in, nil }

	var root *node
	var stack []*node
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("svg: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			n := &node{name: t.Name.Local, props: map[string]string{}}
			for _, a := range t.Attr {
				// xlink:href and href share a key; namespace declarations
				// and xml:space are harmless extras.
				if _, dup := n.props[a.Name.Local]; dup && a.Name.Space != "" {
					continue
				}
				n.props[a.Name.Local] = a.Value
			}
			if len(stack) > 0 {
				p := stack[len(stack)-1]
				p.children = append(p.children, n)
			} else if root == nil {
				root = n
			}
			stack = append(stack, n)
		case xml.EndElement:
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		case xml.CharData:
			if len(stack) > 0 {
				top := stack[len(stack)-1]
				switch top.name {
				case "style":
					top.text += string(t)
				case "text", "tspan":
					// Character data keeps its place among tspans.
					top.children = append(top.children, &node{name: "#text", text: string(t), props: map[string]string{}})
				}
			}
		}
	}
	if root == nil || root.name != "svg" {
		return nil, errors.New("svg: no <svg> root element")
	}

	im := &Image{root: root, ids: map[string]*node{}, skipped: map[string]bool{}}
	var rules []rule
	im.walk(root, func(n *node) {
		if n.name == "style" {
			rules = append(rules, parseStyleSheet(n.text)...)
		}
	})
	sort.SliceStable(rules, func(i, j int) bool { return rules[i].sel.specificity() < rules[j].sel.specificity() })
	im.walk(root, func(n *node) {
		if id := n.props["id"]; id != "" {
			if _, dup := im.ids[id]; !dup {
				im.ids[id] = n
			}
		}
		inline := n.props["style"]
		for _, r := range rules {
			if r.sel.matches(n) {
				for k, v := range r.decls {
					n.props[k] = v
				}
			}
		}
		for k, v := range parseDeclarations(inline) {
			n.props[k] = v
		}
		switch n.name {
		case "image", "mask", "filter", "pattern", "foreignObject", "marker", "textPath":
			im.skipped[n.name] = true
		case "text":
			im.hasText = true
		case "linearGradient", "radialGradient":
			im.skipped["gradient"] = true
		}
	})

	im.W, im.H, _ = Size(data)
	if vb := numberList(root.props["viewBox"]); len(vb) == 4 && vb[2] > 0 && vb[3] > 0 {
		copy(im.viewBox[:], vb)
	} else {
		// No viewBox: user units are CSS px over the intrinsic size.
		w, h := im.W/0.75, im.H/0.75
		if w <= 0 {
			w = 300
		}
		if h <= 0 {
			h = 150
		}
		im.viewBox = [4]float64{0, 0, w, h}
	}
	return im, nil
}

// Unsupported lists the features present in the document that Paint
// ignores or approximates (text without a Shaper, raster images, masks,
// filters, patterns, markers; gradients are painted with their first
// stop colour).
func (im *Image) Unsupported() []string {
	out := make([]string, 0, len(im.skipped)+1)
	for k := range im.skipped {
		out = append(out, k)
	}
	if im.hasText && im.Shaper == nil {
		out = append(out, "text")
	}
	sort.Strings(out)
	return out
}

func (im *Image) walk(n *node, fn func(*node)) {
	fn(n)
	for _, c := range n.children {
		im.walk(c, fn)
	}
}

// selector is a simple selector: tag, .class, #id or a compound of them.
type selector struct {
	tag     string
	id      string
	classes []string
}

func (s selector) specificity() int {
	sp := len(s.classes) * 10
	if s.id != "" {
		sp += 100
	}
	if s.tag != "" {
		sp++
	}
	return sp
}

func (s selector) matches(n *node) bool {
	if s.tag != "" && s.tag != n.name {
		return false
	}
	if s.id != "" && s.id != n.props["id"] {
		return false
	}
	if len(s.classes) > 0 {
		have := strings.Fields(n.props["class"])
		for _, c := range s.classes {
			found := false
			for _, h := range have {
				if h == c {
					found = true
					break
				}
			}
			if !found {
				return false
			}
		}
	}
	return true
}

type rule struct {
	sel   selector
	decls map[string]string
}

// parseStyleSheet reads the rules of a <style> element. Only simple
// selectors are understood; rules with combinators, pseudo-classes or
// attribute selectors, and at-rules, are dropped.
func parseStyleSheet(css string) []rule {
	for {
		i := strings.Index(css, "/*")
		if i < 0 {
			break
		}
		j := strings.Index(css[i+2:], "*/")
		if j < 0 {
			css = css[:i]
			break
		}
		css = css[:i] + " " + css[i+2+j+2:]
	}
	var rules []rule
	for {
		open := strings.IndexByte(css, '{')
		if open < 0 {
			break
		}
		// Find the matching brace so that nested at-rule blocks are skipped whole.
		depth, end := 0, -1
		for i := open; i < len(css); i++ {
			if css[i] == '{' {
				depth++
			} else if css[i] == '}' {
				if depth--; depth == 0 {
					end = i
					break
				}
			}
		}
		if end < 0 {
			break
		}
		prelude, body := css[:open], css[open+1:end]
		css = css[end+1:]
		if strings.HasPrefix(strings.TrimSpace(prelude), "@") {
			continue
		}
		decls := parseDeclarations(body)
		if len(decls) == 0 {
			continue
		}
		for _, s := range strings.Split(prelude, ",") {
			if sel, ok := parseSelector(strings.TrimSpace(s)); ok {
				rules = append(rules, rule{sel: sel, decls: decls})
			}
		}
	}
	return rules
}

func parseSelector(s string) (selector, bool) {
	var sel selector
	if s == "" || strings.ContainsAny(s, " \t\r\n>+~:[") {
		return sel, false
	}
	for s != "" {
		kind := byte(0)
		if s[0] == '.' || s[0] == '#' {
			kind, s = s[0], s[1:]
		}
		end := strings.IndexAny(s, ".#")
		if end < 0 {
			end = len(s)
		}
		name := s[:end]
		s = s[end:]
		if name == "" {
			return sel, false
		}
		switch kind {
		case '.':
			sel.classes = append(sel.classes, name)
		case '#':
			sel.id = name
		default:
			if name != "*" {
				sel.tag = name
			}
		}
	}
	return sel, true
}

// parseDeclarations reads "name: value; …".
func parseDeclarations(s string) map[string]string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	out := map[string]string{}
	for _, d := range strings.Split(s, ";") {
		name, val, ok := strings.Cut(d, ":")
		if !ok {
			continue
		}
		name = strings.ToLower(strings.TrimSpace(name))
		val = strings.TrimSpace(val)
		if i := strings.Index(strings.ToLower(val), "!important"); i >= 0 {
			val = strings.TrimSpace(val[:i])
		}
		if name != "" && val != "" {
			out[name] = val
		}
	}
	return out
}

// userLength converts a length to user units (CSS px); percentages
// resolve against ref.
func userLength(s string, ref float64) (float64, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	i := len(s)
	for i > 0 && (s[i-1] == '%' || (s[i-1] >= 'a' && s[i-1] <= 'z') || (s[i-1] >= 'A' && s[i-1] <= 'Z')) {
		// Keep the exponent of numbers like 1e3 with the number.
		if (s[i-1] == 'e' || s[i-1] == 'E') && i < len(s) && (isDigit(s[i]) || s[i] == '-' || s[i] == '+') {
			break
		}
		i--
	}
	v, err := strconv.ParseFloat(strings.TrimSpace(s[:i]), 64)
	if err != nil {
		return 0, false
	}
	switch strings.ToLower(s[i:]) {
	case "", "px":
		return v, true
	case "pt":
		return v * 96 / 72, true
	case "pc":
		return v * 16, true
	case "mm":
		return v * 96 / 25.4, true
	case "cm":
		return v * 96 / 2.54, true
	case "in":
		return v * 96, true
	case "em", "rem":
		return v * 16, true
	case "ex":
		return v * 8, true
	case "%":
		return v * ref / 100, true
	}
	return 0, false
}
