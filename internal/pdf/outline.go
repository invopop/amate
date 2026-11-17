package pdf

import (
	"fmt"
	"strings"
)

// Destinations, internal links and bookmarks. The painter names the
// places it draws (Anchor), links to them by name (LinkTo), and marks
// the headings that make the outline (Bookmark); Finish resolves the
// links, since a target may lie on a page painted later, and writes the
// outline tree.

// dest is a named place on a page, in the page's top-left coordinates.
type dest struct {
	page *Page
	x, y float64
}

// pendingLink is a link to a named destination, written by Finish.
type pendingLink struct {
	page       *Page
	obj        int
	x, y, w, h float64
	name       string
	structRef  string
}

// outlineItem is one bookmark: a heading of some level at a place.
type outlineItem struct {
	level int
	title string
	page  *Page
	x, y  float64
	obj   int
	kids  []*outlineItem
}

// Anchor names a place on the page (an element's id); the first use
// of a name wins, so a box continued over pages points at its start.
func (p *Page) Anchor(name string, x, y float64) {
	if name == "" {
		return
	}
	if p.doc.dests == nil {
		p.doc.dests = map[string]dest{}
	}
	if _, ok := p.doc.dests[name]; !ok {
		p.doc.dests[name] = dest{p, x, y}
	}
}

// LinkTo adds a link annotation over the rectangle to the named place,
// resolved when the document is finished. A link whose target never
// appears stays a dead link.
func (p *Page) LinkTo(x, y, w, h float64, name string) {
	if name == "" || w <= 0 || h <= 0 {
		return
	}
	an := p.doc.alloc()
	p.doc.links = append(p.doc.links, pendingLink{page: p, obj: an, x: x, y: y, w: w, h: h, name: name, structRef: p.annotRef(an)})
	p.annots = append(p.annots, an)
}

// Bookmark adds an outline entry of the given level (1 is the top) for
// the place, in document order.
func (p *Page) Bookmark(level int, title string, x, y float64) {
	if level < 1 {
		return
	}
	p.doc.outlines = append(p.doc.outlines, &outlineItem{level: level, title: strings.TrimSpace(title), page: p, x: x, y: y})
}

// destString is the /Dest array for a place: the page, the left edge
// and the position's top in PDF coordinates, the zoom unchanged (as
// the reference writes its destinations).
func destString(d dest) string {
	return fmt.Sprintf("[%d 0 R /XYZ 0 %s 0]", d.page.obj, num(d.page.H-d.y))
}

// writeLinks writes the pending link annotations with their resolved
// destinations.
func (d *Document) writeLinks() {
	for _, l := range d.links {
		y1 := l.page.H - (l.y + l.h)
		y2 := l.page.H - l.y
		body := fmt.Sprintf("<< /Type /Annot /Subtype /Link /F 4 /Rect [%s %s %s %s] /Border [0 0 0]%s",
			num(l.x), num(y1), num(l.x+l.w), num(y2), l.structRef)
		if target, ok := d.dests[l.name]; ok {
			body += " /Dest " + destString(target)
		}
		d.set(l.obj, []byte(body+" >>"))
	}
	d.links = nil
}

// writeOutlines writes the outline tree, nesting each bookmark under the
// nearest earlier one of a lower level, and returns the catalog entry.
func (d *Document) writeOutlines() string {
	if len(d.outlines) == 0 {
		return ""
	}
	root := d.alloc()
	var top []*outlineItem
	var open []*outlineItem // the chain of items an entry may nest under
	for _, it := range d.outlines {
		it.obj = d.alloc()
		for len(open) > 0 && open[len(open)-1].level >= it.level {
			open = open[:len(open)-1]
		}
		if len(open) == 0 {
			top = append(top, it)
		} else {
			parent := open[len(open)-1]
			parent.kids = append(parent.kids, it)
		}
		open = append(open, it)
	}
	var write func(items []*outlineItem, parent int) int
	write = func(items []*outlineItem, parent int) int {
		count := 0
		for i, it := range items {
			var b strings.Builder
			fmt.Fprintf(&b, "<< /Title %s /Parent %d 0 R /Dest %s", textString(it.title), parent, destString(dest{it.page, it.x, it.y}))
			if i > 0 {
				fmt.Fprintf(&b, " /Prev %d 0 R", items[i-1].obj)
			}
			if i+1 < len(items) {
				fmt.Fprintf(&b, " /Next %d 0 R", items[i+1].obj)
			}
			n := 0
			if len(it.kids) > 0 {
				n = write(it.kids, it.obj)
				fmt.Fprintf(&b, " /First %d 0 R /Last %d 0 R /Count %d", it.kids[0].obj, it.kids[len(it.kids)-1].obj, n)
			}
			b.WriteString(" >>")
			d.set(it.obj, []byte(b.String()))
			count += 1 + n
		}
		return count
	}
	n := write(top, root)
	d.set(root, []byte(fmt.Sprintf("<< /Type /Outlines /First %d 0 R /Last %d 0 R /Count %d >>", top[0].obj, top[len(top)-1].obj, n)))
	d.outlines = nil
	return fmt.Sprintf("/Outlines %d 0 R", root)
}
