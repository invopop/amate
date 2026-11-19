//go:build !noscript

package amate_test

import (
	"context"
	"testing"

	"github.com/invopop/amate"
)

// TestRenderScriptChanges checks that the document a script leaves
// behind is the one rendered, without a post-layout function: here a
// timer started on load adds a second page.
func TestRenderScriptChanges(t *testing.T) {
	src := []byte(`<html><body><p>one</p><script>
		window.addEventListener("load", function () {
			setTimeout(function () {
				var p = document.createElement("p");
				p.setAttribute("style", "break-before: page");
				p.appendChild(document.createTextNode("two"));
				document.body.appendChild(p);
			}, 10);
		});
	</script></body></html>`)
	pdf, err := amate.Render(context.Background(), src, amate.Options{Fetch: offline, CacheDir: t.TempDir(), Scripting: true})
	if err != nil {
		t.Fatal(err)
	}
	if n := len(pageObjects.FindAll(pdf, -1)); n != 2 {
		t.Errorf("%d pages, want 2", n)
	}
}
