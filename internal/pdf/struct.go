package pdf

import (
	"fmt"
	"sort"
	"strings"
)

// depth is the number of ancestors of an element.
func depth(e *StructElem) int {
	n := 0
	for p := e.parent; p != nil; p = p.parent {
		n++
	}
	return n
}

// Tagging for PDF/A-3a. The painter describes the document's logical
// structure as it draws (headings, paragraphs, lists, tables, figures,
// links), and the writer turns that into the structure tree: every text
// run, image and drawing is a marked-content sequence whose identifier
// the tree refers to, and decoration (backgrounds, borders, rules, page
// margin boxes, printer's marks) is marked as an artifact. Elements are
// written as soon as the painter declares them complete, so a streamed
// document holds only the open ones.

// StructElem is an element of the structure tree.
type StructElem struct {
	doc *Document
	// Type is the standard structure type: Document, Div, P, H1, L, LI,
	// Table, TD, Figure, Link and so on.
	Type   string
	parent *StructElem
	obj    int
	kids   []structKid
	pg     int    // the page object the integer kids refer to
	attrs  string // extra dictionary entries (/Alt, /A)
	// done is set once the element is written (or found empty and
	// dropped, keep false) and its kids released.
	done, keep bool
}

// structKid is a child element, or the written form of a content item
// (an MCID, a marked-content reference or an annotation reference).
type structKid struct {
	elem *StructElem
	ref  string
}

// Tagged reports whether the document carries a structure tree (PDF/A-3a).
func (d *Document) Tagged() bool { return d.opts.PDFA == "3A" }

func (d *Document) tagged() bool { return d.Tagged() }

// Root returns the document element, the root of the structure tree, or
// nil when the document is not tagged.
func (d *Document) Root() *StructElem {
	if !d.tagged() {
		return nil
	}
	if d.root == nil {
		d.structRoot = d.alloc()
		d.ptreeObj = d.alloc()
		d.root = &StructElem{doc: d, Type: "Document"}
		d.pending[d.root] = struct{}{}
	}
	return d.root
}

// NewStruct creates an element of the given type under parent (nil: the
// document element). attrs are extra entries for its dictionary, such as
// `/Alt (…)` or `/A << /O /Table /ColSpan 2 >>`. It returns nil when the
// document is not tagged.
func (d *Document) NewStruct(parent *StructElem, typ, attrs string) *StructElem {
	if !d.tagged() {
		return nil
	}
	if parent == nil {
		parent = d.Root()
	}
	e := &StructElem{doc: d, Type: typ, parent: parent, attrs: attrs}
	parent.kids = append(parent.kids, structKid{elem: e})
	d.pending[e] = struct{}{}
	return e
}

// Done writes the element: everything it contains has been drawn and
// its children are done too. An element with no content, no attributes
// and no kept child is dropped instead (a paragraph opened for lines
// that drew nothing). Elements never marked done are written by Finish.
// Nil is accepted.
func (e *StructElem) Done() {
	if e == nil || e.done {
		return
	}
	e.done = true
	delete(e.doc.pending, e)
	e.keep = e.attrs != "" || e == e.doc.root
	for _, k := range e.kids {
		if k.elem == nil || k.elem.kept() {
			e.keep = true
			break
		}
	}
	if e.keep {
		e.doc.set(e.num(), e.body())
	}
	e.kids = nil
}

// num is the element's object number, reserved on first use so that
// an element dropped as empty takes none.
func (e *StructElem) num() int {
	if e.obj == 0 {
		e.obj = e.doc.alloc()
	}
	return e.obj
}

// kept reports whether the element is, or will be, written.
func (e *StructElem) kept() bool {
	if e.done {
		return e.keep
	}
	if e.attrs != "" {
		return true
	}
	for _, k := range e.kids {
		if k.elem == nil || k.elem.kept() {
			return true
		}
	}
	return false
}

func (e *StructElem) body() []byte {
	var b strings.Builder
	parent := e.doc.structRoot
	if e.parent != nil {
		parent = e.parent.num()
	}
	fmt.Fprintf(&b, "<< /Type /StructElem /S /%s /P %d 0 R", e.Type, parent)
	if e.pg != 0 {
		fmt.Fprintf(&b, " /Pg %d 0 R", e.pg)
	}
	var kids []string
	for _, k := range e.kids {
		switch {
		case k.elem == nil:
			kids = append(kids, k.ref)
		case k.elem.kept():
			kids = append(kids, fmt.Sprintf("%d 0 R", k.elem.num()))
		}
	}
	if len(kids) == 1 {
		fmt.Fprintf(&b, " /K %s", kids[0])
	} else if len(kids) > 1 {
		fmt.Fprintf(&b, " /K [%s]", strings.Join(kids, " "))
	}
	if e.attrs != "" {
		b.WriteString(" " + e.attrs)
	}
	b.WriteString(" >>")
	return []byte(b.String())
}

// content records a marked-content sequence of page p as a kid.
func (e *StructElem) content(p *Page, mcid int) {
	if e.pg == 0 {
		e.pg = p.obj
	}
	if e.pg == p.obj {
		e.kids = append(e.kids, structKid{ref: fmt.Sprint(mcid)})
	} else {
		e.kids = append(e.kids, structKid{ref: fmt.Sprintf("<< /Type /MCR /Pg %d 0 R /MCID %d >>", p.obj, mcid)})
	}
}

// Enter makes e the element the drawing that follows belongs to; Leave
// restores the previous one. A nil e is accepted (and must be left too).
func (p *Page) Enter(e *StructElem) {
	p.doc.stack = append(p.doc.stack, e)
}

// Leave ends the innermost Enter.
func (p *Page) Leave() {
	if n := len(p.doc.stack); n > 0 {
		p.doc.stack = p.doc.stack[:n-1]
	}
}

// current is the innermost entered element, the document element when
// none is, and nil when the document is not tagged.
func (p *Page) current() *StructElem {
	for i := len(p.doc.stack) - 1; i >= 0; i-- {
		if e := p.doc.stack[i]; e != nil {
			return e
		}
	}
	return p.doc.Root()
}

// mark opens a marked-content sequence for the current element and
// returns whether one was opened (none inside an artifact, inside
// another sequence, or in an untagged document).
func (p *Page) mark() bool {
	if p.artifact > 0 || p.inContent || !p.doc.tagged() {
		return false
	}
	e := p.current()
	mcid := len(p.marks)
	p.marks = append(p.marks, e.num())
	e.content(p, mcid)
	fmt.Fprintf(&p.buf, "/%s <</MCID %d>> BDC\n", e.Type, mcid)
	p.inContent = true
	return true
}

func (p *Page) unmark(opened bool) {
	if opened {
		p.buf.WriteString("EMC\n")
		p.inContent = false
	}
}

// BeginContent opens a marked-content sequence for drawing (images,
// vector graphics) that belongs to the current element; EndContent
// closes it. Text marks itself.
func (p *Page) BeginContent() { p.contentOpen = p.mark() }

// EndContent closes the sequence BeginContent opened.
func (p *Page) EndContent() { p.unmark(p.contentOpen); p.contentOpen = false }

// BeginArtifact marks what follows as decoration outside the logical
// structure, until EndArtifact. kind is the artifact type ("Pagination"
// for page margin boxes and marks) or empty. Nested calls are counted
// and only the outermost emits operators.
func (p *Page) BeginArtifact(kind string) {
	if !p.doc.tagged() {
		return
	}
	p.artifact++
	if p.artifact > 1 {
		return
	}
	if kind != "" {
		fmt.Fprintf(&p.buf, "/Artifact << /Type /%s >> BDC\n", kind)
	} else {
		p.buf.WriteString("/Artifact BMC\n")
	}
}

// EndArtifact closes BeginArtifact.
func (p *Page) EndArtifact() {
	if !p.doc.tagged() || p.artifact == 0 {
		return
	}
	p.artifact--
	if p.artifact == 0 {
		p.buf.WriteString("EMC\n")
	}
}

// annotRef makes annotation an a kid of the current element and returns
// the entry to add to the annotation's dictionary.
func (p *Page) annotRef(an int) string {
	if !p.doc.tagged() || p.artifact > 0 {
		return ""
	}
	e := p.current()
	e.kids = append(e.kids, structKid{ref: fmt.Sprintf("<< /Type /OBJR /Obj %d 0 R /Pg %d 0 R >>", an, p.obj)})
	key := p.doc.nextKey
	p.doc.nextKey++
	p.doc.ptree = append(p.doc.ptree, fmt.Sprintf("%d %d 0 R", key, e.num()))
	return fmt.Sprintf(" /StructParent %d", key)
}

// structParents writes the page's parent tree entry and returns the
// page dictionary entry for it.
func (d *Document) structParents(p *Page) string {
	if len(p.marks) == 0 {
		return ""
	}
	refs := make([]string, len(p.marks))
	for i, obj := range p.marks {
		refs[i] = fmt.Sprintf("%d 0 R", obj)
	}
	key := d.nextKey
	d.nextKey++
	d.ptree = append(d.ptree, fmt.Sprintf("%d [%s]", key, strings.Join(refs, " ")))
	return fmt.Sprintf(" /StructParents %d", key)
}

// writeStructTree writes the elements still pending, the parent tree
// and the structure tree root, and returns the catalog entries.
func (d *Document) writeStructTree() string {
	if !d.tagged() {
		return ""
	}
	// Children before parents, so that a parent knows which of its
	// children were kept.
	root := d.Root()
	rest := make([]*StructElem, 0, len(d.pending))
	for e := range d.pending {
		if e != root {
			rest = append(rest, e)
		}
	}
	sort.Slice(rest, func(i, j int) bool { return depth(rest[i]) > depth(rest[j]) })
	for _, e := range rest {
		e.Done()
	}
	root.Done()
	d.set(d.ptreeObj, []byte(fmt.Sprintf("<< /Nums [%s] >>", strings.Join(d.ptree, " "))))
	d.set(d.structRoot, []byte(fmt.Sprintf("<< /Type /StructTreeRoot /K %d 0 R /ParentTree %d 0 R /ParentTreeNextKey %d >>",
		root.num(), d.ptreeObj, d.nextKey)))
	return fmt.Sprintf("/MarkInfo << /Marked true >> /StructTreeRoot %d 0 R", d.structRoot)
}
