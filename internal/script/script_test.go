package script

import (
	"strings"
	"testing"

	"golang.org/x/net/html"
)

func parse(t *testing.T, src string) *html.Node {
	t.Helper()
	doc, err := html.Parse(strings.NewReader(src))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

// TestDOMSubset exercises what the multipage script needs: lookups,
// cloning, insertion, attributes, style and text changes, and boxes.
func TestDOMSubset(t *testing.T) {
	doc := parse(t, `<body><div id="t" class="mp" style="display: none"><span class="amount">0</span></div><p class="tail">end</p><table><tr data-subtotal="5"><td>x</td></tr></table></body>`)
	eng := New(doc, nil)
	var find func(n *html.Node, cls string) *html.Node
	find = func(n *html.Node, cls string) *html.Node {
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if hasClass(c, cls) {
				return c
			}
			if m := find(c, cls); m != nil {
				return m
			}
		}
		return nil
	}
	eng.SetBoxes(map[*html.Node][]Box{find(doc, "tail"): {{PageNum: 3, X: 1, Y: 2, W: 3, H: 4}}})
	err := eng.Run(`
		var templ = document.getElementById("t");
		var el = templ.cloneNode(true);
		el.id = templ.id.replace("t", "copy");
		el.setAttribute("style", "-prince-float-defer-page: 1");
		el.style.display = "block";
		var body = document.getElementsByTagName("body")[0];
		body.insertBefore(el, body.firstChild);
		el.querySelector(".amount").textContent = "42";
		var page = document.querySelector(".tail").getPrinceBoxes()[0].pageNum;
		var n = document.querySelectorAll("div").length;
		var sub = document.querySelectorAll("tr[data-subtotal]")[0].getAttribute("data-subtotal");
		Prince.registerPostLayoutFunc(function () { done = page + ":" + n + ":" + sub; });
		var done = "";
	`)
	if err != nil {
		t.Fatal(err)
	}
	if !eng.Dirty() {
		t.Error("document changes should mark the engine dirty")
	}
	body := find(doc, "tail").Parent
	first := body.FirstChild
	if first.Data != "div" || attr(first, "id") != "copy" || attr(first, "style") != "-prince-float-defer-page: 1; display: block" {
		t.Errorf("inserted clone: tag=%s id=%q style=%q", first.Data, attr(first, "id"), attr(first, "style"))
	}
	if got := textContent(first); got != "42" {
		t.Errorf("clone text %q, want 42 (the template keeps its own)", got)
	}
	if got := textContent(find(doc, "mp").NextSibling); got != "0" && textContent(doc) == "" {
		t.Errorf("template text changed: %q", got)
	}
	fns := eng.TakePostLayout()
	if len(fns) != 1 {
		t.Fatalf("%d post-layout functions, want 1", len(fns))
	}
	eng.Call(fns[0])
	v := eng.vm.Get("done")
	if v == nil || v.String() != "3:2:5" {
		t.Errorf("post-layout result %v, want 3:2:5", v)
	}
}
