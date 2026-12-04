package pdf

import (
	"cmp"
	"fmt"
	"sort"
	"strings"
)

// TextField is a text field's value, maximum length, alignment (0 left, 1 centred, 2 right), the size, colour and standard font an edited value is typed in, and its border ("S" solid, "D" dashed as BorderDash, "U" underline).
type TextField struct {
	Name, Value   string
	MaxLen, Align int
	FontSize      float64
	Color         Color
	Font          string
	Border        string
	BorderWidth   float64
	BorderColor   Color
	BorderDash    []float64
}

// appearance is a text field's drawing, taken off the page and written as a form XObject with the page's resources.
type appearance struct {
	obj        int
	x, y, w, h float64
	data       []byte
}

// fieldFontNames are the resource names viewers give the standard fonts default appearances use.
var fieldFontNames = map[string]string{"Helvetica": "Helv", "Times-Roman": "TiRo", "Courier": "Cour"}

// fieldName returns name, numbered when taken, else base numbered from 1, as the reference names fields.
func (d *Document) fieldName(name, base string) string {
	if d.fieldNames == nil {
		d.fieldNames = map[string]bool{}
	}
	unique := name
	for i := 1; unique == "" || d.fieldNames[unique]; i++ {
		unique = fmt.Sprintf("%s%d", cmp.Or(name, base), i)
	}
	d.fieldNames[unique] = true
	return unique
}

// rect is the annotation rectangle of a box in default (bottom-up) space.
func (p *Page) rect(x, y, w, h float64) string {
	return fmt.Sprintf("[%s %s %s %s]", num(x), num(p.H-(y+h)), num(x+w), num(p.H-y))
}

// SignatureField adds an empty signature field over the rectangle, named name, numbered when taken, else Signature1, Signature2 and so on.
func (p *Page) SignatureField(x, y, w, h float64, name string) {
	if w <= 0 || h <= 0 {
		return
	}
	d := p.doc
	// An empty appearance, which PDF/A requires of every widget.
	ap := d.alloc()
	d.set(ap, d.stream(map[string]string{"/Type": "/XObject", "/Subtype": "/Form", "/BBox": fmt.Sprintf("[0 0 %s %s]", num(w), num(h)), "/Resources": "<< >>"}, nil, false))
	an := d.alloc()
	d.set(an, []byte(fmt.Sprintf("<< /Type /Annot /Subtype /Widget /FT /Sig /T %s /F 4 /P %d 0 R /Rect %s /AP << /N %d 0 R >>%s >>",
		textString(d.fieldName(name, "Signature")), p.obj, p.rect(x, y, w, h), ap, p.annotRef(an))))
	p.annots = append(p.annots, an)
	d.fields = append(d.fields, an)
}

// BeginField starts collecting the drawing of a text field's box, from a graphics state as an appearance starts with.
func (p *Page) BeginField() {
	p.fieldStart = p.buf.Len()
	p.Save()
	p.fillSet, p.strokeSet, p.lineWidth, p.alpha = false, false, 0, 1
}

// EndField ends BeginField and returns the drawing, saved and restored, taken off the page.
func (p *Page) EndField() []byte {
	p.Restore()
	data := append([]byte(nil), p.buf.Bytes()[p.fieldStart:]...)
	p.buf.Truncate(p.fieldStart)
	return data
}

// TextField adds a text field over the rectangle, drawn as data (from EndField, in the coordinates the rectangle is in on the page's flow), named f.Name, numbered when taken, else Text1, Text2 and so on.
func (p *Page) TextField(x, y, w, h, flowX, flowY float64, f TextField, data []byte) {
	if w <= 0 || h <= 0 {
		return
	}
	d := p.doc
	font := fieldFontNames[f.Font]
	if font == "" {
		f.Font, font = "Helvetica", "Helv"
	}
	if d.fieldFonts == nil {
		d.fieldFonts = map[string]int{}
	}
	if d.fieldFonts[f.Font] == 0 {
		obj := d.alloc()
		d.set(obj, []byte(fmt.Sprintf("<< /Type /Font /Subtype /Type1 /BaseFont /%s /Encoding /WinAnsiEncoding >>", f.Font)))
		d.fieldFonts[f.Font] = obj
	}
	ap := appearance{obj: d.alloc(), x: flowX, y: flowY, w: w, h: h, data: data}
	p.appearances = append(p.appearances, ap)
	var sb strings.Builder
	fmt.Fprintf(&sb, "<< /Type /Annot /Subtype /Widget /FT /Tx /T %s /F 4 /P %d 0 R /Rect %s /AP << /N %d 0 R >>",
		textString(d.fieldName(f.Name, "Text")), p.obj, p.rect(x, y, w, h), ap.obj)
	fmt.Fprintf(&sb, " /V %s /DV %s /DA (/%s %s Tf %s %s %s rg) /Q %d", textString(f.Value), textString(f.Value),
		font, num(f.FontSize), num(f.Color.R), num(f.Color.G), num(f.Color.B), f.Align)
	if f.MaxLen > 0 {
		fmt.Fprintf(&sb, " /MaxLen %d", f.MaxLen)
	}
	if f.Border != "" && f.BorderWidth > 0 {
		c := f.BorderColor
		dash := ""
		if f.Border == "D" && len(f.BorderDash) == 2 {
			dash = fmt.Sprintf(" /D [%s %s]", num(f.BorderDash[0]), num(f.BorderDash[1]))
		}
		fmt.Fprintf(&sb, " /BS << /Type /Border /W %s /S /%s%s >> /MK << /BC [%s %s %s] >>", num(f.BorderWidth), f.Border, dash, num(c.R), num(c.G), num(c.B))
	}
	an := d.alloc()
	sb.WriteString(p.annotRef(an) + " >>")
	d.set(an, []byte(sb.String()))
	p.annots = append(p.annots, an)
	d.fields = append(d.fields, an)
}

// writeAppearances writes the text field appearances in the usual [0 0 w h] box, the drawing (in flow coordinates, y down) moved and turned up into it, as editors keep the box when they redraw an edited value.
func (p *Page) writeAppearances(res string) {
	for _, a := range p.appearances {
		data := fmt.Appendf(nil, "/Tx BMC\nq\n1 0 0 -1 %s %s cm\n", num(-a.x), num(a.y+a.h))
		data = append(append(data, a.data...), "Q\nEMC\n"...)
		p.doc.set(a.obj, p.doc.stream(map[string]string{
			"/Type": "/XObject", "/Subtype": "/Form",
			"/BBox":      fmt.Sprintf("[0 0 %s %s]", num(a.w), num(a.h)),
			"/Resources": res,
		}, data, true))
	}
}

// acroForm is the catalogue's /AcroForm entry with the fonts default appearances name, empty without fields.
func (d *Document) acroForm() string {
	if len(d.fields) == 0 {
		return ""
	}
	refs := make([]string, len(d.fields))
	for i, f := range d.fields {
		refs[i] = fmt.Sprintf("%d 0 R", f)
	}
	form := "/AcroForm << /Fields [" + strings.Join(refs, " ") + "]"
	if len(d.fieldFonts) > 0 {
		fonts := make([]string, 0, len(d.fieldFonts))
		for name := range d.fieldFonts {
			fonts = append(fonts, name)
		}
		sort.Strings(fonts)
		form += " /DR << /Font <<"
		for _, name := range fonts {
			form += fmt.Sprintf(" /%s %d 0 R", fieldFontNames[name], d.fieldFonts[name])
		}
		form += " >> >>"
	}
	return form + " >>"
}
