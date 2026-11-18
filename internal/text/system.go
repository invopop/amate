package text

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"log"
	"os"
	"sort"
	"strings"
	"sync"

	"github.com/go-text/typesetting/font"
	ot "github.com/go-text/typesetting/font/opentype"
	"github.com/go-text/typesetting/fontscan"

	"github.com/invopop/merino/internal/css"
)

// Fallback chains. A glyph no requested family has is looked for in
// the bundled fonts and, when Options.SystemFonts is set, in the fonts
// installed on the machine, in the order the production image's
// renderer was measured to use them (DESIGN.md, Fonts): with a
// sans-serif generic in the family list it reaches for the Noto Sans
// faces of each script and the Baekmuk and UMing CJK fonts; with a
// serif generic, or no generic at all (Inter alone, "Geist Mono",
// monospace), for Liberation Serif, Noto Naskh Arabic, Garuda, the
// Lohit faces, Khmer OS, LKLUG and UMing. OpenSymbol supplies the
// dingbats neither Liberation nor the script fonts have.

// chainEntry is one family of a fallback chain, bundled or installed.
type chainEntry struct {
	family  string
	bundled bool
}

var sansChain = []chainEntry{
	{"Liberation Sans", true}, {"Noto Sans Arabic", true}, {"Liberation Serif", true},
	{"Noto Sans Thai", false}, {"Noto Sans Devanagari", false}, {"Noto Sans Bengali", false},
	{"Noto Sans Gurmukhi", false}, {"Noto Sans Gujarati", false}, {"Noto Sans Tamil", false},
	{"Noto Sans Telugu", false}, {"Noto Sans Kannada", false}, {"Noto Sans Malayalam", false},
	{"Noto Sans Sinhala", false}, {"Noto Sans Khmer", false}, {"Noto Sans Lao", false},
	{"Noto Sans Myanmar", false}, {"OpenSymbol", false}, {"Baekmuk Gulim", false},
	{"AR PL UMing CN", false}, {"Noto Emoji", true},
}

var serifChain = []chainEntry{
	{"Liberation Serif", true}, {"Noto Naskh Arabic", false}, {"Noto Sans Arabic", true},
	{"Liberation Sans", true}, {"Garuda", false}, {"Lohit Devanagari", false},
	{"Lohit Bengali", false}, {"Noto Serif Gurmukhi", false}, {"Lohit Gujarati", false},
	{"Lohit Tamil", false}, {"Lohit Telugu", false}, {"Lohit Kannada", false},
	{"Lohit Malayalam", false}, {"LKLUG", false}, {"Khmer OS", false}, {"Noto Serif Lao", false},
	{"Noto Serif Myanmar", false}, {"OpenSymbol", false}, {"AR PL UMing CN", false},
	{"Baekmuk Batang", false}, {"Noto Emoji", true},
}

// sansContext reports whether a family list falls back through the
// sans chain: the first generic among serif and sans-serif decides, and
// a list with neither (monospace, system-ui, unknown names) takes the
// serif chain, as measured.
func sansContext(families []string) bool {
	for _, fam := range families {
		switch strings.ToLower(strings.TrimSpace(fam)) {
		case "sans-serif":
			return true
		case "serif":
			return false
		}
	}
	return false
}

// fallbackChain picks the chain for a family list.
func fallbackChain(families []string) []chainEntry {
	if sansContext(families) {
		return sansChain
	}
	return serifChain
}

// sysIndex is the machine's fonts by normalised family name, built once
// per process from go-text's scan of the usual directories (and the
// ones fontconfig's configuration names).
type sysIndex struct {
	byFamily map[string][]fontscan.Footprint
	families []string // sorted keys, for a deterministic last resort
}

var (
	sysOnce   sync.Once
	sysIdx    *sysIndex
	errSystem error
)

// systemIndex scans the installed fonts on first use. cacheDir holds
// go-text's index across processes; empty uses its default.
func systemIndex(logger *log.Logger, cacheDir string) (*sysIndex, error) {
	sysOnce.Do(func() {
		fps, err := fontscan.SystemFonts(logger, cacheDir)
		if err != nil {
			errSystem = err
			return
		}
		idx := &sysIndex{byFamily: map[string][]fontscan.Footprint{}}
		for _, fp := range fps {
			key := font.NormalizeFamily(fp.Family)
			if _, ok := idx.byFamily[key]; !ok {
				idx.families = append(idx.families, key)
			}
			idx.byFamily[key] = append(idx.byFamily[key], fp)
		}
		sort.Strings(idx.families)
		sysIdx = idx
	})
	return sysIdx, errSystem
}

// sysFont is a parsed installed font, shared by every font set of the
// process: fonts are read-only once parsed, and the CJK collections are
// tens of megabytes.
type sysFont struct {
	parsed     *font.Font
	data       []byte
	collection bool
	psName     string // the font's own PostScript name, the PDF's /BaseFont
}

var (
	sysFontsMu sync.Mutex
	sysFonts   = map[fontscan.Location]*sysFont{}
)

// loadSystemFont parses the font at a location once.
func loadSystemFont(loc fontscan.Location) (*sysFont, error) {
	sysFontsMu.Lock()
	defer sysFontsMu.Unlock()
	if sf, ok := sysFonts[loc]; ok {
		if sf == nil {
			return nil, fmt.Errorf("font %s could not be read", loc.File)
		}
		return sf, nil
	}
	sf, err := parseSystemFont(loc)
	if err != nil {
		sysFonts[loc] = nil
		return nil, err
	}
	sysFonts[loc] = sf
	return sf, nil
}

func parseSystemFont(loc fontscan.Location) (*sysFont, error) {
	raw, err := os.ReadFile(loc.File)
	if err != nil {
		return nil, err
	}
	data, err := toSFNT(raw)
	if err != nil {
		return nil, err
	}
	collection := bytes.HasPrefix(data, []byte("ttcf"))
	var ld *ot.Loader
	if collection {
		lds, err := ot.NewLoaders(bytes.NewReader(data))
		if err != nil {
			return nil, err
		}
		if int(loc.Index) >= len(lds) {
			return nil, fmt.Errorf("font %s has no face %d", loc.File, loc.Index)
		}
		ld = lds[loc.Index]
	} else if ld, err = ot.NewLoader(bytes.NewReader(data)); err != nil {
		return nil, err
	}
	ft, err := font.NewFont(ld)
	if err != nil {
		return nil, err
	}
	return &sysFont{parsed: ft, data: data, collection: collection, psName: postScriptName(ld)}, nil
}

// postScriptName reads name ID 6 of a font's name table: a Windows
// Unicode record first, then a Macintosh one. Empty when there is none
// or it is not a plain ASCII name.
func postScriptName(ld *ot.Loader) string {
	tbl, err := ld.RawTable(ot.MustNewTag("name"))
	if err != nil || len(tbl) < 6 {
		return ""
	}
	count := int(binary.BigEndian.Uint16(tbl[2:]))
	strOff := int(binary.BigEndian.Uint16(tbl[4:]))
	best := ""
	for i := 0; i < count && 6+12*(i+1) <= len(tbl); i++ {
		rec := tbl[6+12*i:]
		platform, encoding, id := binary.BigEndian.Uint16(rec), binary.BigEndian.Uint16(rec[2:]), binary.BigEndian.Uint16(rec[6:])
		if id != 6 {
			continue
		}
		n, off := int(binary.BigEndian.Uint16(rec[8:])), int(binary.BigEndian.Uint16(rec[10:]))
		if strOff+off+n > len(tbl) {
			continue
		}
		raw := tbl[strOff+off : strOff+off+n]
		var name string
		switch {
		case platform == 3 && encoding == 1 || platform == 0: // UTF-16BE
			var b strings.Builder
			for j := 0; j+1 < len(raw); j += 2 {
				b.WriteRune(rune(binary.BigEndian.Uint16(raw[j:])))
			}
			name = b.String()
		case platform == 1 && encoding == 0: // Macintosh Roman
			name = string(raw)
		default:
			continue
		}
		for _, r := range name {
			if r <= ' ' || r > '~' || strings.ContainsRune("[](){}<>/%", r) {
				name = ""
				break
			}
		}
		if name == "" {
			continue
		}
		if platform == 3 {
			return name
		}
		best = name
	}
	return best
}

// systemFamily finds an installed face of a family, nearest to the
// weight and style, with a glyph for r (r < 0: any face of the family).
func (f *Fonts) systemFamily(family string, r rune, weight int, style css.FontStyle) *Face {
	if !f.opts.SystemFonts {
		return nil
	}
	idx, err := f.sysIndex()
	if err != nil {
		return nil
	}
	fps := idx.byFamily[font.NormalizeFamily(family)]
	return f.nearestSystem(fps, r, weight, style)
}

// systemAny finds any installed face with a glyph for r, families in
// name order so the choice does not move between runs.
func (f *Fonts) systemAny(r rune, weight int, style css.FontStyle) *Face {
	if !f.opts.SystemFonts {
		return nil
	}
	idx, err := f.sysIndex()
	if err != nil {
		return nil
	}
	for _, fam := range idx.families {
		if face := f.nearestSystem(idx.byFamily[fam], r, weight, style); face != nil {
			return face
		}
	}
	return nil
}

func (f *Fonts) sysIndex() (*sysIndex, error) {
	cache := ""
	if f.opts.CacheDir != "" {
		cache = f.opts.CacheDir + "/fontscan"
	}
	idx, err := systemIndex(f.logger, cache)
	if err != nil {
		f.logger.Printf("system fonts: %v", err)
	}
	return idx, err
}

// nearestSystem picks, among the footprints covering r, the one nearest
// to the weight and style, and loads it; a footprint whose file cannot
// be read is skipped.
func (f *Fonts) nearestSystem(fps []fontscan.Footprint, r rune, weight int, style css.FontStyle) *Face {
	score := func(fp fontscan.Footprint) int {
		s := 0
		if (fp.Aspect.Style == font.StyleItalic) != (style != css.FontNormal) {
			s += 10000
		}
		w := int(fp.Aspect.Weight)
		if w <= 0 {
			w = 400
		}
		if w > weight {
			s += w - weight
		} else {
			s += weight - w
		}
		return s
	}
	var cands []fontscan.Footprint
	for _, fp := range fps {
		if r < 0 || fp.Runes.Contains(r) {
			cands = append(cands, fp)
		}
	}
	sort.SliceStable(cands, func(i, j int) bool { return score(cands[i]) < score(cands[j]) })
	for _, fp := range cands {
		if face := f.systemFace(fp); face != nil {
			if r < 0 || face.HasGlyph(r) {
				return face
			}
		}
	}
	return nil
}

// systemFace wraps an installed font as a Face of this font set.
func (f *Fonts) systemFace(fp fontscan.Footprint) *Face {
	sf, err := loadSystemFont(fp.Location)
	if err != nil {
		f.logger.Printf("system font %s: %v", fp.Location.File, err)
		return nil
	}
	key := fmt.Sprintf("sys-%s-%d", fp.Location.File, fp.Location.Index)
	f.mu.Lock()
	defer f.mu.Unlock()
	if face, ok := f.byKey[key]; ok {
		return face
	}
	w := int(fp.Aspect.Weight)
	if w <= 0 {
		w = 400
	}
	st := css.FontNormal
	if fp.Aspect.Style == font.StyleItalic {
		st = css.FontItalic
	}
	desc := sf.parsed.Describe()
	family := desc.Family
	if family == "" {
		family = fp.Family
	}
	ps := sf.psName
	if ps == "" {
		ps = strings.ReplaceAll(family, " ", "") + "-" + weightName(w)
		if st != css.FontNormal {
			ps += "Italic"
		}
	}
	mk := func() *font.Face { return font.NewFace(sf.parsed) }
	// A collection's bytes hold every face, so the PDF writer must
	// synthesise the subset from outlines rather than copy glyphs.
	face := &Face{face: mk(), Family: family, Weight: w, Style: st, Data: sf.data, Variable: sf.collection,
		shapers: newShaperPool(), newFace: mk, key: key, psName: ps, upem: float64(sf.parsed.Upem())}
	f.byKey[key] = face
	return face
}
