//go:build noscript

package merino

import (
	"context"
	"errors"
	"io"

	"github.com/invopop/merino/internal/css"
	"github.com/invopop/merino/internal/layout"
	"github.com/invopop/merino/internal/text"
	"golang.org/x/net/html"
)

// ErrNoScripting is returned when Options.Scripting is set on a build made
// with the noscript tag, which leaves the JavaScript engine out (it is
// about 18 MB of a WebAssembly build).
var ErrNoScripting = errors.New("merino: built without scripting (noscript tag)")

func runScripts(_ context.Context, _ *html.Node, _ []*css.Stylesheet, _ *text.Fonts, _ layout.ImageLoader, _ string, _ func(string) ([]byte, error), _ io.Writer, _ *layout.Result) (*layout.Result, error) {
	return nil, ErrNoScripting
}
