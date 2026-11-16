//go:build mage

package main

import (
	"github.com/magefile/mage/mg"
	"github.com/magefile/mage/sh"
)

// Build compiles the CLI into bin/merino.
func Build() error {
	return sh.RunV("go", "build", "-o", "bin/merino", "./cmd/merino")
}

// Test runs the test suite with the race detector.
func Test() error {
	return sh.RunV("go", "test", "-race", "./...")
}

// Lint runs golangci-lint with the repository configuration.
func Lint() error {
	return sh.RunV("golangci-lint", "run")
}

// Check runs lint and the tests, as CI does.
func Check() {
	mg.SerialDeps(Lint, Test)
}
