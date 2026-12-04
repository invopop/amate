// Package pdf writes PDF files from simple page drawing operations in a
// top-left point coordinate system.
package pdf

import (
	"bytes"
	"compress/zlib"
	"crypto/md5"
	"errors"
	"fmt"
	"hash"
	"io"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/invopop/amate/internal/guard"

	"github.com/invopop/amate/internal/text"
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

// Document accumulates pages and resources. Objects that are final are
// written to the output as soon as it has one (StreamTo), so a long
// document holds little more than the page being drawn: each page's
// body goes out compressed when the painter finishes it (Page.EndBody),
// images when they are added, and only the fonts, page dictionaries and
// the catalogue wait for Finish.
type Document struct {
	opts   Options
	objs   [][]byte // bodies of the objects not written yet, by number
	pages  []*Page
	fonts  map[string]*fontRes
	forder []*fontRes
	images []*Image

	// out is the output, once StreamTo set it; everything written goes
	// through hash too, for the file identifier. offsets records where
	// each written object starts (0: not written yet). err is the first
	// output error, returned by Finish.
	out     io.Writer
	hash    hash.Hash
	pos     int64
	offsets []int64
	err     error
	// outMu serialises the output and the object table, which page
	// bodies compressed on other goroutines also write to; jobs counts
	// those compressions, which Finish waits for.
	outMu  sync.Mutex
	jobs   sync.WaitGroup
	failed atomic.Pointer[guard.PanicError] // the first panic of a job, reported by Finish
	sem    chan struct{}
	queue  []*queued // objects set while an earlier body is still compressing

	// The structure tree of a tagged document (see struct.go): its
	// objects, the elements not written yet, the stack of entered
	// elements, and the parent tree's entries and next key.
	root       *StructElem
	structRoot int
	ptreeObj   int
	pending    map[*StructElem]struct{}
	stack      []*StructElem
	ptree      []string
	nextKey    int

	// The form's fields (field.go), the names they took and the standard fonts their default appearances name.
	fields     []int
	fieldNames map[string]bool
	fieldFonts map[string]int

	// Named destinations, the links to them and the bookmarks (see
	// outline.go), resolved and written by Finish.
	dests    map[string]dest
	links    []pendingLink
	outlines []*outlineItem
}

// New creates a document.
func New(o Options) *Document {
	if o.Producer == "" {
		o.Producer = "amate"
	}
	if o.CreationDate.IsZero() {
		o.CreationDate = time.Now()
	}
	return &Document{opts: o, fonts: map[string]*fontRes{}, pending: map[*StructElem]struct{}{}}
}

// StreamTo makes w the output: from now on objects are written as soon
// as they are final, and Finish completes the file. Objects set before
// the call go out with Finish. A document is streamed once.
func (d *Document) StreamTo(w io.Writer) {
	if d.out != nil {
		return
	}
	d.hash = md5.New()
	d.out = io.MultiWriter(w, d.hash)
	d.outMu.Lock()
	d.write([]byte("%PDF-1.7\n%\xe2\xe3\xcf\xd3\n"))
	d.outMu.Unlock()
}

// write sends bytes to the output, keeping the position and the first
// error.
func (d *Document) write(b []byte) {
	if d.err != nil {
		return
	}
	n, err := d.out.Write(b)
	d.pos += int64(n)
	if err != nil {
		d.err = err
	}
}

// alloc reserves an object number.
func (d *Document) alloc() int {
	d.outMu.Lock()
	defer d.outMu.Unlock()
	d.objs = append(d.objs, nil)
	d.offsets = append(d.offsets, 0)
	return len(d.objs)
}

// set gives an object its body: written out at once when the document
// is streaming, kept until then otherwise.
func (d *Document) set(num int, body []byte) {
	d.outMu.Lock()
	defer d.outMu.Unlock()
	if d.out == nil {
		d.objs[num-1] = body
		return
	}
	if len(d.queue) == 0 {
		d.emit(num, body)
		return
	}
	// Behind a body still being compressed: written in its turn.
	d.queue = append(d.queue, &queued{num: num, body: body, ready: true})
}

// emit writes one object; the caller holds outMu.
func (d *Document) emit(num int, body []byte) {
	d.offsets[num-1] = d.pos
	d.write([]byte(fmt.Sprintf("%d 0 obj\n", num)))
	if body == nil {
		body = []byte("null")
	}
	d.write(body)
	d.write([]byte("\nendobj\n"))
	d.objs[num-1] = nil
}

// queued is an object waiting its turn to be written. Objects go out in
// the order they are set, so a body compressed on another goroutine
// (setAsync) finishing early or late does not change the file: a
// document renders to the same bytes every time.
type queued struct {
	num   int
	body  []byte
	ready bool
}

// setAsync compresses a stream object on another goroutine, bounded to
// one per processor, and writes it in its turn; Finish waits for them
// all.
func (d *Document) setAsync(num int, dict map[string]string, data []byte) {
	if d.sem == nil {
		d.sem = make(chan struct{}, runtime.GOMAXPROCS(0))
	}
	q := &queued{num: num}
	d.outMu.Lock()
	if d.out != nil {
		d.queue = append(d.queue, q)
	}
	d.outMu.Unlock()
	d.jobs.Add(1)
	d.sem <- struct{}{}
	go func() {
		defer d.jobs.Done()
		defer func() { <-d.sem }()
		var body []byte
		if p := guard.Run(func() { body = d.stream(dict, data, true) }); p != nil {
			d.failed.CompareAndSwap(nil, p)
		}
		d.outMu.Lock()
		defer d.outMu.Unlock()
		if d.out == nil {
			d.objs[num-1] = body
			return
		}
		q.body, q.ready = body, true
		d.flush()
	}()
}

// flush writes the queued objects whose bodies are ready, in order, up
// to the first still being compressed; the caller holds outMu.
func (d *Document) flush() {
	for len(d.queue) > 0 && d.queue[0].ready {
		d.emit(d.queue[0].num, d.queue[0].body)
		d.queue[0] = nil
		d.queue = d.queue[1:]
	}
}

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
	p := &Page{doc: d, W: w, H: h, obj: d.alloc(), fonts: map[string]*fontRes{}, xobjs: map[string]*Image{}, alphas: map[string]string{}}
	fmt.Fprintf(&p.buf, "1 0 0 -1 0 %s cm\n", num(h))
	d.pages = append(d.pages, p)
	return p
}

// Write serialises the whole document to w. It is StreamTo followed by
// Finish; after StreamTo it only finishes, whatever w is.
func (d *Document) Write(w io.Writer) error {
	d.StreamTo(w)
	return d.Finish()
}

// Finish writes what the output still lacks (fonts, page dictionaries,
// metadata, the catalogue and the cross-reference table) and ends the
// file. StreamTo must have been called.
func (d *Document) Finish() error {
	if d.out == nil {
		return errors.New("pdf: Finish before StreamTo")
	}
	d.jobs.Wait()
	if p := d.failed.Load(); p != nil {
		return fmt.Errorf("pdf: %w", p)
	}
	// Links to named places, now that every page has been painted.
	d.writeLinks()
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
	// Images not written when they were added.
	for _, im := range d.images {
		if im.obj == 0 {
			d.writeImage(im)
		}
	}
	// Pages.
	var kids []string
	for _, p := range d.pages {
		num := p.obj
		kids = append(kids, fmt.Sprintf("%d 0 R", num))
		// The body stream written when the painter finished the page,
		// followed by what came after it (margin boxes, marks); a page
		// never ended has the one stream.
		contents := ""
		if p.bodyObj == 0 {
			p.EndBody()
		}
		contents = fmt.Sprintf("%d 0 R", p.bodyObj)
		if p.buf.Len() > 0 {
			extras := d.alloc()
			d.set(extras, d.stream(map[string]string{}, p.buf.Bytes(), true))
			contents = fmt.Sprintf("[%d 0 R %d 0 R]", p.bodyObj, extras)
		}
		var res bytes.Buffer
		res.WriteString("<< /ProcSet [/PDF /Text /ImageB /ImageC /ImageI] ")
		if len(p.fonts) > 0 {
			res.WriteString("/Font << ")
			for _, name := range sortedKeys(p.fonts) {
				fmt.Fprintf(&res, "/%s %d 0 R ", name, p.fonts[name].obj)
			}
			res.WriteString(">> ")
		}
		if len(p.xobjs) > 0 || len(p.forms) > 0 {
			res.WriteString("/XObject << ")
			for _, name := range sortedKeys(p.xobjs) {
				fmt.Fprintf(&res, "/%s %d 0 R ", name, p.xobjs[name].obj)
			}
			for _, name := range sortedKeys(p.forms) {
				fmt.Fprintf(&res, "/%s %d 0 R ", name, p.forms[name].obj)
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
		if len(p.shadings) > 0 {
			res.WriteString("/Shading << ")
			for _, name := range sortedKeys(p.shadings) {
				fmt.Fprintf(&res, "/%s %d 0 R ", name, p.shadings[name])
			}
			res.WriteString(">> ")
		}
		res.WriteString(">>")
		p.writeForms(res.String())
		p.writeAppearances(res.String())
		var annots string
		if len(p.annots) > 0 {
			var refs []string
			for _, an := range p.annots {
				refs = append(refs, fmt.Sprintf("%d 0 R", an))
			}
			annots = " /Annots [" + strings.Join(refs, " ") + "]"
		}
		annots += d.structParents(p)
		boxes := ""
		if p.TrimBox != nil {
			boxes += fmt.Sprintf(" /TrimBox [%s %s %s %s]", num2(p.TrimBox[0]), num2(p.TrimBox[1]), num2(p.TrimBox[2]), num2(p.TrimBox[3]))
		}
		if p.BleedBox != nil {
			boxes += fmt.Sprintf(" /BleedBox [%s %s %s %s]", num2(p.BleedBox[0]), num2(p.BleedBox[1]), num2(p.BleedBox[2]), num2(p.BleedBox[3]))
		}
		d.set(num, []byte(fmt.Sprintf("<< /Type /Page /Parent %d 0 R /MediaBox [0 0 %s %s]%s /Contents %s /Resources %s%s >>",
			pagesObj, num2(p.W), num2(p.H), boxes, contents, res.String(), annots)))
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
	if x := d.writeStructTree(); x != "" {
		extra += " " + x
	}
	if x := d.writeOutlines(); x != "" {
		extra += " " + x
	}
	if x := d.acroForm(); x != "" {
		extra += " " + x
	}
	cat := fmt.Sprintf("<< /Type /Catalog /Pages %d 0 R", pagesObj)
	if d.opts.Lang != "" {
		cat += " /Lang " + textString(d.opts.Lang)
	}
	cat += extra + " >>"
	d.set(catalog, []byte(cat))

	// Whatever was set before the output existed, then the objects
	// allocated but never set (null), the cross-reference table and the
	// trailer. The identifier digests the file up to the trailer.
	d.outMu.Lock()
	defer d.outMu.Unlock()
	for i := range d.objs {
		if d.offsets[i] == 0 {
			d.emit(i+1, d.objs[i])
		}
	}
	xref := d.pos
	var tail bytes.Buffer
	fmt.Fprintf(&tail, "xref\n0 %d\n0000000000 65535 f \n", len(d.objs)+1)
	for _, off := range d.offsets {
		fmt.Fprintf(&tail, "%010d 00000 n \n", off)
	}
	d.write(tail.Bytes())
	id := d.hash.Sum(nil)
	d.write([]byte(fmt.Sprintf("trailer\n<< /Size %d /Root %d 0 R /Info %d 0 R /ID [<%x> <%x>] >>\nstartxref\n%d\n%%%%EOF\n",
		len(d.objs)+1, catalog, info, id, id, xref)))
	return d.err
}

// TextString encodes a PDF text string (UTF-16BE with BOM when needed).
func TextString(s string) string { return textString(s) }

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
func num(v float64) string { return trimNum(strconv.FormatFloat(v, 'f', 3, 64)) }

func num2(v float64) string { return trimNum(strconv.FormatFloat(v, 'f', 2, 64)) }

// trimNum drops a fixed-point number's trailing zeros and point.
func trimNum(s string) string {
	s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	if s == "" || s == "-0" || s == "-" {
		return "0"
	}
	return s
}

// Color is an sRGB color with alpha.
type Color struct{ R, G, B, A float64 }

// fontRes is a font resource shared by pages.
type fontRes struct {
	face *text.Face
	name string
	obj  int
	sub  *subset
	// used lists the face's glyphs in the order the content first drew
	// them; a glyph's code is its index plus one, so the subset built at
	// the end (in this order) needs no rewriting of the streams. runes
	// is the text each code stands for. A character no font covers is
	// drawn with glyph 0 (.notdef) under a code of its own, so that the
	// text survives extraction: notdefs maps such text to its code.
	used    []uint32
	codes   map[uint32]uint16
	runes   []string
	notdefs map[string]uint16
}

func (d *Document) font(face *text.Face) *fontRes {
	if f, ok := d.fonts[face.Key()]; ok {
		return f
	}
	f := &fontRes{face: face, name: fmt.Sprintf("F%d", len(d.fonts)+1), codes: map[uint32]uint16{}, notdefs: map[string]uint16{}}
	d.fonts[face.Key()] = f
	d.forder = append(d.forder, f)
	return f
}

// code returns the glyph code of a face glyph standing for text,
// assigning the next one on first use. Glyph 0 (a character no font
// covers) gets a code per text, so each keeps its characters; anything
// past the 65,534 glyphs a subset can hold draws plain .notdef.
func (f *fontRes) code(gid uint32, text string) uint16 {
	if gid == 0 {
		if text == "" {
			return 0
		}
		if c, ok := f.notdefs[text]; ok {
			return c
		}
	} else if c, ok := f.codes[gid]; ok {
		if f.runes[c-1] == "" {
			f.runes[c-1] = text
		}
		return c
	}
	if len(f.used) >= 0xFFFE {
		return 0
	}
	f.used = append(f.used, gid)
	f.runes = append(f.runes, text)
	c := uint16(len(f.used))
	if gid == 0 {
		f.notdefs[text] = c
	} else {
		f.codes[gid] = c
	}
	return c
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
