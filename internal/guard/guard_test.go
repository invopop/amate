package guard

import (
	"strings"
	"testing"
)

// TestRun checks that a panic comes back with the stack of where it
// happened, that one raised again is kept rather than wrapped, and
// that a clean run returns nothing.
func TestRun(t *testing.T) {
	if p := Run(func() {}); p != nil {
		t.Fatalf("a clean run returned %v", p)
	}
	p := Run(func() { panic("boom") })
	if p == nil || p.Value != "boom" {
		t.Fatalf("got %v", p)
	}
	if !strings.Contains(string(p.Stack), "guard_test.go") {
		t.Errorf("the stack lacks the panic site:\n%s", p.Stack)
	}
	if !strings.HasPrefix(p.Error(), "panic: boom\n") {
		t.Errorf("error text %q", p.Error())
	}
	if again := Run(func() { panic(p) }); again != p {
		t.Error("a PanicError raised again was wrapped")
	}
}
