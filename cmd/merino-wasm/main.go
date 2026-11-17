//go:build js && wasm

// Command merino-wasm is merino for the browser (and Node): it registers
// a global merinoRender(html, options) that returns a Promise resolving
// to the PDF as a Uint8Array.
//
//	const pdf = await merinoRender(html, { base: "https://example.com/", scripting: true })
//
// Remote stylesheets, fonts and images are fetched with the host's fetch
// (Go's net/http uses it under js/wasm), so they must allow CORS; relative
// references need options.base. There is no font cache between calls
// and no system fonts: documents fall back to the bundled Liberation and
// Noto Sans Arabic faces.
//
// Options: base (string), scripting (bool), title (string), creator
// (string), pdfProfile (string, e.g. "PDF/A-3b"), fetch (an async
// function (url) => Uint8Array that replaces the built-in download, for a
// proxy, a cache or credentials; Go turns its fetch transport off under
// Node, so Node hosts must pass one).
package main

import (
	"context"
	"errors"
	"fmt"
	"syscall/js"

	"github.com/invopop/merino"
)

func main() {
	js.Global().Set("merinoRender", js.FuncOf(render))
	js.Global().Set("merinoVersion", merino.Version)
	select {}
}

func render(_ js.Value, args []js.Value) any {
	if len(args) < 1 || args[0].Type() != js.TypeString {
		return reject("merinoRender(html, options): html must be a string")
	}
	src := args[0].String()
	var o merino.Options
	if len(args) > 1 && args[1].Type() == js.TypeObject {
		opts := args[1]
		o.Base = str(opts, "base")
		o.Title = str(opts, "title")
		o.Creator = str(opts, "creator")
		o.PDFProfile = str(opts, "pdfProfile")
		if v := opts.Get("scripting"); v.Type() == js.TypeBoolean {
			o.Scripting = v.Bool()
		}
		if f := opts.Get("fetch"); f.Type() == js.TypeFunction {
			o.Fetch = jsFetch(f)
		}
	}
	return js.Global().Get("Promise").New(js.FuncOf(func(_ js.Value, p []js.Value) any {
		resolve, rejectFn := p[0], p[1]
		go func() {
			out, err := merino.Render(context.Background(), []byte(src), o)
			if err != nil {
				rejectFn.Invoke(js.Global().Get("Error").New(err.Error()))
				return
			}
			arr := js.Global().Get("Uint8Array").New(len(out))
			js.CopyBytesToJS(arr, out)
			resolve.Invoke(arr)
		}()
		return nil
	}))
}

func str(v js.Value, key string) string {
	if f := v.Get(key); f.Type() == js.TypeString {
		return f.String()
	}
	return ""
}

func reject(msg string) any {
	return js.Global().Get("Promise").Call("reject", js.Global().Get("Error").New(msg))
}

// jsFetch adapts a JS async function (url) => Uint8Array | ArrayBuffer to
// a merino fetcher. It blocks the calling goroutine only; the JS event
// loop keeps running.
func jsFetch(f js.Value) merino.Fetcher {
	return func(ctx context.Context, url string) ([]byte, error) {
		type result struct {
			b   []byte
			err error
		}
		ch := make(chan result, 1)
		var onOK, onErr js.Func
		onOK = js.FuncOf(func(_ js.Value, a []js.Value) any {
			defer onOK.Release()
			defer onErr.Release()
			v := a[0]
			if v.InstanceOf(js.Global().Get("ArrayBuffer")) {
				v = js.Global().Get("Uint8Array").New(v)
			}
			if !v.InstanceOf(js.Global().Get("Uint8Array")) {
				ch <- result{err: fmt.Errorf("fetch %s: expected a Uint8Array", url)}
				return nil
			}
			b := make([]byte, v.Get("length").Int())
			js.CopyBytesToGo(b, v)
			ch <- result{b: b}
			return nil
		})
		onErr = js.FuncOf(func(_ js.Value, a []js.Value) any {
			defer onOK.Release()
			defer onErr.Release()
			msg := "rejected"
			if len(a) > 0 {
				msg = a[0].Call("toString").String()
			}
			ch <- result{err: fmt.Errorf("fetch %s: %s", url, msg)}
			return nil
		})
		js.Global().Get("Promise").Call("resolve", f.Invoke(url)).Call("then", onOK, onErr)
		select {
		case r := <-ch:
			return r.b, r.err
		case <-ctx.Done():
			return nil, errors.Join(ctx.Err(), fmt.Errorf("fetch %s", url))
		}
	}
}
