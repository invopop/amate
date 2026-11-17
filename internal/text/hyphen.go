package text

import (
	"bufio"
	"bytes"
	"embed"
	"strings"
	"sync"
	"unicode"
)

// Hyphenation patterns in the TeX format of the hyph-utf8 project; each
// file carries its own licence in its header (see hyph/README.md). They
// are stored brotli-compressed, like the fonts.
//
//go:embed hyph/*.tex.br
var patternFiles embed.FS

// Hyphenator finds the hyphenation points of words in one language with
// Liang's algorithm (TeX82, Appendix H) over a pattern set. The files'
// \hyphenation exception lists are not applied: the reference breaks
// "ca-ble" but leaves "table" whole, which is what the patterns alone say
// (Liang's exceptions add "ta-ble").
type Hyphenator struct {
	patterns map[string][]uint8 // letters → digit positions (len(letters)+1)
	maxLen   int
	// LeftMin and RightMin are the fewest letters allowed before and after
	// a hyphen; the reference uses two on each side (measured: "late-ly",
	// "re-ceptors").
	LeftMin, RightMin int
}

// languages maps a language subtag to its pattern file.
var languages = map[string]string{
	"en": "hyph-en-us.tex",
	"de": "hyph-de-1996.tex",
	"fr": "hyph-fr.tex",
	"es": "hyph-es.tex",
	"pt": "hyph-pt.tex",
	"it": "hyph-it.tex",
	"nl": "hyph-nl.tex",
}

var (
	hyphMu    sync.Mutex
	hyphCache = map[string]*Hyphenator{}
)

// HyphenatorFor returns the hyphenator of a BCP 47 language tag ("en",
// "en-US", "pt-BR"), or nil when no patterns are bundled for it. An
// empty tag means English, as it does for the reference.
func HyphenatorFor(lang string) *Hyphenator {
	tag := strings.ToLower(lang)
	if i := strings.IndexAny(tag, "-_"); i >= 0 {
		tag = tag[:i]
	}
	if tag == "" {
		tag = "en"
	}
	file, ok := languages[tag]
	if !ok {
		return nil
	}
	hyphMu.Lock()
	defer hyphMu.Unlock()
	if h, ok := hyphCache[tag]; ok {
		return h
	}
	data, err := patternFiles.ReadFile("hyph/" + file + ".br")
	if err == nil {
		data, err = decompress(data)
	}
	if err != nil {
		hyphCache[tag] = nil
		return nil
	}
	h := parsePatterns(data)
	hyphCache[tag] = h
	return h
}

// parsePatterns reads a TeX pattern file: the tokens inside \patterns{}
// and the words inside \hyphenation{}, comments stripped.
func parsePatterns(data []byte) *Hyphenator {
	h := &Hyphenator{patterns: map[string][]uint8{}, LeftMin: 2, RightMin: 2}
	section := ""
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		if i := strings.IndexByte(line, '%'); i >= 0 {
			line = line[:i]
		}
		for _, tok := range strings.Fields(line) {
			switch {
			case strings.HasPrefix(tok, `\patterns`):
				section = "patterns"
				tok = strings.TrimPrefix(tok, `\patterns`)
				tok = strings.TrimPrefix(tok, "{")
			case strings.HasPrefix(tok, `\hyphenation`):
				section = "exceptions"
				tok = strings.TrimPrefix(tok, `\hyphenation`)
				tok = strings.TrimPrefix(tok, "{")
			case strings.HasPrefix(tok, `\`):
				continue
			}
			if strings.HasSuffix(tok, "}") {
				tok = strings.TrimSuffix(tok, "}")
				defer func() { section = "" }()
			}
			if tok == "" {
				continue
			}
			if section == "patterns" {
				h.addPattern(tok)
			}
			if strings.Contains(line, "}") && strings.HasSuffix(line, "}") {
				section = ""
			}
		}
	}
	return h
}

func (h *Hyphenator) addPattern(tok string) {
	var letters []rune
	var digits []uint8
	digits = append(digits, 0)
	for _, r := range tok {
		if r >= '0' && r <= '9' {
			digits[len(digits)-1] = uint8(r - '0')
			continue
		}
		letters = append(letters, unicode.ToLower(r))
		digits = append(digits, 0)
	}
	if len(letters) == 0 {
		return
	}
	h.patterns[string(letters)] = digits
	if len(letters) > h.maxLen {
		h.maxLen = len(letters)
	}
}

// Points returns the positions inside word (indexes of the letter a hyphen
// would precede) where it may be hyphenated, honouring LeftMin and
// RightMin. The word is letters only; case is ignored.
func (h *Hyphenator) Points(word []rune) []int {
	n := len(word)
	if h == nil || n < h.LeftMin+h.RightMin {
		return nil
	}
	lower := make([]rune, n)
	for i, r := range word {
		lower[i] = unicode.ToLower(r)
	}
	var out []int
	// Dotted word: positions 0..n+2 between the characters of ".word.".
	w := make([]rune, 0, n+2)
	w = append(w, '.')
	w = append(w, lower...)
	w = append(w, '.')
	score := make([]uint8, len(w)+1)
	for i := 0; i < len(w); i++ {
		for j := i + 1; j <= len(w) && j-i <= h.maxLen; j++ {
			d, ok := h.patterns[string(w[i:j])]
			if !ok {
				continue
			}
			for k, v := range d {
				if v > score[i+k] {
					score[i+k] = v
				}
			}
		}
	}
	// score[p] is the value before w[p]; w[p] = word[p-1].
	for p := h.LeftMin; p <= n-h.RightMin; p++ {
		if score[p+1]%2 == 1 {
			out = append(out, p)
		}
	}
	return out
}
