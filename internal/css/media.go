package css

import (
	"regexp"
	"strconv"
	"strings"
)

// Letter in CSS pixels, the page the default evaluator assumes: the
// reference renderer's default page without a locale (measured).
const (
	defaultWidthPx  = 816
	defaultHeightPx = 1056
)

var defaultMedia = MediaFor(defaultWidthPx, defaultHeightPx)

// PrintMedia evaluates a media query for a Letter print page; see MediaFor.
func PrintMedia(query string) bool { return defaultMedia(query) }

// MediaFor returns the evaluator for a print page of the given size in
// CSS pixels. It follows the reference renderer: the media type is print
// (and `all`), `width`/`height` features measure the page box,
// orientation follows from them, the colour scheme is light, the
// resolution is high, and interaction features (hover, pointer) and
// anything unknown are false.
func MediaFor(widthPx, heightPx float64) Media {
	return func(query string) bool {
		for _, q := range strings.Split(query, ",") {
			if evalMediaQuery(strings.ToLower(strings.TrimSpace(q)), widthPx, heightPx) {
				return true
			}
		}
		return false
	}
}

// evalMediaQuery evaluates one comma-free query: [not|only] [type] [and
// (feature)]*, or alternatives joined by "or", any of which matching.
func evalMediaQuery(q string, w, h float64) bool {
	if q == "" {
		return true
	}
	if alts := splitTopLevel(q, " or "); len(alts) > 1 {
		// Media Queries 4 lets "or" join conditions only, never a
		// negated query or a media type: those are invalid and match
		// nothing.
		for _, a := range alts {
			a = strings.TrimSpace(a)
			if strings.HasPrefix(a, "not ") || !strings.HasPrefix(a, "(") {
				return false
			}
		}
		for _, a := range alts {
			if evalMediaQuery(strings.TrimSpace(a), w, h) {
				return true
			}
		}
		return false
	}
	neg, ok := false, true
	for rest := strings.TrimSpace(q); rest != ""; rest = strings.TrimSpace(rest) {
		if rest[0] == '(' {
			depth, i := 0, 0
			for ; i < len(rest); i++ {
				if rest[i] == '(' {
					depth++
				} else if rest[i] == ')' {
					depth--
					if depth == 0 {
						break
					}
				}
			}
			if i >= len(rest) {
				return false
			}
			if !evalMediaFeature(rest[1:i], w, h) {
				ok = false
			}
			rest = rest[i+1:]
			continue
		}
		word := rest
		if j := strings.IndexAny(rest, " ("); j >= 0 {
			word, rest = rest[:j], rest[j:]
		} else {
			rest = ""
		}
		switch word {
		case "not":
			neg = !neg
		case "only", "and", "or":
		case "print", "all":
		default:
			// screen, speech, tv… and unknown types.
			ok = false
		}
	}
	if neg {
		return !ok
	}
	return ok
}

// splitTopLevel splits s at sep outside parentheses.
func splitTopLevel(s, sep string) []string {
	var out []string
	depth, start := 0, 0
	for i := 0; i < len(s); i++ {
		switch {
		case s[i] == '(':
			depth++
		case s[i] == ')':
			depth--
		case depth == 0 && strings.HasPrefix(s[i:], sep):
			out = append(out, s[start:i])
			start = i + len(sep)
			i = start - 1
		}
	}
	return append(out, s[start:])
}

var rangeOp = regexp.MustCompile(`\s*(<=|>=|<|>|=)\s*`)

// evalMediaFeature evaluates the inside of one parenthesised feature.
func evalMediaFeature(f string, w, h float64) bool {
	f = strings.TrimSpace(f)
	if strings.ContainsAny(f, "<>=") && !strings.Contains(f, ":") {
		return evalMediaRange(f, w, h)
	}
	name, val, _ := strings.Cut(f, ":")
	name, val = strings.TrimSpace(name), strings.TrimSpace(val)
	switch name {
	case "width":
		return val == "" || absf(mediaLength(val, w, h)-w) < 0.5
	case "min-width":
		return w >= mediaLength(val, w, h)
	case "max-width":
		return w <= mediaLength(val, w, h)
	case "height":
		return val == "" || absf(mediaLength(val, w, h)-h) < 0.5
	case "min-height":
		return h >= mediaLength(val, w, h)
	case "max-height":
		return h <= mediaLength(val, w, h)
	case "orientation":
		return val == "" || (val == "portrait") == (h >= w)
	case "aspect-ratio", "min-aspect-ratio", "max-aspect-ratio":
		return evalAspect(name, val, w, h)
	case "prefers-color-scheme":
		return val == "" || val == "light"
	case "prefers-reduced-motion", "prefers-contrast", "prefers-reduced-transparency":
		return val == "" || val == "no-preference"
	case "resolution", "min-resolution", "-webkit-min-device-pixel-ratio", "min-device-pixel-ratio", "-webkit-device-pixel-ratio", "device-pixel-ratio":
		return true
	case "max-resolution", "-webkit-max-device-pixel-ratio", "max-device-pixel-ratio":
		return false
	case "color", "color-gamut", "forced-colors":
		return name != "forced-colors" || val == "none"
	case "hover", "any-hover", "pointer", "any-pointer":
		return val == "none"
	}
	return false
}

// evalMediaRange handles the level 4 range syntax: `width >= 500px` and
// `500px <= width <= 900px`.
func evalMediaRange(f string, w, h float64) bool {
	parts := rangeOp.Split(f, -1)
	ops := rangeOp.FindAllStringSubmatch(f, -1)
	if len(parts) != len(ops)+1 || len(ops) == 0 || len(ops) > 2 {
		return false
	}
	for i, op := range ops {
		if !compareMedia(strings.TrimSpace(parts[i]), op[1], strings.TrimSpace(parts[i+1]), w, h) {
			return false
		}
	}
	return true
}

func compareMedia(a, op, b string, w, h float64) bool {
	av, aok := mediaOperand(a, w, h)
	bv, bok := mediaOperand(b, w, h)
	if !aok || !bok {
		return false
	}
	switch op {
	case "<":
		return av < bv
	case "<=":
		return av <= bv
	case ">":
		return av > bv
	case ">=":
		return av >= bv
	}
	return absf(av-bv) < 0.5
}

func mediaOperand(s string, w, h float64) (float64, bool) {
	switch s {
	case "width":
		return w, true
	case "height":
		return h, true
	}
	if s == "" {
		return 0, false
	}
	return mediaLength(s, w, h), true
}

func evalAspect(name, val string, w, h float64) bool {
	num, den, ok := strings.Cut(val, "/")
	if !ok {
		return false
	}
	n, err1 := strconv.ParseFloat(strings.TrimSpace(num), 64)
	d, err2 := strconv.ParseFloat(strings.TrimSpace(den), 64)
	if err1 != nil || err2 != nil || d == 0 {
		return false
	}
	want, have := n/d, w/h
	switch name {
	case "min-aspect-ratio":
		return have >= want
	case "max-aspect-ratio":
		return have <= want
	}
	return absf(have-want) < 0.01
}

// mediaLength converts a media feature length to CSS pixels.
func mediaLength(s string, w, h float64) float64 {
	s = strings.TrimSpace(s)
	i := len(s)
	for i > 0 && (s[i-1] < '0' || s[i-1] > '9') && s[i-1] != '.' {
		i--
	}
	v, err := strconv.ParseFloat(s[:i], 64)
	if err != nil {
		return 0
	}
	switch s[i:] {
	case "", "px":
		return v
	case "pt":
		return v * 96 / 72
	case "pc":
		return v * 16
	case "in":
		return v * 96
	case "cm":
		return v * 96 / 2.54
	case "mm":
		return v * 96 / 25.4
	case "q":
		return v * 96 / 101.6
	case "em", "rem", "ch":
		return v * 16
	case "vw":
		return v * w / 100
	case "vh":
		return v * h / 100
	}
	return v
}

func absf(x float64) float64 {
	if x < 0 {
		return -x
	}
	return x
}
