package pdf

import "fmt"

// Group opacity (CSS Color 4 opacity): what a box and its content draw
// is collected into a transparency group, a form XObject composited as
// a whole with the box's opacity, so overlapping content inside it does
// not show through itself. A tagged document cannot hold its marked
// content inside a form, so there the opacity scales the alpha of each
// drawing operation instead.

// group is a transparency group being collected: where its content
// starts in the page's buffer and the cached graphics state outside it.
type group struct {
	start                  int
	fill, stroke           Color
	fillSet, strokeSet     bool
	lineWidth, alpha, mult float64
	saved                  int
	opacity                float64
}

// form is a group's content, written as a form XObject with the page.
type form struct {
	obj  int
	data []byte
}

// BeginGroup starts collecting drawing that EndGroup paints with the
// given opacity.
func (p *Page) BeginGroup(opacity float64) {
	g := group{start: p.buf.Len(), fill: p.fill, stroke: p.stroke, fillSet: p.fillSet, strokeSet: p.strokeSet,
		lineWidth: p.lineWidth, alpha: p.alpha, mult: p.mult(), saved: len(p.savedAlpha), opacity: opacity}
	p.groups = append(p.groups, g)
	if p.doc.tagged() {
		p.opacity = g.mult * opacity
		p.alpha, p.fillSet, p.strokeSet = -1, false, false // the next fill or stroke sets its alpha
		return
	}
	// A group starts with the alpha constant at 1.
	p.alpha = 1
}

// EndGroup paints the drawing since the matching BeginGroup.
func (p *Page) EndGroup() {
	n := len(p.groups)
	if n == 0 {
		return
	}
	g := p.groups[n-1]
	p.groups = p.groups[:n-1]
	if p.doc.tagged() {
		p.opacity = g.mult
		p.alpha, p.fillSet, p.strokeSet = -1, false, false
		return
	}
	data := append([]byte(nil), p.buf.Bytes()[g.start:]...)
	p.buf.Truncate(g.start)
	p.fill, p.stroke, p.fillSet, p.strokeSet = g.fill, g.stroke, g.fillSet, g.strokeSet
	p.lineWidth, p.alpha = g.lineWidth, g.alpha
	p.savedAlpha = p.savedAlpha[:g.saved]
	if len(data) == 0 || g.opacity <= 0 {
		return
	}
	f := form{obj: p.doc.alloc(), data: data}
	name := fmt.Sprintf("Fm%d", f.obj)
	if p.forms == nil {
		p.forms = map[string]form{}
	}
	p.forms[name] = f
	p.Save()
	p.setAlpha(g.opacity)
	fmt.Fprintf(&p.buf, "/%s Do\n", name)
	p.Restore()
}

// mult is the opacity that scales every alpha drawn (1 outside groups
// of a tagged document).
func (p *Page) mult() float64 {
	if p.opacity == 0 {
		return 1
	}
	return p.opacity
}

// writeForms writes the page's groups with the page's resources.
func (p *Page) writeForms(res string) {
	for _, name := range sortedKeys(p.forms) {
		f := p.forms[name]
		p.doc.set(f.obj, p.doc.stream(map[string]string{
			"/Type": "/XObject", "/Subtype": "/Form",
			"/BBox":      "[-100000 -100000 100000 100000]",
			"/Group":     "<< /S /Transparency >>",
			"/Resources": res,
		}, f.data, true))
	}
}
