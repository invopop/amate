package pdf

import (
	"encoding/binary"
	"math"
	"sort"

	"github.com/invopop/merino/internal/text"
)

// subset is a synthesised TrueType font program holding only the glyphs a
// document uses, drawn at the face's variation instance.
type subset struct {
	// Program is the sfnt file.
	Program []byte
	// GID maps the face's glyph IDs to the dense IDs of the program.
	GID map[uint32]uint16
	// Order lists the face's glyph IDs by new ID (Order[0] is .notdef).
	Order []uint32
	// Advances are the hmtx advances by new ID, in font units.
	Advances []uint16
	// BBox is the union of the glyph boxes in font units.
	BBox [4]int16
}

type ttPoint struct {
	x, y int16
	on   bool
}

type ttGlyph struct {
	contours               [][]ttPoint
	xMin, yMin, xMax, yMax int16
	points                 int
}

// glyphAdvance is the advance the embedded program (and the W array)
// carries for a glyph: the face's advance rounded to whole font units.
func glyphAdvance(face *text.Face, gid uint32) float64 {
	a := math.Round(face.Advance(gid))
	if a < 0 {
		return 0
	}
	if a > 0xFFFF {
		return 0xFFFF
	}
	return a
}

// buildSubset synthesises the font program for the used glyphs. used
// lists the face's glyph IDs in the order the content streams first
// referred to them, which becomes the program's glyph order (from ID 1;
// ID 0 is .notdef, and a used entry of 0 is a copy of it standing for a
// character no font covers), so the codes already written need no
// rewriting. runes gives the text each entry stands for; single BMP
// characters of real glyphs go into the program's cmap.
func buildSubset(face *text.Face, used []uint32, runes []string) *subset {
	gids := used
	if len(gids) > 0xFFFE {
		gids = gids[:0xFFFE]
	}
	s := &subset{GID: map[uint32]uint16{0: 0}, Order: append([]uint32{0}, gids...)}
	for i, g := range s.Order {
		if _, ok := s.GID[g]; !ok {
			s.GID[g] = uint16(i)
		}
	}
	cmapRune := map[uint16]rune{} // by new ID
	taken := map[rune]bool{}
	for i, g := range gids {
		if g == 0 || i >= len(runes) {
			continue
		}
		rs := []rune(runes[i])
		if len(rs) == 1 && rs[0] > 0 && rs[0] < 0xFFFF && !taken[rs[0]] {
			cmapRune[uint16(i+1)] = rs[0]
			taken[rs[0]] = true
		}
	}

	n := len(s.Order)
	glyphs := make([]ttGlyph, n)
	s.Advances = make([]uint16, n)
	tol := face.Upem() / 2000
	for i, g := range s.Order {
		glyphs[i] = makeGlyph(face.Outline(g), tol)
		s.Advances[i] = uint16(glyphAdvance(face, g))
	}

	// glyf and loca.
	var glyf []byte
	offsets := make([]int, n+1)
	maxPoints, maxContours := 0, 0
	first := true
	var advMax uint16
	minLSB, minRSB, maxExtent := int16(0), int16(0), int16(0)
	firstMetric := true
	for i := range glyphs {
		g := &glyphs[i]
		offsets[i] = len(glyf)
		if s.Advances[i] > advMax {
			advMax = s.Advances[i]
		}
		if len(g.contours) == 0 {
			continue
		}
		glyf = appendGlyph(glyf, g, face.Variable)
		if len(glyf)%2 == 1 {
			glyf = append(glyf, 0)
		}
		if g.points > maxPoints {
			maxPoints = g.points
		}
		if len(g.contours) > maxContours {
			maxContours = len(g.contours)
		}
		if first {
			s.BBox = [4]int16{g.xMin, g.yMin, g.xMax, g.yMax}
			first = false
		} else {
			s.BBox[0] = min(s.BBox[0], g.xMin)
			s.BBox[1] = min(s.BBox[1], g.yMin)
			s.BBox[2] = max(s.BBox[2], g.xMax)
			s.BBox[3] = max(s.BBox[3], g.yMax)
		}
		rsb := clamp16(float64(s.Advances[i]) - float64(g.xMax))
		if firstMetric {
			minLSB, minRSB, maxExtent = g.xMin, rsb, g.xMax
			firstMetric = false
		} else {
			minLSB = min(minLSB, g.xMin)
			minRSB = min(minRSB, rsb)
			maxExtent = max(maxExtent, g.xMax)
		}
	}
	offsets[n] = len(glyf)
	longLoca := len(glyf) > 0x1FFFE
	var loca []byte
	for _, o := range offsets {
		if longLoca {
			loca = binary.BigEndian.AppendUint32(loca, uint32(o))
		} else {
			loca = binary.BigEndian.AppendUint16(loca, uint16(o/2))
		}
	}
	if len(glyf) == 0 {
		// Some parsers reject a zero-length table.
		glyf = []byte{0, 0}
	}

	be := binary.BigEndian
	upem := face.Upem()
	m := face.Metrics(upem)

	head := make([]byte, 54)
	be.PutUint32(head[0:], 0x00010000)
	be.PutUint32(head[4:], 0x00010000)
	be.PutUint32(head[12:], 0x5F0F3CF5)
	be.PutUint16(head[16:], 0x0003) // baseline at y=0, lsb at x=0
	be.PutUint16(head[18:], uint16(upem))
	for i, v := range s.BBox {
		be.PutUint16(head[36+2*i:], uint16(v))
	}
	var macStyle uint16
	if face.Weight >= 600 {
		macStyle |= 1
	}
	if face.Style != 0 {
		macStyle |= 2
	}
	be.PutUint16(head[44:], macStyle)
	be.PutUint16(head[46:], 6) // lowestRecPPEM
	be.PutUint16(head[48:], 2) // fontDirectionHint
	if longLoca {
		be.PutUint16(head[50:], 1)
	}

	hhea := make([]byte, 36)
	be.PutUint32(hhea[0:], 0x00010000)
	be.PutUint16(hhea[4:], uint16(clamp16(m.Ascent)))
	be.PutUint16(hhea[6:], uint16(clamp16(-m.Descent)))
	be.PutUint16(hhea[8:], uint16(clamp16(m.LineGap)))
	be.PutUint16(hhea[10:], advMax)
	be.PutUint16(hhea[12:], uint16(minLSB))
	be.PutUint16(hhea[14:], uint16(minRSB))
	be.PutUint16(hhea[16:], uint16(maxExtent))
	be.PutUint16(hhea[18:], 1) // caretSlopeRise
	be.PutUint16(hhea[34:], uint16(n))

	hmtx := make([]byte, 0, 4*n)
	for i := range glyphs {
		hmtx = be.AppendUint16(hmtx, s.Advances[i])
		hmtx = be.AppendUint16(hmtx, uint16(glyphs[i].xMin))
	}

	maxp := make([]byte, 32)
	be.PutUint32(maxp[0:], 0x00010000)
	be.PutUint16(maxp[4:], uint16(n))
	be.PutUint16(maxp[6:], uint16(maxPoints))
	be.PutUint16(maxp[8:], uint16(maxContours))
	be.PutUint16(maxp[14:], 2) // maxZones

	post := make([]byte, 32)
	be.PutUint32(post[0:], 0x00030000)
	if face.Style != 0 {
		italic := int32(-12 * 65536)
		be.PutUint32(post[4:], uint32(italic))
	}
	be.PutUint16(post[8:], uint16(clamp16(-m.UnderlinePos)))
	be.PutUint16(post[10:], uint16(clamp16(m.UnderlineThick)))

	// cmap (3,1) format 4 from the single-character glyphs: one segment
	// per run of consecutive characters, encoded with a delta when their
	// glyph IDs are consecutive too and through the glyph array otherwise.
	type pair struct {
		r   uint16
		gid uint16
	}
	pairs := make([]pair, 0, len(cmapRune))
	for id, r := range cmapRune {
		pairs = append(pairs, pair{uint16(r), id})
	}
	sort.Slice(pairs, func(i, j int) bool { return pairs[i].r < pairs[j].r })
	type seg struct {
		start, end uint16
		gids       []uint16
	}
	var segs []seg
	for _, p := range pairs {
		if k := len(segs) - 1; k >= 0 && segs[k].end+1 == p.r {
			segs[k].end = p.r
			segs[k].gids = append(segs[k].gids, p.gid)
			continue
		}
		segs = append(segs, seg{p.r, p.r, []uint16{p.gid}})
	}
	segs = append(segs, seg{0xFFFF, 0xFFFF, nil})
	sc := len(segs)
	deltas := make([]uint16, sc)
	rangeOffsets := make([]uint16, sc)
	var glyphArray []uint16
	for i, sg := range segs {
		if sg.gids == nil {
			deltas[i] = 1
			continue
		}
		delta := sg.gids[0] - sg.start
		consecutive := true
		for j, g := range sg.gids {
			if g != sg.start+uint16(j)+delta {
				consecutive = false
				break
			}
		}
		if consecutive {
			deltas[i] = delta
			continue
		}
		// The glyph lives at idRangeOffset[i] + 2·(c − start) bytes from
		// idRangeOffset[i] itself.
		rangeOffsets[i] = uint16(2*(sc-i) + 2*len(glyphArray))
		glyphArray = append(glyphArray, sg.gids...)
	}
	length := 16 + 8*sc + 2*len(glyphArray)
	cmap := make([]byte, 0, 12+length)
	cmap = be.AppendUint16(cmap, 0)
	cmap = be.AppendUint16(cmap, 1)
	cmap = be.AppendUint16(cmap, 3)
	cmap = be.AppendUint16(cmap, 1)
	cmap = be.AppendUint32(cmap, 12)
	cmap = be.AppendUint16(cmap, 4)
	cmap = be.AppendUint16(cmap, uint16(length))
	cmap = be.AppendUint16(cmap, 0)
	cmap = be.AppendUint16(cmap, uint16(2*sc))
	sel := 0
	for 1<<(sel+1) <= sc {
		sel++
	}
	cmap = be.AppendUint16(cmap, uint16(2<<sel))
	cmap = be.AppendUint16(cmap, uint16(sel))
	cmap = be.AppendUint16(cmap, uint16(2*sc-(2<<sel)))
	for _, sg := range segs {
		cmap = be.AppendUint16(cmap, sg.end)
	}
	cmap = be.AppendUint16(cmap, 0)
	for _, sg := range segs {
		cmap = be.AppendUint16(cmap, sg.start)
	}
	for _, d := range deltas {
		cmap = be.AppendUint16(cmap, d)
	}
	for _, o := range rangeOffsets {
		cmap = be.AppendUint16(cmap, o)
	}
	for _, g := range glyphArray {
		cmap = be.AppendUint16(cmap, g)
	}

	s.Program = assembleSFNT([]sfntTable{
		{"cmap", cmap}, {"glyf", glyf}, {"head", head}, {"hhea", hhea},
		{"hmtx", hmtx}, {"loca", loca}, {"maxp", maxp}, {"post", post},
	})
	return s
}

type sfntTable struct {
	tag  string
	data []byte
}

// assembleSFNT writes the table directory, the padded tables (given in
// tag order) and the checksums.
func assembleSFNT(tables []sfntTable) []byte {
	be := binary.BigEndian
	n := len(tables)
	sel := 0
	for 1<<(sel+1) <= n {
		sel++
	}
	out := make([]byte, 12+16*n)
	be.PutUint32(out[0:], 0x00010000)
	be.PutUint16(out[4:], uint16(n))
	be.PutUint16(out[6:], uint16(16<<sel))
	be.PutUint16(out[8:], uint16(sel))
	be.PutUint16(out[10:], uint16(16*n-(16<<sel)))
	headOff := -1
	for i, t := range tables {
		off := len(out)
		if t.tag == "head" {
			headOff = off
		}
		out = append(out, t.data...)
		for len(out)%4 != 0 {
			out = append(out, 0)
		}
		rec := out[12+16*i:]
		copy(rec, t.tag)
		be.PutUint32(rec[4:], sfntChecksum(out[off:]))
		be.PutUint32(rec[8:], uint32(off))
		be.PutUint32(rec[12:], uint32(len(t.data)))
	}
	if headOff >= 0 {
		be.PutUint32(out[headOff+8:], 0xB1B0AFBA-sfntChecksum(out))
	}
	return out
}

func sfntChecksum(b []byte) uint32 {
	var sum uint32
	for i := 0; i+4 <= len(b); i += 4 {
		sum += binary.BigEndian.Uint32(b[i:])
	}
	if r := len(b) % 4; r != 0 {
		var last [4]byte
		copy(last[:], b[len(b)-r:])
		sum += binary.BigEndian.Uint32(last[:])
	}
	return sum
}

func clamp16(v float64) int16 {
	v = math.Round(v)
	if v > math.MaxInt16 {
		return math.MaxInt16
	}
	if v < math.MinInt16 {
		return math.MinInt16
	}
	return int16(v)
}

// makeGlyph converts outline segments to TrueType contours: coordinates
// rounded to the unit grid, cubics approximated by quadratics, and
// on-curve points that sit exactly between two control points left
// implicit, as in hand-made TrueType outlines.
func makeGlyph(segs []text.Segment, tol float64) ttGlyph {
	var g ttGlyph
	var cur []ttPoint
	var px, py float64 // current point, unrounded
	flush := func() {
		if c := cleanContour(cur); len(c) >= 2 {
			g.contours = append(g.contours, c)
		}
		cur = nil
	}
	pt := func(x, y float64, on bool) ttPoint { return ttPoint{clamp16(x), clamp16(y), on} }
	for _, s := range segs {
		switch s.Op {
		case 0:
			flush()
			px, py = s.Pts[0][0], s.Pts[0][1]
			cur = append(cur, pt(px, py, true))
		case 1:
			px, py = s.Pts[0][0], s.Pts[0][1]
			cur = append(cur, pt(px, py, true))
		case 2:
			cur = append(cur, pt(s.Pts[0][0], s.Pts[0][1], false))
			px, py = s.Pts[1][0], s.Pts[1][1]
			cur = append(cur, pt(px, py, true))
		case 3:
			cubicToQuads(px, py, s.Pts[0][0], s.Pts[0][1], s.Pts[1][0], s.Pts[1][1], s.Pts[2][0], s.Pts[2][1], tol, 0,
				func(cx, cy, ex, ey float64) {
					cur = append(cur, pt(cx, cy, false), pt(ex, ey, true))
				})
			px, py = s.Pts[2][0], s.Pts[2][1]
		}
	}
	flush()
	first := true
	for _, c := range g.contours {
		g.points += len(c)
		for _, p := range c {
			if first {
				g.xMin, g.xMax, g.yMin, g.yMax = p.x, p.x, p.y, p.y
				first = false
				continue
			}
			g.xMin, g.xMax = min(g.xMin, p.x), max(g.xMax, p.x)
			g.yMin, g.yMax = min(g.yMin, p.y), max(g.yMax, p.y)
		}
	}
	return g
}

// cleanContour drops the closing point, repeated points and on-curve
// points implied by their neighbours.
func cleanContour(c []ttPoint) []ttPoint {
	if len(c) > 1 && c[0].on && c[len(c)-1].on && c[0].x == c[len(c)-1].x && c[0].y == c[len(c)-1].y {
		c = c[:len(c)-1]
	}
	out := c[:0:0]
	for _, p := range c {
		if k := len(out) - 1; k >= 0 && p.on && out[k].on && out[k].x == p.x && out[k].y == p.y {
			continue
		}
		out = append(out, p)
	}
	n := len(out)
	if n < 4 {
		return out
	}
	// The first point always stays, so every contour keeps an explicit
	// start.
	kept := out[:1:1]
	for i := 1; i < n; i++ {
		p, prev, next := out[i], out[i-1], out[(i+1)%n]
		if p.on && !prev.on && !next.on &&
			2*int(p.x) == int(prev.x)+int(next.x) && 2*int(p.y) == int(prev.y)+int(next.y) {
			continue
		}
		kept = append(kept, p)
	}
	return kept
}

// cubicToQuads approximates a cubic Bézier by quadratics within tol font
// units, emitting (control, end) pairs.
func cubicToQuads(x0, y0, x1, y1, x2, y2, x3, y3, tol float64, depth int, emit func(cx, cy, ex, ey float64)) {
	// Error of the single-quadratic approximation: √3/36 · |p3 − 3p2 + 3p1 − p0|.
	dx := x3 - 3*x2 + 3*x1 - x0
	dy := y3 - 3*y2 + 3*y1 - y0
	if depth >= 6 || math.Sqrt(3)/36*math.Hypot(dx, dy) <= tol {
		emit((3*(x1+x2)-(x0+x3))/4, (3*(y1+y2)-(y0+y3))/4, x3, y3)
		return
	}
	x01, y01 := (x0+x1)/2, (y0+y1)/2
	x12, y12 := (x1+x2)/2, (y1+y2)/2
	x23, y23 := (x2+x3)/2, (y2+y3)/2
	xa, ya := (x01+x12)/2, (y01+y12)/2
	xb, yb := (x12+x23)/2, (y12+y23)/2
	xm, ym := (xa+xb)/2, (ya+yb)/2
	cubicToQuads(x0, y0, x01, y01, xa, ya, xm, ym, tol, depth+1, emit)
	cubicToQuads(xm, ym, xb, yb, x23, y23, x3, y3, tol, depth+1, emit)
}

// appendGlyph writes a simple glyph description.
func appendGlyph(b []byte, g *ttGlyph, overlap bool) []byte {
	be := binary.BigEndian
	b = be.AppendUint16(b, uint16(len(g.contours)))
	b = be.AppendUint16(b, uint16(g.xMin))
	b = be.AppendUint16(b, uint16(g.yMin))
	b = be.AppendUint16(b, uint16(g.xMax))
	b = be.AppendUint16(b, uint16(g.yMax))
	end := -1
	for _, c := range g.contours {
		end += len(c)
		b = be.AppendUint16(b, uint16(end))
	}
	b = be.AppendUint16(b, 0) // no instructions

	const (
		onCurve       = 0x01
		xShort        = 0x02
		yShort        = 0x04
		repeat        = 0x08
		xSame         = 0x10 // or positive, with xShort
		ySame         = 0x20
		overlapSimple = 0x40
	)
	flags := make([]byte, 0, g.points)
	var xs, ys []byte
	var lx, ly int
	for _, c := range g.contours {
		for _, p := range c {
			var f byte
			if p.on {
				f |= onCurve
			}
			dx, dy := int(p.x)-lx, int(p.y)-ly
			lx, ly = int(p.x), int(p.y)
			switch {
			case dx == 0:
				f |= xSame
			case dx >= -255 && dx <= 255:
				f |= xShort
				if dx > 0 {
					f |= xSame
					xs = append(xs, byte(dx))
				} else {
					xs = append(xs, byte(-dx))
				}
			default:
				xs = be.AppendUint16(xs, uint16(int16(dx)))
			}
			switch {
			case dy == 0:
				f |= ySame
			case dy >= -255 && dy <= 255:
				f |= yShort
				if dy > 0 {
					f |= ySame
					ys = append(ys, byte(dy))
				} else {
					ys = append(ys, byte(-dy))
				}
			default:
				ys = be.AppendUint16(ys, uint16(int16(dy)))
			}
			flags = append(flags, f)
		}
	}
	if overlap && len(flags) > 0 {
		// Instances of variable fonts keep overlapping contours.
		flags[0] |= overlapSimple
	}
	for i := 0; i < len(flags); {
		j := i + 1
		for j < len(flags) && flags[j] == flags[i] && j-i < 256 {
			j++
		}
		if j-i > 1 {
			b = append(b, flags[i]|repeat, byte(j-i-1))
		} else {
			b = append(b, flags[i])
		}
		i = j
	}
	b = append(b, xs...)
	return append(b, ys...)
}
