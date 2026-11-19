package script

import (
	"math"
	"sort"
	"strings"

	"github.com/dop251/goja"
	"golang.org/x/net/html"
)

// The window a document's scripts finish building it in. A document is
// rendered once, so the browser's event loop runs to completion before
// layout: the load events fire, then every timer and animation frame in
// the order of a clock that jumps from one to the next, until none is
// left. Elements with an id are globals, as browsers make them.

// maxTasks bounds the callbacks one document's event loop runs, so a
// script that keeps scheduling itself ends.
const maxTasks = 10000

// frameMS is the clock's step between animation frames.
const frameMS = 16.0

// task is a timer or animation frame waiting to run.
type task struct {
	at       float64
	seq      int
	id       int
	fn       goja.Callable
	args     []goja.Value
	interval float64 // > 0: a setInterval that runs again
	frame    bool
}

// installWindow defines window, its timers and the named elements.
func (e *Engine) installWindow() {
	g := e.vm.GlobalObject()
	_ = g.Set("window", g)
	_ = g.Set("self", g)
	schedule := func(call goja.FunctionCall, interval bool) goja.Value {
		fn, ok := goja.AssertFunction(call.Argument(0))
		if !ok {
			return e.vm.ToValue(0)
		}
		delay := math.Max(call.Argument(1).ToFloat(), 0)
		if math.IsNaN(delay) {
			delay = 0
		}
		// The runtime reuses the arguments' storage: the timer keeps a copy.
		var args []goja.Value
		if len(call.Arguments) > 2 {
			args = append(args, call.Arguments[2:]...)
		}
		t := e.addTask(e.now+delay, fn, args)
		if interval {
			t.interval = math.Max(delay, 1)
		}
		return e.vm.ToValue(t.id)
	}
	cancel := e.fn(func(call goja.FunctionCall) goja.Value {
		id := int(call.Argument(0).ToInteger())
		for i, t := range e.tasks {
			if t.id == id {
				e.tasks = append(e.tasks[:i], e.tasks[i+1:]...)
				break
			}
		}
		return goja.Undefined()
	})
	_ = g.Set("setTimeout", e.fn(func(call goja.FunctionCall) goja.Value { return schedule(call, false) }))
	_ = g.Set("setInterval", e.fn(func(call goja.FunctionCall) goja.Value { return schedule(call, true) }))
	_ = g.Set("clearTimeout", cancel)
	_ = g.Set("clearInterval", cancel)
	_ = g.Set("cancelAnimationFrame", cancel)
	_ = g.Set("requestAnimationFrame", e.fn(func(call goja.FunctionCall) goja.Value {
		fn, ok := goja.AssertFunction(call.Argument(0))
		if !ok {
			return e.vm.ToValue(0)
		}
		next := (math.Floor(e.now/frameMS) + 1) * frameMS
		t := e.addTask(next, fn, nil)
		t.frame = true
		return e.vm.ToValue(t.id)
	}))
	_ = g.Set("queueMicrotask", e.fn(func(call goja.FunctionCall) goja.Value {
		if fn, ok := goja.AssertFunction(call.Argument(0)); ok {
			e.addTask(e.now, fn, nil)
		}
		return goja.Undefined()
	}))
	_ = g.Set("addEventListener", e.listen())
	_ = g.Set("removeEventListener", e.fn(func(goja.FunctionCall) goja.Value { return goja.Undefined() }))
	_ = g.Set("getComputedStyle", e.fn(func(call goja.FunctionCall) goja.Value {
		if n := e.unwrap(call.Argument(0)); n != nil {
			return e.vm.NewDynamicObject(&styleObject{e: e, n: n})
		}
		return goja.Undefined()
	}))
	for _, n := range findAll(e.doc, func(m *html.Node) bool { return attr(m, "id") != "" }) {
		id := attr(n, "id")
		if identifier(id) && g.Get(id) == nil {
			_ = g.Set(id, e.wrap(n))
		}
	}
}

// identifier reports whether s can be a JavaScript global's name.
func identifier(s string) bool {
	for i, r := range s {
		ok := r == '_' || r == '$' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r > 0x7f
		if !ok && (i == 0 || r < '0' || r > '9') {
			return false
		}
	}
	return s != ""
}

// listen is addEventListener: the load events are kept to fire once the
// scripts have run; the document's other events never happen.
func (e *Engine) listen() goja.Value {
	return e.fn(func(call goja.FunctionCall) goja.Value {
		typ := strings.ToLower(call.Argument(0).String())
		fn, ok := goja.AssertFunction(call.Argument(1))
		if ok && (typ == "load" || typ == "domcontentloaded") {
			e.listeners[typ] = append(e.listeners[typ], fn)
		}
		return goja.Undefined()
	})
}

func (e *Engine) addTask(at float64, fn goja.Callable, args []goja.Value) *task {
	e.seq++
	t := &task{at: at, seq: e.seq, id: e.seq, fn: fn, args: args}
	e.tasks = append(e.tasks, t)
	return t
}

// Settle fires the load events and runs the timers and animation frames
// they and the scripts scheduled, until none is left.
func (e *Engine) Settle() {
	e.fire("domcontentloaded")
	e.fire("load")
	g := e.vm.GlobalObject()
	if fn, ok := goja.AssertFunction(g.Get("onload")); ok {
		e.call(fn, e.event("load"))
	}
	if body := findTag(e.doc, "body"); body != nil {
		if src := attr(body, "onload"); src != "" {
			_ = e.Run(src)
		}
	}
	for ran := 0; len(e.tasks) > 0 && ran < maxTasks; ran++ {
		sort.SliceStable(e.tasks, func(i, j int) bool {
			if e.tasks[i].at != e.tasks[j].at {
				return e.tasks[i].at < e.tasks[j].at
			}
			return e.tasks[i].seq < e.tasks[j].seq
		})
		t := e.tasks[0]
		e.tasks = e.tasks[1:]
		e.now = math.Max(e.now, t.at)
		args := t.args
		if t.frame {
			args = []goja.Value{e.vm.ToValue(e.now)}
		}
		if t.interval > 0 {
			e.seq++
			e.tasks = append(e.tasks, &task{at: e.now + t.interval, seq: e.seq, id: t.id, fn: t.fn, args: t.args, interval: t.interval})
		}
		e.call(t.fn, args...)
	}
	e.tasks = nil
}

func (e *Engine) fire(typ string) {
	fns := e.listeners[typ]
	e.listeners[typ] = nil
	for _, fn := range fns {
		e.call(fn, e.event(typ))
	}
}

// event is the event object a listener receives.
func (e *Engine) event(typ string) goja.Value {
	o := e.vm.NewObject()
	if typ == "domcontentloaded" {
		typ = "DOMContentLoaded"
	}
	_ = o.Set("type", typ)
	_ = o.Set("target", e.documentObject())
	return o
}

func (e *Engine) call(fn goja.Callable, args ...goja.Value) {
	if _, err := fn(goja.Undefined(), args...); err != nil {
		e.log(e.vm.ToValue("script error: " + err.Error()))
	}
}

// pxPerPt converts the layout's points to the CSS pixels scripts read.
const pxPerPt = 4.0 / 3

// metric is one of an element's offset, client or scroll sizes, from the
// first box of the last layout (zero before it): scripts read them
// mostly to make the browser lay out before a change.
func (e *Engine) metric(n *html.Node, key string) float64 {
	bs := e.boxes[n]
	if len(bs) == 0 || strings.HasPrefix(key, "scroll") && (strings.HasSuffix(key, "Top") || strings.HasSuffix(key, "Left")) {
		return 0
	}
	b := bs[0]
	switch {
	case strings.HasSuffix(key, "Top"):
		if strings.HasPrefix(key, "client") {
			return 0
		}
		return math.Round(b.Y * pxPerPt)
	case strings.HasSuffix(key, "Left"):
		if strings.HasPrefix(key, "client") {
			return 0
		}
		return math.Round(b.X * pxPerPt)
	case strings.HasSuffix(key, "Width"):
		return math.Round(b.W * pxPerPt)
	}
	return math.Round(b.H * pxPerPt)
}

// classList is element.classList over the class attribute.
func (e *Engine) classList(n *html.Node) goja.Value {
	classes := func() []string { return strings.Fields(attr(n, "class")) }
	set := func(cs []string) {
		setAttr(n, "class", strings.Join(cs, " "))
		e.dirty = true
	}
	has := func(c string) bool {
		for _, x := range classes() {
			if x == c {
				return true
			}
		}
		return false
	}
	remove := func(c string) {
		var out []string
		for _, x := range classes() {
			if x != c {
				out = append(out, x)
			}
		}
		set(out)
	}
	o := e.vm.NewObject()
	_ = o.Set("contains", e.fn(func(call goja.FunctionCall) goja.Value {
		return e.vm.ToValue(has(call.Argument(0).String()))
	}))
	_ = o.Set("add", e.fn(func(call goja.FunctionCall) goja.Value {
		for _, a := range call.Arguments {
			if c := a.String(); !has(c) {
				set(append(classes(), c))
			}
		}
		return goja.Undefined()
	}))
	_ = o.Set("remove", e.fn(func(call goja.FunctionCall) goja.Value {
		for _, a := range call.Arguments {
			remove(a.String())
		}
		return goja.Undefined()
	}))
	_ = o.Set("toggle", e.fn(func(call goja.FunctionCall) goja.Value {
		c := call.Argument(0).String()
		on := !has(c)
		if len(call.Arguments) > 1 {
			on = call.Argument(1).ToBoolean()
		}
		if on && !has(c) {
			set(append(classes(), c))
		} else if !on {
			remove(c)
		}
		return e.vm.ToValue(on)
	}))
	_ = o.Set("length", len(classes()))
	return o
}

// layoutMember is an element member scripts read from the layout or use
// to follow it: classList, the event listeners, the offset, client and
// scroll sizes and getBoundingClientRect.
func (e *Engine) layoutMember(n *html.Node, key string) (goja.Value, bool) {
	switch key {
	case "classList":
		return e.classList(n), true
	case "addEventListener":
		return e.listen(), true
	case "removeEventListener":
		return e.fn(func(goja.FunctionCall) goja.Value { return goja.Undefined() }), true
	case "offsetTop", "offsetLeft", "offsetWidth", "offsetHeight",
		"clientTop", "clientLeft", "clientWidth", "clientHeight",
		"scrollWidth", "scrollHeight", "scrollTop", "scrollLeft":
		return e.vm.ToValue(e.metric(n, key)), true
	case "getBoundingClientRect":
		return e.fn(func(goja.FunctionCall) goja.Value {
			o := e.vm.NewObject()
			var b Box
			if bs := e.boxes[n]; len(bs) > 0 {
				b = bs[0]
			}
			for k, v := range map[string]float64{"x": b.X, "y": b.Y, "left": b.X, "top": b.Y,
				"width": b.W, "height": b.H, "right": b.X + b.W, "bottom": b.Y + b.H} {
				_ = o.Set(k, v*pxPerPt)
			}
			return o
		}), true
	}
	return nil, false
}
