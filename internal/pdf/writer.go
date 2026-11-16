// Package pdf writes PDF files from simple page drawing operations in a
// top-left point coordinate system.
package pdf

import (
	"bytes"
	"compress/zlib"
	"crypto/md5"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/invopop/merino/internal/text"
)

// Attachment is an embedded file (PDF/A-3 associated file).
type Attachment struct {
	Name         string
	Description  string
	MIME         string
	Relationship string // Data, Source, Alternative, Supplement, Unspecified
	Data         []byte
	ModDate      time.Time
}

// Options configure the document.
type Options struct {
	Title, Author, Subject, Keywords string
	Creator, Producer                string
	Lang                             string
	CreationDate                     time.Time
	// PDFA selects a conformance level: "", "3B" or "3A". With a level set
	// the writer adds XMP metadata, an output intent and embeds files as
	// associated files.
	PDFA string
	// XMP, when set, is an extra XMP packet whose rdf:Description
	// children are merged into the document metadata (Factur-X schema).
	XMP         []byte
	Attachments []Attachment
	// Compress enables Flate on content streams and embedded data.
	Compress bool
}

// Document accumulates pages and resources.
type Document struct {
	opts   Options
	objs   [][]byte
	pages  []*Page
	fonts  map[string]*fontRes
	forder []*fontRes
	images []*Image
}

// New creates a document.
func New(o Options) *Document {
	if o.Producer == "" {
		o.Producer = "merino"
	}
	if o.CreationDate.IsZero() {
		o.CreationDate = time.Now()
	}
	return &Document{opts: o, fonts: map[string]*fontRes{}}
}

// alloc reserves an object number.
func (d *Document) alloc() int {
	d.objs = append(d.objs, nil)
	return len(d.objs)
}

func (d *Document) set(num int, body []byte) { d.objs[num-1] = body }

// stream builds a stream object body from a dictionary and data.
func (d *Document) stream(dict map[string]string, data []byte, compress bool) []byte {
	var buf bytes.Buffer
	if compress && d.opts.Compress {
		var z bytes.Buffer
		w := zlib.NewWriter(&z)
		if _, err := w.Write(data); err == nil && w.Close() == nil {
			data = z.Bytes()
			dict["/Filter"] = "/FlateDecode"
		}
	}
	dict["/Length"] = fmt.Sprint(len(data))
	buf.WriteString("<<")
	writeDict(&buf, dict)
	buf.WriteString(">>\nstream\n")
	buf.Write(data)
	buf.WriteString("\nendstream")
	return buf.Bytes()
}

func writeDict(buf *bytes.Buffer, dict map[string]string) {
	keys := make([]string, 0, len(dict))
	for k := range dict {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		buf.WriteString(k)
		buf.WriteByte(' ')
		buf.WriteString(dict[k])
		buf.WriteByte(' ')
	}
}

// AddPage appends a page of the given size in points.
func (d *Document) AddPage(w, h float64) *Page {
	p := &Page{doc: d, W: w, H: h, fonts: map[string]*fontRes{}, xobjs: map[string]*Image{}, alphas: map[string]string{}}
	fmt.Fprintf(&p.buf, "1 0 0 -1 0 %s cm\n", num(h))
	d.pages = append(d.pages, p)
	return p
}

// Write serialises the document.
func (d *Document) Write(w io.Writer) error {
	// Fixed object numbers first.
	catalog := d.alloc()
	pagesObj := d.alloc()
	info := d.alloc()

	// Fonts.
	for _, f := range d.forder {
		if err := d.writeFont(f); err != nil {
			return err
		}
	}
	// Images.
	for _, im := range d.images {
		d.writeImage(im)
	}
	// Pages.
	tags := d.newStructTree()
	var kids []string
	for _, p := range d.pages {
		num := d.alloc()
		kids = append(kids, fmt.Sprintf("%d 0 R", num))
		content := d.alloc()
		p.patchGlyphs()
		d.set(content, d.stream(map[string]string{}, p.buf.Bytes(), true))
		var res bytes.Buffer
		res.WriteString("<< /ProcSet [/PDF /Text /ImageB /ImageC /ImageI] ")
		if len(p.fonts) > 0 {
			res.WriteString("/Font << ")
			for _, name := range sortedKeys(p.fonts) {
				fmt.Fprintf(&res, "/%s %d 0 R ", name, p.fonts[name].obj)
			}
			res.WriteString(">> ")
		}
		if len(p.xobjs) > 0 {
			res.WriteString("/XObject << ")
			for _, name := range sortedKeys(p.xobjs) {
				fmt.Fprintf(&res, "/%s %d 0 R ", name, p.xobjs[name].obj)
			}
			res.WriteString(">> ")
		}
		if len(p.alphas) > 0 {
			res.WriteString("/ExtGState << ")
			for _, name := range sortedKeys(p.alphas) {
				fmt.Fprintf(&res, "/%s %s ", name, p.alphas[name])
			}
			res.WriteString(">> ")
		}
		res.WriteString(">>")
		var annots string
		if len(p.annots) > 0 {
			var refs []string
			for _, a := range p.annots {
				an := d.alloc()
				d.set(an, []byte(a))
				refs = append(refs, fmt.Sprintf("%d 0 R", an))
			}
			annots = " /Annots [" + strings.Join(refs, " ") + "]"
		}
		annots += tags.addPage(p, num)
		boxes := ""
		if p.TrimBox != nil {
			boxes += fmt.Sprintf(" /TrimBox [%s %s %s %s]", num2(p.TrimBox[0]), num2(p.TrimBox[1]), num2(p.TrimBox[2]), num2(p.TrimBox[3]))
		}
		if p.BleedBox != nil {
			boxes += fmt.Sprintf(" /BleedBox [%s %s %s %s]", num2(p.BleedBox[0]), num2(p.BleedBox[1]), num2(p.BleedBox[2]), num2(p.BleedBox[3]))
		}
		d.set(num, []byte(fmt.Sprintf("<< /Type /Page /Parent %d 0 R /MediaBox [0 0 %s %s]%s /Contents %d 0 R /Resources %s%s >>",
			pagesObj, num2(p.W), num2(p.H), boxes, content, res.String(), annots)))
	}
	d.set(pagesObj, []byte(fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), len(kids))))

	// Info. The values are those of the XMP packet (see metadata).
	md, err := d.metadata()
	if err != nil {
		return err
	}
	var ib bytes.Buffer
	ib.WriteString("<< ")
	for _, kv := range [][2]string{{"Title", md.Title}, {"Author", md.Author}, {"Subject", md.Subject},
		{"Keywords", md.Keywords}, {"Creator", md.Creator}, {"Producer", md.Producer}} {
		if kv[1] != "" {
			fmt.Fprintf(&ib, "/%s %s ", kv[0], textString(kv[1]))
		}
	}
	fmt.Fprintf(&ib, "/CreationDate %s /ModDate %s >>", dateString(d.opts.CreationDate), dateString(d.opts.CreationDate))
	d.set(info, ib.Bytes())

	// Catalog extras: metadata, output intent, embedded files.
	extra := ""
	if x := d.writeExtras(md); x != "" {
		extra = " " + x
	}
	if x := tags.write(); x != "" {
		extra += " " + x
	}
	cat := fmt.Sprintf("<< /Type /Catalog /Pages %d 0 R", pagesObj)
	if d.opts.Lang != "" {
		cat += " /Lang " + textString(d.opts.Lang)
	}
	cat += extra + " >>"
	d.set(catalog, []byte(cat))

	// Serialise.
	var out bytes.Buffer
	out.WriteString("%PDF-1.7\n%\xe2\xe3\xcf\xd3\n")
	offsets := make([]int, len(d.objs))
	for i, body := range d.objs {
		offsets[i] = out.Len()
		fmt.Fprintf(&out, "%d 0 obj\n", i+1)
		if body == nil {
			body = []byte("null")
		}
		out.Write(body)
		out.WriteString("\nendobj\n")
	}
	xref := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(d.objs)+1)
	for _, off := range offsets {
		fmt.Fprintf(&out, "%010d 00000 n \n", off)
	}
	id := md5.Sum(out.Bytes())
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root %d 0 R /Info %d 0 R /ID [<%x> <%x>] >>\nstartxref\n%d\n%%%%EOF\n",
		len(d.objs)+1, catalog, info, id, id, xref)
	_, err = w.Write(out.Bytes())
	return err
}

// textString encodes a PDF text string (UTF-16BE with BOM when needed).
func textString(s string) string {
	ascii := true
	for _, r := range s {
		if r > 126 || r < 32 {
			ascii = false
			break
		}
	}
	if ascii {
		r := strings.NewReplacer("\\", "\\\\", "(", "\\(", ")", "\\)")
		return "(" + r.Replace(s) + ")"
	}
	var sb strings.Builder
	sb.WriteString("<FEFF")
	for _, r := range s {
		if r >= 0x10000 {
			r -= 0x10000
			_, _ = fmt.Fprintf(&sb, "%04X%04X", 0xD800+(r>>10), 0xDC00+(r&0x3FF))
		} else {
			_, _ = fmt.Fprintf(&sb, "%04X", r)
		}
	}
	sb.WriteString(">")
	return sb.String()
}

func dateString(t time.Time) string {
	t = t.UTC()
	return fmt.Sprintf("(D:%sZ)", t.Format("20060102150405"))
}

// num formats a coordinate compactly.
func num(v float64) string {
	s := fmt.Sprintf("%.3f", v)
	s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	if s == "" || s == "-0" || s == "-" {
		return "0"
	}
	return s
}

func num2(v float64) string {
	s := fmt.Sprintf("%.2f", v)
	s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	if s == "" || s == "-0" {
		return "0"
	}
	return s
}

// Color is an sRGB color with alpha.
type Color struct{ R, G, B, A float64 }

// fontRes is a font resource shared by pages.
type fontRes struct {
	face  *text.Face
	name  string
	obj   int
	sub   *subset
	used  map[uint32]struct{}
	runes map[uint32]string
}

func (d *Document) font(face *text.Face) *fontRes {
	if f, ok := d.fonts[face.Key()]; ok {
		return f
	}
	f := &fontRes{face: face, name: fmt.Sprintf("F%d", len(d.fonts)+1), used: map[uint32]struct{}{}, runes: map[uint32]string{}}
	d.fonts[face.Key()] = f
	d.forder = append(d.forder, f)
	return f
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
