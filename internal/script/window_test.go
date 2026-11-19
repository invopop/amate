package script

import (
	"bytes"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

// settle runs src in a new engine over doc, settles it and returns the
// engine and what it logged.
func settle(t *testing.T, doc, src string) (*Engine, *bytes.Buffer) {
	t.Helper()
	var log bytes.Buffer
	eng := New(parse(t, doc), &log)
	if err := eng.Run(src); err != nil {
		t.Fatal(err)
	}
	eng.Settle()
	return eng, &log
}

// eval returns a JavaScript expression's value as a string.
func eval(t *testing.T, eng *Engine, expr string) string {
	t.Helper()
	v, err := eng.vm.RunString(expr)
	if err != nil {
		t.Fatalf("%s: %v", expr, err)
	}
	return v.String()
}

// TestSettleOrder checks that the load events fire first, DOMContentLoaded
// before load, window.onload and the body's onload after the listeners,
// and that the timers and frames then run in the clock's order, those due
// at the same time in the order they were scheduled.
func TestSettleOrder(t *testing.T) {
	eng, _ := settle(t, `<body onload="log.push('body')"></body>`, `
		var log = [];
		window.addEventListener("load", function(ev) { log.push(ev.type); });
		document.addEventListener("DOMContentLoaded", function(ev) { log.push(ev.type); });
		window.onload = function() { log.push("onload"); };
		setTimeout(function() { log.push("t50"); }, 50);
		setTimeout(function() { log.push("t0a"); }, 0);
		setTimeout(function() { log.push("t0b"); });
		queueMicrotask(function() { log.push("micro"); });
		requestAnimationFrame(function() {
			log.push("raf1");
			requestAnimationFrame(function() { log.push("raf2"); });
			setTimeout(function() { log.push("t-in-raf"); }, 100);
		});
		log.push("script");
	`)
	want := "script,DOMContentLoaded,load,onload,body,t0a,t0b,micro,raf1,raf2,t50,t-in-raf"
	if got := eval(t, eng, `log.join(",")`); got != want {
		t.Errorf("order\n got %s\nwant %s", got, want)
	}
}

// TestTimers checks the timers' arguments, intervals, cancelling and the
// clock the animation frames receive.
func TestTimers(t *testing.T) {
	eng, _ := settle(t, `<body></body>`, `
		var args = "", n = 0, m = 0, frames = [], never = [];
		setTimeout(function(a, b) { args = a + b; }, 0, "x", "y");
		var iv = setInterval(function() { if (++n == 3) clearInterval(iv); }, 10);
		var iz = setInterval(function() { if (++m == 5) clearInterval(iz); }, 0);
		never.push(setTimeout(function() { never.push("timeout"); }, 5));
		clearTimeout(never[0]);
		var f = requestAnimationFrame(function() { never.push("frame"); });
		cancelAnimationFrame(f);
		setTimeout(function() {
			requestAnimationFrame(function(ts) { frames.push(ts); });
		}, 20);
		requestAnimationFrame(function(ts) { frames.push(ts); });
		var bad = [setTimeout("not a function"), requestAnimationFrame(null)];
		setTimeout(function() { args += "!"; }, -5);
		setTimeout(function() { args += "?"; }, "soon");
	`)
	for expr, want := range map[string]string{
		`args`:                     "xy!?",
		`n`:                        "3",
		`m`:                        "5",
		`never.length`:             "1",
		`frames.join(",")`:         "16,32",
		`bad.join(",")`:            "0,0",
		`typeof never[0]`:          "number",
		`window === self`:          "true",
		`typeof window.setTimeout`: "function",
	} {
		if got := eval(t, eng, expr); got != want {
			t.Errorf("%s = %s, want %s", expr, got, want)
		}
	}
}

// TestSettleErrors checks that a callback that throws is reported and
// does not stop the others.
func TestSettleErrors(t *testing.T) {
	eng, log := settle(t, `<body></body>`, `
		var ran = [];
		window.addEventListener("load", function() { throw new Error("in load"); });
		window.addEventListener("load", function() { ran.push("load"); });
		setTimeout(function() { undefinedFunction(); }, 1);
		setTimeout(function() { ran.push("timer"); }, 2);
	`)
	if got := eval(t, eng, `ran.join(",")`); got != "load,timer" {
		t.Errorf("ran %q, want load,timer", got)
	}
	for _, want := range []string{"in load", "undefinedFunction"} {
		if !strings.Contains(log.String(), want) {
			t.Errorf("log %q does not report %q", log, want)
		}
	}
}

// TestSettleEnds checks that a script that keeps scheduling itself stops
// after maxTasks callbacks, and that a second Settle has nothing left.
func TestSettleEnds(t *testing.T) {
	for name, src := range map[string]string{
		"frames":   `var k = 0; requestAnimationFrame(function again() { k++; requestAnimationFrame(again); });`,
		"interval": `var k = 0; setInterval(function() { k++; }, 0);`,
	} {
		eng, _ := settle(t, `<body></body>`, src)
		if got := eval(t, eng, `k`); got != "10000" {
			t.Errorf("%s: ran %s callbacks, want maxTasks (%d)", name, got, maxTasks)
		}
		eng.Settle()
		if got := eval(t, eng, `k`); got != "10000" {
			t.Errorf("%s: a second Settle ran more callbacks (%s)", name, got)
		}
	}
}

// TestNamedElements checks that elements with an id are globals, except
// where the id is not a name or the global already exists.
func TestNamedElements(t *testing.T) {
	eng, _ := settle(t, `<body><div id="mc">a</div><p id="two words"></p><p id="9x"></p><div id="document"></div></body>`, ``)
	for expr, want := range map[string]string{
		`mc.textContent`:      "a",
		`window.mc === mc`:    "true",
		`typeof window["9x"]`: "undefined",
		`document.nodeName`:   "#document",
	} {
		if got := eval(t, eng, expr); got != want {
			t.Errorf("%s = %s, want %s", expr, got, want)
		}
	}
}

func TestIdentifier(t *testing.T) {
	for s, want := range map[string]bool{
		"mc": true, "_a1": true, "$": true, "é": true, "A_9": true,
		"": false, "9x": false, "a-b": false, "a b": false, "a.b": false,
	} {
		if got := identifier(s); got != want {
			t.Errorf("identifier(%q) = %v, want %v", s, got, want)
		}
	}
}

// TestClassList checks classList against the class attribute it edits,
// and that every change marks the document changed.
func TestClassList(t *testing.T) {
	doc := parse(t, `<html class="reftest-wait"><body><div id="mc" class="a b"></div></body></html>`)
	eng := New(doc, nil)
	eng.SetBoxes(nil)
	err := eng.Run(`
		var cl = mc.classList, seen = [cl.length, cl.contains("a"), cl.contains("z")];
		cl.remove("a");
		cl.add("c", "b", "d");
		seen.push(cl.toggle("d"), cl.toggle("e"), cl.toggle("b", true), cl.toggle("x", false));
		document.documentElement.classList.remove("reftest-wait");
	`)
	if err != nil {
		t.Fatal(err)
	}
	if got := eval(t, eng, `seen.join(",")`); got != "2,true,false,false,true,true,false" {
		t.Errorf("results %s", got)
	}
	div := findBy(doc, func(m *html.Node) bool { return attr(m, "id") == "mc" })
	if c := attr(div, "class"); c != "b c e" {
		t.Errorf("class %q, want %q", c, "b c e")
	}
	if c := attr(findTag(doc, "html"), "class"); c != "" {
		t.Errorf("html class %q, want empty", c)
	}
	if !eng.Dirty() {
		t.Error("document not marked changed")
	}
}

// TestMetrics checks the sizes scripts read from the last layout, in CSS
// pixels, and that an element without a box reads zero.
func TestMetrics(t *testing.T) {
	doc := parse(t, `<body><div id="a"></div><div id="b"></div></body>`)
	eng := New(doc, nil)
	a := findBy(doc, func(m *html.Node) bool { return attr(m, "id") == "a" })
	eng.SetBoxes(map[*html.Node][]Box{a: {{PageNum: 1, X: 3, Y: 6, W: 30, H: 15}, {PageNum: 2, W: 99, H: 99}}})
	for expr, want := range map[string]string{
		`a.offsetLeft`:   "4",
		`a.offsetTop`:    "8",
		`a.offsetWidth`:  "40",
		`a.offsetHeight`: "20",
		`a.clientWidth`:  "40",
		`a.clientTop`:    "0",
		`a.clientLeft`:   "0",
		`a.scrollHeight`: "20",
		`a.scrollTop`:    "0",
		`a.scrollLeft`:   "0",
		`b.offsetWidth`:  "0",
		`(function(r) { return [r.x, r.y, r.width, r.height, r.right, r.bottom].join(","); })(a.getBoundingClientRect())`: "4,8,40,20,44,28",
		`b.getBoundingClientRect().right`: "0",
	} {
		if got := eval(t, eng, expr); got != want {
			t.Errorf("%s = %s, want %s", expr, got, want)
		}
	}
}
