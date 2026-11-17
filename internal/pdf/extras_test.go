package pdf

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"regexp"
	"strings"
	"testing"
	"time"
)

// callerXMP is the shape of the packet pdf.go sends for Factur-X: it
// carries its own identification, producer and dates next to the fx:
// fields and their extension schema.
const callerXMP = `<?xpacket begin="" id="W5M0MpCehiHzreSzNTczkc9d"?>
<x:xmpmeta xmlns:x="adobe:ns:meta/">
  <rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#">
    <rdf:Description rdf:about="" xmlns:pdfaid="http://www.aiim.org/pdfa/ns/id/">
      <pdfaid:part>3</pdfaid:part>
      <pdfaid:conformance>A</pdfaid:conformance>
    </rdf:Description>
    <rdf:Description rdf:about="" xmlns:dc="http://purl.org/dc/elements/1.1/">
      <dc:title><rdf:Alt><rdf:li xml:lang="x-default">Packet title</rdf:li></rdf:Alt></dc:title>
      <dc:creator><rdf:Seq><rdf:li>Invopop</rdf:li></rdf:Seq></dc:creator>
      <dc:description><rdf:Alt><rdf:li xml:lang="x-default">Factur-X &amp; ZUGFeRD</rdf:li></rdf:Alt></dc:description>
    </rdf:Description>
    <rdf:Description rdf:about="" xmlns:pdf="http://ns.adobe.com/pdf/1.3/">
      <pdf:Producer>pypdf</pdf:Producer>
    </rdf:Description>
    <rdf:Description xmlns:xmp="http://ns.adobe.com/xap/1.0/" rdf:about="">
      <xmp:CreatorTool>Packet tool</xmp:CreatorTool>
      <xmp:CreateDate>2020-01-01T00:00:00Z</xmp:CreateDate>
      <xmp:ModifyDate>2020-01-01T00:00:00Z</xmp:ModifyDate>
    </rdf:Description>
    <rdf:Description xmlns:pdfaExtension="http://www.aiim.org/pdfa/ns/extension/" xmlns:pdfaSchema="http://www.aiim.org/pdfa/ns/schema#" xmlns:pdfaProperty="http://www.aiim.org/pdfa/ns/property#" rdf:about="">
      <pdfaExtension:schemas>
        <rdf:Bag>
          <rdf:li rdf:parseType="Resource">
            <pdfaSchema:schema>Factur-X PDFA Extension Schema</pdfaSchema:schema>
            <pdfaSchema:namespaceURI>urn:factur-x:pdfa:CrossIndustryDocument:invoice:1p0#</pdfaSchema:namespaceURI>
            <pdfaSchema:prefix>fx</pdfaSchema:prefix>
            <pdfaSchema:property>
              <rdf:Seq>
                <rdf:li rdf:parseType="Resource">
                  <pdfaProperty:name>DocumentFileName</pdfaProperty:name>
                  <pdfaProperty:valueType>Text</pdfaProperty:valueType>
                  <pdfaProperty:category>external</pdfaProperty:category>
                  <pdfaProperty:description>The name of the embedded XML document</pdfaProperty:description>
                </rdf:li>
              </rdf:Seq>
            </pdfaSchema:property>
          </rdf:li>
        </rdf:Bag>
      </pdfaExtension:schemas>
    </rdf:Description>
    <rdf:Description xmlns:fx="urn:factur-x:pdfa:CrossIndustryDocument:invoice:1p0#" rdf:about="" fx:Version="1.0">
      <fx:DocumentType>INVOICE</fx:DocumentType>
      <fx:DocumentFileName>factur-x.xml</fx:DocumentFileName>
      <fx:ConformanceLevel>EN 16931</fx:ConformanceLevel>
    </rdf:Description>
  </rdf:RDF>
</x:xmpmeta>
<?xpacket end="w"?>`

var testDate = time.Date(2026, 11, 12, 10, 30, 15, 0, time.FixedZone("CET", 3600))

func writeDoc(t *testing.T, o Options, draw func(d *Document)) string {
	t.Helper()
	d := New(o)
	if draw != nil {
		draw(d)
	} else {
		d.AddPage(595, 842)
	}
	var buf bytes.Buffer
	if err := d.Write(&buf); err != nil {
		t.Fatalf("write: %v", err)
	}
	return buf.String()
}

func packetOf(t *testing.T, pdf string) string {
	t.Helper()
	i, j := strings.Index(pdf, "<?xpacket begin"), strings.Index(pdf, "<?xpacket end")
	if i < 0 || j < 0 {
		t.Fatal("no XMP packet")
	}
	packet := pdf[i:j]
	dec := xml.NewDecoder(strings.NewReader(packet))
	for {
		if _, err := dec.Token(); err == io.EOF {
			break
		} else if err != nil {
			t.Fatalf("packet is not well-formed: %v", err)
		}
	}
	return packet
}

func count(s, sub string) int { return strings.Count(s, sub) }

func TestXMPMerge(t *testing.T) {
	out := writeDoc(t, Options{Title: "Invoice <1>", Creator: "invopop.com", Producer: "merino test",
		CreationDate: testDate, PDFA: "3A", XMP: []byte(callerXMP)}, nil)
	packet := packetOf(t, out)

	for _, want := range []string{
		// Options win over the packet…
		`<dc:title><rdf:Alt><rdf:li xml:lang="x-default">Invoice &lt;1&gt;</rdf:li></rdf:Alt></dc:title>`,
		`<xmp:CreatorTool>invopop.com</xmp:CreatorTool>`,
		// …the packet fills what they leave empty…
		`<dc:creator><rdf:Seq><rdf:li>Invopop</rdf:li></rdf:Seq></dc:creator>`,
		`<dc:description><rdf:Alt><rdf:li xml:lang="x-default">Factur-X &amp; ZUGFeRD</rdf:li></rdf:Alt></dc:description>`,
		// …and producer, dates and identification are the writer's.
		`<pdf:Producer>merino test</pdf:Producer>`,
		`<xmp:CreateDate>2026-11-12T09:30:15Z</xmp:CreateDate>`,
		`<xmp:ModifyDate>2026-11-12T09:30:15Z</xmp:ModifyDate>`,
		`<pdfaid:part>3</pdfaid:part>`,
		`<pdfaid:conformance>A</pdfaid:conformance>`,
		// The Factur-X fields and their schema survive, attribute form included.
		`<fx:DocumentType>INVOICE</fx:DocumentType>`,
		`<fx:DocumentFileName>factur-x.xml</fx:DocumentFileName>`,
		`<fx:ConformanceLevel>EN 16931</fx:ConformanceLevel>`,
		`<fx:Version>1.0</fx:Version>`,
		`<pdfaSchema:namespaceURI>urn:factur-x:pdfa:CrossIndustryDocument:invoice:1p0#</pdfaSchema:namespaceURI>`,
		`<pdfaProperty:name>DocumentFileName</pdfaProperty:name>`,
		`xmlns:fx="urn:factur-x:pdfa:CrossIndustryDocument:invoice:1p0#"`,
		`xmlns:pdfaExtension="http://www.aiim.org/pdfa/ns/extension/"`,
	} {
		if !strings.Contains(packet, want) {
			t.Errorf("packet lacks %s", want)
		}
	}
	for _, once := range []string{"<pdfaid:part>", "<pdfaid:conformance>", "<pdf:Producer>", "<dc:title>",
		"<dc:creator>", "<dc:description>", "<xmp:CreateDate>", "<xmp:CreatorTool>", "<pdfaExtension:schemas>"} {
		if n := count(packet, once); n != 1 {
			t.Errorf("%s appears %d times", once, n)
		}
	}
	for _, gone := range []string{"pypdf", "Packet title", "Packet tool", "2020-01-01"} {
		if strings.Contains(packet, gone) {
			t.Errorf("packet still carries %q", gone)
		}
	}

	// The Info dictionary says the same.
	for _, want := range []string{"/Title (Invoice <1>)", "/Author (Invopop)", "/Subject (Factur-X & ZUGFeRD)",
		"/Creator (invopop.com)", "/Producer (merino test)",
		"/CreationDate (D:20261112093015Z)", "/ModDate (D:20261112093015Z)"} {
		if !strings.Contains(out, want) {
			t.Errorf("Info lacks %s", want)
		}
	}
}

func TestXMPLevels(t *testing.T) {
	for level, want := range map[string]string{"3B": "B", "3A": "A", "3U": "U"} {
		out := writeDoc(t, Options{CreationDate: testDate, PDFA: level, XMP: []byte(callerXMP)}, nil)
		packet := packetOf(t, out)
		if !strings.Contains(packet, "<pdfaid:conformance>"+want+"</pdfaid:conformance>") {
			t.Errorf("%s: wrong conformance in packet", level)
		}
		if !strings.Contains(out, "/OutputIntents [<< /Type /OutputIntent /S /GTS_PDFA1") {
			t.Errorf("%s: no output intent", level)
		}
		if tagged := strings.Contains(out, "/StructTreeRoot"); tagged != (level == "3A") {
			t.Errorf("%s: tagged = %v", level, tagged)
		}
	}
	// Without a level nothing claims PDF/A, whatever the packet says, and
	// the packet's own values are used where Options are empty.
	out := writeDoc(t, Options{CreationDate: testDate, XMP: []byte(callerXMP)}, nil)
	packet := packetOf(t, out)
	if strings.Contains(packet, "pdfaid:") || strings.Contains(out, "/OutputIntents") {
		t.Error("plain document claims PDF/A")
	}
	if !strings.Contains(packet, "Packet title") || !strings.Contains(out, "/Title (Packet title)") ||
		!strings.Contains(out, "/Creator (Packet tool)") {
		t.Error("packet values not adopted")
	}
	// No XMP and no level: no metadata stream at all.
	if out := writeDoc(t, Options{CreationDate: testDate}, nil); strings.Contains(out, "/Metadata") {
		t.Error("unexpected metadata stream")
	}
}

func TestXMPInvalid(t *testing.T) {
	d := New(Options{XMP: []byte("<x:xmpmeta><rdf:RDF><unclosed></rdf:RDF>")})
	d.AddPage(100, 100)
	if err := d.Write(io.Discard); err == nil {
		t.Error("expected an error for a malformed packet")
	}
}

func TestAttachments(t *testing.T) {
	mod := time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)
	out := writeDoc(t, Options{CreationDate: testDate, PDFA: "3B", Attachments: []Attachment{
		{Name: "gobl.json", Description: "GOBL JSON", MIME: "application/json", Relationship: "Source", Data: []byte(`{"a":1}`)},
		{Name: "factur-x.xml", Description: "Factur-X XML", MIME: "text/xml", Relationship: "Alternative", Data: []byte("<x/>"), ModDate: mod},
		{Name: "other.bin", Relationship: "bogus", Data: []byte{1, 2, 3}},
	}}, nil)

	obj := func(n string) string {
		m := regexp.MustCompile(`(?s)\n` + n + ` 0 obj\n(.*?)\nendobj`).FindStringSubmatch(out)
		if m == nil {
			t.Fatalf("no object %s", n)
		}
		return m[1]
	}
	names := regexp.MustCompile(`/Names << /EmbeddedFiles << /Names \[(.*?)\] >> >>`).FindStringSubmatch(out)
	if names == nil {
		t.Fatal("no EmbeddedFiles name tree")
	}
	// Name tree keys are sorted.
	keys := regexp.MustCompile(`\(([^)]*)\) (\d+) 0 R`).FindAllStringSubmatch(names[1], -1)
	if len(keys) != 3 || keys[0][1] != "factur-x.xml" || keys[1][1] != "gobl.json" || keys[2][1] != "other.bin" {
		t.Fatalf("name tree: %v", names[1])
	}
	af := regexp.MustCompile(`/AF \[(.*?)\]`).FindStringSubmatch(out)
	if af == nil || len(strings.Split(af[1], " R")) != 4 {
		t.Fatalf("catalog /AF: %v", af)
	}
	// /AF keeps the caller's order.
	if want := fmt.Sprintf("%s 0 R %s 0 R %s 0 R", keys[1][2], keys[0][2], keys[2][2]); af[1] != want {
		t.Errorf("/AF = %s, want %s", af[1], want)
	}

	spec := obj(keys[0][2])
	for _, want := range []string{"/Type /Filespec", "/F (factur-x.xml)", "/UF (factur-x.xml)", "/Desc (Factur-X XML)", "/AFRelationship /Alternative"} {
		if !strings.Contains(spec, want) {
			t.Errorf("filespec lacks %s: %s", want, spec)
		}
	}
	ef := regexp.MustCompile(`/EF << /F (\d+) 0 R /UF (\d+) 0 R >>`).FindStringSubmatch(spec)
	if ef == nil || ef[1] != ef[2] {
		t.Fatalf("filespec /EF: %s", spec)
	}
	stream := obj(ef[1])
	for _, want := range []string{"/Type /EmbeddedFile", "/Subtype /text#2Fxml", "/Params << /Size 4 /ModDate (D:20250102030405Z) >>", "stream\n<x/>\nendstream"} {
		if !strings.Contains(stream, want) {
			t.Errorf("embedded file lacks %q: %s", want, stream)
		}
	}
	// Defaults: creation date, generic type, Unspecified, no empty /Desc.
	other := obj(keys[2][2])
	if !strings.Contains(other, "/AFRelationship /Unspecified") || strings.Contains(other, "/Desc") {
		t.Errorf("default filespec: %s", other)
	}
	ef = regexp.MustCompile(`/EF << /F (\d+) 0 R`).FindStringSubmatch(other)
	if s := obj(ef[1]); !strings.Contains(s, "/Subtype /application#2Foctet-stream") || !strings.Contains(s, "/ModDate (D:20261112093015Z)") {
		t.Errorf("default embedded file: %s", s)
	}
}

// TestFontObjects checks that the widths, the glyph codes in the content
// and the ToUnicode map all speak the subset's glyph numbering.
func TestFontObjects(t *testing.T) {
	face := bundledFace(t, "Liberation Sans", 400)
	const word = "Total 19,0%"
	out := writeDoc(t, Options{CreationDate: testDate, PDFA: "3A", Lang: "en"}, func(d *Document) {
		p := d.AddPage(595, 842)
		var glyphs []PlacedGlyph
		x := 50.0
		for _, r := range word {
			gid, _ := face.GoFace().NominalGlyph(r)
			glyphs = append(glyphs, PlacedGlyph{GID: uint32(gid), X: x, Y: 100, Text: string(r)})
			x += glyphAdvance(face, uint32(gid)) * 10 / face.Upem()
		}
		para := d.NewStruct(nil, "P", "")
		p.Enter(para)
		p.Glyphs(face, 10, Color{A: 1}, glyphs, 0)
		p.Enter(d.NewStruct(para, "Link", ""))
		p.Link(50, 90, 40, 12, "https://example.com")
		p.Leave()
		p.Leave()
	})

	// ToUnicode: code → text.
	uni := map[string]string{}
	for _, m := range regexp.MustCompile(`<([0-9A-F]{4})> <([0-9A-F]{4})>\n`).FindAllStringSubmatch(out, -1) {
		var r rune
		if _, err := fmt.Sscanf(m[2], "%X", &r); err != nil {
			t.Fatal(err)
		}
		uni[m[1]] = string(r)
	}
	delete(uni, "0000") // the codespace range line, not a mapping
	// Content: one TJ with no adjustments, since the glyphs were placed
	// by their advances.
	tj := regexp.MustCompile(`Tm \[<([0-9A-F]+)>\] TJ`).FindStringSubmatch(out)
	if tj == nil {
		t.Fatalf("no single-string TJ in content")
	}
	var text strings.Builder
	var codes []int
	for i := 0; i < len(tj[1]); i += 4 {
		text.WriteString(uni[tj[1][i:i+4]])
		var c int
		if _, err := fmt.Sscanf(tj[1][i:i+4], "%X", &c); err != nil {
			t.Fatal(err)
		}
		codes = append(codes, c)
	}
	if text.String() != word {
		t.Errorf("content decodes to %q, want %q", text.String(), word)
	}

	// Widths: /W lists every CID from 0, in thousandths of an em.
	w := regexp.MustCompile(`/W \[0\[([^\]]*)\]\]`).FindStringSubmatch(out)
	if w == nil {
		t.Fatal("no /W array")
	}
	if strings.Contains(out, "/DW") {
		t.Error("/DW should not be written (poppler ignores fractional values)")
	}
	widths := strings.Fields(w[1])
	for i, r := range []rune(word) {
		gid, _ := face.GoFace().NominalGlyph(r)
		want := num(glyphAdvance(face, uint32(gid)) * 1000 / face.Upem())
		if codes[i] <= 0 || codes[i] >= len(widths) {
			t.Fatalf("code %d outside /W (%d widths)", codes[i], len(widths))
		}
		if widths[codes[i]] != want {
			t.Errorf("%q: /W[%d] = %s, want %s", r, codes[i], widths[codes[i]], want)
		}
	}
	if len(widths) != len(uni)+1 {
		t.Errorf("%d widths for %d mapped glyphs", len(widths), len(uni))
	}

	for _, want := range []string{"/CIDToGIDMap /Identity", "/FontFile2", "+LiberationSans-Regular", "/Subtype /Link /F 4",
		"/MarkInfo << /Marked true >>", "/P <</MCID 0>> BDC", "/StructParent 0", "/StructParents 1",
		"/Type /OBJR", "/S /Document", "/S /P", "/S /Link", "/Lang (en)"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %s", want)
		}
	}
	if !regexp.MustCompile(`/BaseFont /[A-Z]{6}\+LiberationSans-Regular`).MatchString(out) {
		t.Error("no subset tag on the font name")
	}
}
