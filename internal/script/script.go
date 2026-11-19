// Package script runs a document's JavaScript the way the reference
// renderer does: the scripts execute once against a small DOM, and the
// functions they register with the post-layout hook (api.go) run after
// each layout with access to the boxes elements produced, so a script can
// move content, insert page breaks or fill in page-dependent text and ask
// for another layout.
package script

import (
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/andybalholm/cascadia"
	"github.com/dop251/goja"
	"golang.org/x/net/html"
)

// Box is the position of one fragment of an element on a page, in points
// from the page's top left corner, as the element box query reports it.
type Box struct {
	PageNum    int // 1-based
	X, Y, W, H float64
}

// Engine holds a JavaScript runtime bound to one document.
type Engine struct {
	vm       *goja.Runtime
	doc      *html.Node
	debug    io.Writer
	wrappers map[*html.Node]*goja.Object
	queue    []goja.Callable
	boxes    map[*html.Node][]Box
	dirty    bool

	// The event loop (window.go): the clock in milliseconds, the
	// timers and frames waiting, and the load listeners.
	now       float64
	seq       int
	tasks     []*task
	listeners map[string][]goja.Callable
}

// New binds a runtime to the document. debug receives console.log output.
func New(doc *html.Node, debug io.Writer) *Engine {
	e := &Engine{vm: goja.New(), doc: doc, debug: debug, wrappers: map[*html.Node]*goja.Object{}, listeners: map[string][]goja.Callable{}}
	_ = e.vm.Set("document", e.documentObject())
	_ = e.vm.Set(apiGlobal, e.apiObject())
	console := e.vm.NewObject()
	_ = console.Set("log", e.fn(func(call goja.FunctionCall) goja.Value {
		e.log(call.Arguments...)
		return goja.Undefined()
	}))
	_ = e.vm.Set("console", console)
	e.installWindow()
	return e
}

// Run executes a script. Errors are reported, not raised: a failing
// script leaves the document as it was.
func (e *Engine) Run(src string) error {
	_, err := e.vm.RunString(src)
	if err != nil {
		e.log(e.vm.ToValue(fmt.Sprintf("script error: %v", err)))
	}
	return err
}

// TakePostLayout returns the functions registered since the last call.
func (e *Engine) TakePostLayout() []goja.Callable {
	q := e.queue
	e.queue = nil
	return q
}

// TakePostLayoutPeek returns the functions registered since the last
// TakePostLayout without clearing them.
func (e *Engine) TakePostLayoutPeek() []goja.Callable { return e.queue }

// SetBoxes gives the next post-layout functions the elements' boxes.
func (e *Engine) SetBoxes(boxes map[*html.Node][]Box) {
	e.boxes = boxes
	e.dirty = false
}

// Dirty reports whether a script changed the document since SetBoxes.
func (e *Engine) Dirty() bool { return e.dirty }

// Call runs one post-layout function.
func (e *Engine) Call(fn goja.Callable) {
	if _, err := fn(goja.Undefined()); err != nil {
		e.log(e.vm.ToValue(fmt.Sprintf("post-layout error: %v", err)))
	}
}

func (e *Engine) log(args ...goja.Value) {
	if e.debug == nil {
		return
	}
	parts := make([]string, len(args))
	for i, a := range args {
		parts[i] = a.String()
	}
	_, _ = fmt.Fprintln(e.debug, "script:", strings.Join(parts, " "))
}

func (e *Engine) fn(f func(call goja.FunctionCall) goja.Value) goja.Value {
	return e.vm.ToValue(f)
}

// apiObject is the global object the scripts register their post-layout
// functions on.
func (e *Engine) apiObject() *goja.Object {
	o := e.vm.NewObject()
	_ = o.Set("trackBoxes", false)
	_ = o.Set("registerPostLayoutFunc", e.fn(func(call goja.FunctionCall) goja.Value {
		if fn, ok := goja.AssertFunction(call.Argument(0)); ok {
			e.queue = append(e.queue, fn)
		}
		return goja.Undefined()
	}))
	_ = o.Set("registerScriptFunc", e.fn(func(goja.FunctionCall) goja.Value { return goja.Undefined() }))
	return o
}

// nodeObject is the JavaScript view of an element, document or text node.
type nodeObject struct {
	e *Engine
	n *html.Node
}

func (e *Engine) wrap(n *html.Node) goja.Value {
	if n == nil {
		return goja.Null()
	}
	if o, ok := e.wrappers[n]; ok {
		return o
	}
	o := e.vm.NewDynamicObject(&nodeObject{e: e, n: n})
	e.wrappers[n] = o
	return o
}

func (e *Engine) unwrap(v goja.Value) *html.Node {
	if v == nil {
		return nil
	}
	if o, ok := v.(*goja.Object); ok {
		for n, w := range e.wrappers {
			if w == o {
				return n
			}
		}
	}
	return nil
}

func (e *Engine) documentObject() *goja.Object { return e.wrap(e.doc).(*goja.Object) }

func (e *Engine) nodeList(nodes []*html.Node) goja.Value {
	vals := make([]interface{}, len(nodes))
	for i, n := range nodes {
		vals[i] = e.wrap(n)
	}
	return e.vm.NewArray(vals...)
}

func (o *nodeObject) Get(key string) goja.Value {
	if v, ok := o.e.layoutMember(o.n, key); ok {
		return v
	}
	return o.member(key)
}

// member is a DOM member of the node: its tree, attributes and the
// methods that change them.
func (o *nodeObject) member(key string) goja.Value {
	e, n := o.e, o.n
	switch key {
	case "nodeType":
		switch n.Type {
		case html.ElementNode:
			return e.vm.ToValue(1)
		case html.TextNode:
			return e.vm.ToValue(3)
		case html.DocumentNode:
			return e.vm.ToValue(9)
		}
		return e.vm.ToValue(0)
	case "nodeName", "tagName":
		if n.Type == html.ElementNode {
			return e.vm.ToValue(strings.ToUpper(n.Data))
		}
		return e.vm.ToValue("#" + strings.ToLower(nodeTypeName(n)))
	case "id":
		return e.vm.ToValue(attr(n, "id"))
	case "className":
		return e.vm.ToValue(attr(n, "class"))
	case "textContent", "innerText":
		return e.vm.ToValue(textContent(n))
	case "data", "nodeValue":
		if n.Type == html.TextNode {
			return e.vm.ToValue(n.Data)
		}
		return goja.Null()
	case "parentNode", "parentElement":
		return e.wrap(n.Parent)
	case "firstChild":
		return e.wrap(n.FirstChild)
	case "lastChild":
		return e.wrap(n.LastChild)
	case "nextSibling":
		return e.wrap(n.NextSibling)
	case "previousSibling":
		return e.wrap(n.PrevSibling)
	case "firstElementChild":
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if c.Type == html.ElementNode {
				return e.wrap(c)
			}
		}
		return goja.Null()
	case "childNodes", "children":
		var out []*html.Node
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if key == "childNodes" || c.Type == html.ElementNode {
				out = append(out, c)
			}
		}
		return e.nodeList(out)
	case "body", "documentElement", "head":
		if n.Type != html.DocumentNode {
			return goja.Undefined()
		}
		want := key
		if key == "documentElement" {
			want = "html"
		}
		return e.wrap(findTag(n, want))
	case "style":
		return e.vm.NewDynamicObject(&styleObject{e: e, n: n})
	case "dataset":
		return e.vm.NewDynamicObject(&datasetObject{e: e, n: n})
	case "getAttribute":
		return e.fn(func(call goja.FunctionCall) goja.Value {
			name := call.Argument(0).String()
			for _, a := range n.Attr {
				if strings.EqualFold(a.Key, name) {
					return e.vm.ToValue(a.Val)
				}
			}
			return goja.Null()
		})
	case "hasAttribute":
		return e.fn(func(call goja.FunctionCall) goja.Value {
			name := call.Argument(0).String()
			for _, a := range n.Attr {
				if strings.EqualFold(a.Key, name) {
					return e.vm.ToValue(true)
				}
			}
			return e.vm.ToValue(false)
		})
	case "setAttribute":
		return e.fn(func(call goja.FunctionCall) goja.Value {
			setAttr(n, call.Argument(0).String(), call.Argument(1).String())
			e.dirty = true
			return goja.Undefined()
		})
	case "removeAttribute":
		return e.fn(func(call goja.FunctionCall) goja.Value {
			removeAttr(n, call.Argument(0).String())
			e.dirty = true
			return goja.Undefined()
		})
	case "cloneNode":
		return e.fn(func(call goja.FunctionCall) goja.Value {
			return e.wrap(cloneNode(n, call.Argument(0).ToBoolean()))
		})
	case "appendChild":
		return e.fn(func(call goja.FunctionCall) goja.Value {
			c := e.unwrap(call.Argument(0))
			if c != nil {
				detach(c)
				n.AppendChild(c)
				e.dirty = true
			}
			return call.Argument(0)
		})
	case "insertBefore":
		return e.fn(func(call goja.FunctionCall) goja.Value {
			c := e.unwrap(call.Argument(0))
			ref := e.unwrap(call.Argument(1))
			if c != nil {
				detach(c)
				if ref != nil && ref.Parent == n {
					n.InsertBefore(c, ref)
				} else {
					n.AppendChild(c)
				}
				e.dirty = true
			}
			return call.Argument(0)
		})
	case "removeChild":
		return e.fn(func(call goja.FunctionCall) goja.Value {
			c := e.unwrap(call.Argument(0))
			if c != nil && c.Parent == n {
				n.RemoveChild(c)
				e.dirty = true
			}
			return call.Argument(0)
		})
	case "remove":
		return e.fn(func(goja.FunctionCall) goja.Value {
			detach(n)
			e.dirty = true
			return goja.Undefined()
		})
	case "querySelector":
		return e.fn(func(call goja.FunctionCall) goja.Value {
			sel, err := cascadia.Parse(call.Argument(0).String())
			if err != nil {
				return goja.Null()
			}
			return e.wrap(cascadia.Query(n, sel))
		})
	case "querySelectorAll":
		return e.fn(func(call goja.FunctionCall) goja.Value {
			sel, err := cascadia.Parse(call.Argument(0).String())
			if err != nil {
				return e.nodeList(nil)
			}
			return e.nodeList(cascadia.QueryAll(n, sel))
		})
	case "getElementById":
		return e.fn(func(call goja.FunctionCall) goja.Value {
			id := call.Argument(0).String()
			return e.wrap(findBy(n, func(m *html.Node) bool { return attr(m, "id") == id }))
		})
	case "getElementsByTagName":
		return e.fn(func(call goja.FunctionCall) goja.Value {
			tag := strings.ToLower(call.Argument(0).String())
			return e.nodeList(findAll(n, func(m *html.Node) bool { return tag == "*" || m.Data == tag }))
		})
	case "getElementsByClassName":
		return e.fn(func(call goja.FunctionCall) goja.Value {
			cls := call.Argument(0).String()
			return e.nodeList(findAll(n, func(m *html.Node) bool { return hasClass(m, cls) }))
		})
	case "createElement":
		return e.fn(func(call goja.FunctionCall) goja.Value {
			return e.wrap(&html.Node{Type: html.ElementNode, Data: strings.ToLower(call.Argument(0).String())})
		})
	case "createTextNode":
		return e.fn(func(call goja.FunctionCall) goja.Value {
			return e.wrap(&html.Node{Type: html.TextNode, Data: call.Argument(0).String()})
		})
	case boxesMethod:
		return e.fn(func(goja.FunctionCall) goja.Value {
			boxes := e.boxes[n]
			vals := make([]interface{}, len(boxes))
			for i, b := range boxes {
				o := e.vm.NewObject()
				_ = o.Set("pageNum", b.PageNum)
				_ = o.Set("x", b.X)
				_ = o.Set("y", b.Y)
				_ = o.Set("w", b.W)
				_ = o.Set("h", b.H)
				vals[i] = o
			}
			return e.vm.NewArray(vals...)
		})
	}
	return goja.Undefined()
}

func (o *nodeObject) Set(key string, val goja.Value) bool {
	e, n := o.e, o.n
	switch key {
	case "id":
		setAttr(n, "id", val.String())
	case "className":
		setAttr(n, "class", val.String())
	case "textContent", "innerText":
		for n.FirstChild != nil {
			n.RemoveChild(n.FirstChild)
		}
		n.AppendChild(&html.Node{Type: html.TextNode, Data: val.String()})
	case "data", "nodeValue":
		if n.Type == html.TextNode {
			n.Data = val.String()
		}
	case "innerHTML":
		for n.FirstChild != nil {
			n.RemoveChild(n.FirstChild)
		}
		frag, err := html.ParseFragment(strings.NewReader(val.String()), n)
		if err == nil {
			for _, c := range frag {
				n.AppendChild(c)
			}
		}
	default:
		return false
	}
	e.dirty = true
	return true
}

func (o *nodeObject) Has(key string) bool { return !goja.IsUndefined(o.Get(key)) }
func (o *nodeObject) Delete(string) bool  { return false }
func (o *nodeObject) Keys() []string {
	return []string{"id", "className", "textContent", "style", "parentNode", "firstChild", "children"}
}

// styleObject is element.style: reads and writes the style attribute.
type styleObject struct {
	e *Engine
	n *html.Node
}

func (s *styleObject) Get(key string) goja.Value {
	for _, d := range styleDecls(s.n) {
		if d[0] == cssName(key) {
			return s.e.vm.ToValue(d[1])
		}
	}
	return s.e.vm.ToValue("")
}

func (s *styleObject) Set(key string, val goja.Value) bool {
	name := cssName(key)
	decls := styleDecls(s.n)
	found := false
	for i := range decls {
		if decls[i][0] == name {
			decls[i][1] = val.String()
			found = true
		}
	}
	if !found {
		decls = append(decls, [2]string{name, val.String()})
	}
	var parts []string
	for _, d := range decls {
		if d[1] != "" {
			parts = append(parts, d[0]+": "+d[1])
		}
	}
	setAttr(s.n, "style", strings.Join(parts, "; "))
	s.e.dirty = true
	return true
}

func (s *styleObject) Has(string) bool    { return true }
func (s *styleObject) Delete(string) bool { return false }
func (s *styleObject) Keys() []string {
	var ks []string
	for _, d := range styleDecls(s.n) {
		ks = append(ks, d[0])
	}
	return ks
}

// datasetObject is element.dataset over data-* attributes.
type datasetObject struct {
	e *Engine
	n *html.Node
}

func (d *datasetObject) Get(key string) goja.Value {
	return d.e.vm.ToValue(attr(d.n, "data-"+cssName(key)))
}

func (d *datasetObject) Set(key string, val goja.Value) bool {
	setAttr(d.n, "data-"+cssName(key), val.String())
	d.e.dirty = true
	return true
}

func (d *datasetObject) Has(key string) bool    { return attr(d.n, "data-"+cssName(key)) != "" }
func (d *datasetObject) Delete(key string) bool { removeAttr(d.n, "data-"+cssName(key)); return true }
func (d *datasetObject) Keys() []string {
	var ks []string
	for _, a := range d.n.Attr {
		if strings.HasPrefix(a.Key, "data-") {
			ks = append(ks, a.Key[5:])
		}
	}
	sort.Strings(ks)
	return ks
}

// cssName turns a camelCase property name into its CSS spelling.
func cssName(js string) string {
	var sb strings.Builder
	for _, r := range js {
		if r >= 'A' && r <= 'Z' {
			sb.WriteByte('-')
			sb.WriteRune(r + ('a' - 'A'))
		} else {
			sb.WriteRune(r)
		}
	}
	return sb.String()
}

func styleDecls(n *html.Node) [][2]string {
	var out [][2]string
	for _, part := range strings.Split(attr(n, "style"), ";") {
		name, val, ok := strings.Cut(part, ":")
		if !ok {
			continue
		}
		out = append(out, [2]string{strings.ToLower(strings.TrimSpace(name)), strings.TrimSpace(val)})
	}
	return out
}

func attr(n *html.Node, key string) string {
	if n == nil {
		return ""
	}
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

func setAttr(n *html.Node, key, val string) {
	key = strings.ToLower(key)
	for i := range n.Attr {
		if n.Attr[i].Key == key {
			n.Attr[i].Val = val
			return
		}
	}
	n.Attr = append(n.Attr, html.Attribute{Key: key, Val: val})
}

func removeAttr(n *html.Node, key string) {
	key = strings.ToLower(key)
	for i := range n.Attr {
		if n.Attr[i].Key == key {
			n.Attr = append(n.Attr[:i], n.Attr[i+1:]...)
			return
		}
	}
}

func hasClass(n *html.Node, cls string) bool {
	for _, c := range strings.Fields(attr(n, "class")) {
		if c == cls {
			return true
		}
	}
	return false
}

func textContent(n *html.Node) string {
	var sb strings.Builder
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.TextNode {
			sb.WriteString(n.Data)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return sb.String()
}

func nodeTypeName(n *html.Node) string {
	switch n.Type {
	case html.TextNode:
		return "text"
	case html.DocumentNode:
		return "document"
	case html.CommentNode:
		return "comment"
	}
	return "node"
}

func detach(n *html.Node) {
	if n.Parent != nil {
		n.Parent.RemoveChild(n)
	}
}

func cloneNode(n *html.Node, deep bool) *html.Node {
	c := &html.Node{Type: n.Type, DataAtom: n.DataAtom, Data: n.Data, Namespace: n.Namespace,
		Attr: append([]html.Attribute(nil), n.Attr...)}
	if deep {
		for k := n.FirstChild; k != nil; k = k.NextSibling {
			c.AppendChild(cloneNode(k, true))
		}
	}
	return c
}

func findTag(n *html.Node, tag string) *html.Node {
	return findBy(n, func(m *html.Node) bool { return m.Data == tag })
}

func findBy(n *html.Node, pred func(*html.Node) bool) *html.Node {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && pred(c) {
			return c
		}
		if m := findBy(c, pred); m != nil {
			return m
		}
	}
	return nil
}

func findAll(n *html.Node, pred func(*html.Node) bool) []*html.Node {
	var out []*html.Node
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if c.Type == html.ElementNode && pred(c) {
				out = append(out, c)
			}
			walk(c)
		}
	}
	walk(n)
	return out
}
