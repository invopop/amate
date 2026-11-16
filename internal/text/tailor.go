package text

import (
	"sort"
	"unicode"
)

// tailorBreaks adjusts UAX#14 break opportunities to match the reference
// renderer's line breaking where it departs from the default rules
// (probed with narrow boxes):
//
//   - no break after a hyphen-minus that follows a digit ("9078-cb1e",
//     "a1-b2"), while "test-f368" still breaks after the hyphen;
//   - no break after U+2010 HYPHEN;
//   - no break after '?' or '!' when a letter or digit follows ("abc?def");
//   - an en dash allows a break before it as well as after, like an em dash.
func tailorBreaks(text []rune, br []Break) []Break {
	out := br[:0]
	seen := make(map[int]bool, len(br))
	for _, b := range br {
		p := b.Pos
		if !b.Mandatory && p > 0 && p < len(text) {
			prev, next := text[p-1], text[p]
			switch {
			case prev == '-' && p >= 2 && unicode.IsDigit(text[p-2]):
				continue
			case prev == '‐':
				continue
			case (prev == '?' || prev == '!') && (unicode.IsLetter(next) || unicode.IsDigit(next)):
				continue
			case prev == '|' && !unicode.IsSpace(next):
				// "SERVICES |FORFAIT": the bar stays with the word after it.
				continue
			}
		}
		out = append(out, b)
		seen[p] = true
	}
	added := false
	for i, r := range text {
		if seen[i] || i == 0 {
			continue
		}
		switch {
		case r == '–' && !unicode.IsSpace(text[i-1]):
			out = append(out, Break{Pos: i})
			added = true
		case text[i-1] == ' ' && r != ' ' && !afterOpening(text, i-1):
			// the reference breaks after a space even before '/', '!' or ')',
			// where UAX#14 LB13 forbids it ("Company / شركة").
			out = append(out, Break{Pos: i})
			added = true
		}
	}
	if added {
		sort.Slice(out, func(i, j int) bool { return out[i].Pos < out[j].Pos })
	}
	return out
}

// afterOpening reports whether the spaces ending at text[i] follow an
// opening bracket (UAX#14 LB14: no break after "( ").
func afterOpening(text []rune, i int) bool {
	for i >= 0 && text[i] == ' ' {
		i--
	}
	if i < 0 {
		return false
	}
	switch text[i] {
	case '(', '[', '{', '«', '‹', '“', '‘':
		return true
	}
	return false
}
