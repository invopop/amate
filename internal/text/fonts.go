// Package text loads fonts and shapes text: the glyphs, advances and break
// opportunities layout needs, and the outlines the PDF writer embeds.
package text

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io/fs"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"

	"github.com/go-text/typesetting/shaping"

	"github.com/go-text/typesetting/font"
	ot "github.com/go-text/typesetting/font/opentype"
	"github.com/go-text/typesetting/fontscan"
	tdfont "github.com/tdewolff/font"

	"github.com/invopop/merino/internal/css"
)

// Metrics are font-wide vertical metrics in points for a given size.
type Metrics struct {
	Ascent    float64 // positive, above baseline
	Descent   float64 // positive, below baseline
	LineGap   float64
	CapHeight float64
	XHeight   float64
	// Underline position (below baseline, positive) and thickness.
	UnderlinePos, UnderlineThick float64
}

// Segment is one outline operation in font units, y up.
type Segment struct {
	Op  uint8 // 0 move, 1 line, 2 quad, 3 cubic
	Pts [3][2]float64
}

// Face is a font at one variation instance, ready to shape and embed.
type Face struct {
	face   *font.Face
	Family string
	Weight int
	Style  css.FontStyle
	// Data holds the sfnt bytes this face was parsed from; Variable
	// reports whether coordinates were applied (the PDF writer must then
	// synthesise an instance).
	Data     []byte
	Variable bool
	key      string
	psName   string
	upem     float64
	mu       sync.Mutex // guards the face's own glyph lookups
	// shapers lends out shaping slots, one per concurrent caller. A slot
	// has a go-text face of its own (faces cache glyph lookups and are
	// not safe to share; the font behind them is) and a harfbuzz shaper,
	// which keeps the font's OpenType accelerators and a buffer between
	// runs: a fresh shaper per run rebuilt them each time, which was most
	// of the time spent on a long table. newFace makes a slot's face.
	shapers chan *shaperSlot
	newFace func() *font.Face
}

// shaperSlot is what one goroutine shapes with.
type shaperSlot struct {
	face   *font.Face
	shaper shaping.HarfbuzzShaper
}

// shaper lends a slot; putShaper returns it. A slot that finds the pool
// full is dropped.
func (f *Face) shaper() *shaperSlot {
	select {
	case s := <-f.shapers:
		return s
	default:
		return &shaperSlot{face: f.newFace()}
	}
}

func (f *Face) putShaper(s *shaperSlot) {
	select {
	case f.shapers <- s:
	default:
	}
}

func newShaperPool() chan *shaperSlot {
	return make(chan *shaperSlot, runtime.GOMAXPROCS(0))
}

// Key identifies the face (bytes + instance) for caching and embedding.
func (f *Face) Key() string { return f.key }

// PostScriptName returns a name usable as the embedded font's BaseFont.
func (f *Face) PostScriptName() string { return f.psName }

// Upem returns units per em.
func (f *Face) Upem() float64 { return f.upem }

// GoFace exposes the go-text face for shaping.
func (f *Face) GoFace() *font.Face { return f.face }

// HasGlyph reports whether the font maps the rune.
func (f *Face) HasGlyph(r rune) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.face.NominalGlyph(r)
	return ok
}

// GID returns the glyph the font maps the rune to.
func (f *Face) GID(r rune) (uint32, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	g, ok := f.face.NominalGlyph(r)
	return uint32(g), ok
}

// Advance returns the horizontal advance of a glyph in font units.
func (f *Face) Advance(gid uint32) float64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return float64(f.face.HorizontalAdvance(font.GID(gid)))
}

// Outline returns the glyph outline in font units.
func (f *Face) Outline(gid uint32) []Segment {
	f.mu.Lock()
	defer f.mu.Unlock()
	data := f.face.GlyphData(font.GID(gid))
	out, ok := data.(font.GlyphOutline)
	if !ok {
		return nil
	}
	segs := make([]Segment, len(out.Segments))
	for i, s := range out.Segments {
		segs[i].Op = uint8(s.Op)
		for j := 0; j < 3; j++ {
			segs[i].Pts[j] = [2]float64{float64(s.Args[j].X), float64(s.Args[j].Y)}
		}
	}
	return segs
}

// GlyphBounds returns the glyph bounding box in font units (xmin, ymin, xmax, ymax).
func (f *Face) GlyphBounds(gid uint32) [4]float64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	ext, ok := f.face.GlyphExtents(font.GID(gid))
	if !ok {
		return [4]float64{}
	}
	return [4]float64{float64(ext.XBearing), float64(ext.YBearing + ext.Height), float64(ext.XBearing + ext.Width), float64(ext.YBearing)}
}

// Metrics returns vertical metrics scaled to size points.
func (f *Face) Metrics(size float64) Metrics {
	f.mu.Lock()
	defer f.mu.Unlock()
	scale := size / f.upem
	m := Metrics{}
	if ext, ok := f.face.FontHExtents(); ok {
		m.Ascent = float64(ext.Ascender) * scale
		m.Descent = -float64(ext.Descender) * scale
		m.LineGap = float64(ext.LineGap) * scale
	} else {
		m.Ascent = 0.8 * size
		m.Descent = 0.2 * size
	}
	m.CapHeight = float64(f.face.LineMetric(font.CapHeight)) * scale
	m.XHeight = float64(f.face.LineMetric(font.XHeight)) * scale
	m.UnderlinePos = -float64(f.face.LineMetric(font.UnderlinePosition)) * scale
	m.UnderlineThick = float64(f.face.LineMetric(font.UnderlineThickness)) * scale
	if m.CapHeight == 0 {
		m.CapHeight = 0.7 * size
	}
	if m.XHeight == 0 {
		m.XHeight = 0.5 * size
	}
	if m.UnderlineThick == 0 {
		m.UnderlineThick = size / 14
	}
	if m.UnderlinePos == 0 {
		m.UnderlinePos = size / 10
	}
	return m
}

// Options configure font loading.
type Options struct {
	// CacheDir stores fetched font files; empty disables the disk cache.
	CacheDir string
	// Fetch retrieves a font source: http(s) URLs, and local references
	// too, so the document's own resource policy applies to fonts. Nil
	// disables network fonts and reads local paths directly.
	Fetch func(url string) ([]byte, error)
	// SystemFonts enables fallback to fonts installed on the machine.
	SystemFonts bool
	// Logger receives warnings; nil discards them.
	Logger *log.Logger
}

type loadedFace struct {
	decl   css.FontFace
	data   []byte // sfnt bytes
	parsed *font.Font
	axes   bool // has variations (wght axis)

	sumOnce sync.Once
	sum     string // short digest of data, the stable part of a Face key
}

// id is a short digest of the font bytes. It is computed once: instance()
// runs for every text run, and hashing 400 KB each time dominated layout.
func (lf *loadedFace) id() string {
	lf.sumOnce.Do(func() {
		s := sha256.Sum256(lf.data)
		lf.sum = hex.EncodeToString(s[:6])
	})
	return lf.sum
}

// Fonts holds the fonts of one document.
type Fonts struct {
	opts   Options
	faces  []*loadedFace
	byKey  map[string]*Face
	system *fontscan.FontMap
	sysMu  sync.Mutex
	mu     sync.Mutex
	logger *log.Logger
	// shaped and shapedOld memoise Shape by its whole request, in two
	// generations: a table repeats its strings, and layout shapes each
	// text twice in close succession (intrinsic sizes, then lines).
	// Callers never change the runs they get.
	shaped, shapedOld map[shapeKey][]Run
	shapedMu          sync.Mutex
	// runeFaces remembers which face a rune gets in a font set.
	runeFaces map[runeKey]*Face
	runeMu    sync.RWMutex
}

// runeKey identifies a rune's face lookup: the families asked for, the
// weight and style, and the rune.
type runeKey struct {
	families string
	weight   int
	style    css.FontStyle
	r        rune
}

// NewFonts creates an empty font set.
func NewFonts(o Options) *Fonts {
	f := &Fonts{opts: o, byKey: map[string]*Face{}, logger: o.Logger}
	if f.logger == nil {
		f.logger = log.New(os.Stderr, "", 0)
		f.logger.SetOutput(discard{})
	}
	return f
}

type discard struct{}

func (discard) Write(p []byte) (int, error) { return len(p), nil }

// AddFontFace loads the first usable source of an @font-face rule.
func (f *Fonts) AddFontFace(ff css.FontFace, base string) error {
	var lastErr error
	for _, src := range ff.Src {
		if src.Local != "" {
			continue
		}
		if src.Format != "" {
			switch src.Format {
			case "truetype", "opentype", "woff", "woff2", "truetype-variations", "opentype-variations", "woff2-variations":
			default:
				continue
			}
		}
		data, err := f.loadURL(src.URL, base)
		if err != nil {
			lastErr = err
			continue
		}
		sfnt, err := toSFNT(data)
		if err != nil {
			lastErr = err
			continue
		}
		ld, err := ot.NewLoader(bytes.NewReader(sfnt))
		if err != nil {
			lastErr = err
			continue
		}
		ft, err := font.NewFont(ld)
		if err != nil {
			lastErr = err
			continue
		}
		lf := &loadedFace{decl: ff, data: sfnt, parsed: ft}
		lf.axes = hasWeightAxis(ft)
		f.mu.Lock()
		f.faces = append(f.faces, lf)
		f.mu.Unlock()
		return nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("no usable src")
	}
	return fmt.Errorf("@font-face %q: %w", ff.Family, lastErr)
}

// AddFontData registers a font file under a family name (used for bundled
// fallback fonts).
func (f *Fonts) AddFontData(family string, weight int, style css.FontStyle, data []byte) error {
	ff := css.FontFace{Family: family, Weight: [2]int{weight, weight}, Style: style}
	sfnt, err := toSFNT(data)
	if err != nil {
		return err
	}
	ld, err := ot.NewLoader(bytes.NewReader(sfnt))
	if err != nil {
		return err
	}
	ft, err := font.NewFont(ld)
	if err != nil {
		return err
	}
	lf := &loadedFace{decl: ff, data: sfnt, parsed: ft, axes: hasWeightAxis(ft)}
	f.mu.Lock()
	f.faces = append(f.faces, lf)
	f.mu.Unlock()
	return nil
}

func hasWeightAxis(ft *font.Font) bool {
	// A probe face gets one coordinate per fvar axis once a variation is
	// set, and none when the font is static. (NormalizeVariations(nil)
	// panics on fonts that do have axes.)
	probe := font.NewFace(ft)
	probe.SetVariations([]font.Variation{{Tag: ot.MustNewTag("wght"), Value: 400}})
	return len(probe.Coords()) > 0
}

// toSFNT unwraps woff/woff2 containers.
// maxFontSize bounds what a WOFF file may say it decodes to, since the
// decoder allocates that much on its word.
const maxFontSize = 64 << 20

func toSFNT(data []byte) ([]byte, error) {
	var sfnt []byte
	var err error
	switch {
	case bytes.HasPrefix(data, []byte("wOF2")), bytes.HasPrefix(data, []byte("wOFF")):
		if n, err := woffSize(data); err != nil {
			return nil, err
		} else if n > maxFontSize {
			return nil, fmt.Errorf("font decodes to %d bytes, more than %d", n, maxFontSize)
		}
		if data[3] == '2' {
			sfnt, err = tdfont.ParseWOFF2(data)
		} else {
			sfnt, err = tdfont.ParseWOFF(data)
		}
	case bytes.HasPrefix(data, []byte{0, 1, 0, 0}), bytes.HasPrefix(data, []byte("true")),
		bytes.HasPrefix(data, []byte("OTTO")), bytes.HasPrefix(data, []byte("ttcf")):
		sfnt = data
	default:
		return nil, fmt.Errorf("unknown font format")
	}
	if err != nil {
		return nil, err
	}
	if err := checkTables(sfnt); err != nil {
		return nil, err
	}
	return sfnt, nil
}

// woffSize is what a WOFF or WOFF2 file says it decodes to: the larger
// of its header's total size and the sum of its tables' original
// lengths, which the decoder allocates on the file's word.
func woffSize(data []byte) (uint64, error) {
	if len(data) < 48 {
		return 0, fmt.Errorf("truncated font")
	}
	total := uint64(binary.BigEndian.Uint32(data[16:20]))
	n := int(binary.BigEndian.Uint16(data[12:14]))
	var sum uint64
	if data[3] == 'F' { // WOFF: fixed 20-byte entries from offset 44
		if len(data) < 44+20*n {
			return 0, fmt.Errorf("truncated font")
		}
		for i := range n {
			sum += uint64(binary.BigEndian.Uint32(data[44+20*i+12:]))
		}
		return max(total, sum), nil
	}
	// WOFF2: entries of a flags byte, a 4-byte tag when the flags say
	// so, and base-128 lengths, a transformed length after the original
	// one for glyf and loca under transform 0 and other tables under
	// any other transform.
	p := 48
	base128 := func() (uint64, error) {
		var v uint64
		for i := 0; i < 5; i++ {
			if p >= len(data) {
				return 0, fmt.Errorf("truncated font")
			}
			b := data[p]
			p++
			v = v<<7 | uint64(b&0x7f)
			if b&0x80 == 0 {
				return v, nil
			}
		}
		return 0, fmt.Errorf("bad font length")
	}
	for range n {
		if p >= len(data) {
			return 0, fmt.Errorf("truncated font")
		}
		flags := data[p]
		p++
		tag := int(flags & 0x3f)
		if tag == 63 {
			p += 4
		}
		orig, err := base128()
		if err != nil {
			return 0, err
		}
		sum += orig
		glyfLoca := tag == 10 || tag == 11
		if transform := flags >> 6; (glyfLoca && transform == 0) || (!glyfLoca && transform != 0) {
			if _, err := base128(); err != nil {
				return 0, err
			}
		}
	}
	return max(total, sum), nil
}

// checkTables checks that every table the directory lists lies inside
// the file. The OpenType loader allocates a table of the length the
// directory claims before reading it, so a damaged length (one flipped
// byte, as fuzzing found) would ask for gigabytes.
func checkTables(sfnt []byte) error {
	var offsets []uint32
	if bytes.HasPrefix(sfnt, []byte("ttcf")) {
		if len(sfnt) < 12 {
			return fmt.Errorf("truncated font collection")
		}
		n := binary.BigEndian.Uint32(sfnt[8:12])
		if n > 1024 || len(sfnt) < 12+4*int(n) {
			return fmt.Errorf("font collection directory out of the file")
		}
		for i := range int(n) {
			offsets = append(offsets, binary.BigEndian.Uint32(sfnt[12+4*i:]))
		}
	} else {
		offsets = []uint32{0}
	}
	size := uint64(len(sfnt))
	for _, off := range offsets {
		o := uint64(off)
		if o+12 > size {
			return fmt.Errorf("font directory out of the file")
		}
		n := int(binary.BigEndian.Uint16(sfnt[o+4:]))
		if o+12+16*uint64(n) > size {
			return fmt.Errorf("font directory out of the file")
		}
		for i := range n {
			rec := sfnt[o+12+16*uint64(i):]
			start, length := uint64(binary.BigEndian.Uint32(rec[8:])), uint64(binary.BigEndian.Uint32(rec[12:]))
			if start+length > size {
				return fmt.Errorf("font table %q out of the file", rec[:4])
			}
		}
	}
	return nil
}

func (f *Fonts) loadURL(u, base string) ([]byte, error) {
	switch {
	case strings.HasPrefix(u, "data:"):
		return decodeDataURL(u)
	case strings.HasPrefix(u, "http://"), strings.HasPrefix(u, "https://"):
		return f.fetchCached(u)
	case f.opts.Fetch != nil:
		// A local reference goes through the document's loader, which
		// decides what the document may read.
		return f.opts.Fetch(u)
	case strings.HasPrefix(u, "file://"):
		return os.ReadFile(strings.TrimPrefix(u, "file://"))
	}
	if base != "" {
		return os.ReadFile(filepath.Join(base, u))
	}
	return os.ReadFile(u)
}

func decodeDataURL(u string) ([]byte, error) {
	i := strings.IndexByte(u, ',')
	if i < 0 {
		return nil, fmt.Errorf("bad data url")
	}
	meta, payload := u[5:i], u[i+1:]
	if len(meta) >= 7 && strings.EqualFold(meta[len(meta)-7:], ";base64") {
		b, err := base64.StdEncoding.DecodeString(payload)
		if err != nil {
			b, err = base64.RawStdEncoding.DecodeString(strings.TrimRight(payload, "="))
		}
		return b, err
	}
	// A plain payload is percent-encoded.
	if d, err := url.PathUnescape(payload); err == nil {
		return []byte(d), nil
	}
	return []byte(payload), nil
}

func (f *Fonts) fetchCached(u string) ([]byte, error) {
	var path string
	if f.opts.CacheDir != "" {
		sum := sha256.Sum256([]byte(u))
		path = filepath.Join(f.opts.CacheDir, "fonts", hex.EncodeToString(sum[:8]))
		if b, err := os.ReadFile(path); err == nil && len(b) > 0 {
			return b, nil
		}
	}
	if f.opts.Fetch == nil {
		return nil, fmt.Errorf("network fonts disabled: %s", u)
	}
	b, err := f.opts.Fetch(u)
	if err != nil {
		return nil, err
	}
	if path != "" {
		_ = os.MkdirAll(filepath.Dir(path), 0o755)
		_ = os.WriteFile(path, b, 0o644)
	}
	return b, nil
}

var genericFamilies = map[string][]string{
	"serif":      {"Liberation Serif", "DejaVu Serif", "Times New Roman", "Noto Serif"},
	"sans-serif": {"Liberation Sans", "DejaVu Sans", "Arial", "Helvetica", "Noto Sans"},
	"monospace":  {"Liberation Mono", "DejaVu Sans Mono", "Courier New", "Noto Sans Mono"},
	"system-ui":  {"Liberation Sans", "DejaVu Sans"},
	"cursive":    {"Liberation Serif"},
	"fantasy":    {"Liberation Sans"},
}

// Match picks the face for a family list, weight and style, following
// CSS font matching: first family with a face, nearest weight. Generic
// and well-known families resolve to the bundled Liberation fonts (what
// the production renderer image uses); system fonts are a last resort.
func (f *Fonts) Match(families []string, weight int, style css.FontStyle) *Face {
	for _, fam := range families {
		// Prefer the face covering basic Latin when a family is split into
		// unicode-range subsets, so metrics and plain text come from it.
		lf := f.bestDeclared(fam, weight, style, 'A')
		if lf == nil {
			lf = f.bestDeclared(fam, weight, style, -1)
		}
		if lf != nil {
			return f.instance(lf, weight)
		}
		if bf := bundledFamily(fam); bf != "" {
			if lf := bestOf(loadBundled(), bf, weight, style); lf != nil {
				return f.instance(lf, weight)
			}
		}
	}
	if f.opts.SystemFonts {
		for _, fam := range families {
			if face := f.systemFace(fam, weight, style, -1); face != nil {
				return face
			}
		}
	}
	if lf := bestOf(loadBundled(), "Liberation Sans", weight, style); lf != nil {
		return f.instance(lf, weight)
	}
	f.mu.Lock()
	var first *loadedFace
	if len(f.faces) > 0 {
		first = f.faces[0]
	}
	f.mu.Unlock()
	if first != nil {
		return f.instance(first, weight)
	}
	return nil
}

// MatchRune picks the face for one rune following the family list: the
// first family with a face whose unicode-range covers r and whose font has
// the glyph (Google Fonts serves families split into subsets), nearest
// weight and style. It returns nil when no requested family has the glyph.
func (f *Fonts) MatchRune(r rune, families []string, weight int, style css.FontStyle) *Face {
	for _, fam := range families {
		if lf := f.bestDeclared(fam, weight, style, r); lf != nil {
			return f.instance(lf, weight)
		}
		if bf := bundledFamily(fam); bf != "" {
			if lf := bestOf(loadBundled(), bf, weight, style); lf != nil {
				if _, ok := lf.parsed.NominalGlyph(r); ok {
					return f.instance(lf, weight)
				}
			}
		}
	}
	return nil
}

// Fallback finds a face outside the requested families that has a glyph
// for r: the bundled fallback chain (what the production image falls back to),
// then system fonts.
func (f *Fonts) Fallback(r rune, weight int, style css.FontStyle) *Face {
	bundled := loadBundled()
	for _, fam := range fallbackOrder {
		lf := bestOf(bundled, fam, weight, style)
		if lf == nil {
			continue
		}
		if _, ok := lf.parsed.NominalGlyph(r); ok {
			return f.instance(lf, weight)
		}
	}
	if f.opts.SystemFonts {
		if face := f.systemFace("", weight, style, r); face != nil {
			return face
		}
	}
	return nil
}

// bestDeclared picks the @font-face of a family nearest to weight/style
// (CSS Fonts 4 §5.2 simplified). r >= 0 restricts the candidates to faces
// whose unicode-range covers r and whose font has a glyph for it.
func (f *Fonts) bestDeclared(family string, weight int, style css.FontStyle, r rune) *loadedFace {
	f.mu.Lock()
	defer f.mu.Unlock()
	var cands []*loadedFace
	for _, lf := range f.faces {
		if !strings.EqualFold(lf.decl.Family, family) {
			continue
		}
		if r >= 0 {
			if !lf.decl.Covers(r) {
				continue
			}
			if _, ok := lf.parsed.NominalGlyph(r); !ok {
				continue
			}
		}
		cands = append(cands, lf)
	}
	if len(cands) == 0 {
		return nil
	}
	score := func(lf *loadedFace) int {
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
				s -= lo - weight // prefer slightly heavier for normal weights
			}
		default:
			s += (weight - hi) * 2
		}
		return s
	}
	sort.SliceStable(cands, func(i, j int) bool { return score(cands[i]) < score(cands[j]) })
	return cands[0]
}

// instance returns the Face of a loaded font at the requested weight,
// applying the wght axis for variable fonts.
func (f *Fonts) instance(lf *loadedFace, weight int) *Face {
	w := weight
	if !lf.axes {
		w = lf.decl.Weight[0]
	} else {
		if w < lf.decl.Weight[0] {
			w = lf.decl.Weight[0]
		}
		if w > lf.decl.Weight[1] {
			w = lf.decl.Weight[1]
		}
	}
	key := fmt.Sprintf("%s-%d-%d", lf.id(), w, lf.decl.Style)
	f.mu.Lock()
	defer f.mu.Unlock()
	if face, ok := f.byKey[key]; ok {
		return face
	}
	mk := func() *font.Face {
		gf := font.NewFace(lf.parsed)
		if lf.axes {
			gf.SetVariations([]font.Variation{{Tag: ot.MustNewTag("wght"), Value: float32(w)}})
		}
		return gf
	}
	gf := mk()
	desc := lf.parsed.Describe()
	ps := strings.ReplaceAll(desc.Family, " ", "")
	if ps == "" {
		ps = strings.ReplaceAll(lf.decl.Family, " ", "")
	}
	ps += "-" + weightName(w)
	if lf.decl.Style != css.FontNormal {
		ps += "Italic"
	}
	face := &Face{face: gf, Family: lf.decl.Family, Weight: w, Style: lf.decl.Style, Data: lf.data,
		shapers: newShaperPool(), newFace: mk, Variable: lf.axes, key: key, psName: ps, upem: float64(lf.parsed.Upem())}
	f.byKey[key] = face
	return face
}

func weightName(w int) string {
	switch {
	case w < 150:
		return "Thin"
	case w < 250:
		return "ExtraLight"
	case w < 350:
		return "Light"
	case w < 450:
		return "Regular"
	case w < 550:
		return "Medium"
	case w < 650:
		return "SemiBold"
	case w < 750:
		return "Bold"
	case w < 850:
		return "ExtraBold"
	}
	return "Black"
}

// systemFace resolves through the system font map. r < 0 means any face
// of the family; otherwise one that has the rune.
func (f *Fonts) systemFace(family string, weight int, style css.FontStyle, r rune) *Face {
	if !f.opts.SystemFonts {
		return nil
	}
	f.sysMu.Lock()
	defer f.sysMu.Unlock()
	if f.system == nil {
		fm := fontscan.NewFontMap(f.logger)
		cache := ""
		if f.opts.CacheDir != "" {
			cache = filepath.Join(f.opts.CacheDir, "fontscan")
		}
		if err := fm.UseSystemFonts(cache); err != nil {
			f.logger.Printf("system fonts: %v", err)
			return nil
		}
		f.system = fm
	}
	fams := []string{}
	if family != "" {
		if g, ok := genericFamilies[strings.ToLower(family)]; ok {
			fams = append(fams, g...)
		} else {
			fams = append(fams, family)
		}
	}
	aspect := font.Aspect{Weight: font.Weight(weight), Style: font.StyleNormal}
	if style != css.FontNormal {
		aspect.Style = font.StyleItalic
	}
	f.system.SetQuery(fontscan.Query{Families: fams, Aspect: aspect})
	probe := r
	if probe < 0 {
		probe = 'a'
	}
	gf := f.system.ResolveFace(probe)
	if gf == nil {
		return nil
	}
	if r < 0 && family != "" {
		// Make sure we got the family asked for, not an arbitrary fallback.
		fam, _ := f.system.FontMetadata(gf.Font)
		want := fams
		found := false
		for _, w := range want {
			if strings.EqualFold(fam, w) {
				found = true
				break
			}
		}
		if !found {
			return nil
		}
	}
	loc := f.system.FontLocation(gf.Font)
	data, err := os.ReadFile(loc.File)
	if err != nil {
		return nil
	}
	fam, asp := f.system.FontMetadata(gf.Font)
	key := fmt.Sprintf("sys-%s-%d-%d", loc.File, loc.Index, int(asp.Style))
	f.mu.Lock()
	defer f.mu.Unlock()
	if face, ok := f.byKey[key]; ok {
		return face
	}
	st := css.FontNormal
	if asp.Style == font.StyleItalic {
		st = css.FontItalic
	}
	face := &Face{face: gf, Family: fam, Weight: int(asp.Weight), Style: st, Data: data,
		shapers: newShaperPool(), newFace: func() *font.Face { return font.NewFace(gf.Font) },
		key: key, psName: strings.ReplaceAll(fam, " ", "") + "-" + weightName(int(asp.Weight)), upem: float64(gf.Upem())}
	if loc.Index > 0 {
		// Collections need the right face extracted; keep bytes but flag.
		face.Variable = true
	}
	f.byKey[key] = face
	return face
}

// AddFontDir registers every font file under dir (TrueType, OpenType,
// WOFF and WOFF2) under the family, weight and style its own name and
// OS/2 tables declare, so documents can ask for them by family name. It
// returns how many faces were added; unreadable files are skipped.
func (f *Fonts) AddFontDir(dir string) (int, error) {
	n := 0
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		switch strings.ToLower(filepath.Ext(path)) {
		case ".ttf", ".otf", ".woff", ".woff2":
		default:
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		if f.AddFontFile(data) == nil {
			n++
		}
		return nil
	})
	return n, err
}

// AddFontFile registers a font file under the family, weight and style
// it declares.
func (f *Fonts) AddFontFile(data []byte) error {
	sfnt, err := toSFNT(data)
	if err != nil {
		return err
	}
	ld, err := ot.NewLoader(bytes.NewReader(sfnt))
	if err != nil {
		return err
	}
	ft, err := font.NewFont(ld)
	if err != nil {
		return err
	}
	desc := ft.Describe()
	if desc.Family == "" {
		return fmt.Errorf("font has no family name")
	}
	w := int(desc.Aspect.Weight)
	if w <= 0 {
		w = 400
	}
	style := css.FontNormal
	if desc.Aspect.Style == font.StyleItalic {
		style = css.FontItalic
	}
	lf := &loadedFace{decl: css.FontFace{Family: desc.Family, Weight: [2]int{w, w}, Style: style}, data: sfnt, parsed: ft, axes: hasWeightAxis(ft)}
	f.mu.Lock()
	f.faces = append(f.faces, lf)
	f.mu.Unlock()
	return nil
}
