package pdf

import (
	"bytes"
	_ "embed"
	"encoding/xml"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"
)

// srgbProfile is the ICC's "sRGB IEC61966-2-1 black scaled" profile, the
// PDF/A output intent. See icc/LICENSE-ICC.txt.
//
//go:embed icc/sRGB_IEC61966-2-1_black_scaled.icc
var srgbProfile []byte

const (
	nsRDF    = "http://www.w3.org/1999/02/22-rdf-syntax-ns#"
	nsDC     = "http://purl.org/dc/elements/1.1/"
	nsPDF    = "http://ns.adobe.com/pdf/1.3/"
	nsXMP    = "http://ns.adobe.com/xap/1.0/"
	nsPDFAID = "http://www.aiim.org/pdfa/ns/id/"
)

// docMeta is the document information after merging Options with the
// caller's XMP packet. The Info dictionary and the XMP packet are both
// written from it, so they always agree.
type docMeta struct {
	Title, Subject, Keywords string
	Author                   string
	Authors                  []string
	Creator, Producer        string
	// extra holds the caller's XMP properties that the writer does not
	// own, as raw XML, and ns the namespace prefixes they use.
	extra []string
	ns    map[string]string
}

// metadata merges Options and Options.XMP. Options win; the packet fills
// in title, author (dc:creator), subject (dc:description), keywords and
// creator tool when Options leave them empty. Producer, dates and the
// PDF/A identification are always the writer's own, whatever the packet
// says. Every other property of the packet (extension schemas, Factur-X
// fields…) is kept as is.
func (d *Document) metadata() (*docMeta, error) {
	o := d.opts
	md := &docMeta{Title: o.Title, Author: o.Author, Subject: o.Subject, Keywords: o.Keywords,
		Creator: o.Creator, Producer: o.Producer, ns: map[string]string{}}
	if o.Author != "" {
		md.Authors = []string{o.Author}
	}
	if len(bytes.TrimSpace(o.XMP)) == 0 {
		return md, nil
	}
	props, ns, err := parseXMP(o.XMP)
	if err != nil {
		return nil, fmt.Errorf("xmp: %w", err)
	}
	md.ns = ns
	for _, p := range props {
		switch p.space {
		case nsPDFAID:
			continue
		case nsPDF:
			switch p.local {
			case "Producer":
				continue
			case "Keywords":
				if md.Keywords == "" {
					md.Keywords = firstOf(p.values)
				}
				continue
			}
		case nsXMP:
			switch p.local {
			case "CreateDate", "ModifyDate", "MetadataDate":
				continue
			case "CreatorTool":
				if md.Creator == "" {
					md.Creator = firstOf(p.values)
				}
				continue
			}
		case nsDC:
			switch p.local {
			case "title":
				if md.Title == "" {
					md.Title = firstOf(p.values)
				}
				continue
			case "description":
				if md.Subject == "" {
					md.Subject = firstOf(p.values)
				}
				continue
			case "creator":
				if len(md.Authors) == 0 {
					md.Authors = p.values
					md.Author = strings.Join(p.values, ", ")
				}
				continue
			case "format":
				continue
			}
		}
		md.extra = append(md.extra, p.raw)
	}
	return md, nil
}

func firstOf(v []string) string {
	if len(v) == 0 {
		return ""
	}
	return v[0]
}

// xmpProp is one property of an XMP packet.
type xmpProp struct {
	space, local string
	raw          string   // the element as written, prefixes included
	values       []string // text of its rdf:li items, or its own text
}

// parseXMP splits a packet into the properties of its top-level
// rdf:Description elements and collects the namespace prefixes declared
// anywhere in it.
func parseXMP(packet []byte) ([]xmpProp, map[string]string, error) {
	dec := xml.NewDecoder(bytes.NewReader(packet))
	ns := map[string]string{}
	var props []xmpProp
	declare := func(se xml.StartElement) error {
		for _, a := range se.Attr {
			if a.Name.Space != "xmlns" {
				continue
			}
			if old, ok := ns[a.Name.Local]; ok && old != a.Value {
				return fmt.Errorf("prefix %q bound to both %q and %q", a.Name.Local, old, a.Value)
			}
			ns[a.Name.Local] = a.Value
		}
		return nil
	}
	prefixOf := func(uri string) string {
		var found []string
		for p, u := range ns {
			if u == uri {
				found = append(found, p)
			}
		}
		sort.Strings(found)
		return firstOf(found)
	}
	inRDF := false
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, nil, err
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		if err := declare(se); err != nil {
			return nil, nil, err
		}
		if se.Name.Space == nsRDF && se.Name.Local == "RDF" {
			inRDF = true
			continue
		}
		if !inRDF || se.Name.Space != nsRDF || se.Name.Local != "Description" {
			continue
		}
		// Properties in attribute form.
		for _, a := range se.Attr {
			if a.Name.Space == "xmlns" || a.Name.Space == nsRDF || a.Name.Space == "" ||
				a.Name.Space == "xml" || a.Name.Space == "http://www.w3.org/XML/1998/namespace" {
				continue
			}
			pre := prefixOf(a.Name.Space)
			if pre == "" {
				continue
			}
			props = append(props, xmpProp{space: a.Name.Space, local: a.Name.Local, values: []string{a.Value},
				raw: fmt.Sprintf("<%s:%s>%s</%s:%s>", pre, a.Name.Local, xmlEscape(a.Value), pre, a.Name.Local)})
		}
		// Child elements, each one a property.
		for {
			start := dec.InputOffset()
			tok, err := dec.Token()
			if err != nil {
				return nil, nil, err
			}
			if _, ok := tok.(xml.EndElement); ok {
				break
			}
			child, ok := tok.(xml.StartElement)
			if !ok {
				continue
			}
			if err := declare(child); err != nil {
				return nil, nil, err
			}
			p := xmpProp{space: child.Name.Space, local: child.Name.Local}
			var own strings.Builder
			var items []string
			var item *strings.Builder
			for depth := 1; depth > 0; {
				tok, err := dec.Token()
				if err != nil {
					return nil, nil, err
				}
				switch t := tok.(type) {
				case xml.StartElement:
					if err := declare(t); err != nil {
						return nil, nil, err
					}
					depth++
					if t.Name.Space == nsRDF && t.Name.Local == "li" && item == nil {
						item = &strings.Builder{}
					}
				case xml.EndElement:
					depth--
					if t.Name.Space == nsRDF && t.Name.Local == "li" && item != nil {
						items = append(items, strings.TrimSpace(item.String()))
						item = nil
					}
				case xml.CharData:
					if item != nil {
						item.Write(t)
					} else if depth == 1 {
						own.Write(t)
					}
				}
			}
			p.raw = string(packet[start:dec.InputOffset()])
			if i := strings.IndexByte(p.raw, '<'); i > 0 {
				p.raw = p.raw[i:]
			}
			p.values = items
			if len(items) == 0 {
				if s := strings.TrimSpace(own.String()); s != "" {
					p.values = []string{s}
				}
			}
			props = append(props, p)
		}
	}
	if !inRDF {
		return nil, nil, fmt.Errorf("no rdf:RDF element")
	}
	delete(ns, "x")
	delete(ns, "rdf")
	delete(ns, "xml")
	return props, ns, nil
}

// PDFA reports whether the document conforms to a PDF/A level.
func (d *Document) PDFA() bool { return d.opts.PDFA != "" }

// pdfaLevel splits Options.PDFA ("3B") into part and conformance.
func (d *Document) pdfaLevel() (part, conformance string) {
	if d.opts.PDFA == "" {
		return "", ""
	}
	if len(d.opts.PDFA) == 2 {
		return d.opts.PDFA[:1], strings.ToUpper(d.opts.PDFA[1:])
	}
	return "3", "B"
}

// writeExtras emits XMP metadata, the output intent and embedded files,
// returning the catalog entries that reference them.
func (d *Document) writeExtras(md *docMeta) string {
	var parts []string
	if d.opts.PDFA != "" || d.opts.XMP != nil {
		// Left uncompressed so that tools can find the packet by scanning.
		meta := d.alloc()
		d.set(meta, d.stream(map[string]string{"/Type": "/Metadata", "/Subtype": "/XML"}, d.xmp(md), false))
		parts = append(parts, fmt.Sprintf("/Metadata %d 0 R", meta))
	}
	if d.opts.PDFA != "" {
		icc := d.alloc()
		d.set(icc, d.stream(map[string]string{"/N": "3"}, srgbProfile, true))
		parts = append(parts, fmt.Sprintf("/OutputIntents [<< /Type /OutputIntent /S /GTS_PDFA1 /OutputConditionIdentifier (sRGB IEC61966-2.1) /Info (sRGB IEC61966-2.1) /DestOutputProfile %d 0 R >>]", icc))
	}
	if len(d.opts.Attachments) > 0 {
		type entry struct{ name, ref string }
		var entries []entry
		var afs []string
		for _, a := range d.opts.Attachments {
			stream := d.alloc()
			dict := map[string]string{"/Type": "/EmbeddedFile"}
			mime := a.MIME
			if mime == "" {
				mime = "application/octet-stream"
			}
			dict["/Subtype"] = pdfName(mime)
			mod := a.ModDate
			if mod.IsZero() {
				mod = d.opts.CreationDate
			}
			dict["/Params"] = fmt.Sprintf("<< /Size %d /ModDate %s >>", len(a.Data), dateString(mod))
			d.set(stream, d.stream(dict, a.Data, true))
			spec := d.alloc()
			rel := a.Relationship
			switch rel {
			case "Source", "Data", "Alternative", "Supplement", "Unspecified":
			default:
				rel = "Unspecified"
			}
			desc := ""
			if a.Description != "" {
				desc = " /Desc " + textString(a.Description)
			}
			d.set(spec, []byte(fmt.Sprintf("<< /Type /Filespec /F %s /UF %s%s /AFRelationship /%s /EF << /F %d 0 R /UF %d 0 R >> >>",
				textString(a.Name), textString(a.Name), desc, rel, stream, stream)))
			entries = append(entries, entry{a.Name, fmt.Sprintf("%d 0 R", spec)})
			afs = append(afs, fmt.Sprintf("%d 0 R", spec))
		}
		// Name tree keys must be sorted; the /AF array keeps the caller's
		// order.
		sort.SliceStable(entries, func(i, j int) bool { return entries[i].name < entries[j].name })
		var names []string
		for _, e := range entries {
			names = append(names, textString(e.name)+" "+e.ref)
		}
		parts = append(parts, fmt.Sprintf("/Names << /EmbeddedFiles << /Names [%s] >> >>", strings.Join(names, " ")))
		parts = append(parts, fmt.Sprintf("/AF [%s]", strings.Join(afs, " ")))
	}
	return strings.Join(parts, " ")
}

// pdfName writes a name object, escaping what the syntax requires.
func pdfName(s string) string {
	var b strings.Builder
	b.WriteByte('/')
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c <= 32 || c >= 127 || strings.IndexByte("#/()<>[]{}%", c) >= 0 {
			fmt.Fprintf(&b, "#%02X", c)
		} else {
			b.WriteByte(c)
		}
	}
	return b.String()
}

// xmp builds the metadata packet: the document information (the same
// values as the Info dictionary), the PDF/A identification, and the
// caller's remaining properties.
func (d *Document) xmp(md *docMeta) []byte {
	ns := map[string]string{}
	for p, u := range md.ns {
		ns[p] = u
	}
	ns["dc"], ns["pdf"], ns["xmp"] = nsDC, nsPDF, nsXMP
	part, conf := d.pdfaLevel()
	if part != "" {
		ns["pdfaid"] = nsPDFAID
	}

	var b bytes.Buffer
	b.WriteString("<?xpacket begin=\"\xEF\xBB\xBF\" id=\"W5M0MpCehiHzreSzNTczkc9d\"?>\n<x:xmpmeta xmlns:x=\"adobe:ns:meta/\">\n<rdf:RDF xmlns:rdf=\"" + nsRDF + "\">\n<rdf:Description rdf:about=\"\"")
	for _, p := range sortedKeys(ns) {
		fmt.Fprintf(&b, "\n xmlns:%s=\"%s\"", p, xmlEscape(ns[p]))
	}
	b.WriteString(">\n")
	alt := func(name, v string) {
		if v != "" {
			fmt.Fprintf(&b, "<%s><rdf:Alt><rdf:li xml:lang=\"x-default\">%s</rdf:li></rdf:Alt></%s>\n", name, xmlEscape(v), name)
		}
	}
	simple := func(name, v string) {
		if v != "" {
			fmt.Fprintf(&b, "<%s>%s</%s>\n", name, xmlEscape(v), name)
		}
	}
	alt("dc:title", md.Title)
	if len(md.Authors) > 0 {
		b.WriteString("<dc:creator><rdf:Seq>")
		for _, a := range md.Authors {
			fmt.Fprintf(&b, "<rdf:li>%s</rdf:li>", xmlEscape(a))
		}
		b.WriteString("</rdf:Seq></dc:creator>\n")
	}
	alt("dc:description", md.Subject)
	simple("dc:format", "application/pdf")
	simple("pdf:Producer", md.Producer)
	simple("pdf:Keywords", md.Keywords)
	date := d.opts.CreationDate.UTC().Format(time.RFC3339)
	simple("xmp:CreateDate", date)
	simple("xmp:ModifyDate", date)
	simple("xmp:CreatorTool", md.Creator)
	simple("pdfaid:part", part)
	simple("pdfaid:conformance", conf)
	for _, raw := range md.extra {
		b.WriteString(raw)
		b.WriteString("\n")
	}
	b.WriteString("</rdf:Description>\n</rdf:RDF>\n</x:xmpmeta>\n<?xpacket end=\"w\"?>")
	return b.Bytes()
}

func xmlEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "\"", "&quot;").Replace(s)
}
