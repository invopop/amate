package text

import (
	"archive/tar"
	"bytes"
	_ "embed" // the bundled fonts
	"fmt"
	"io"
	"path"
	"strings"
	"sync"

	"github.com/andybalholm/brotli"
	"github.com/go-text/typesetting/font"
	ot "github.com/go-text/typesetting/font/opentype"

	"github.com/invopop/merino/internal/css"
)

// The bundled fonts are the ones the production renderer image falls
// back to (Liberation 2.x for the generic families and Noto Sans Arabic),
// so metrics match the references, plus Noto Emoji (monochrome, the
// weight-400 instance of Google Fonts' variable font) as the last
// fallback, for the emoji and symbols no other font has. The reference's
// own two-glyph last-resort font is not redistributable; a rune no font
// covers is drawn as the primary face's .notdef instead.
//
// The files are stored as one brotli-compressed tar (5.8 MB of TrueType
// in 2.1 MB; one stream, since the faces share much), decoded on first
// use. `brotli -dc fonts.tar.br | tar -t` lists them.
//
//go:embed fonts/fonts.tar.br
var bundledTar []byte

var (
	bundledOnce  sync.Once
	bundledFaces []*loadedFace
	archiveOnce  sync.Once
	archive      map[string][]byte
	errArchive   error
)

// bundledSpec describes one embedded file.
type bundledSpec struct {
	file   string
	family string
	weight int
	style  css.FontStyle
}

var bundledSpecs = []bundledSpec{
	{"LiberationSans-Regular.ttf", "Liberation Sans", 400, css.FontNormal},
	{"LiberationSans-Bold.ttf", "Liberation Sans", 700, css.FontNormal},
	{"LiberationSans-Italic.ttf", "Liberation Sans", 400, css.FontItalic},
	{"LiberationSans-BoldItalic.ttf", "Liberation Sans", 700, css.FontItalic},
	{"LiberationSerif-Regular.ttf", "Liberation Serif", 400, css.FontNormal},
	{"LiberationSerif-Bold.ttf", "Liberation Serif", 700, css.FontNormal},
	{"LiberationSerif-Italic.ttf", "Liberation Serif", 400, css.FontItalic},
	{"LiberationSerif-BoldItalic.ttf", "Liberation Serif", 700, css.FontItalic},
	{"LiberationMono-Regular.ttf", "Liberation Mono", 400, css.FontNormal},
	{"LiberationMono-Bold.ttf", "Liberation Mono", 700, css.FontNormal},
	{"LiberationMono-Italic.ttf", "Liberation Mono", 400, css.FontItalic},
	{"LiberationMono-BoldItalic.ttf", "Liberation Mono", 700, css.FontItalic},
	{"NotoSansArabic-Regular.ttf", "Noto Sans Arabic", 400, css.FontNormal},
	{"NotoSansArabic-Bold.ttf", "Noto Sans Arabic", 700, css.FontNormal},
	{"NotoEmoji-Regular.ttf", "Noto Emoji", 400, css.FontNormal},
}

// fallbackOrder lists bundled families tried for glyphs the document's
// fonts lack.
var fallbackOrder = []string{"Liberation Sans", "Noto Sans Arabic", "Liberation Serif", "Noto Emoji"}

// aliases map generic and well-known family names to bundled families.
var aliases = map[string]string{
	"sans-serif": "Liberation Sans", "system-ui": "Liberation Sans", "ui-sans-serif": "Liberation Sans",
	"arial": "Liberation Sans", "helvetica": "Liberation Sans", "helvetica neue": "Liberation Sans",
	"liberation sans": "Liberation Sans", "arimo": "Liberation Sans",
	"serif": "Liberation Serif", "times": "Liberation Serif", "times new roman": "Liberation Serif",
	"liberation serif": "Liberation Serif", "tinos": "Liberation Serif", "georgia": "Liberation Serif",
	"monospace": "Liberation Mono", "courier": "Liberation Mono", "courier new": "Liberation Mono",
	"liberation mono": "Liberation Mono", "cousine": "Liberation Mono", "ui-monospace": "Liberation Mono",
	"noto sans arabic": "Noto Sans Arabic", "noto emoji": "Noto Emoji",
	"cursive": "Liberation Serif", "fantasy": "Liberation Sans",
}

// BundledFont returns the TrueType bytes of a bundled file by its name
// ("LiberationMono-Regular.ttf").
func BundledFont(file string) ([]byte, error) {
	archiveOnce.Do(func() {
		archive = map[string][]byte{}
		tr := tar.NewReader(brotli.NewReader(bytes.NewReader(bundledTar)))
		for {
			h, err := tr.Next()
			if err == io.EOF {
				return
			}
			if err == nil {
				var data []byte
				if data, err = io.ReadAll(tr); err == nil {
					archive[path.Base(h.Name)] = data
					continue
				}
			}
			errArchive = fmt.Errorf("bundled fonts: %w", err)
			return
		}
	})
	if errArchive != nil {
		return nil, errArchive
	}
	data, ok := archive[file]
	if !ok {
		return nil, fmt.Errorf("no bundled font %s", file)
	}
	return data, nil
}

// decompress inflates a brotli-compressed embedded file.
func decompress(data []byte) ([]byte, error) {
	return io.ReadAll(brotli.NewReader(bytes.NewReader(data)))
}

func loadBundled() []*loadedFace {
	bundledOnce.Do(func() {
		for _, sp := range bundledSpecs {
			data, err := BundledFont(sp.file)
			if err != nil {
				continue
			}
			ld, err := ot.NewLoader(bytes.NewReader(data))
			if err != nil {
				continue
			}
			ft, err := font.NewFont(ld)
			if err != nil {
				continue
			}
			bundledFaces = append(bundledFaces, &loadedFace{
				decl:   css.FontFace{Family: sp.family, Weight: [2]int{sp.weight, sp.weight}, Style: sp.style},
				data:   data,
				parsed: ft,
			})
		}
	})
	return bundledFaces
}

// bundledFamily resolves a requested family to a bundled one, if any.
func bundledFamily(name string) string {
	if fam, ok := aliases[strings.ToLower(strings.TrimSpace(name))]; ok {
		return fam
	}
	return ""
}

// bestOf picks the face of a family nearest to weight/style among cands.
func bestOf(cands []*loadedFace, family string, weight int, style css.FontStyle) *loadedFace {
	var best *loadedFace
	bestScore := 0
	for _, lf := range cands {
		if !strings.EqualFold(lf.decl.Family, family) {
			continue
		}
		s := 0
		if (lf.decl.Style == css.FontNormal) != (style == css.FontNormal) {
			s += 10000
		}
		lo, hi := lf.decl.Weight[0], lf.decl.Weight[1]
		switch {
		case weight >= lo && weight <= hi:
		case weight < lo:
			s += (lo - weight) * 2
			if weight >= 400 && weight <= 500 && lo <= 500 {
				s -= lo - weight
			}
		default:
			s += (weight - hi) * 2
		}
		if best == nil || s < bestScore {
			best, bestScore = lf, s
		}
	}
	return best
}
