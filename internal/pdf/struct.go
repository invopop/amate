package pdf

import (
	"fmt"
	"math"
	"strings"
)

// Tagging for PDF/A-3a. The writer only sees drawing operations, so the
// structure it can describe is shallow: every text run is a marked-content
// sequence, runs sharing a baseline form one P element, and the P elements
// hang off a single Document element in painting order. Graphics and
// images are left unmarked. That satisfies the structural rules a
// validator can check; real semantics (headings, tables, lists, artifacts,
// alternate text) need the layout tree and are not conveyed yet.

// mark is one marked-content sequence of a page; its index is the MCID.
type mark struct {
	elem int // index of the page's structure element it belongs to
}

// tagged reports whether the document carries a structure tree.
func (d *Document) tagged() bool { return d.opts.PDFA == "3A" }

// mark opens a marked-content sequence for text on baseline y and returns
// its MCID.
func (p *Page) mark(y float64) int {
	if p.elems == 0 || math.Abs(y-p.elemY) > 0.01 {
		p.elems++
		p.elemY = y
	}
	p.marks = append(p.marks, mark{elem: p.elems - 1})
	return len(p.marks) - 1
}

type structTree struct {
	d                *Document
	root, doc, ptree int
	kids             []string // P elements, in order
	nums             []string // parent tree entries
}

func (d *Document) newStructTree() *structTree {
	if !d.tagged() {
		return nil
	}
	return &structTree{d: d, root: d.alloc(), doc: d.alloc(), ptree: d.alloc()}
}

// addPage writes the structure elements of a page and returns the entries
// to add to its dictionary.
func (t *structTree) addPage(p *Page, pageObj int) string {
	if t == nil || len(p.marks) == 0 {
		return ""
	}
	mcids := make([][]string, p.elems)
	for id, m := range p.marks {
		mcids[m.elem] = append(mcids[m.elem], fmt.Sprint(id))
	}
	objs := make([]int, p.elems)
	for i, ids := range mcids {
		objs[i] = t.d.alloc()
		k := ids[0]
		if len(ids) > 1 {
			k = "[" + strings.Join(ids, " ") + "]"
		}
		t.d.set(objs[i], []byte(fmt.Sprintf("<</S/P/P %d 0 R/Pg %d 0 R/K %s>>", t.doc, pageObj, k)))
		t.kids = append(t.kids, fmt.Sprintf("%d 0 R", objs[i]))
	}
	parents := make([]string, len(p.marks))
	for id, m := range p.marks {
		parents[id] = fmt.Sprintf("%d 0 R", objs[m.elem])
	}
	key := len(t.nums)
	t.nums = append(t.nums, fmt.Sprintf("%d [%s]", key, strings.Join(parents, " ")))
	return fmt.Sprintf(" /StructParents %d", key)
}

// write emits the tree and returns the catalog entries.
func (t *structTree) write() string {
	if t == nil {
		return ""
	}
	t.d.set(t.root, []byte(fmt.Sprintf("<< /Type /StructTreeRoot /K %d 0 R /ParentTree %d 0 R /ParentTreeNextKey %d >>",
		t.doc, t.ptree, len(t.nums))))
	t.d.set(t.doc, []byte(fmt.Sprintf("<< /Type /StructElem /S /Document /P %d 0 R /K [%s] >>",
		t.root, strings.Join(t.kids, " "))))
	t.d.set(t.ptree, []byte(fmt.Sprintf("<< /Nums [%s] >>", strings.Join(t.nums, " "))))
	return fmt.Sprintf("/MarkInfo << /Marked true >> /StructTreeRoot %d 0 R", t.root)
}
