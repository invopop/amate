package pdf

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"strings"

	"github.com/invopop/merino/internal/text"
)

// writeFont emits the Type0 font, its CIDFont, descriptor, program and
// ToUnicode map for one face. The program is a TrueType subset synthesised
// from the outlines of the glyphs used, at the face's variation instance;
// CIDs are the subset's glyph IDs (Identity CIDToGIDMap), and the glyph
// codes already written to the content streams are patched to match.
func (d *Document) writeFont(f *fontRes) error {
	face := f.face
	f.obj = d.alloc()
	cid := d.alloc()
	desc := d.alloc()
	file := d.alloc()
	tounicode := d.alloc()

	sub := buildSubset(face, f.used, f.runes)
	f.sub = sub
	upem := face.Upem()
	if upem <= 0 {
		return fmt.Errorf("font %s has no units per em", face.PostScriptName())
	}
	k := 1000 / upem
	m := face.Metrics(1000) // metrics per 1000 units

	// Widths by CID. All of them are listed: font units rarely map to
	// whole thousandths, and some readers (poppler) only honour an integer
	// /DW, so a fractional default width would be read as 1000.
	var w strings.Builder
	w.WriteString("[0[")
	for i, a := range sub.Advances {
		if i > 0 {
			w.WriteByte(' ')
		}
		w.WriteString(num(float64(a) * k))
	}
	w.WriteString("]]")

	flags := 4 // symbolic
	if face.Style != 0 {
		flags |= 1 << 6
	}
	bbox := fmt.Sprintf("[%s %s %s %s]", num(float64(sub.BBox[0])*k), num(float64(sub.BBox[1])*k),
		num(float64(sub.BBox[2])*k), num(float64(sub.BBox[3])*k))
	psName := subsetTag(face, sub) + "+" + face.PostScriptName()

	d.set(f.obj, []byte(fmt.Sprintf("<< /Type /Font /Subtype /Type0 /BaseFont /%s /Encoding /Identity-H /DescendantFonts [%d 0 R] /ToUnicode %d 0 R >>",
		psName, cid, tounicode)))
	d.set(cid, []byte(fmt.Sprintf("<< /Type /Font /Subtype /CIDFontType2 /BaseFont /%s /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> /FontDescriptor %d 0 R /W %s /CIDToGIDMap /Identity >>",
		psName, desc, w.String())))
	italic := 0.0
	if face.Style != 0 {
		italic = -12
	}
	stemV := 80 + (face.Weight-400)/10
	if stemV < 50 {
		stemV = 50
	}
	d.set(desc, []byte(fmt.Sprintf("<< /Type /FontDescriptor /FontName /%s /Flags %d /FontBBox %s /ItalicAngle %s /Ascent %s /Descent %s /CapHeight %s /XHeight %s /StemV %d /FontFile2 %d 0 R >>",
		psName, flags, bbox, num(italic), num(m.Ascent), num(-m.Descent), num(m.CapHeight), num(m.XHeight), stemV, file)))

	d.set(file, d.stream(map[string]string{"/Length1": fmt.Sprint(len(sub.Program))}, sub.Program, true))
	d.set(tounicode, d.stream(map[string]string{}, toUnicodeCMap(f), true))
	return nil
}

// subsetTag derives the six-letter subset prefix from the face and the
// glyphs it keeps, so that equal subsets get equal names.
func subsetTag(face *text.Face, sub *subset) string {
	h := sha256.New()
	h.Write([]byte(face.Key()))
	var b [4]byte
	for _, g := range sub.Order {
		binary.BigEndian.PutUint32(b[:], g)
		h.Write(b[:])
	}
	sum := h.Sum(nil)
	tag := make([]byte, 6)
	for i := range tag {
		tag[i] = 'A' + sum[i]%26
	}
	return string(tag)
}

// patchGlyphs rewrites the glyph codes of the page content from the
// face's glyph IDs to the subsets' IDs. Codes are fixed-width hex, so
// this happens in place.
func (p *Page) patchGlyphs() {
	buf := p.buf.Bytes()
	const hex = "0123456789ABCDEF"
	for _, pt := range p.patches {
		g := pt.font.sub.GID[pt.gid]
		buf[pt.off] = hex[g>>12]
		buf[pt.off+1] = hex[g>>8&15]
		buf[pt.off+2] = hex[g>>4&15]
		buf[pt.off+3] = hex[g&15]
	}
	p.patches = nil
}

func toUnicodeCMap(f *fontRes) []byte {
	var b bytes.Buffer
	b.WriteString(`/CIDInit /ProcSet findresource begin
12 dict begin
begincmap
/CIDSystemInfo << /Registry (Adobe) /Ordering (UCS) /Supplement 0 >> def
/CMapName /Adobe-Identity-UCS def
/CMapType 2 def
1 begincodespacerange
<0000> <FFFF>
endcodespacerange
`)
	// Every glyph gets a mapping (PDF/A-3a and 3u require it); a glyph
	// with no known text maps to U+FFFD.
	n := len(f.sub.Order)
	for i := 1; i < n; i += 100 {
		end := min(i+100, n)
		fmt.Fprintf(&b, "%d beginbfchar\n", end-i)
		for c := i; c < end; c++ {
			fmt.Fprintf(&b, "<%04X> <%s>\n", c, utf16Hex(f.runes[f.sub.Order[c]]))
		}
		b.WriteString("endbfchar\n")
	}
	b.WriteString("endcmap\nCMapName currentdict /CMap defineresource pop\nend\nend\n")
	return b.Bytes()
}

func utf16Hex(s string) string {
	var sb strings.Builder
	for _, r := range s {
		if r >= 0x10000 {
			r -= 0x10000
			fmt.Fprintf(&sb, "%04X%04X", 0xD800+(r>>10), 0xDC00+(r&0x3FF))
		} else {
			fmt.Fprintf(&sb, "%04X", r)
		}
	}
	if sb.Len() == 0 {
		return "FFFD"
	}
	return sb.String()
}
