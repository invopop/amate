package text

import (
	"fmt"
	"sort"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"

	ot "github.com/go-text/typesetting/font/opentype"

	"github.com/go-text/typesetting/di"
	"github.com/go-text/typesetting/language"
	"github.com/go-text/typesetting/segmenter"
	"github.com/go-text/typesetting/shaping"
	"golang.org/x/image/math/fixed"
	"golang.org/x/text/unicode/bidi"

	"github.com/invopop/amate/internal/css"
)

// Glyph is one positioned glyph in points.
type Glyph struct {
	GID     uint32
	Cluster int // index of the first rune of the cluster in the item text
	Advance float64
	XOffset float64
	YOffset float64
}

// Run is a shaped piece of text in one face and direction.
type Run struct {
	Face    *Face
	Size    float64
	Start   int // rune range within the item text
	End     int
	RTL     bool
	Glyphs  []Glyph // visual order
	Advance float64
}

// Item is what layout asks to shape: a rune slice with uniform style.
type Item struct {
	Text     []rune
	Families []string
	Weight   int
	Style    css.FontStyle
	Size     float64
	RTL      bool // base direction of the containing paragraph
	Lang     string
	// Override forces the paragraph direction on every run (unicode-bidi: bidi-override).
	Override bool
	// Bidi, when set, gives the directional runs of Text resolved over the
	// whole paragraph (so neutrals at item edges take their real
	// direction). Nil resolves the item on its own.
	Bidi []BidiSpan
	// Features are the OpenType feature settings to shape with.
	Features []css.FontFeature
	// Vertical marks text of a vertical flow, whose characters set
	// upright (Upright, with Orientation) take a full em along the line.
	Vertical    bool
	Orientation css.TextOrientation
	// Breaks, when set, lists the break opportunities inside Text (rune
	// positions after which a line may break, ascending, excluding 0 and
	// the end) the caller already found, so shaping need not find them
	// again; nil finds them.
	Breaks []int
}

// BidiSpan is a directional run of a rune slice.
type BidiSpan struct {
	Start, End int
	RTL        bool
}

// BidiRuns resolves the directional runs of a paragraph (UAX #9) in
// logical order.
func BidiRuns(text []rune, baseRTL bool) []BidiSpan {
	var out []BidiSpan
	for _, sp := range bidiRuns(text, baseRTL, false) {
		out = append(out, BidiSpan{sp.start, sp.end, sp.rtl})
	}
	return out
}

// Shape itemizes by bidi level, script and font coverage, shapes each run
// and returns the runs in logical order.
func (f *Fonts) Shape(it Item) []Run {
	if len(it.Text) == 0 {
		return nil
	}
	key, memo := f.shapeKey(it)
	if memo {
		if runs, ok := f.memoised(key); ok {
			return runs
		}
	}
	runs := f.shape(it)
	if memo {
		f.memoise(key, runs)
	}
	return runs
}

// memoised looks a request up in the two generations of the memo, and
// promotes a hit in the old one.
func (f *Fonts) memoised(key shapeKey) ([]Run, bool) {
	f.shapedMu.Lock()
	defer f.shapedMu.Unlock()
	if runs, ok := f.shaped[key]; ok {
		return runs, true
	}
	if runs, ok := f.shapedOld[key]; ok {
		f.memoiseLocked(key, runs)
		return runs, true
	}
	return nil, false
}

func (f *Fonts) memoise(key shapeKey, runs []Run) {
	f.shapedMu.Lock()
	f.memoiseLocked(key, runs)
	f.shapedMu.Unlock()
}

// memoiseLocked stores a result; a full generation becomes the old one
// and the one before it is dropped, so the memo holds at most two
// generations' worth and forgets what is not asked for again.
func (f *Fonts) memoiseLocked(key shapeKey, runs []Run) {
	if f.shaped == nil {
		f.shaped = map[shapeKey][]Run{}
	}
	if len(f.shaped) >= shapedGeneration {
		f.shapedOld, f.shaped = f.shaped, map[shapeKey][]Run{}
	}
	f.shaped[key] = runs
}

// shapeKey is what Shape's result depends on. Very long texts are not
// memoised (memo false): they are shaped once per pass and would crowd
// out the rest.
type shapeKey struct {
	text, families, lang, bidi, features string
	weight                               int
	style                                css.FontStyle
	size                                 float64
	rtl, override                        bool
	vertical                             bool
	orientation                          css.TextOrientation
}

// shapedGeneration is the size of one memo generation: enough for the
// second shaping of a row's texts to find the first, and for a
// document's recurring strings, without holding a long table whole.
const shapedGeneration = 8192

func (f *Fonts) shapeKey(it Item) (shapeKey, bool) {
	if len(it.Text) > 200 {
		return shapeKey{}, false
	}
	k := shapeKey{text: string(it.Text), families: familyKey(it.Families), lang: it.Lang,
		weight: it.Weight, style: it.Style, size: it.Size, rtl: it.RTL, override: it.Override,
		vertical: it.Vertical, orientation: it.Orientation}
	if it.Bidi != nil {
		var sb strings.Builder
		for _, b := range it.Bidi {
			fmt.Fprintf(&sb, "%d:%d:%t;", b.Start, b.End, b.RTL)
		}
		k.bidi = sb.String()
	}
	if len(it.Features) > 0 {
		var sb strings.Builder
		for _, f := range it.Features {
			fmt.Fprintf(&sb, "%s=%d;", f.Tag, f.Value)
		}
		k.features = sb.String()
	}
	return k, true
}

// familyKey joins a family list into one map key.
func familyKey(families []string) string {
	if len(families) == 1 {
		return families[0]
	}
	return strings.Join(families, "\x00")
}

// shape does the work of Shape.
func (f *Fonts) shape(it Item) []Run {
	primary := f.Match(it.Families, it.Weight, it.Style)
	if primary == nil {
		return nil
	}
	lang := language.NewLanguage(langOr(it.Lang))
	famKey := familyKey(it.Families)
	var feats []shaping.FontFeature
	for _, f := range it.Features {
		if len(f.Tag) == 4 {
			feats = append(feats, shaping.FontFeature{Tag: ot.MustNewTag(f.Tag), Value: f.Value})
		}
	}
	var runs []Run
	spans := bidiRuns(it.Text, it.RTL, it.Override)
	if it.Bidi != nil && !it.Override {
		spans = spans[:0]
		for _, b := range it.Bidi {
			if b.End > b.Start {
				spans = append(spans, span{b.Start, b.End, b.RTL, nil})
			}
		}
	}
	// The reference shapes each unbreakable segment on its own, so no kerning
	// (or ligature) applies across a line-break opportunity: "L-T" keeps
	// the L- pair but not the -T one. Split runs at the opportunities, and
	// before a run of spaces too: a space keeps its full advance after a
	// letter it has a kerning pair with (measured: "A x" in Liberation
	// Sans, where the font kerns A and space).
	brk := it.Breaks
	if brk == nil {
		for _, b := range Breaks(it.Text) {
			if b.Pos > 0 && b.Pos < len(it.Text) {
				brk = append(brk, b.Pos)
			}
		}
	} else {
		brk = append([]int(nil), brk...)
	}
	for i := 1; i < len(it.Text); i++ {
		if it.Text[i] == ' ' && it.Text[i-1] != ' ' {
			brk = append(brk, i)
		}
	}
	sort.Ints(brk)
	for _, br := range spans {
		for _, fr := range f.faceRuns(it.Text, br.start, br.end, primary, it, famKey) {
			for _, sr := range scriptRuns(it.Text, fr.start, fr.end) {
				s := sr.start
				for _, p := range brk {
					if p <= s {
						continue
					}
					if p >= sr.end {
						break
					}
					runs = append(runs, f.shapeRun(it, s, p, fr.face, br.rtl, lang, feats))
					s = p
				}
				runs = append(runs, f.shapeRun(it, s, sr.end, fr.face, br.rtl, lang, feats))
			}
		}
	}
	return runs
}

type span struct {
	start, end int
	rtl        bool
	face       *Face
}

// bidiRuns splits the text into directional runs (logical order).
func bidiRuns(text []rune, baseRTL, override bool) []span {
	if override {
		return []span{{0, len(text), baseRTL, nil}}
	}
	// Fast path: no strong RTL characters.
	hasRTL := false
	for _, r := range text {
		if isRTL(r) {
			hasRTL = true
			break
		}
	}
	if !hasRTL && !baseRTL {
		return []span{{0, len(text), false, nil}}
	}
	s := string(text)
	var p bidi.Paragraph
	dir := bidi.LeftToRight
	if baseRTL {
		dir = bidi.RightToLeft
	}
	if _, err := p.SetString(s, bidi.DefaultDirection(dir)); err != nil {
		return []span{{0, len(text), baseRTL, nil}}
	}
	ord, err := p.Order()
	if err != nil {
		return []span{{0, len(text), baseRTL, nil}}
	}
	// Run.Pos reports rune offsets with an inclusive end.
	var out []span
	for i := 0; i < ord.NumRuns(); i++ {
		run := ord.Run(i)
		rs, re := run.Pos()
		re++
		if rs < 0 || re > len(text) || re <= rs {
			continue
		}
		out = append(out, span{rs, re, run.Direction() == bidi.RightToLeft, nil})
	}
	// Ordering returns visual order; sort back to logical for layout.
	sortSpans(out)
	if len(out) == 0 {
		return []span{{0, len(text), baseRTL, nil}}
	}
	return out
}

func sortSpans(s []span) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j].start < s[j-1].start; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

func isRTL(r rune) bool {
	return unicode.Is(unicode.Arabic, r) || unicode.Is(unicode.Hebrew, r) || unicode.Is(unicode.Syriac, r) || unicode.Is(unicode.Thaana, r)
}

// faceRuns assigns a face to each rune: the first requested family whose
// face covers it (unicode-range and glyph), otherwise a fallback. Spaces
// and combining marks stick to the surrounding face.
func (f *Fonts) faceRuns(text []rune, start, end int, primary *Face, it Item, famKey string) []span {
	var out []span
	cur := primary
	runStart := start
	// Per-rune family matching: Google Fonts splits a family into
	// unicode-range subsets, so the face depends on the rune. The
	// answer is kept per font set, as a document asks for the same
	// runes in the same style over and over.
	pick := func(r rune) *Face {
		key := runeKey{famKey, it.Weight, it.Style, r}
		f.runeMu.RLock()
		face, ok := f.runeFaces[key]
		f.runeMu.RUnlock()
		if ok {
			return face
		}
		face = f.MatchRune(r, it.Families, it.Weight, it.Style)
		if face == nil {
			face = f.Fallback(r, it.Families, it.Weight, it.Style)
		}
		if face == nil {
			face = primary // .notdef
		}
		f.runeMu.Lock()
		if f.runeFaces == nil {
			f.runeFaces = map[runeKey]*Face{}
		}
		if len(f.runeFaces) < 1<<16 {
			f.runeFaces[key] = face
		}
		f.runeMu.Unlock()
		return face
	}
	for i := start; i < end; i++ {
		r := text[i]
		face := cur
		if r == ' ' || r == '\u00a0' || unicode.Is(unicode.Mn, r) || r == '\u200b' || r == '\u200c' || r == '\u200d' {
			if !cur.HasGlyph(r) {
				face = pick(r)
			}
		} else {
			face = pick(r)
		}
		if face != cur {
			if i > runStart {
				out = append(out, span{runStart, i, false, cur})
			}
			runStart = i
			cur = face
		}
	}
	if end > runStart {
		out = append(out, span{runStart, end, false, cur})
	}
	return out
}

// scriptRuns splits on script changes, with common/inherited scripts
// attached to the surrounding run.
func scriptRuns(text []rune, start, end int) []span {
	var out []span
	cur := language.Script(0)
	runStart := start
	for i := start; i < end; i++ {
		s := language.LookupScript(text[i])
		if s == language.Common || s == language.Inherited || s == language.Unknown {
			continue
		}
		if cur == 0 {
			cur = s
			continue
		}
		if s != cur {
			out = append(out, span{runStart, i, false, nil})
			runStart = i
			cur = s
		}
	}
	out = append(out, span{runStart, end, false, nil})
	return out
}

func (f *Fonts) shapeRun(it Item, start, end int, face *Face, rtl bool, lang language.Language, feats []shaping.FontFeature) Run {
	slot := face.shaper()
	defer face.putShaper(slot)
	// go-text rounds the requested size up to whole points before scaling
	// (7.5pt shapes like 8pt), so shape in font units and scale ourselves.
	upem := face.upem
	in := shaping.Input{
		Text:     it.Text,
		RunStart: start,
		RunEnd:   end,
		Face:     slot.face,
		Size:     fixed.I(int(upem)),
		Language: lang,
	}
	in.FontFeatures = feats
	in.Direction = di.DirectionLTR
	if rtl {
		in.Direction = di.DirectionRTL
	}
	// Script from the first strong character.
	in.Script = language.Latin
	for i := start; i < end; i++ {
		s := language.LookupScript(it.Text[i])
		if s != language.Common && s != language.Inherited && s != language.Unknown {
			in.Script = s
			break
		}
	}
	out := slot.shaper.Shape(in)
	scale := it.Size / upem
	run := Run{Face: face, Size: it.Size, Start: start, End: end, RTL: rtl, Advance: fixedToFloat(out.Advance) * scale}
	run.Glyphs = make([]Glyph, len(out.Glyphs))
	for i, g := range out.Glyphs {
		run.Glyphs[i] = Glyph{
			GID:     uint32(g.GlyphID),
			Cluster: g.TextIndex(),
			Advance: fixedToFloat(g.Advance) * scale,
			XOffset: fixedToFloat(g.XOffset) * scale,
			YOffset: fixedToFloat(g.YOffset) * scale,
		}
		if it.Vertical && g.TextIndex() < len(it.Text) && Upright(it.Text[g.TextIndex()], it.Orientation) && run.Glyphs[i].Advance > 0 {
			run.Advance += it.Size - run.Glyphs[i].Advance
			run.Glyphs[i].Advance = it.Size
		}
	}
	return run
}

func langOr(l string) string {
	if l == "" {
		return "en"
	}
	return l
}

func fixedToFloat(v fixed.Int26_6) float64 { return float64(v) / 64 }

// Break is a line break opportunity after rune index Pos (exclusive end of
// the segment).
type Break struct {
	Pos       int
	Mandatory bool
	// Hyphen marks an opportunity inside a word (a soft hyphen, or a
	// hyphenation point): a line ending there shows a hyphen.
	Hyphen bool
}

// Breaks returns the UAX#14 break opportunities of a paragraph.
func Breaks(text []rune) []Break {
	var seg segmenter.Segmenter
	seg.Init(text)
	var out []Break
	it := seg.LineIterator()
	for it.Next() {
		l := it.Line()
		end := l.Offset + len(l.Text)
		mandatory := l.IsMandatoryBreak
		// The segmenter reports the end of the text as a mandatory break;
		// for layout only an explicit newline forces a line end there.
		if end == len(text) && (len(text) == 0 || text[len(text)-1] != '\n') {
			mandatory = false
		}
		// A break right after a soft hyphen shows a hyphen when taken.
		out = append(out, Break{Pos: end, Mandatory: mandatory, Hyphen: end > 0 && text[end-1] == '\u00ad'})
	}
	return tailorBreaks(text, out)
}

// Hyphenate adds the hyphenation points of the words in text[from:to]
// to the break opportunities. Words are runs of letters; a point is a
// Hyphen break before the letter it precedes.
func Hyphenate(breaks []Break, text []rune, from, to int, h *Hyphenator) []Break {
	if h == nil {
		return breaks
	}
	have := map[int]bool{}
	for _, b := range breaks {
		have[b.Pos] = true
	}
	added := false
	for i := from; i < to; {
		if !unicode.IsLetter(text[i]) {
			i++
			continue
		}
		j := i
		for j < to && unicode.IsLetter(text[j]) {
			j++
		}
		for _, p := range h.Points(text[i:j]) {
			if !have[i+p] {
				breaks = append(breaks, Break{Pos: i + p, Hyphen: true})
				have[i+p] = true
				added = true
			}
		}
		i = j
	}
	if added {
		sort.Slice(breaks, func(a, b int) bool { return breaks[a].Pos < breaks[b].Pos })
	}
	return breaks
}

// Graphemes returns the start index of every grapheme cluster plus the
// final end index; useful for mid-word emergency breaks.
func Graphemes(text []rune) []int {
	var seg segmenter.Segmenter
	seg.Init(text)
	var out []int
	it := seg.GraphemeIterator()
	for it.Next() {
		g := it.Grapheme()
		out = append(out, g.Offset)
	}
	out = append(out, len(text))
	return out
}

// ClusterTexts assigns the runes of a run to its glyphs for the PDF
// text layer, cluster by cluster. A glyph the font maps from one of
// the cluster's runes (a letter, a mark, a vowel sign drawn before its
// consonant) takes that rune, so the glyph reads the same wherever it
// appears; what no glyph claims goes to the first glyph without one (a
// ligature, a contextual or half form, a reph), or to the last glyph.
// A cluster with glyphs left over is tried again on its compatibility
// decomposition: Thai sara am shapes as two glyphs.
func ClusterTexts(run Run, runes []rune) []string {
	out := make([]string, len(run.Glyphs))
	if len(run.Glyphs) == 0 {
		return out
	}
	// The common case: one glyph per rune, in order.
	if len(run.Glyphs) == run.End-run.Start && run.End <= len(runes) {
		simple := true
		for i, g := range run.Glyphs {
			if g.Cluster != run.Start+i {
				simple = false
				break
			}
		}
		if simple {
			for i := range out {
				out[i] = string(runes[run.Start+i])
			}
			return out
		}
	}
	// Distinct cluster starts in increasing order give each cluster its
	// rune range.
	starts := make([]int, 0, len(run.Glyphs))
	seen := map[int]bool{}
	byCluster := map[int][]int{}
	for gi, g := range run.Glyphs {
		if !seen[g.Cluster] {
			seen[g.Cluster] = true
			starts = append(starts, g.Cluster)
		}
		byCluster[g.Cluster] = append(byCluster[g.Cluster], gi)
	}
	sort.Ints(starts)
	for i, c := range starts {
		lo, hi := c, run.End
		if i+1 < len(starts) {
			hi = starts[i+1]
		}
		lo = max(lo, 0)
		hi = min(hi, len(runes))
		if hi <= lo {
			continue
		}
		cl := runes[lo:hi]
		gis := byCluster[c]
		if len(gis) == 1 {
			out[gis[0]] = string(cl)
			continue
		}
		texts, empty := claimRunes(run, gis, cl)
		if empty > 0 && len(gis) > len(cl) {
			if d := []rune(norm.NFKD.String(string(cl))); len(d) > len(cl) {
				if t2, e2 := claimRunes(run, gis, d); e2 < empty {
					texts = t2
				}
			}
		}
		for k, gi := range gis {
			out[gi] = texts[k]
		}
	}
	return out
}

// claimRunes gives each glyph of a cluster the rune the font maps to it
// and the rest to the first unclaimed glyph; it reports how many glyphs
// got no text.
func claimRunes(run Run, gis []int, cl []rune) (texts []string, empty int) {
	texts = make([]string, len(gis))
	used := make([]bool, len(cl))
	first := -1 // the first glyph without a rune of its own
	for k, gi := range gis {
		gid := run.Glyphs[gi].GID
		for ri, r := range cl {
			if used[ri] {
				continue
			}
			if g, ok := run.Face.GID(r); ok && g == gid {
				used[ri] = true
				texts[k] = string(r)
				break
			}
		}
		if texts[k] == "" && first < 0 {
			first = k
		}
	}
	var left []rune
	for ri, r := range cl {
		if !used[ri] {
			left = append(left, r)
		}
	}
	if len(left) > 0 {
		k := first
		if k < 0 {
			k = len(gis) - 1
		}
		texts[k] += string(left)
	}
	for _, t := range texts {
		if t == "" {
			empty++
		}
	}
	return texts, empty
}
