package script

import (
	"testing"

	"golang.org/x/net/html"
)

// TestSettle checks that the load events, timers and animation frames
// all run before layout, in the clock's order, and that named elements
// and classList work as the web-platform-tests use them.
func TestSettle(t *testing.T) {
	doc := parse(t, `<html class="reftest-wait"><body onload="log.push('body')"><div id="mc" class="a b"></div></body></html>`)
	eng := New(doc, nil)
	err := eng.Run(`
		var log = [];
		window.addEventListener("load", function(ev) { log.push(ev.type); });
		document.addEventListener("DOMContentLoaded", function() { log.push("ready"); });
		setTimeout(function() { log.push("t50"); }, 50);
		setTimeout(function(x) { log.push("t0" + x); }, 0, "!");
		requestAnimationFrame(function() {
			log.push("raf1");
			requestAnimationFrame(function() {
				log.push("raf2");
				mc.style.height = "100px";
				mc.classList.remove("a");
				mc.classList.add("c");
				document.documentElement.classList.remove("reftest-wait");
			});
		});
		var n = 0, iv = setInterval(function() { if (++n == 3) clearInterval(iv); }, 10);
		var cancelled = setTimeout(function() { log.push("never"); }, 5);
		clearTimeout(cancelled);
	`)
	if err != nil {
		t.Fatal(err)
	}
	eng.Settle()
	got, _ := eng.vm.RunString(`log.join(",") + " n=" + n`)
	if want := "ready,load,body,t0!,raf1,raf2,t50 n=3"; got.String() != want {
		t.Errorf("order %q, want %q", got, want)
	}
	div := findBy(doc, func(m *html.Node) bool { return attr(m, "id") == "mc" })
	if c := attr(div, "class"); c != "b c" {
		t.Errorf("class %q, want %q", c, "b c")
	}
	if s := attr(div, "style"); s != "height: 100px" {
		t.Errorf("style %q", s)
	}
	if c := attr(findTag(doc, "html"), "class"); c != "" {
		t.Errorf("html class %q, want empty", c)
	}
	if !eng.Dirty() {
		t.Error("document not marked changed")
	}
}

// TestSettleEnds checks that a script that keeps scheduling itself stops.
func TestSettleEnds(t *testing.T) {
	eng := New(parse(t, `<body></body>`), nil)
	_ = eng.Run(`var k = 0; (function again() { k++; requestAnimationFrame(again); })();`)
	eng.Settle()
	if v, _ := eng.vm.RunString(`k`); v.ToInteger() > maxTasks+1 {
		t.Errorf("ran %d frames", v.ToInteger())
	}
}
