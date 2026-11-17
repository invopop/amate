// Package guard carries a panic from a worker goroutine to the one that
// waits for it, so a bug met while rendering a document fails that
// render instead of the process. A worker runs each unit of work
// through Run and keeps the first PanicError; the waiting goroutine raises
// it again, and Render turns it into an error with the worker's stack.
package guard

import (
	"fmt"
	"runtime/debug"
)

// PanicError is a recovered panic with the stack of the goroutine it
// happened on.
type PanicError struct {
	Value any
	Stack []byte
}

func (p *PanicError) Error() string { return fmt.Sprintf("panic: %v\n%s", p.Value, p.Stack) }

// Run calls f and returns the panic it raised, if any.
func Run(f func()) (p *PanicError) {
	defer func() {
		if r := recover(); r != nil {
			p = From(r)
		}
	}()
	f()
	return nil
}

// From wraps a recovered value with the current stack; a PanicError raised
// again keeps its own.
func From(r any) *PanicError {
	if p, ok := r.(*PanicError); ok {
		return p
	}
	return &PanicError{Value: r, Stack: debug.Stack()}
}
