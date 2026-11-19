package css

import "strings"

// Quotation marks by language for quotes: auto, outer pair then inner
// pair, from CLDR as the HTML rendering section lists them. A language
// is looked up with its subtags and then without them, one at a time.
var langQuotes = map[string]string{
	"af": "“”‘’", "am": "«»‹›", "ar": "”“’‘", "az": "«»‹›", "be": "«»„“", "bg": "„“„“",
	"bn": "“”‘’", "bs": "„“‘’", "ca": "«»“”", "chr": "“”‘’", "cs": "„“‚‘", "cy": "‘’“”",
	"da": "“”‘’", "de": "„“‚‘", "de-ch": "«»‹›", "el": "«»“”", "en": "“”‘’", "es": "«»“”",
	"et": "„“‚‘", "eu": "«»‹›", "fa": "«»‹›", "fi": "””’’", "fil": "“”‘’", "fr": "«»«»",
	"fr-ch": "«»‹›", "ga": "“”‘’", "gl": "“”‘’", "gu": "“”‘’", "he": "””’’", "hi": "“”‘’",
	"hr": "„“‚‘", "hu": "„”»«", "hy": "«»«»", "id": "“”‘’", "is": "„“‚‘", "it": "«»“”",
	"ja": "「」『』", "ka": "„“«»", "kk": "«»„“", "km": "“”‘’", "kn": "“”‘’", "ko": "“”‘’",
	"lo": "“”‘’", "lt": "„“„“", "lv": "„“„“", "mk": "„“‚‘", "ml": "“”‘’", "mn": "“”‘’",
	"mr": "“”‘’", "ms": "“”‘’", "my": "“”‘’", "nb": "«»‘’", "ne": "“”‘’", "nl": "‘’‘’",
	"nn": "«»‘’", "no": "«»‘’", "pa": "“”‘’", "pl": "„”«»", "pt": "“”‘’", "pt-pt": "«»“”",
	"ro": "„”«»", "ru": "«»„“", "si": "“”‘’", "sk": "„“‚‘", "sl": "„“‚‘", "sq": "«»“”",
	"sr": "„“‘’", "sv": "””’’", "sw": "“”‘’", "ta": "“”‘’", "te": "“”‘’", "th": "“”‘’",
	"tr": "“”‘’", "uk": "«»„“", "ur": "”“’‘", "uz": "“”’‘", "vi": "“”‘’", "zh": "“”‘’",
	"zh-hant": "「」『』", "zh-tw": "「」『』", "zh-hk": "「」『』", "zu": "“”‘’",
}

// QuotesFor returns the quotation marks of a language (a BCP 47 tag,
// any case), English ones when it is unknown.
func QuotesFor(lang string) []string {
	tag := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(lang), "_", "-"))
	for tag != "" {
		if q, ok := langQuotes[tag]; ok {
			var out []string
			for _, r := range q {
				out = append(out, string(r))
			}
			return out
		}
		i := strings.LastIndex(tag, "-")
		if i < 0 {
			break
		}
		tag = tag[:i]
	}
	return []string{"“", "”", "‘", "’"}
}
