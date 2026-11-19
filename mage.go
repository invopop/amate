//go:build mage

package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/magefile/mage/mg"
	"github.com/magefile/mage/sh"

	"github.com/invopop/merino/internal/gallery"
)

// Build compiles the CLI into bin/merino without the symbol tables and
// DWARF data (a third of the file); `go build ./cmd/merino` keeps them.
func Build() error {
	return sh.RunV("go", "build", "-trimpath", "-ldflags=-s -w", "-o", "bin/merino", "./cmd/merino")
}

// Wasm builds the WebAssembly module for browsers and Node into
// bin/wasm: merino.wasm (with scripting), merino-noscript.wasm (without
// the JavaScript engine, 18 MB smaller), Go's wasm_exec.js loader and
// the demo page.
func Wasm() error {
	env := map[string]string{"GOOS": "js", "GOARCH": "wasm"}
	if err := os.MkdirAll("bin/wasm", 0o755); err != nil {
		return err
	}
	flags := []string{"build", "-trimpath", "-ldflags=-s -w"}
	if err := sh.RunWithV(env, "go", append(flags, "-o", "bin/wasm/merino.wasm", "./cmd/merino-wasm")...); err != nil {
		return err
	}
	if err := sh.RunWithV(env, "go", append(flags, "-tags", "noscript", "-o", "bin/wasm/merino-noscript.wasm", "./cmd/merino-wasm")...); err != nil {
		return err
	}
	root, err := sh.Output("go", "env", "GOROOT")
	if err != nil {
		return err
	}
	if err := sh.Copy("bin/wasm/wasm_exec.js", filepath.Join(strings.TrimSpace(root), "lib", "wasm", "wasm_exec.js")); err != nil {
		return err
	}
	return sh.Copy("bin/wasm/index.html", "cmd/merino-wasm/index.html")
}

// Test runs the test suite with the race detector.
func Test() error {
	return sh.RunV("go", "test", "-race", "./...")
}

// Lint runs golangci-lint with the repository configuration.
func Lint() error {
	return sh.RunV("golangci-lint", "run")
}

// Examples renders testdata/examples (see its README): a preview image
// of each gobl.html and Gotenberg document, and the web-platform-tests
// results. PDFs go to bin/examples. It needs pdftoppm (poppler-utils)
// and network access for the documents' web fonts and logos.
func Examples(ctx context.Context) error {
	return gallery.Run(ctx, gallery.Options{Root: "testdata/examples", Out: "bin/examples", Log: os.Stdout})
}

// Check runs lint and the tests, as CI does.
func Check() {
	mg.SerialDeps(Lint, Test)
}
