package css

import (
	"strings"
	"testing"
)

// TestQuotesFor checks the language lookup: any case, underscores for
// hyphens, subtags dropped one at a time until a language is known, and
// English marks for an unknown one.
func TestQuotesFor(t *testing.T) {
	for lang, want := range map[string]string{
		"fr":            "«»«»",
		"de":            "„“‚‘",
		"de-CH":         "«»‹›",
		"de-AT":         "„“‚‘",
		"DE_ch":         "«»‹›",
		" ja ":          "「」『』",
		"zh":            "“”‘’",
		"zh-Hant-TW":    "「」『』",
		"zh-Hans-CN":    "“”‘’",
		"pt-PT":         "«»“”",
		"pt-BR":         "“”‘’",
		"x-unknown":     "“”‘’",
		"":              "“”‘’",
		"-":             "“”‘’",
		"es-419-u-co-x": "«»“”",
	} {
		q := QuotesFor(lang)
		if got := strings.Join(q, ""); got != want || len(q) != 4 {
			t.Errorf("QuotesFor(%q) = %q, want %q", lang, q, want)
		}
	}
}
